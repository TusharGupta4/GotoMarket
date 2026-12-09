package companyintel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/enrichcache"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
)

// FitCacheKey builds a version-pinned enrichment_cache key for Product Fit /
// Thesis Alignment. Seller IP lives only in these workspace-scoped entries.
func FitCacheKey(field, website, company string, pins FitPins) (string, bool) {
	site := NormalizeWebsiteIdentity(website)
	org := strings.TrimSpace(strings.ToLower(company))
	if site == "" && org == "" {
		return "", false
	}
	raw := fmt.Sprintf("%s|%s|%s|v%d|p:%s|m:%s|ts:%s|tsv:%d",
		field, site, org,
		pins.BusinessProfileVersion,
		strings.TrimSpace(pins.ProductID),
		strings.TrimSpace(pins.ModuleID),
		strings.TrimSpace(pins.TargetStrategyID),
		pins.TargetStrategyVersion,
	)
	sum := sha256.Sum256([]byte(raw))
	return field + ":" + hex.EncodeToString(sum[:16]), true
}

// SaveProductFitCached stores a Product Fit assessment in enrichment_cache.
func SaveProductFitCached(ctx context.Context, pool *pgxpool.Pool, workspaceID string, res ProductFitAssessment, ttl time.Duration, now time.Time) (string, error) {
	if pool == nil || workspaceID == "" || res.SchemaVersion != FitSchemaVersion {
		return "", nil
	}
	key, ok := FitCacheKey(ProductFitCacheField, res.Website, res.CompanyName, res.Pins)
	if !ok {
		return "", nil
	}
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	conf := 0.4
	if res.EvidenceStatus == EvidenceVerified {
		conf = 0.85
	} else if res.EvidenceStatus == EvidenceInferred {
		conf = 0.6
	}
	err = tenancy.InWorkspace(ctx, pool, workspaceID, func(tx pgx.Tx) error {
		return enrichcache.PutAt(ctx, tx, workspaceID, key, ProductFitCacheField, enrichcache.Hit{
			Value:      string(raw),
			Confidence: conf,
			Provider:   "product_fit",
		}, ttl, now)
	})
	return key, err
}

// LoadProductFitCached loads a fresh Product Fit assessment when present.
func LoadProductFitCached(ctx context.Context, pool *pgxpool.Pool, workspaceID, website, company string, pins FitPins, now time.Time) (ProductFitAssessment, bool, error) {
	var out ProductFitAssessment
	if pool == nil || workspaceID == "" {
		return out, false, nil
	}
	key, ok := FitCacheKey(ProductFitCacheField, website, company, pins)
	if !ok {
		return out, false, nil
	}
	var hit enrichcache.Hit
	var found bool
	err := tenancy.InWorkspace(ctx, pool, workspaceID, func(tx pgx.Tx) error {
		var gerr error
		hit, found, gerr = enrichcache.Get(ctx, tx, workspaceID, key, ProductFitCacheField, now)
		return gerr
	})
	if err != nil || !found {
		return out, false, err
	}
	if json.Unmarshal([]byte(hit.Value), &out) != nil || out.SchemaVersion != FitSchemaVersion {
		return ProductFitAssessment{}, false, nil
	}
	out.Cached = true
	return out, true, nil
}

// SaveThesisAlignmentCached stores a Thesis Alignment assessment.
func SaveThesisAlignmentCached(ctx context.Context, pool *pgxpool.Pool, workspaceID string, res ThesisAlignmentAssessment, ttl time.Duration, now time.Time) (string, error) {
	if pool == nil || workspaceID == "" || res.SchemaVersion != FitSchemaVersion {
		return "", nil
	}
	key, ok := FitCacheKey(ThesisAlignmentCacheField, res.Website, res.FundName, res.Pins)
	if !ok {
		return "", nil
	}
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	err = tenancy.InWorkspace(ctx, pool, workspaceID, func(tx pgx.Tx) error {
		return enrichcache.PutAt(ctx, tx, workspaceID, key, ThesisAlignmentCacheField, enrichcache.Hit{
			Value:      string(raw),
			Confidence: 0.7,
			Provider:   "thesis_alignment",
		}, ttl, now)
	})
	return key, err
}

// LoadThesisAlignmentCached loads a fresh Thesis Alignment assessment when present.
func LoadThesisAlignmentCached(ctx context.Context, pool *pgxpool.Pool, workspaceID, website, fund string, pins FitPins, now time.Time) (ThesisAlignmentAssessment, bool, error) {
	var out ThesisAlignmentAssessment
	if pool == nil || workspaceID == "" {
		return out, false, nil
	}
	key, ok := FitCacheKey(ThesisAlignmentCacheField, website, fund, pins)
	if !ok {
		return out, false, nil
	}
	var hit enrichcache.Hit
	var found bool
	err := tenancy.InWorkspace(ctx, pool, workspaceID, func(tx pgx.Tx) error {
		var gerr error
		hit, found, gerr = enrichcache.Get(ctx, tx, workspaceID, key, ThesisAlignmentCacheField, now)
		return gerr
	})
	if err != nil || !found {
		return out, false, err
	}
	if json.Unmarshal([]byte(hit.Value), &out) != nil || out.SchemaVersion != FitSchemaVersion {
		return ThesisAlignmentAssessment{}, false, nil
	}
	out.Cached = true
	return out, true, nil
}
