package postintel

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/queue"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

const (
	TrackCustomer = "customer"
	TrackInvestor = "investor"
)

// NormalizeTrack maps free-form labels onto customer|investor.
// Generic search intents (e.g. market_search) must NOT become investor.
func NormalizeTrack(track string) string {
	switch strings.ToLower(strings.TrimSpace(track)) {
	case TrackInvestor, "investors":
		return TrackInvestor
	default:
		return TrackCustomer
	}
}

// TrackFromProfile returns the explicit collection track from a SearchProfile.
// Never infers investor from generic market_search intent.
func TrackFromProfile(p *searchprofile.SearchProfile) string {
	if p == nil || p.IsLegacyDefault {
		return TrackCustomer
	}
	role := searchprofile.EffectiveTargetRole(p)
	if role == searchprofile.TargetRoleInvestor ||
		strings.EqualFold(p.Objective, searchprofile.ObjectiveInvestors) ||
		p.EffectiveEntityMode() == searchprofile.EntityInvestor {
		return TrackInvestor
	}
	return TrackCustomer
}

// TrackFromIntentDetails reads an explicit collection_track / target_type stamped
// into collection_jobs.intent_details. Generic intents are ignored.
func TrackFromIntentDetails(intentDetails string) string {
	raw := strings.TrimSpace(intentDetails)
	if raw == "" {
		return ""
	}
	var root map[string]any
	if json.Unmarshal([]byte(raw), &root) != nil || root == nil {
		return ""
	}
	// Explicit track stamps always win (written by the collect pipeline).
	for _, key := range []string{"collection_track", "track", "discovery_track"} {
		if s, ok := root[key].(string); ok && strings.TrimSpace(s) != "" {
			return NormalizeTrack(s)
		}
	}
	for _, key := range []string{"target_type", "target_role", "objective"} {
		s, ok := root[key].(string)
		if !ok {
			continue
		}
		low := strings.ToLower(strings.TrimSpace(s))
		switch low {
		case TrackInvestor, "investors":
			return TrackInvestor
		case TrackCustomer, "customers":
			return TrackCustomer
		}
	}
	return ""
}

// EnqueueAfterCollect schedules a fire-keyed post_collect_intel job for the
// explicit track. Failures are soft (collect already succeeded).
func EnqueueAfterCollect(ctx context.Context, pool *pgxpool.Pool, workspaceID, collectionJobID, track string) error {
	if pool == nil || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(collectionJobID) == "" {
		return nil
	}
	track = NormalizeTrack(track)
	fireKey := fmt.Sprintf("post_collect_intel:%s:%s:%s", workspaceID, collectionJobID, track)
	payload := Payload{
		WorkspaceID:     workspaceID,
		CollectionJobID: collectionJobID,
		Track:           track,
		TopK:            envTopK(os.Getenv),
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, _, err := queue.EnqueueOnce(ctx, tx, JobType, workspaceID, payload, fireKey, "go")
		return err
	})
}

// EnqueueReprocess schedules a one-shot investor/customer intel reprocess for an
// already-finished collection job without re-running discovery. Uses a distinct
// fire key so it does not collide with the original post-collect enqueue.
// Does not delete existing enrichment_cache rows; Analyze* cache checks still apply
// unless ForceRefresh is later added to the job payload.
func EnqueueReprocess(ctx context.Context, pool *pgxpool.Pool, workspaceID, collectionJobID, track string, topK int) (int64, error) {
	return EnqueueEnrichBatch(ctx, pool, workspaceID, collectionJobID, track, topK, nil, fmt.Sprintf("reprocess:%d", time.Now().UTC().Unix()))
}

// EnqueueEnrichBatch schedules an adaptive enrichment batch with an idempotent fire_key
// keyed by (job_id, batchCursor/lead_ids). Cached leads are skipped inside Handle.
func EnqueueEnrichBatch(ctx context.Context, pool *pgxpool.Pool, workspaceID, collectionJobID, track string, topK int, leadIDs []int64, batchCursor string) (int64, error) {
	if pool == nil {
		return 0, fmt.Errorf("postintel: pool required")
	}
	ws := strings.TrimSpace(workspaceID)
	jobID := strings.TrimSpace(collectionJobID)
	if ws == "" || jobID == "" {
		return 0, fmt.Errorf("postintel: workspace_id and collection_job_id required")
	}
	track = NormalizeTrack(track)
	if topK <= 0 {
		topK = envTopK(os.Getenv)
	}
	cursor := strings.TrimSpace(batchCursor)
	if cursor == "" {
		if len(leadIDs) > 0 {
			parts := make([]string, 0, len(leadIDs))
			for _, id := range leadIDs {
				parts = append(parts, strconv.FormatInt(id, 10))
			}
			cursor = "leads:" + strings.Join(parts, ",")
		} else {
			cursor = fmt.Sprintf("batch:%d", time.Now().UTC().Unix())
		}
	}
	fireKey := fmt.Sprintf("post_collect_intel:%s:%s:%s:%s", ws, jobID, track, cursor)
	payload := Payload{
		WorkspaceID:     ws,
		CollectionJobID: jobID,
		Track:           track,
		TopK:            topK,
		LeadIDs:         append([]int64(nil), leadIDs...),
	}
	var id int64
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		newID, created, err := queue.EnqueueOnce(ctx, tx, JobType, ws, payload, fireKey, "go")
		if err != nil {
			return err
		}
		if !created {
			id = newID
			return nil
		}
		id = newID
		return nil
	})
	return id, err
}
