package companyintel

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/db/gen"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/enrichcache"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/workbook"
)

// Store isolates persistence across OpenGTM's three existing storage tables:
//   - enrichment_cache: full CompanyIntelligenceResult (workspace-isolated, versioned)
//   - company_entities.accepted_fields: verified canonical facts ONLY (never unverified)
//   - leads.field_provenance: lightweight ProvenanceSummary (< 1 KiB)
type Store interface {
	LoadCached(ctx context.Context, workspaceID, website, companyName string, now time.Time) (CompanyIntelligenceResult, bool, error)
	SaveCached(ctx context.Context, workspaceID string, res CompanyIntelligenceResult, ttl time.Duration, now time.Time) (string, error)
	LoadInvestorCached(ctx context.Context, workspaceID, website, fundName string, now time.Time) (InvestorIntelligenceResult, bool, error)
	SaveInvestorCached(ctx context.Context, workspaceID string, res InvestorIntelligenceResult, ttl time.Duration, now time.Time) (string, error)
	ResolveCompanyEntityID(ctx context.Context, workspaceID string, leadID int32) (string, error)
	SaveVerifiedToEntity(ctx context.Context, workspaceID, entityID string, verified IntelligenceFields) error
	MergeLeadProvenance(ctx context.Context, workspaceID string, leadID int32, summary ProvenanceSummary) error
}

// CacheKeyFor returns the canonical versioned enrichment_cache key for a site
// or company name.
func CacheKeyFor(website, companyName string) (string, bool) {
	return enrichcache.CanonicalKey(CacheFieldName, enrichcache.Lead{
		Website: website,
		Company: companyName,
	})
}

// NormalizeWebsiteIdentity returns the canonical root origin/domain used to
// validate cache identity matches across calls.
func NormalizeWebsiteIdentity(website string) string {
	s := strings.TrimSpace(website)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	if canon, _, ok := leadweb.NormalizePageURL(s); ok {
		if origin, err := leadweb.OriginKey(canon); err == nil {
			return origin
		}
		return canon
	}
	return strings.ToLower(s)
}

// ShouldCache returns true only for completed or partially truncated crawls
// that analyzed at least one page. Failed, robots-blocked, zero-page, or
// LLM-errored runs are never persisted into 7-day enrichment_cache.
func ShouldCache(res CompanyIntelligenceResult) bool {
	if res.SchemaVersion != SchemaVersion {
		return false
	}
	if res.Status != "complete" && res.Status != "partial_truncated" {
		return false
	}
	return len(res.Discovery.PagesAnalyzed) > 0
}

// CanonicalFact is the concise canonical representation written to
// company_entities.accepted_fields. Only verified facts are allowed.
type CanonicalFact struct {
	Value            string           `json:"value"`
	Details          string           `json:"details,omitempty"`
	Category         string           `json:"category,omitempty"`
	SourceURL        string           `json:"source_url"`
	EvidenceType     EvidenceType     `json:"evidence_type"`
	Confidence       float64          `json:"confidence"`
	ValidationStatus ValidationStatus `json:"validation_status"`
	FetchedAt        string           `json:"fetched_at,omitempty"`
}

// CanonicalVerifiedPayload builds the verified-only JSON map written to
// company_entities.accepted_fields. Any unverified or inferred fact is
// defensively filtered out so it can never enter canonical storage.
func CanonicalVerifiedPayload(v IntelligenceFields) map[string]any {
	out := map[string]any{}
	put := func(key string, facts []SourcedFact) {
		var kept []CanonicalFact
		for _, f := range facts {
			if !f.IsVerified() {
				continue
			}
			kept = append(kept, CanonicalFact{
				Value:            f.Value,
				Details:          f.Details,
				Category:         f.Category,
				SourceURL:        f.SourceURL,
				EvidenceType:     f.EvidenceType,
				Confidence:       f.Confidence,
				ValidationStatus: f.ValidationStatus,
				FetchedAt:        f.FetchedAt,
			})
		}
		if len(kept) > 0 {
			out[key] = kept
		}
	}
	put("company_overview", v.CompanyOverview)
	put("business_model", v.BusinessModel)
	put("products", v.Products)
	put("services", v.Services)
	put("target_industries", v.TargetIndustries)
	put("customer_segments", v.CustomerSegments)
	put("integrations_and_partners", v.IntegrationsAndPartners)
	put("customers_and_partnerships", v.CustomersAndPartnerships)
	put("case_studies", v.CaseStudies)
	put("certifications_and_compliance", v.CertificationsAndCompliance)
	return out
}

// BuildProvenanceSummary constructs the compact (< 1 KiB) lead provenance
// summary without duplicating claim lists, quotes, or unverified text.
func BuildProvenanceSummary(res CompanyIntelligenceResult, cacheKey string) ProvenanceSummary {
	return ProvenanceSummary{
		Status:          res.Status,
		SchemaVersion:   res.SchemaVersion,
		CacheKey:        cacheKey,
		EntityID:        res.CompanyEntityID,
		ExtractedAt:     res.ExtractedAt,
		PagesAnalyzed:   len(res.Discovery.PagesAnalyzed),
		CrawlTruncated:  res.Discovery.CrawlTruncated || res.Discovery.BundleTruncated,
		RobotsOutcome:   string(res.Discovery.RobotsOutcome),
		VerifiedCounts:  res.Verified.Counts(),
		UnverifiedCount: res.Unverified.TotalCount(),
	}
}

func summaryToProvenanceMap(s ProvenanceSummary) map[string]any {
	m := map[string]any{
		"status":           s.Status,
		"schema_version":   s.SchemaVersion,
		"extracted_at":     s.ExtractedAt,
		"pages_analyzed":   s.PagesAnalyzed,
		"unverified_count": s.UnverifiedCount,
	}
	if s.CacheKey != "" {
		m["cache_key"] = s.CacheKey
	}
	if s.EntityID != "" {
		m["entity_id"] = s.EntityID
	}
	if s.CrawlTruncated {
		m["crawl_truncated"] = true
	}
	if s.RobotsOutcome != "" {
		m["robots_outcome"] = s.RobotsOutcome
	}
	if len(s.VerifiedCounts) > 0 {
		vc := make(map[string]any, len(s.VerifiedCounts))
		for k, v := range s.VerifiedCounts {
			vc[k] = v
		}
		m["verified_counts"] = vc
	}
	return m
}

// ── PostgreSQL Store (zero DDL, reuses existing tables + RLS) ─────────────

// PGStore persists company intelligence using OpenGTM's existing PostgreSQL
// tables inside tenancy.InWorkspace.
type PGStore struct {
	Pool *pgxpool.Pool
}

func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{Pool: pool}
}

func (s *PGStore) LoadCached(ctx context.Context, workspaceID, website, companyName string, now time.Time) (CompanyIntelligenceResult, bool, error) {
	if s == nil || s.Pool == nil || workspaceID == "" {
		return CompanyIntelligenceResult{}, false, nil
	}
	key, ok := CacheKeyFor(website, companyName)
	if !ok {
		return CompanyIntelligenceResult{}, false, nil
	}
	wantSite := NormalizeWebsiteIdentity(website)

	var hit enrichcache.Hit
	var found bool
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		var gerr error
		hit, found, gerr = enrichcache.Get(ctx, tx, workspaceID, key, CacheFieldName, now)
		return gerr
	})
	if err != nil || !found {
		return CompanyIntelligenceResult{}, false, err
	}
	return decodeValidatedCacheEntry(hit.Value, workspaceID, wantSite)
}

func (s *PGStore) SaveCached(ctx context.Context, workspaceID string, res CompanyIntelligenceResult, ttl time.Duration, now time.Time) (string, error) {
	if s == nil || s.Pool == nil || workspaceID == "" || !ShouldCache(res) {
		return "", nil
	}
	key, ok := CacheKeyFor(res.Website, res.CompanyName)
	if !ok {
		return "", nil
	}
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	res.SchemaVersion = SchemaVersion
	res.WorkspaceID = workspaceID
	res.Website = NormalizeWebsiteIdentity(res.Website)
	raw, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	err = tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		return enrichcache.PutAt(ctx, tx, workspaceID, key, CacheFieldName, enrichcache.Hit{
			Value:      string(raw),
			Confidence: averageVerifiedConfidence(res.Verified),
			Provider:   "company_intelligence",
		}, ttl, now)
	})
	return key, err
}

func (s *PGStore) LoadInvestorCached(ctx context.Context, workspaceID, website, fundName string, now time.Time) (InvestorIntelligenceResult, bool, error) {
	if s == nil || s.Pool == nil || workspaceID == "" {
		return InvestorIntelligenceResult{}, false, nil
	}
	key, ok := InvestorCacheKeyFor(website, fundName)
	if !ok {
		return InvestorIntelligenceResult{}, false, nil
	}
	wantSite := NormalizeWebsiteIdentity(website)
	var hit enrichcache.Hit
	var found bool
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		var gerr error
		hit, found, gerr = enrichcache.Get(ctx, tx, workspaceID, key, InvestorCacheFieldName, now)
		return gerr
	})
	if err != nil || !found {
		return InvestorIntelligenceResult{}, false, err
	}
	return decodeValidatedInvestorCache(hit.Value, workspaceID, wantSite)
}

func (s *PGStore) SaveInvestorCached(ctx context.Context, workspaceID string, res InvestorIntelligenceResult, ttl time.Duration, now time.Time) (string, error) {
	if s == nil || s.Pool == nil || workspaceID == "" || !ShouldCacheInvestor(res) {
		return "", nil
	}
	key, ok := InvestorCacheKeyFor(res.Website, res.FundName)
	if !ok {
		return "", nil
	}
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	res.SchemaVersion = InvestorSchemaVersion
	res.WorkspaceID = workspaceID
	res.Website = NormalizeWebsiteIdentity(res.Website)
	raw, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	err = tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		return enrichcache.PutAt(ctx, tx, workspaceID, key, InvestorCacheFieldName, enrichcache.Hit{
			Value:      string(raw),
			Confidence: 0.7,
			Provider:   "investor_intelligence",
		}, ttl, now)
	})
	return key, err
}

func decodeValidatedInvestorCache(raw, wantWorkspace, wantSite string) (InvestorIntelligenceResult, bool, error) {
	var res InvestorIntelligenceResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return InvestorIntelligenceResult{}, false, nil
	}
	if res.SchemaVersion != InvestorSchemaVersion {
		return InvestorIntelligenceResult{}, false, nil
	}
	if res.WorkspaceID != "" && res.WorkspaceID != wantWorkspace {
		return InvestorIntelligenceResult{}, false, nil
	}
	if wantSite != "" && res.Website != "" && res.Website != wantSite {
		return InvestorIntelligenceResult{}, false, nil
	}
	res.Cached = true
	return res, true, nil
}

func (s *PGStore) ResolveCompanyEntityID(ctx context.Context, workspaceID string, leadID int32) (string, error) {
	if s == nil || s.Pool == nil || workspaceID == "" || leadID <= 0 {
		return "", nil
	}
	var entityID string
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		var cid string
		err := tx.QueryRow(ctx, `
			SELECT COALESCE(NULLIF(l.company_entity_id, ''), NULLIF(rl.company_id, ''), '')
			FROM leads l
			LEFT JOIN legacy_record_links rl
			  ON rl.workspace_id = l.workspace_id AND rl.lead_id = l.id
			WHERE l.workspace_id = $1 AND l.id = $2
		`, workspaceID, leadID).Scan(&cid)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		entityID = cid
		return nil
	})
	return entityID, err
}

func (s *PGStore) SaveVerifiedToEntity(ctx context.Context, workspaceID, entityID string, verified IntelligenceFields) error {
	if s == nil || s.Pool == nil || workspaceID == "" || entityID == "" {
		return nil
	}
	payload := CanonicalVerifiedPayload(verified)
	if len(payload) == 0 {
		return nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		// replace_values=false protects higher-priority manual edits in
		// record_field_owners and records audit rows in record_observations.
		_, execErr := tx.Exec(ctx,
			`SELECT opengtm_record_accept($1, 'company', $2, $3::jsonb, $4, false)`,
			workspaceID, entityID, string(raw), RecordAcceptSource,
		)
		return execErr
	})
}

func (s *PGStore) MergeLeadProvenance(ctx context.Context, workspaceID string, leadID int32, summary ProvenanceSummary) error {
	if s == nil || s.Pool == nil || workspaceID == "" || leadID <= 0 {
		return nil
	}
	return tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		cur, err := gen.New(tx).LockLeadFieldProvenance(ctx, leadID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		merged := workbook.MergeFieldProvenance(cur.String, map[string]any{
			"company_intelligence": summaryToProvenanceMap(summary),
		})
		_, err = tx.Exec(ctx,
			`UPDATE leads SET field_provenance = $1 WHERE workspace_id = $2 AND id = $3`,
			merged, workspaceID, leadID,
		)
		return err
	})
}

func decodeValidatedCacheEntry(raw, wantWorkspace, wantSite string) (CompanyIntelligenceResult, bool, error) {
	var res CompanyIntelligenceResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return CompanyIntelligenceResult{}, false, nil
	}
	// Strict cache version, workspace, and website verification.
	if res.SchemaVersion != SchemaVersion {
		return CompanyIntelligenceResult{}, false, nil
	}
	if res.WorkspaceID != wantWorkspace {
		return CompanyIntelligenceResult{}, false, nil
	}
	if wantSite != "" && res.Website != "" && res.Website != wantSite {
		return CompanyIntelligenceResult{}, false, nil
	}
	res.Cached = true
	return res, true, nil
}

func averageVerifiedConfidence(v IntelligenceFields) float64 {
	var sum float64
	var n int
	add := func(list []SourcedFact) {
		for _, f := range list {
			if f.IsVerified() {
				sum += f.Confidence
				n++
			}
		}
	}
	add(v.CompanyOverview)
	add(v.BusinessModel)
	add(v.Products)
	add(v.Services)
	add(v.TargetIndustries)
	add(v.CustomerSegments)
	add(v.IntegrationsAndPartners)
	add(v.CustomersAndPartnerships)
	add(v.CaseStudies)
	add(v.CertificationsAndCompliance)
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// ── In-Memory Store (for deterministic unit tests of RLS/versioning/split) ─

type memCacheRow struct {
	raw   string
	expAt time.Time
}

// MemoryStore is an in-memory reference implementation of Store preserving the
// exact workspace isolation, schema-version verification, verified-only entity
// write, and lightweight lead provenance contracts of PGStore.
type MemoryStore struct {
	mu             sync.Mutex
	cache          map[string]memCacheRow    // ws|field|key -> row
	leadEntities   map[string]string         // ws|leadID -> entityID
	entityAccepted map[string]map[string]any // ws|entityID -> accepted_fields
	leadProvenance map[string]string         // ws|leadID -> field_provenance JSON
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		cache:          map[string]memCacheRow{},
		leadEntities:   map[string]string{},
		entityAccepted: map[string]map[string]any{},
		leadProvenance: map[string]string{},
	}
}

func (m *MemoryStore) BindLeadEntity(workspaceID string, leadID int32, entityID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.leadEntities[leadKey(workspaceID, leadID)] = entityID
}

func (m *MemoryStore) EntityAcceptedFields(workspaceID, entityID string) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.entityAccepted[workspaceID+"|"+entityID]
	if src == nil {
		return nil
	}
	cp := make(map[string]any, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

func (m *MemoryStore) LeadProvenanceJSON(workspaceID string, leadID int32) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leadProvenance[leadKey(workspaceID, leadID)]
}

// PutRawCacheEntry allows tests to inject stale-version or foreign-workspace
// payloads to verify strict cache validation.
func (m *MemoryStore) PutRawCacheEntry(workspaceID, fieldName, cacheKey, raw string, expAt time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cache[workspaceID+"|"+fieldName+"|"+cacheKey] = memCacheRow{raw: raw, expAt: expAt}
}

func (m *MemoryStore) LoadCached(_ context.Context, workspaceID, website, companyName string, now time.Time) (CompanyIntelligenceResult, bool, error) {
	if workspaceID == "" {
		return CompanyIntelligenceResult{}, false, nil
	}
	key, ok := CacheKeyFor(website, companyName)
	if !ok {
		return CompanyIntelligenceResult{}, false, nil
	}
	m.mu.Lock()
	row, found := m.cache[workspaceID+"|"+CacheFieldName+"|"+key]
	m.mu.Unlock()
	if !found || now.After(row.expAt) {
		return CompanyIntelligenceResult{}, false, nil
	}
	return decodeValidatedCacheEntry(row.raw, workspaceID, NormalizeWebsiteIdentity(website))
}

func (m *MemoryStore) SaveCached(_ context.Context, workspaceID string, res CompanyIntelligenceResult, ttl time.Duration, now time.Time) (string, error) {
	if workspaceID == "" || !ShouldCache(res) {
		return "", nil
	}
	key, ok := CacheKeyFor(res.Website, res.CompanyName)
	if !ok {
		return "", nil
	}
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	res.SchemaVersion = SchemaVersion
	res.WorkspaceID = workspaceID
	res.Website = NormalizeWebsiteIdentity(res.Website)
	raw, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.cache[workspaceID+"|"+CacheFieldName+"|"+key] = memCacheRow{raw: string(raw), expAt: now.Add(ttl)}
	m.mu.Unlock()
	return key, nil
}

func (m *MemoryStore) LoadInvestorCached(_ context.Context, workspaceID, website, fundName string, now time.Time) (InvestorIntelligenceResult, bool, error) {
	if workspaceID == "" {
		return InvestorIntelligenceResult{}, false, nil
	}
	key, ok := InvestorCacheKeyFor(website, fundName)
	if !ok {
		return InvestorIntelligenceResult{}, false, nil
	}
	m.mu.Lock()
	row, found := m.cache[workspaceID+"|"+InvestorCacheFieldName+"|"+key]
	m.mu.Unlock()
	if !found || now.After(row.expAt) {
		return InvestorIntelligenceResult{}, false, nil
	}
	return decodeValidatedInvestorCache(row.raw, workspaceID, NormalizeWebsiteIdentity(website))
}

func (m *MemoryStore) SaveInvestorCached(_ context.Context, workspaceID string, res InvestorIntelligenceResult, ttl time.Duration, now time.Time) (string, error) {
	if workspaceID == "" || !ShouldCacheInvestor(res) {
		return "", nil
	}
	key, ok := InvestorCacheKeyFor(res.Website, res.FundName)
	if !ok {
		return "", nil
	}
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	res.SchemaVersion = InvestorSchemaVersion
	res.WorkspaceID = workspaceID
	res.Website = NormalizeWebsiteIdentity(res.Website)
	raw, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.cache[workspaceID+"|"+InvestorCacheFieldName+"|"+key] = memCacheRow{raw: string(raw), expAt: now.Add(ttl)}
	m.mu.Unlock()
	return key, nil
}

func (m *MemoryStore) ResolveCompanyEntityID(_ context.Context, workspaceID string, leadID int32) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leadEntities[leadKey(workspaceID, leadID)], nil
}

func (m *MemoryStore) SaveVerifiedToEntity(_ context.Context, workspaceID, entityID string, verified IntelligenceFields) error {
	if workspaceID == "" || entityID == "" {
		return nil
	}
	payload := CanonicalVerifiedPayload(verified)
	if len(payload) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	k := workspaceID + "|" + entityID
	if m.entityAccepted[k] == nil {
		m.entityAccepted[k] = map[string]any{}
	}
	for field, val := range payload {
		if _, exists := m.entityAccepted[k][field]; !exists {
			m.entityAccepted[k][field] = val
		}
	}
	return nil
}

func (m *MemoryStore) MergeLeadProvenance(_ context.Context, workspaceID string, leadID int32, summary ProvenanceSummary) error {
	if workspaceID == "" || leadID <= 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	lk := leadKey(workspaceID, leadID)
	cur := m.leadProvenance[lk]
	m.leadProvenance[lk] = workbook.MergeFieldProvenance(cur, map[string]any{
		"company_intelligence": summaryToProvenanceMap(summary),
	})
	return nil
}

func leadKey(workspaceID string, leadID int32) string {
	return workspaceID + "|" + strconv.FormatInt(int64(leadID), 10)
}
