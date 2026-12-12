// Package postintel runs Phase 3 budget-gated async company/investor
// intelligence after a collect job completes.
package postintel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
	db "github.com/debpalash/OpenGTM/apps/backend-go/internal/db/gen"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/queue"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

const (
	// JobType is the durable queue job type claimed by the Go worker.
	JobType = "post_collect_intel"
	// DefaultTopK shortlists the highest-scored leads from a collection job.
	// Raised from 8 → 50 so Combined-mode batches (~25–50 stored) get priority_fit.
	DefaultTopK = 50
	// JobTimeout is the wall-clock limit for one post-collect intel batch.
	JobTimeout = 20 * time.Minute
)

// Payload identifies the finished collect run to research.
type Payload struct {
	WorkspaceID     string  `json:"workspace_id"`
	CollectionJobID string  `json:"collection_job_id"`
	Track           string  `json:"track,omitempty"` // customer | investor
	TopK            int     `json:"top_k,omitempty"`
	LeadIDs         []int64 `json:"lead_ids,omitempty"`
}

// Deps wires the async intel batch.
type Deps struct {
	Pool            *pgxpool.Pool
	Intel           *companyintel.Service // optional shared service (tests)
	NewIntel        func(ws string) *companyintel.Service
	Log             *slog.Logger
	TopK            int
	Getenv          func(string) string
	BusinessContext    func(ctx context.Context, workspaceID string) string
	JobBusinessContext func(ctx context.Context, workspaceID, collectionJobID string) string
}

type leadRow struct {
	ID      int64
	Company string
	Website string
	Score   int
}

func envTopK(getenv func(string) string) int {
	if getenv == nil {
		return DefaultTopK
	}
	raw := strings.TrimSpace(getenv("POST_COLLECT_INTEL_TOP_K"))
	if raw == "" {
		return DefaultTopK
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return DefaultTopK
	}
	if n > 50 {
		return 50
	}
	return n
}

// Handle runs the budget-gated intel batch. HTTP 429 / rate limits soft-fail
// per lead and never fail the durable job.
func Handle(ctx context.Context, d Deps, c *queue.Claim) error {
	var p Payload
	if err := json.Unmarshal(c.Payload, &p); err != nil {
		return &queue.PermanentError{Err: fmt.Errorf("postintel: payload: %w", err)}
	}
	ws := c.WorkspaceID
	if ws == "" {
		ws = p.WorkspaceID
	}
	if ws == "" || p.CollectionJobID == "" {
		return &queue.PermanentError{Err: errors.New("postintel: workspace_id and collection_job_id required")}
	}
	intel := d.Intel
	if d.NewIntel != nil {
		intel = d.NewIntel(ws)
	}
	if d.Pool == nil || intel == nil {
		return &queue.PermanentError{Err: errors.New("postintel: pool/intel not configured")}
	}
	topK := p.TopK
	if topK <= 0 {
		topK = d.TopK
	}
	if topK <= 0 {
		topK = envTopK(d.Getenv)
	}

	leads, err := selectTopLeads(ctx, d.Pool, ws, p.CollectionJobID, p.LeadIDs, topK)
	if err != nil {
		return err
	}
	if len(leads) == 0 {
		d.log().Info("postintel: no leads to research", "workspace_id", ws, "collection_job_id", p.CollectionJobID)
		return nil
	}

	bizCtx := ""
	if d.JobBusinessContext != nil {
		bizCtx = d.JobBusinessContext(ctx, ws, p.CollectionJobID)
	}
	if bizCtx == "" && d.BusinessContext != nil {
		bizCtx = d.BusinessContext(ctx, ws)
	}

	track := NormalizeTrack(p.Track)
	fitCtx := loadJobFitContext(ctx, d.Pool, ws, p.CollectionJobID, track)
	now := time.Now().UTC()
	ok, soft, fail := 0, 0, 0
	for _, lead := range leads {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if strings.TrimSpace(lead.Website) == "" {
			soft++
			continue
		}
		var status string
		var runErr error
		if track == "investor" {
			res, err := intel.AnalyzeInvestor(ctx, companyintel.AnalyzeInvestorRequest{
				WorkspaceID:     ws,
				LeadID:          int32(lead.ID),
				FundName:        lead.Company,
				Website:         lead.Website,
				BusinessContext: bizCtx,
			}, companyintel.AnalyzeOptions{})
			status, runErr = res.Status, err
			if res.Status == "rate_limited" {
				soft++
				d.log().Warn("postintel: rate limited (investor)", "lead_id", lead.ID)
				continue
			}
			if runErr == nil && status != "rate_limited" && status != "llm_error_structured_only" && status != "error" {
				if ferr := applyInvestorFitAfterIntel(ctx, d.Pool, ws, lead, res, fitCtx, now); ferr != nil {
					d.log().Warn("postintel: thesis alignment failed", "lead_id", lead.ID, "err", ferr.Error())
				}
			}
		} else {
			res, err := intel.AnalyzeLead(ctx, companyintel.AnalyzeRequest{
				WorkspaceID:     ws,
				LeadID:          int32(lead.ID),
				CompanyName:     lead.Company,
				Website:         lead.Website,
				BusinessContext: bizCtx,
			}, companyintel.AnalyzeOptions{})
			status, runErr = res.Status, err
			if runErr == nil && status != "rate_limited" && status != "llm_error_structured_only" && status != "error" {
				if ferr := applyCustomerFitAfterIntel(ctx, d.Pool, ws, lead, res, fitCtx, now); ferr != nil {
					d.log().Warn("postintel: product fit failed", "lead_id", lead.ID, "err", ferr.Error())
				}
			}
		}
		if runErr != nil {
			if isSoftRateLimit(runErr) {
				soft++
				d.log().Warn("postintel: soft rate limit", "lead_id", lead.ID, "err", runErr.Error())
				continue
			}
			fail++
			d.log().Warn("postintel: lead failed", "lead_id", lead.ID, "err", runErr.Error())
			continue
		}
		if status == "rate_limited" || status == "llm_error_structured_only" {
			soft++
			continue
		}
		ok++
	}
	d.log().Info("postintel complete",
		"workspace_id", ws,
		"collection_job_id", p.CollectionJobID,
		"track", track,
		"researched", ok,
		"soft_failures", soft,
		"hard_failures", fail,
		"top_k", topK,
	)
	// Soft/hard per-lead failures must not break the durable job (429 resilience).
	return nil
}

func (d Deps) log() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}

func selectTopLeads(ctx context.Context, pool *pgxpool.Pool, ws, jobID string, explicit []int64, topK int) ([]leadRow, error) {
	var out []leadRow
	err := tenancy.InWorkspace(ctx, pool, ws, func(tx pgx.Tx) error {
		if len(explicit) > 0 {
			rows, qerr := tx.Query(ctx, `
				SELECT id, COALESCE(company,''), COALESCE(website,''), COALESCE(score,0)
				FROM leads
				WHERE workspace_id = $1 AND id = ANY($2)
				ORDER BY score DESC NULLS LAST, id ASC
				LIMIT $3`, ws, explicit, topK)
			if qerr != nil {
				return qerr
			}
			defer rows.Close()
			for rows.Next() {
				var r leadRow
				if err := rows.Scan(&r.ID, &r.Company, &r.Website, &r.Score); err != nil {
					return err
				}
				out = append(out, r)
			}
			return rows.Err()
		}
		rows, qerr := tx.Query(ctx, `
			SELECT id, COALESCE(company,''), COALESCE(website,''), COALESCE(score,0)
			FROM leads
			WHERE workspace_id = $1 AND collection_job_id = $2 AND COALESCE(website,'') <> ''
			ORDER BY score DESC NULLS LAST, id ASC
			LIMIT $3`, ws, jobID, topK)
		if qerr != nil {
			return qerr
		}
		defer rows.Close()
		for rows.Next() {
			var r leadRow
			if err := rows.Scan(&r.ID, &r.Company, &r.Website, &r.Score); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

func isSoftRateLimit(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "429") ||
		strings.Contains(msg, "rate limit") ||
		strings.Contains(msg, "rate_limited") ||
		strings.Contains(msg, "too many requests")
}

// BusinessContextFromProfiles loads approved business profile text when available.
func BusinessContextFromProfiles(pool *pgxpool.Pool) func(ctx context.Context, workspaceID string) string {
	return func(ctx context.Context, workspaceID string) string {
		if pool == nil || workspaceID == "" {
			return ""
		}
		svc := &wsprofiles.Service{Store: &wsprofiles.Store{Pool: pool}}
		biz, _, err := svc.LoadApprovedBusiness(ctx, workspaceID)
		if err != nil {
			return ""
		}
		return biz.ICPBlock()
	}
}

// JobBusinessContextFromProfiles loads approved business profile text scoped to the
// collection job's pinned product_id and module_id from collection_jobs.intent_details.
// Falls back to workspace-level biz.ICPBlock() when no product/module is pinned.
func JobBusinessContextFromProfiles(pool *pgxpool.Pool) func(ctx context.Context, workspaceID, collectionJobID string) string {
	return func(ctx context.Context, workspaceID, collectionJobID string) string {
		if pool == nil || workspaceID == "" {
			return ""
		}
		svc := &wsprofiles.Service{Store: &wsprofiles.Store{Pool: pool}}
		biz, _, err := svc.LoadApprovedBusiness(ctx, workspaceID)
		if err != nil {
			return ""
		}
		var intentRaw string
		if collectionJobID != "" {
			_ = tenancy.InWorkspace(ctx, pool, workspaceID, func(tx pgx.Tx) error {
				row, err := db.New(tx).CJGet(ctx, collectionJobID)
				if err == nil {
					intentRaw = row.IntentDetails
				}
				return nil
			})
		}
		productID, moduleID := extractJobProductModule(intentRaw)
		return BuildJobBusinessContext(biz, productID, moduleID)
	}
}

func extractJobProductModule(intentDetails string) (string, string) {
	if strings.TrimSpace(intentDetails) == "" {
		return "", ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(intentDetails), &m) != nil {
		return "", ""
	}
	prod, _ := m["product_id"].(string)
	mod, _ := m["module_id"].(string)
	return strings.TrimSpace(prod), strings.TrimSpace(mod)
}

// BuildJobBusinessContext builds module-scoped business context when product_id/module_id
// are pinned, preventing unrelated module value propositions from leaking into postintel.
func BuildJobBusinessContext(biz wsprofiles.BusinessData, productID, moduleID string) string {
	if strings.TrimSpace(productID) == "" && strings.TrimSpace(moduleID) == "" {
		return biz.ICPBlock()
	}
	mr := wsprofiles.BuildModuleResearchContext(biz, productID, moduleID)
	if mr.ModuleName == "" && mr.ProductName == "" {
		return biz.ICPBlock()
	}
	var lines []string
	if biz.CompanyName != "" {
		lines = append(lines, "Company: "+biz.CompanyName)
	}
	if mr.ProductName != "" {
		lines = append(lines, "Product: "+mr.ProductName)
	}
	if mr.ModuleName != "" {
		lines = append(lines, "Module: "+mr.ModuleName)
	}
	if mr.ValueContext != "" {
		lines = append(lines, "Value proposition: "+mr.ValueContext)
	}
	if mr.Description != "" {
		lines = append(lines, "Module description: "+mr.Description)
	}
	if len(mr.Capabilities) > 0 {
		lines = append(lines, "Capabilities: "+strings.Join(mr.Capabilities, "; "))
	}
	if len(mr.ProblemsSolved) > 0 {
		lines = append(lines, "Problems solved: "+strings.Join(mr.ProblemsSolved, "; "))
	}
	if len(mr.UseCases) > 0 {
		lines = append(lines, "Use cases: "+strings.Join(mr.UseCases, "; "))
	}
	if len(mr.Personas) > 0 {
		lines = append(lines, "Target personas: "+strings.Join(mr.Personas, "; "))
	}
	return strings.Join(lines, "\n")
}
