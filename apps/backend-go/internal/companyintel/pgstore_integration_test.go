//go:build integration

package companyintel

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/testpg"
)

// ownerExecIT runs SQL as the database owner (RLS bypass) for seeding and inspection.
func ownerQueryRow(t *testing.T, dest any, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if err := c.QueryRow(ctx, sql, args...).Scan(dest); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func ownerExecIT(t *testing.T, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func itFact(value, url string, status ValidationStatus) SourcedFact {
	ev := EvidenceFirstPartyPageQuote
	if status == StatusUnverifiedInferred {
		ev = EvidenceAIInference
	}
	return SourcedFact{
		Value: value, SourceURL: url, Quote: value, EvidenceType: ev, Confidence: 0.9,
		ValidationStatus: status, Extractor: "llm", FetchedAt: "2026-12-01T00:00:00Z",
	}
}

// TestPGStorePersistenceSplitIsolationAndManualEditProtection exercises the real PostgreSQL path (FORCE RLS as a
// NOBYPASSRLS role): cache round-trip, workspace isolation, schema-version miss, verified-only entity writes,
// protection of manual edits, and lead provenance merge that preserves other keys.
func TestPGStorePersistenceSplitIsolationAndManualEditProtection(t *testing.T) {
	pool := testpg.NewAppPool(t, 4)
	ctx := context.Background()
	st := NewPGStore(pool)
	now := time.Now().UTC()
	const wsA, wsB = "ws-intel-it-a", "ws-intel-it-b"
	const entity = "ent-intel-it-a"
	cleanup := func() {
		for _, ws := range []string{wsA, wsB} {
			ownerExecIT(t, `DELETE FROM record_observations WHERE workspace_id=$1`, ws)
			ownerExecIT(t, `DELETE FROM record_field_owners WHERE workspace_id=$1`, ws)
			ownerExecIT(t, `DELETE FROM leads WHERE workspace_id=$1`, ws)
			ownerExecIT(t, `DELETE FROM company_entities WHERE workspace_id=$1`, ws)
			ownerExecIT(t, `DELETE FROM enrichment_cache WHERE workspace_id=$1`, ws)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	ownerExecIT(t, `INSERT INTO company_entities (id, workspace_id, canonical_name) VALUES ($1,$2,'Acme Intel')`, entity, wsA)
	var leadID int32
	ownerQueryRow(t, &leadID, `INSERT INTO leads (workspace_id, company, city, company_entity_id, field_provenance)
		VALUES ($1,'Acme Intel','Austin',$2,$3) RETURNING id`, wsA, entity, `{"email":{"source":"manual"}}`)

	res := CompanyIntelligenceResult{
		SchemaVersion: SchemaVersion,
		Website:       "https://acmeintel.io",
		CompanyName:   "Acme Intel",
		Status:        "complete",
		ExtractedAt:   now.Format(time.RFC3339),
		Discovery:     DiscoveryMeta{SeedURL: "https://acmeintel.io", PagesAnalyzed: []string{"https://acmeintel.io/"}},
		Verified: IntelligenceFields{
			CompanyOverview: []SourcedFact{itFact("Acme builds routing software", "https://acmeintel.io/", StatusVerifiedGrounded)},
			Products:        []SourcedFact{itFact("RouteIQ", "https://acmeintel.io/products", StatusVerifiedStructuredData)},
		},
		Unverified: IntelligenceFields{
			CaseStudies: []SourcedFact{itFact("Saved Globex 40% fuel", "https://acmeintel.io/blog", StatusUnverifiedInferred)},
		},
	}

	// Cache write + workspace-isolated read.
	key, err := st.SaveCached(ctx, wsA, res, time.Hour, now)
	if err != nil || key == "" {
		t.Fatalf("SaveCached: key=%q err=%v", key, err)
	}
	got, hit, err := st.LoadCached(ctx, wsA, "acmeintel.io", "Acme Intel", now)
	if err != nil || !hit || !got.Cached || got.WorkspaceID != wsA {
		t.Fatalf("LoadCached A: hit=%v cached=%v ws=%q err=%v", hit, got.Cached, got.WorkspaceID, err)
	}
	if len(got.Verified.Products) != 1 || len(got.Unverified.CaseStudies) != 1 {
		t.Fatalf("round trip lost facts: %+v", got)
	}
	if _, hit, err := st.LoadCached(ctx, wsB, "acmeintel.io", "Acme Intel", now); err != nil || hit {
		t.Fatalf("workspace B must not see workspace A's cache: hit=%v err=%v", hit, err)
	}
	if _, hit, _ := st.LoadCached(ctx, wsA, "acmeintel.io", "Acme Intel", now.Add(2*time.Hour)); hit {
		t.Fatal("expired cache entry must miss")
	}
	// Non-cacheable results (failed crawl) are never stored.
	bad := res
	bad.Status = "robots_blocked"
	bad.CompanyName = "Other Co"
	bad.Website = "https://other.example"
	if k, err := st.SaveCached(ctx, wsA, bad, time.Hour, now); err != nil || k != "" {
		t.Fatalf("robots_blocked must not be cached: %q %v", k, err)
	}
	// Stale schema version row is a miss.
	ownerExecIT(t, `UPDATE enrichment_cache
		SET value = to_jsonb(replace(value #>> '{}', '"schema_version":', '"schema_version":-'))
		WHERE workspace_id=$1 AND field_name=$2`, wsA, CacheFieldName)
	if _, hit, _ := st.LoadCached(ctx, wsA, "acmeintel.io", "Acme Intel", now); hit {
		t.Fatal("schema-version mismatch must miss")
	}

	// Entity resolution is workspace scoped.
	if eid, err := st.ResolveCompanyEntityID(ctx, wsA, leadID); err != nil || eid != entity {
		t.Fatalf("resolve A: %q %v", eid, err)
	}
	if eid, err := st.ResolveCompanyEntityID(ctx, wsB, leadID); err != nil || eid != "" {
		t.Fatalf("resolve B must be empty: %q %v", eid, err)
	}

	// A manual edit on products must survive; overview (no owner) is written; unverified never is.
	manual, _ := json.Marshal(map[string]any{"products": []map[string]any{{"value": "Hand-edited product"}}})
	if err := tenancy.InWorkspace(ctx, pool, wsA, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `SELECT opengtm_record_accept($1,'company',$2,$3::jsonb,'manual',true)`, wsA, entity, string(manual))
		return e
	}); err != nil {
		t.Fatalf("manual edit: %v", err)
	}
	if err := st.SaveVerifiedToEntity(ctx, wsA, entity, res.Verified); err != nil {
		t.Fatalf("SaveVerifiedToEntity: %v", err)
	}
	var accepted string
	ownerQueryRow(t, &accepted, `SELECT accepted_fields::text FROM company_entities WHERE id=$1`, entity)
	if !strings.Contains(accepted, "Hand-edited product") || strings.Contains(accepted, "RouteIQ") {
		t.Fatalf("manual edit was overwritten: %s", accepted)
	}
	if !strings.Contains(accepted, "Acme builds routing software") {
		t.Fatalf("verified overview missing: %s", accepted)
	}
	if strings.Contains(accepted, "Globex") || strings.Contains(accepted, "case_studies") {
		t.Fatalf("unverified claim leaked into canonical storage: %s", accepted)
	}
	// Writing into another workspace's entity id must fail/no-op under RLS.
	if err := st.SaveVerifiedToEntity(ctx, wsB, entity, res.Verified); err == nil {
		var after string
		ownerQueryRow(t, &after, `SELECT accepted_fields::text FROM company_entities WHERE id=$1`, entity)
		if after != accepted {
			t.Fatalf("workspace B mutated workspace A entity: %s", after)
		}
	}

	// Lead provenance: compact summary merged, existing keys preserved, no claim text.
	sum := BuildProvenanceSummary(res, key)
	if err := st.MergeLeadProvenance(ctx, wsA, leadID, sum); err != nil {
		t.Fatalf("MergeLeadProvenance: %v", err)
	}
	var prov string
	ownerQueryRow(t, &prov, `SELECT field_provenance FROM leads WHERE id=$1`, leadID)
	if !strings.Contains(prov, `"company_intelligence"`) || !strings.Contains(prov, `"email"`) {
		t.Fatalf("provenance merge lost keys: %s", prov)
	}
	if strings.Contains(prov, "RouteIQ") || strings.Contains(prov, "Globex") || len(prov) > 2048 {
		t.Fatalf("provenance must stay a compact summary: %s", prov)
	}
	// Another workspace cannot write this lead's provenance.
	if err := st.MergeLeadProvenance(ctx, wsB, leadID, sum); err != nil {
		t.Fatalf("cross-workspace merge should be a silent no-op: %v", err)
	}
}
