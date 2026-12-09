package leadscore

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const scoreAssessmentField = "score_assessment"

// WriteScoreObservation appends one score snapshot into record_observations when
// a company_entity_id is known. Idempotent on snapshot_id via reason marker.
func WriteScoreObservation(ctx context.Context, tx pgx.Tx, workspaceID, companyEntityID string, snap ScoreSnapshot, source string) error {
	if tx == nil || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(companyEntityID) == "" {
		return nil
	}
	if snap.SnapshotID == "" {
		return nil
	}
	if source == "" {
		source = "opengtm:score"
	}
	// Serialize concurrent writers for the same (workspace, entity, snapshot_id) without requiring a schema migration.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1 || '|' || $2 || '|' || $3))`,
		workspaceID, companyEntityID, snap.SnapshotID); err != nil {
		return err
	}
	var exists bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM record_observations
			WHERE workspace_id=$1 AND record_type='company' AND record_id=$2
			  AND field_name=$3 AND reason=$4
		)`, workspaceID, companyEntityID, scoreAssessmentField, "snapshot:"+snap.SnapshotID).Scan(&exists)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	observedAt := time.Now().UTC()
	if ts, err := time.Parse(time.RFC3339Nano, snap.Timestamp); err == nil {
		observedAt = ts
	} else if ts, err := time.Parse(time.RFC3339, snap.Timestamp); err == nil {
		observedAt = ts
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO record_observations
			(workspace_id, record_type, record_id, field_name, value, source, observed_at, accepted, reason)
		VALUES ($1,'company',$2,$3,$4::jsonb,$5,$6,true,$7)`,
		workspaceID, companyEntityID, scoreAssessmentField, string(raw), source, observedAt, "snapshot:"+snap.SnapshotID)
	return err
}

// TransferScoreHistoryToObservations copies lead field_provenance score_history
// into record_observations after entity linking. Idempotent per snapshot_id.
func TransferScoreHistoryToObservations(ctx context.Context, tx pgx.Tx, workspaceID, companyEntityID, fieldProvenance string) (int, error) {
	if tx == nil || companyEntityID == "" {
		return 0, nil
	}
	hist := ScoreHistoryFromProvenance(fieldProvenance)
	n := 0
	for _, snap := range hist {
		if err := WriteScoreObservation(ctx, tx, workspaceID, companyEntityID, snap, "opengtm:score_history_backfill"); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
