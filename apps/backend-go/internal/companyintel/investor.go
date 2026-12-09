package companyintel

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/enrichcache"
)

const (
	// InvestorSchemaVersion versions investor_intelligence cache payloads.
	InvestorSchemaVersion = 1
	// InvestorCacheFieldName is enrichment_cache.field_name for investor intel.
	InvestorCacheFieldName = "investor_intelligence:v1"
)

// InvestorIntelligenceResult is a grounded investor / fund research payload.
type InvestorIntelligenceResult struct {
	SchemaVersion int           `json:"schema_version"`
	Status        string        `json:"status"`
	WorkspaceID   string        `json:"workspace_id,omitempty"`
	Website       string        `json:"website"`
	FundName      string        `json:"fund_name"`
	ExtractedAt   string        `json:"extracted_at"`
	Cached        bool          `json:"cached,omitempty"`
	Thesis        []SourcedFact `json:"thesis,omitempty"`
	Stages        []SourcedFact `json:"stages,omitempty"`
	Portfolio     []SourcedFact `json:"portfolio,omitempty"`
	TeamRoles     []SourcedFact `json:"team_roles,omitempty"`
	Geography     []SourcedFact `json:"geography,omitempty"`
	Unverified    []SourcedFact `json:"unverified,omitempty"`
	Discovery     DiscoveryMeta `json:"discovery"`
	Error         string        `json:"error,omitempty"`
}

// AnalyzeInvestorRequest identifies one investor/fund lead for research.
type AnalyzeInvestorRequest struct {
	WorkspaceID     string
	LeadID          int32
	FundName        string
	Website         string
	BusinessContext string
}

// InvestorCacheKeyFor returns the enrichment_cache key for investor intel.
func InvestorCacheKeyFor(website, fundName string) (string, bool) {
	return enrichcache.CanonicalKey(InvestorCacheFieldName, enrichcache.Lead{
		Website: website,
		Company: fundName,
	})
}

// ShouldCacheInvestor mirrors company intel cache eligibility.
func ShouldCacheInvestor(res InvestorIntelligenceResult) bool {
	if res.SchemaVersion != InvestorSchemaVersion {
		return false
	}
	if res.Status != "complete" && res.Status != "partial_truncated" {
		return false
	}
	return len(res.Discovery.PagesAnalyzed) > 0 ||
		len(res.Thesis)+len(res.Stages)+len(res.Portfolio)+len(res.TeamRoles)+len(res.Geography) > 0
}

// AnalyzeInvestor runs investor research by reusing AnalyzeLead grounding,
// then mapping facts into the investor-intel schema. Rate-limit / soft errors
// never fail the caller hard — Status carries the outcome.
func (s *Service) AnalyzeInvestor(ctx context.Context, req AnalyzeInvestorRequest, opts AnalyzeOptions) (InvestorIntelligenceResult, error) {
	if s == nil {
		return InvestorIntelligenceResult{}, errors.New("companyintel service not configured")
	}
	ws := strings.TrimSpace(req.WorkspaceID)
	website := strings.TrimSpace(req.Website)
	if website == "" {
		return InvestorIntelligenceResult{}, errors.New("website is required")
	}
	normSite := NormalizeWebsiteIdentity(website)
	now := s.now()
	ts := now.Format(time.RFC3339)

	out := InvestorIntelligenceResult{
		SchemaVersion: InvestorSchemaVersion,
		WorkspaceID:   ws,
		Website:       normSite,
		FundName:      strings.TrimSpace(req.FundName),
		ExtractedAt:   ts,
	}

	if s.Store != nil && ws != "" && !opts.ForceRefresh {
		if cached, hit, err := s.Store.LoadInvestorCached(ctx, ws, normSite, req.FundName, now); err == nil && hit {
			return cached, nil
		}
	}

	ci, err := s.AnalyzeLead(ctx, AnalyzeRequest{
		WorkspaceID:     ws,
		LeadID:          req.LeadID,
		CompanyName:     req.FundName,
		Website:         website,
		BusinessContext: strings.TrimSpace(req.BusinessContext + "\nFocus: investor/fund thesis, cheque stages, portfolio companies, partner/GP roles, geography."),
	}, opts)
	if err != nil {
		if isRateLimited(err) {
			out.Status = "rate_limited"
			out.Error = "llm_rate_limited"
			return out, nil
		}
		out.Status = "error"
		out.Error = err.Error()
		return out, nil
	}

	out.Status = ci.Status
	out.Discovery = ci.Discovery
	out.Thesis = filterFacts(flattenFields(ci.Verified), "thesis", "about", "overview", "focus", "invest")
	out.Stages = filterFacts(flattenFields(ci.Verified), "stage", "seed", "series", "cheque", "check size", "pre-seed")
	out.Portfolio = filterFacts(flattenFields(ci.Verified, ci.Unverified), "portfolio", "invested", "companies", "backed")
	out.TeamRoles = filterFacts(flattenFields(ci.Verified), "partner", "principal", "gp", "team", "founder", "managing")
	out.Geography = filterFacts(flattenFields(ci.Verified), "geo", "region", "india", "global", "location", "based")
	out.Unverified = flattenFields(ci.Unverified)
	_ = s.persistInvestor(ctx, ws, &out, opts.CacheTTL, now)
	return out, nil
}

func (s *Service) persistInvestor(ctx context.Context, workspaceID string, res *InvestorIntelligenceResult, ttl time.Duration, now time.Time) error {
	if s == nil || s.Store == nil || res == nil || strings.TrimSpace(workspaceID) == "" {
		return nil
	}
	if !ShouldCacheInvestor(*res) {
		return nil
	}
	_, err := s.Store.SaveInvestorCached(ctx, workspaceID, *res, ttl, now)
	return err
}

func flattenFields(fields ...IntelligenceFields) []SourcedFact {
	var out []SourcedFact
	for _, f := range fields {
		out = append(out, f.CompanyOverview...)
		out = append(out, f.BusinessModel...)
		out = append(out, f.Products...)
		out = append(out, f.Services...)
		out = append(out, f.TargetIndustries...)
		out = append(out, f.CustomerSegments...)
		out = append(out, f.IntegrationsAndPartners...)
		out = append(out, f.CustomersAndPartnerships...)
		out = append(out, f.CaseStudies...)
		out = append(out, f.CertificationsAndCompliance...)
	}
	return out
}

func filterFacts(facts []SourcedFact, keys ...string) []SourcedFact {
	var out []SourcedFact
	seen := map[string]struct{}{}
	for _, f := range facts {
		blob := strings.ToLower(f.Category + " " + f.Value + " " + f.Details)
		keep := false
		for _, k := range keys {
			if strings.Contains(blob, k) {
				keep = true
				break
			}
		}
		if !keep {
			continue
		}
		id := f.SourceURL + "|" + f.Value
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, f)
	}
	return out
}

func isRateLimited(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "429") || strings.Contains(msg, "rate limit") || strings.Contains(msg, "rate_limited")
}

// DecodeInvestorCached unmarshals a cached investor payload.
func DecodeInvestorCached(raw json.RawMessage) (InvestorIntelligenceResult, error) {
	var out InvestorIntelligenceResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return InvestorIntelligenceResult{}, err
	}
	return out, nil
}
