package entities

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/db/gen"
)

// Statutory registry source keys stored on record_external_identities.source.
var statutoryExternalSources = map[string]bool{
	"aishe": true, "ugc": true, "aicte": true, "nirf": true, "naac": true,
}

// NormalizeExternalSource maps lead/registry labels onto canonical source keys.
func NormalizeExternalSource(src string) string {
	s := strings.ToLower(strings.TrimSpace(src))
	s = strings.TrimPrefix(s, "registry:")
	s = strings.TrimSuffix(s, "_list")
	switch {
	case strings.Contains(s, "aishe"):
		return "aishe"
	case strings.Contains(s, "ugc"):
		return "ugc"
	case strings.Contains(s, "aicte"):
		return "aicte"
	case strings.Contains(s, "nirf"):
		return "nirf"
	case strings.Contains(s, "naac"):
		return "naac"
	default:
		return s
	}
}

// IsStatutoryExternalSource reports whether source is an AISHE/UGC/AICTE/NIRF/NAAC key.
func IsStatutoryExternalSource(src string) bool {
	return statutoryExternalSources[NormalizeExternalSource(src)]
}

// LookupExternalIdentity returns the company_entities id for (source, external_id), or "".
func LookupExternalIdentity(ctx context.Context, tx pgx.Tx, ws, source, externalID string) (string, error) {
	source = NormalizeExternalSource(source)
	externalID = strings.TrimSpace(externalID)
	if ws == "" || source == "" || externalID == "" {
		return "", nil
	}
	var id string
	err := tx.QueryRow(ctx, `
		SELECT record_id FROM record_external_identities
		WHERE workspace_id = $1 AND source = $2 AND record_type = 'company' AND external_id = $3`,
		ws, source, externalID,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("entities: lookup external identity: %w", err)
	}
	return id, nil
}

// LinkExternalIdentity upserts (workspace, source, company, external_id) → entityID
// idempotently. ON CONFLICT keeps the existing mapping (does not steal identities).
func LinkExternalIdentity(ctx context.Context, tx pgx.Tx, ws, source, externalID, entityID string) error {
	source = NormalizeExternalSource(source)
	externalID = strings.TrimSpace(externalID)
	entityID = strings.TrimSpace(entityID)
	if ws == "" || source == "" || externalID == "" || entityID == "" {
		return nil
	}
	if !IsStatutoryExternalSource(source) {
		return nil
	}
	// Ensure the entity exists in this workspace before linking.
	if _, err := gen.New(tx).GetCompanyEntity(ctx, gen.GetCompanyEntityParams{ID: entityID, WorkspaceID: ws}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("entities: link external identity: entity %s not found", entityID)
		}
		return err
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO record_external_identities (workspace_id, source, record_type, external_id, record_id)
		VALUES ($1, $2, 'company', $3, $4)
		ON CONFLICT (workspace_id, source, record_type, external_id) DO NOTHING`,
		ws, source, externalID, entityID,
	)
	if err != nil {
		return fmt.Errorf("entities: link external identity: %w", err)
	}
	return nil
}

// ListExternalIdentities returns source/external_id pairs for a company entity.
func ListExternalIdentities(ctx context.Context, tx pgx.Tx, ws, entityID string) ([][2]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT source, external_id FROM record_external_identities
		WHERE workspace_id = $1 AND record_type = 'company' AND record_id = $2
		ORDER BY source, external_id`, ws, entityID)
	if err != nil {
		return nil, fmt.Errorf("entities: list external identities: %w", err)
	}
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var src, ext string
		if err := rows.Scan(&src, &ext); err != nil {
			return nil, err
		}
		out = append(out, [2]string{src, ext})
	}
	return out, rows.Err()
}

// StatutoryExternalFromLead reads external_source / external_id from a Getter lead
// (field_provenance keys or top-level fields).
func StatutoryExternalFromLead(lead Getter) (source, externalID string) {
	if lead == nil {
		return "", ""
	}
	if v, ok := lead.Get("external_source"); ok {
		source = NormalizeExternalSource(strOf(v))
	}
	if v, ok := lead.Get("external_id"); ok {
		externalID = strings.TrimSpace(strOf(v))
	}
	if source != "" && externalID != "" && IsStatutoryExternalSource(source) {
		return source, externalID
	}
	// Fall back to field_provenance JSON when present as a string map via nested access.
	if provRaw, ok := lead.Get("field_provenance"); ok {
		switch p := provRaw.(type) {
		case string:
			src, id := statutoryFromProvenanceJSON(p)
			if src != "" && id != "" {
				return src, id
			}
		case map[string]any:
			src := NormalizeExternalSource(strOf(p["external_source"]))
			id := strings.TrimSpace(strOf(p["external_id"]))
			if IsStatutoryExternalSource(src) && id != "" {
				return src, id
			}
		}
	}
	return "", ""
}

func statutoryFromProvenanceJSON(raw string) (source, externalID string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw[0] != '{' {
		return "", ""
	}
	m := map[string]any{}
	if unmarshalJSON(raw, &m) != nil {
		return "", ""
	}
	source = NormalizeExternalSource(strOf(m["external_source"]))
	externalID = strings.TrimSpace(strOf(m["external_id"]))
	if !IsStatutoryExternalSource(source) || externalID == "" {
		return "", ""
	}
	return source, externalID
}

// SkipAffiliateParentMatch reports whether a name-match candidate is the affiliating
// parent university of the probe college and must not be auto-merged.
func SkipAffiliateParentMatch(probeCompany, candidateCompany, parentUniversity string) bool {
	parent := NormalizeCompany(parentUniversity)
	if parent == "" {
		return false
	}
	cand := NormalizeCompany(candidateCompany)
	probe := NormalizeCompany(probeCompany)
	return cand != "" && cand == parent && probe != parent
}

func parentUniversityFromLead(lead Getter) string {
	if lead == nil {
		return ""
	}
	if v, ok := lead.Get("parent_university"); ok {
		if s := strings.TrimSpace(strOf(v)); s != "" {
			return s
		}
	}
	if provRaw, ok := lead.Get("field_provenance"); ok {
		switch p := provRaw.(type) {
		case string:
			m := map[string]any{}
			if unmarshalJSON(p, &m) == nil {
				return strings.TrimSpace(strOf(m["parent_university"]))
			}
		case map[string]any:
			return strings.TrimSpace(strOf(p["parent_university"]))
		}
	}
	return ""
}

func unmarshalJSON(raw string, dest any) error {
	return json.Unmarshal([]byte(raw), dest)
}
