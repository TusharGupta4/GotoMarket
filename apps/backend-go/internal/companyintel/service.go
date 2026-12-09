package companyintel

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

// AnalyzeRequest identifies one individual lead/company for on-demand
// intelligence extraction.
type AnalyzeRequest struct {
	WorkspaceID string
	LeadID      int32
	CompanyName string
	Website     string
	// BusinessContext is optional approved Business Profile text injected into
	// the extraction prompt for fit-aware grounding. Empty preserves prior behavior.
	BusinessContext string
}

// AnalyzeOptions configures crawl, extraction, and cache behavior for one
// on-demand AnalyzeLead execution.
type AnalyzeOptions struct {
	ForceRefresh   bool
	CrawlOpts      leadweb.CrawlOptions
	MaxBundleChars int
	LLMMaxTokens   int
	CacheTTL       time.Duration
}

// Service orchestrates on-demand single-lead company intelligence:
// cache check -> leadweb.CrawlSite -> multi-page evidence bundle ->
// ExtractWithLLM -> GroundAndPartition -> split persistence.
type Service struct {
	Fetcher *leadweb.Fetcher
	LLM     JSONExtractor
	Store   Store
	Now     func() time.Time
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// AnalyzeLead runs on-demand structured company intelligence for a single lead.
func (s *Service) AnalyzeLead(ctx context.Context, req AnalyzeRequest, opts AnalyzeOptions) (CompanyIntelligenceResult, error) {
	if s == nil || s.Fetcher == nil {
		return CompanyIntelligenceResult{}, errors.New("companyintel service fetcher not configured")
	}
	ws := strings.TrimSpace(req.WorkspaceID)
	website := strings.TrimSpace(req.Website)
	if website == "" {
		return CompanyIntelligenceResult{}, errors.New("website is required")
	}
	normSite := NormalizeWebsiteIdentity(website)
	now := s.now()
	ts := now.Format(time.RFC3339)

	// 1. Check workspace-isolated, schema-versioned enrichment_cache unless bypassed.
	if s.Store != nil && ws != "" && !opts.ForceRefresh {
		if cached, hit, err := s.Store.LoadCached(ctx, ws, normSite, req.CompanyName, now); err == nil && hit {
			return cached, nil
		}
	}

	// 2. Crawl company website with workspace-scoped OriginRobotsCache.
	crawlCtx := leadweb.WithWorkspace(ctx, ws)
	crawl := leadweb.CrawlSite(crawlCtx, s.Fetcher, website, opts.CrawlOpts)

	res := CompanyIntelligenceResult{
		SchemaVersion: SchemaVersion,
		WorkspaceID:   ws,
		Website:       normSite,
		CompanyName:   strings.TrimSpace(req.CompanyName),
		ExtractedAt:   ts,
		Discovery: DiscoveryMeta{
			SeedURL:           crawl.SeedURL,
			FinalSeedURL:      crawl.FinalSeedURL,
			RobotsOutcome:     crawl.RobotsOutcome,
			RobotsOrigins:     crawl.RobotsOrigins,
			SitemapURLsFound:  len(crawl.Sitemap.KeptURLs),
			SitemapTruncated:  crawl.Sitemap.TruncatedChildSitemaps || crawl.Sitemap.TruncatedURLs || crawl.Sitemap.TruncatedPayload,
			CrawlTruncated:    crawl.Truncated,
			TruncationReasons: append([]string(nil), crawl.TruncationReasons...),
		},
	}

	if crawl.StoppedByRobots {
		res.Status = "robots_blocked"
		s.persistSplit(ctx, ws, req.LeadID, &res, opts.CacheTTL, now)
		return res, nil
	}
	if len(crawl.Pages) == 0 {
		res.Status = "no_pages"
		s.persistSplit(ctx, ws, req.LeadID, &res, opts.CacheTTL, now)
		return res, nil
	}

	// 3. Build multi-page, prompt-injection-guarded evidence bundle and extract
	// conservative JSON-LD structured metadata per page.
	bundle := BuildCrawlEvidenceBundle(crawl, opts.MaxBundleChars)
	res.Discovery.PagesAnalyzed = make([]string, 0, len(bundle.Pages))
	for _, p := range bundle.Pages {
		res.Discovery.PagesAnalyzed = append(res.Discovery.PagesAnalyzed, p.SourceURL)
	}
	res.Discovery.TruncatedPages = append([]string(nil), bundle.TruncatedPages...)
	res.Discovery.BundleTruncated = bundle.BundleTruncated

	if res.CompanyName == "" {
		for _, p := range bundle.Pages {
			if sf, ok := bundle.StructuredFacts[p.SourceURL]; ok && sf.CompanyName != "" {
				res.CompanyName = sf.CompanyName
				break
			}
		}
	}

	// 4. Single-pass bounded LLM extraction with graceful failure handling.
	var raw RawExtraction
	llmFailed := false
	if s.LLM != nil {
		var err error
		raw, err = ExtractWithLLM(ctx, s.LLM, res.CompanyName, bundle, opts.LLMMaxTokens, req.BusinessContext)
		if err != nil {
			llmFailed = true
			res.Errors = append(res.Errors, "llm extraction failed: "+err.Error())
		}
	}

	// 5. Deterministic grounding + strict Verified vs. Unverified partitioning.
	res.Verified, res.Unverified, res.Supplementary = GroundAndPartition(bundle, raw, ts)

	switch {
	case llmFailed:
		res.Status = "llm_error_structured_only"
	case res.Discovery.CrawlTruncated || res.Discovery.BundleTruncated || len(res.Discovery.TruncatedPages) > 0:
		res.Status = "partial_truncated"
	default:
		res.Status = "complete"
	}

	// 6. Split persistence across enrichment_cache, company_entities, and
	// leads.field_provenance.
	s.persistSplit(ctx, ws, req.LeadID, &res, opts.CacheTTL, now)
	return res, nil
}

func (s *Service) persistSplit(
	ctx context.Context,
	workspaceID string,
	leadID int32,
	res *CompanyIntelligenceResult,
	cacheTTL time.Duration,
	now time.Time,
) {
	if s.Store == nil || workspaceID == "" {
		return
	}
	if leadID > 0 {
		if eid, err := s.Store.ResolveCompanyEntityID(ctx, workspaceID, leadID); err == nil && eid != "" {
			res.CompanyEntityID = eid
		}
	}

	// 1) Full evidence artifact -> enrichment_cache (only for completed/partial
	//    runs with crawled pages).
	var cacheKey string
	if ShouldCache(*res) {
		if k, err := s.Store.SaveCached(ctx, workspaceID, *res, cacheTTL, now); err == nil {
			cacheKey = k
		} else {
			res.Errors = append(res.Errors, "cache save failed: "+err.Error())
		}
	}

	// 2) Verified canonical facts ONLY -> company_entities.accepted_fields.
	if res.CompanyEntityID != "" && res.Verified.TotalCount() > 0 {
		if err := s.Store.SaveVerifiedToEntity(ctx, workspaceID, res.CompanyEntityID, res.Verified); err != nil {
			res.Errors = append(res.Errors, "entity save failed: "+err.Error())
		}
	}

	// 3) Lightweight summary (< 1 KiB) -> leads.field_provenance.
	if leadID > 0 {
		summary := BuildProvenanceSummary(*res, cacheKey)
		if err := s.Store.MergeLeadProvenance(ctx, workspaceID, leadID, summary); err != nil {
			res.Errors = append(res.Errors, "provenance merge failed: "+err.Error())
		}
	}
}
