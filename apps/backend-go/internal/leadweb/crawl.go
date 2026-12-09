package leadweb

import (
	"container/heap"
	"context"
	"mime"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/egress"
)

const (
	defaultCrawlMaxPages          = 12
	defaultCrawlMaxDepth          = 2
	defaultCrawlMaxPerCategory    = 3
	defaultCrawlMaxSubdomainPages = 3
	defaultCrawlMaxPerSubHost     = 2
	defaultCrawlConcurrency       = 2
	maxCrawlConcurrency           = 4
	defaultCrawlPerPageTimeout    = 12 * time.Second
	defaultCrawlSiteBudget        = 60 * time.Second
	defaultCrawlMaxPageBytes      = 2 << 20 // 2 MiB bounded HTML per page
)

var defaultCrawlSeedPaths = []string{
	"/about",
	"/about-us",
	"/products",
	"/product",
	"/services",
	"/solutions",
	"/use-cases",
	"/customers",
	"/case-studies",
	"/integrations",
	"/security",
	"/contact",
}

// categoryPageCap prioritises Products/Solutions/About/Use-cases/Case-studies
// without raising career/other page budgets.
func categoryPageCap(cat PageCategory, defaultCap int) int {
	if defaultCap <= 0 {
		defaultCap = defaultCrawlMaxPerCategory
	}
	switch cat {
	case CatAbout, CatOfferings, CatCustomers:
		if defaultCap < 4 {
			return 4
		}
		return defaultCap
	case CatCareersContact, CatOther:
		if defaultCap > 2 {
			return 2
		}
		return defaultCap
	default:
		return defaultCap
	}
}

// CrawlOptions configures CrawlSite budgets, concurrency, and discovery policy.
// Zero-value CrawlOptions applies safe V3 defaults (robots respected, sitemaps
// discovered, bounded pages/depth/size/time). Pass negative values for MaxDepth
// or MaxSubdomainPages to force 0 (homepage-only or primary-host-only).
type CrawlOptions struct {
	MaxPages            int
	MaxDepth            int
	MaxPerCategory      int
	MaxSubdomainPages   int
	MaxPerSubdomainHost int
	Concurrency         int
	PerPageTimeout      time.Duration
	SiteBudget          time.Duration
	MaxPageBytes        int
	MaxCleanChars       int
	SkipRobots          bool // false by default: always check robots.txt per origin
	SkipSitemap         bool // false by default: always discover sitemaps first
	SkipFallbackSeeds   bool // false by default: seed high-value fallback paths at low order
	RobotsCache         *OriginRobotsCache
	SitemapOpts         SitemapOptions
	SeedPaths           []string
	UserAgent           string
}

func (o CrawlOptions) withDefaults() CrawlOptions {
	if o.MaxPages <= 0 {
		o.MaxPages = defaultCrawlMaxPages
	}
	if o.MaxDepth < 0 {
		o.MaxDepth = 0
	} else if o.MaxDepth == 0 {
		o.MaxDepth = defaultCrawlMaxDepth
	}
	if o.MaxPerCategory <= 0 {
		o.MaxPerCategory = defaultCrawlMaxPerCategory
	}
	if o.MaxSubdomainPages < 0 {
		o.MaxSubdomainPages = 0
	} else if o.MaxSubdomainPages == 0 {
		o.MaxSubdomainPages = defaultCrawlMaxSubdomainPages
	}
	if o.MaxPerSubdomainHost <= 0 {
		o.MaxPerSubdomainHost = defaultCrawlMaxPerSubHost
	}
	if o.Concurrency <= 0 {
		o.Concurrency = defaultCrawlConcurrency
	}
	if o.Concurrency > maxCrawlConcurrency {
		o.Concurrency = maxCrawlConcurrency
	}
	if o.PerPageTimeout <= 0 {
		o.PerPageTimeout = defaultCrawlPerPageTimeout
	}
	if o.SiteBudget <= 0 {
		o.SiteBudget = defaultCrawlSiteBudget
	}
	if o.MaxPageBytes <= 0 {
		o.MaxPageBytes = defaultCrawlMaxPageBytes
	}
	if o.MaxCleanChars <= 0 {
		o.MaxCleanChars = DefaultCleanPageMaxChars
	}
	if o.UserAgent == "" {
		o.UserAgent = DefaultDiscoveryUA
	}
	if len(o.SeedPaths) == 0 && !o.SkipFallbackSeeds {
		o.SeedPaths = defaultCrawlSeedPaths
	}
	if o.SitemapOpts.UserAgent == "" {
		o.SitemapOpts.UserAgent = o.UserAgent
	}
	if o.SitemapOpts.Timeout <= 0 {
		o.SitemapOpts.Timeout = min(o.PerPageTimeout, DefaultRawTimeout)
	}
	return o
}

// CrawledPage holds one fetched, verified, cleaned company website page.
type CrawledPage struct {
	RequestedURL string       `json:"requested_url"`
	SourceURL    string       `json:"source_url"`
	StatusCode   int          `json:"status_code"`
	TierUsed     int          `json:"tier_used"`
	Depth        int          `json:"depth"`
	Category     PageCategory `json:"category"`
	Priority     int          `json:"priority"`
	HostTier     HostTier     `json:"host_tier"`
	RawHTML      string       `json:"-"`
	RawTruncated bool         `json:"raw_truncated,omitempty"`
	Cleaned      CleanedPage  `json:"cleaned"`
}

// CrawlResult captures all crawled pages along with robots, sitemap, skip, and
// truncation telemetry.
type CrawlResult struct {
	SeedURL               string                   `json:"seed_url"`
	FinalSeedURL          string                   `json:"final_seed_url"`
	Pages                 []CrawledPage            `json:"pages"`
	RobotsOutcome         RobotsOutcome            `json:"robots_outcome"`
	RobotsOrigins         map[string]RobotsOutcome `json:"robots_origins"`
	StoppedByRobots       bool                     `json:"stopped_by_robots"`
	Sitemap               SitemapDiscoveryResult   `json:"sitemap"`
	PagesAttempted        int                      `json:"pages_attempted"`
	SkippedByRobots       int                      `json:"skipped_by_robots"`
	SkippedAuthOrSoft404  int                      `json:"skipped_auth_or_soft404"`
	SkippedDuplicates     int                      `json:"skipped_duplicates"`
	SkippedByCap          int                      `json:"skipped_by_cap"`
	SubdomainPagesFetched int                      `json:"subdomain_pages_fetched"`
	Truncated             bool                     `json:"truncated"`
	TruncationReasons     []string                 `json:"truncation_reasons,omitempty"`
	Duration              time.Duration            `json:"duration"`
}

func (r *CrawlResult) addTruncation(reason string) {
	r.Truncated = true
	if reason != "" && !slices.Contains(r.TruncationReasons, reason) {
		r.TruncationReasons = append(r.TruncationReasons, reason)
	}
}

var (
	passwordInputRe = regexp.MustCompile(`(?i)<input\b[^>]*\btype\s*=\s*["']?password["']?`)
	authTitleRe     = regexp.MustCompile(`(?i)\b(?:sign\s*in|log\s*in|login|single\s*sign[- ]on|sso|authenticate|create\s+account|forgot\s+password)\b`)
	soft404TitleRe  = regexp.MustCompile(`(?i)\b(?:404|page\s+not\s+found|not\s+found|error\s+404|doesn'?t\s+exist|does\s+not\s+exist|cannot\s+be\s+found|no\s+longer\s+available)\b`)
	parkedPageRe    = regexp.MustCompile(`(?i)(?:domain\s+(?:is\s+)?for\s+sale|buy\s+this\s+domain|parked\s+domain|site\s+not\s+configured)`)
)

// IsAuthOrSoft404Page detects HTTP errors, auth/SSO redirects, login password
// shells, soft-404 error pages, and parked-domain placeholders so low-signal
// shells do not consume crawl budget or pollute clean content.
func IsAuthOrSoft404Page(status int, finalURL, rawHTML, cleanText string) (bool, string) {
	if status == 401 || status == 403 {
		return true, "http_auth_status"
	}
	if status == 404 || status == 410 || status >= 500 || status < 200 || status >= 400 {
		return true, "http_error_status"
	}
	if finalURL != "" && IsExcludedCrawlPath(finalURL) {
		return true, "auth_redirect"
	}

	title, _ := Meta(rawHTML)
	cleanLen := utf8.RuneCountInString(strings.TrimSpace(cleanText))

	// Check login / password-form shell.
	if passwordInputRe.MatchString(rawHTML) {
		if cleanLen < 400 || authTitleRe.MatchString(title) {
			return true, "auth_wall"
		}
	}
	if cleanLen < 250 && authTitleRe.MatchString(title) {
		return true, "auth_wall"
	}

	// Check soft-404: title or leading heading clearly indicates missing page
	// while clean body is short.
	firstLine := cleanText
	if nl := strings.IndexByte(firstLine, '\n'); nl >= 0 {
		firstLine = firstLine[:nl]
	}
	if cleanLen < 1200 && (soft404TitleRe.MatchString(title) || soft404TitleRe.MatchString(firstLine)) {
		return true, "soft_404"
	}

	// Check parked-domain placeholder on short pages.
	if cleanLen < 600 && (parkedPageRe.MatchString(title) || parkedPageRe.MatchString(cleanText)) {
		return true, "parked_domain"
	}

	return false, ""
}

// ── priority queue for BFS frontier ───────────────────────────────────────

type crawlItem struct {
	url      string
	anchor   string
	category PageCategory
	priority int
	hostTier HostTier
	depth    int
	order    int
}

type crawlHeap []crawlItem

func (h crawlHeap) Len() int { return len(h) }
func (h crawlHeap) Less(i, j int) bool {
	if h[i].priority != h[j].priority {
		return h[i].priority > h[j].priority
	}
	if h[i].depth != h[j].depth {
		return h[i].depth < h[j].depth
	}
	if h[i].order != h[j].order {
		return h[i].order < h[j].order
	}
	return h[i].url < h[j].url
}
func (h crawlHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *crawlHeap) Push(x any)   { *h = append(*h, x.(crawlItem)) }
func (h *crawlHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

// ── origin crawl-delay pacer ──────────────────────────────────────────────

type originPacer struct {
	mu   sync.Mutex
	next map[string]time.Time
}

func newOriginPacer() *originPacer {
	return &originPacer{next: map[string]time.Time{}}
}

func (p *originPacer) wait(ctx context.Context, origin string, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	if delay > maxCrawlDelay {
		delay = maxCrawlDelay
	}
	p.mu.Lock()
	now := time.Now()
	target := p.next[origin]
	var sleepFor time.Duration
	if target.After(now) {
		sleepFor = target.Sub(now)
		p.next[origin] = target.Add(delay)
	} else {
		p.next[origin] = now.Add(delay)
	}
	p.mu.Unlock()

	if sleepFor <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(sleepFor)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type pageFetchOutcome struct {
	finalURL     string
	statusCode   int
	html         string
	tierUsed     int
	rawTruncated bool
	errMsg       string
}

// browserAvailable reports whether the browser tier can serve fetches. leadweb.New hands the browser-service
// client over as a Browser even when no service is configured (a typed-nil *browserclient.Client), which a plain
// nil check treats as present; deployments without a browser service (docker-compose.lite.yml) then failed every
// crawled page instead of using the raw HTTP path.
func browserAvailable(b Browser) bool {
	if b == nil {
		return false
	}
	if c, ok := b.(interface{ Configured() bool }); ok {
		return c.Configured()
	}
	return true
}

func fetchCrawlPage(ctx context.Context, f *Fetcher, rawURL string, opts CrawlOptions) pageFetchOutcome {
	if err := egress.CheckURLFor(f.appEnv, f.allow, rawURL, true); err != nil {
		return pageFetchOutcome{finalURL: rawURL, errMsg: "blocked url"}
	}
	pctx, cancel := context.WithTimeout(ctx, opts.PerPageTimeout)
	defer cancel()

	// Use tiered Fetch (impersonate -> browser -> FlareSolverr) when browser
	// service is configured; fall back to bounded FetchRaw for HTTP-only fetchers.
	if browserAvailable(f.browser) {
		r := f.Fetch(pctx, rawURL, FetchOptions{Tier: 2, Timeout: opts.PerPageTimeout})
		finalURL := r.FinalURL
		if finalURL == "" {
			finalURL = r.URL
		}
		if r.Error != "" {
			return pageFetchOutcome{finalURL: finalURL, statusCode: r.StatusCode, tierUsed: r.TierUsed, errMsg: r.Error}
		}
		body := r.Text
		truncated := false
		if len(body) > opts.MaxPageBytes {
			body = truncateUTF8Bytes(body, opts.MaxPageBytes)
			truncated = true
		}
		return pageFetchOutcome{
			finalURL:     finalURL,
			statusCode:   r.StatusCode,
			html:         body,
			tierUsed:     r.TierUsed,
			rawTruncated: truncated,
		}
	}

	raw := f.FetchRaw(pctx, rawURL, RawFetchOptions{
		MaxBytes:            opts.MaxPageBytes,
		Timeout:             opts.PerPageTimeout,
		MaxRedirects:        DefaultRawMaxRedirects,
		UserAgent:           opts.UserAgent,
		Accept:              "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8",
		AllowedContentTypes: []string{"text/html", "application/xhtml+xml"},
		TruncateOnLimit:     true,
	})
	if raw.Error != "" {
		return pageFetchOutcome{finalURL: raw.FinalURL, statusCode: raw.StatusCode, errMsg: raw.Error}
	}
	return pageFetchOutcome{
		finalURL:     raw.FinalURL,
		statusCode:   raw.StatusCode,
		html:         decodeHTMLBytes(raw.Body, raw.ContentType),
		tierUsed:     0,
		rawTruncated: raw.Truncated,
	}
}

func decodeHTMLBytes(b []byte, ctype string) string {
	if _, params, err := mime.ParseMediaType(ctype); err == nil {
		switch strings.ToLower(params["charset"]) {
		case "iso-8859-1", "latin-1", "latin1":
			r := make([]rune, len(b))
			for i, c := range b {
				r[i] = rune(c)
			}
			return string(r)
		}
	}
	return strings.ToValidUTF8(string(b), "")
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	b := []byte(s[:maxBytes])
	// Trim any split multi-byte UTF-8 sequence at the boundary.
	start := len(b) - 1
	for start > 0 && len(b)-start < utf8.UTFMax && (b[start]&0xC0) == 0x80 {
		start--
	}
	if r, size := utf8.DecodeRune(b[start:]); r == utf8.RuneError && size == 1 && !utf8.FullRune(b[start:]) {
		b = b[:start]
	}
	return string(b)
}

func normalizeSeedInput(raw string) (string, *url.URL, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil, false
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	return NormalizePageURL(s)
}

// CrawlSite discovers and fetches high-value pages on a company website using
// priority-based BFS:
//  1. Evaluates the seed origin's robots.txt via OriginRobotsCache.
//  2. Fetches the homepage and discovers sitemap URLs via DiscoverSitemapURLs.
//  3. Expands discovered links and sitemap URLs in priority order (about,
//     products/services/solutions, customers/case studies, integrations/security,
//     careers/contact) under V3's three-tier subdomain policy.
//  4. Checks robots.txt for every candidate's actual origin (including secondary
//     subdomains and cross-origin redirects) before fetching.
//  5. Filters auth walls & soft-404s, deduplicates URLs & content hashes,
//     preserves cleaned headings/text/link context, and enforces bounded page,
//     depth, response-size, concurrency, and time budgets.
func CrawlSite(ctx context.Context, f *Fetcher, seedURL string, opts CrawlOptions) CrawlResult {
	start := time.Now()
	opts = opts.withDefaults()

	canonSeed, parsedSeed, ok := normalizeSeedInput(seedURL)
	res := CrawlResult{
		SeedURL:       seedURL,
		FinalSeedURL:  canonSeed,
		RobotsOrigins: map[string]RobotsOutcome{},
	}
	if !ok || parsedSeed == nil {
		res.RobotsOutcome = RobotsBlockedURL
		res.StoppedByRobots = true
		res.Duration = time.Since(start)
		return res
	}
	if f == nil {
		res.RobotsOutcome = RobotsUnreachableTimeout
		res.Duration = time.Since(start)
		return res
	}
	if err := egress.CheckURLFor(f.appEnv, f.allow, canonSeed, true); err != nil {
		res.RobotsOutcome = RobotsBlockedURL
		res.StoppedByRobots = true
		res.Duration = time.Since(start)
		return res
	}

	crawlCtx, cancel := context.WithTimeout(ctx, opts.SiteBudget)
	defer cancel()

	robotsCache := opts.RobotsCache
	if robotsCache == nil {
		robotsCache = NewOriginRobotsCache(f, RobotsCacheOptions{
			WorkspaceID: WorkspaceFrom(ctx),
			UserAgent:   opts.UserAgent,
		})
	}

	seedOrigin, oerr := OriginKey(canonSeed)
	if oerr != nil {
		res.RobotsOutcome = RobotsBlockedURL
		res.StoppedByRobots = true
		res.Duration = time.Since(start)
		return res
	}

	// Step 1: Check seed origin robots.txt before any page or sitemap fetch.
	var seedPol *RobotsPolicy
	if !opts.SkipRobots {
		seedPol = robotsCache.EvaluateOrigin(crawlCtx, canonSeed)
		res.RobotsOutcome = seedPol.Outcome
		res.RobotsOrigins[seedOrigin] = seedPol.Outcome
		if !seedPol.AllowedToCrawl {
			res.StoppedByRobots = true
			res.Duration = time.Since(start)
			return res
		}
	}

	// Step 2: Discover sitemap URLs (if enabled).
	if !opts.SkipSitemap && crawlCtx.Err() == nil {
		var rc *OriginRobotsCache
		if !opts.SkipRobots {
			rc = robotsCache
		}
		res.Sitemap = DiscoverSitemapURLs(crawlCtx, f, rc, canonSeed, opts.SitemapOpts)
		if res.Sitemap.TruncatedChildSitemaps || res.Sitemap.TruncatedURLs || res.Sitemap.TruncatedPayload {
			res.addTruncation("sitemap_truncated")
		}
	}

	pacer := newOriginPacer()

	// Shared crawl state guarded by stateMu during concurrent BFS workers.
	var stateMu sync.Mutex
	visited := map[string]bool{}
	queued := map[string]bool{}
	seenHashes := map[uint64]bool{}
	catCounts := map[PageCategory]int{}
	subHostCounts := map[string]int{}
	pq := &crawlHeap{}
	heap.Init(pq)
	nextOrder := 0
	effectiveSeed := canonSeed
	depthLimitHit := false

	recordOriginOutcome := func(pol *RobotsPolicy) {
		if pol == nil || pol.Origin == "" {
			return
		}
		stateMu.Lock()
		res.RobotsOrigins[pol.Origin] = pol.Outcome
		stateMu.Unlock()
	}

	enqueueLocked := func(raw, anchor string, depth int, forcedTier HostTier) {
		canon, parsed, valid := NormalizePageURL(raw)
		if !valid || visited[canon] || queued[canon] {
			return
		}
		tier := forcedTier
		if tier == "" {
			tier = ClassifyHostBoundary(canon, effectiveSeed)
		}
		if tier == HostExcluded || IsExcludedCrawlPath(canon) {
			return
		}
		if depth > opts.MaxDepth {
			depthLimitHit = true
			return
		}
		cat, prio := ClassifyPageURL(parsed, anchor, tier)
		nextOrder++
		queued[canon] = true
		heap.Push(pq, crawlItem{
			url:      canon,
			anchor:   anchor,
			category: cat,
			priority: prio,
			hostTier: tier,
			depth:    depth,
			order:    nextOrder,
		})
	}

	// processFetched validates post-redirect origin/robots, auth/soft-404,
	// cleans HTML, deduplicates by ContentHash, records CrawledPage, and
	// expands discovered links.
	processFetched := func(item crawlItem, fetched pageFetchOutcome) (bool, []InternalLink) {
		if fetched.errMsg != "" {
			return false, nil
		}
		finalCanon := item.url
		if fetched.finalURL != "" {
			if fc, _, ok := NormalizePageURL(fetched.finalURL); ok {
				finalCanon = fc
			}
		}

		// Validate post-redirect host boundary, excluded paths, and destination origin robots.
		if finalCanon != item.url {
			stateMu.Lock()
			seed := effectiveSeed
			stateMu.Unlock()
			destTier := ClassifyHostBoundary(finalCanon, seed)
			if destTier == HostExcluded || IsExcludedCrawlPath(finalCanon) {
				stateMu.Lock()
				res.SkippedAuthOrSoft404++
				stateMu.Unlock()
				return false, nil
			}
			if !opts.SkipRobots {
				reqOrigin, _ := OriginKey(item.url)
				destOrigin, derr := OriginKey(finalCanon)
				if derr == nil && destOrigin != reqOrigin {
					allowed, pol := robotsCache.Allows(crawlCtx, finalCanon)
					recordOriginOutcome(pol)
					if !allowed {
						stateMu.Lock()
						res.SkippedByRobots++
						stateMu.Unlock()
						return false, nil
					}
				}
			}
		}

		stateMu.Lock()
		seed := effectiveSeed
		stateMu.Unlock()

		cleaned := ExtractCleanedPage(fetched.html, finalCanon, seed, opts.MaxCleanChars)
		if skip, _ := IsAuthOrSoft404Page(fetched.statusCode, finalCanon, fetched.html, cleaned.CleanText); skip {
			stateMu.Lock()
			res.SkippedAuthOrSoft404++
			stateMu.Unlock()
			return false, nil
		}

		stateMu.Lock()
		defer stateMu.Unlock()

		if finalCanon != item.url && visited[finalCanon] {
			res.SkippedDuplicates++
			return false, nil
		}
		visited[finalCanon] = true

		if cleaned.ContentHash != 0 && seenHashes[cleaned.ContentHash] {
			res.SkippedDuplicates++
			return false, nil
		}
		if len(res.Pages) >= opts.MaxPages {
			res.SkippedByCap++
			res.addTruncation("max_pages")
			return false, nil
		}
		if item.category != CatHomepage && catCounts[item.category] >= categoryPageCap(item.category, opts.MaxPerCategory) {
			res.SkippedByCap++
			res.addTruncation("category_cap")
			return false, nil
		}
		if item.hostTier == HostSecondaryUseful {
			h := normalizedHostname(finalCanon)
			if res.SubdomainPagesFetched >= opts.MaxSubdomainPages || subHostCounts[h] >= opts.MaxPerSubdomainHost {
				res.SkippedByCap++
				res.addTruncation("subdomain_cap")
				return false, nil
			}
		}
		if cleaned.ContentHash != 0 {
			seenHashes[cleaned.ContentHash] = true
		}

		if item.depth == 0 {
			res.FinalSeedURL = finalCanon
			if ClassifyHostBoundary(finalCanon, effectiveSeed) == HostPrimary {
				effectiveSeed = finalCanon
			}
		}
		if fetched.rawTruncated {
			res.addTruncation("page_body_truncated")
		}
		if cleaned.Truncated {
			res.addTruncation("clean_text_truncated")
		}

		catCounts[item.category]++
		if item.hostTier == HostSecondaryUseful {
			h := normalizedHostname(finalCanon)
			subHostCounts[h]++
			res.SubdomainPagesFetched++
		}

		res.Pages = append(res.Pages, CrawledPage{
			RequestedURL: item.url,
			SourceURL:    finalCanon,
			StatusCode:   fetched.statusCode,
			TierUsed:     fetched.tierUsed,
			Depth:        item.depth,
			Category:     item.category,
			Priority:     item.priority,
			HostTier:     item.hostTier,
			RawHTML:      fetched.html,
			RawTruncated: fetched.rawTruncated,
			Cleaned:      cleaned,
		})
		return true, cleaned.InternalLinks
	}

	// Step 3: Fetch homepage first (depth 0) if allowed by robots.
	visited[canonSeed] = true
	homeAllowed := true
	if !opts.SkipRobots && seedPol != nil {
		homeAllowed = seedPol.Allows(opts.UserAgent, canonSeed)
		if !homeAllowed {
			res.SkippedByRobots++
		}
	}
	if homeAllowed && crawlCtx.Err() == nil {
		if seedPol != nil && seedPol.CrawlDelay > 0 {
			_ = pacer.wait(crawlCtx, seedOrigin, seedPol.CrawlDelay)
		}
		res.PagesAttempted++
		homeItem := crawlItem{
			url:      canonSeed,
			category: CatHomepage,
			priority: 100,
			hostTier: HostPrimary,
			depth:    0,
			order:    0,
		}
		fetched := fetchCrawlPage(crawlCtx, f, canonSeed, opts)
		_, homeLinks := processFetched(homeItem, fetched)
		stateMu.Lock()
		for _, l := range homeLinks {
			enqueueLocked(l.URL, l.Anchor, 1, l.HostTier)
		}
		stateMu.Unlock()
	}

	// Step 4: Seed priority frontier with prioritized sitemap candidates,
	// then fallback standard paths at lower order.
	var initialCands []DiscoveryCandidate
	for idx, entry := range res.Sitemap.KeptURLs {
		initialCands = append(initialCands, DiscoveryCandidate{
			URL:      entry.URL,
			Category: entry.Category,
			Priority: entry.Priority,
			HostTier: entry.HostTier,
			Depth:    1,
			Order:    idx + 1,
			Source:   "sitemap",
		})
	}
	if len(initialCands) > 0 {
		// Retain a generous prioritized slice from sitemaps so BFS has backup
		// candidates if some sitemap URLs 404 or are skipped.
		sel := PrioritizeCandidates(initialCands, PriorityBudget{
			MaxPages:            max(opts.MaxPages*4, 32),
			MaxPerCategory:      max(opts.MaxPerCategory*3, 8),
			MaxSubdomainPages:   max(opts.MaxSubdomainPages*3, 8),
			MaxPerSubdomainHost: max(opts.MaxPerSubdomainHost*2, 4),
		})
		stateMu.Lock()
		for _, c := range sel.Selected {
			enqueueLocked(c.URL, c.Anchor, c.Depth, c.HostTier)
		}
		stateMu.Unlock()
	}

	if len(opts.SeedPaths) > 0 {
		seedBaseOrigin, err := OriginKey(effectiveSeed)
		if err == nil {
			stateMu.Lock()
			for _, sp := range opts.SeedPaths {
				if sp == "" || sp == "/" {
					continue
				}
				if !strings.HasPrefix(sp, "/") {
					sp = "/" + sp
				}
				enqueueLocked(seedBaseOrigin+sp, "", 1, HostPrimary)
			}
			stateMu.Unlock()
		}
	}

	// Step 5: Bounded concurrent priority-BFS expansion.
	inFlight := 0
	var activeWG sync.WaitGroup
	sem := make(chan struct{}, opts.Concurrency)
	wakeup := make(chan struct{}, opts.Concurrency*2)

	// popNext atomically decides under stateMu whether to pop the next
	// frontier item, wait for an in-flight worker, or terminate the crawl.
	popNext := func() (crawlItem, bool, bool) {
		stateMu.Lock()
		defer stateMu.Unlock()
		if len(res.Pages) >= opts.MaxPages {
			return crawlItem{}, false, inFlight == 0
		}
		if inFlight >= opts.Concurrency || len(res.Pages)+inFlight >= opts.MaxPages {
			return crawlItem{}, false, false
		}
		for pq.Len() > 0 {
			it := heap.Pop(pq).(crawlItem)
			if visited[it.url] {
				continue
			}
			if it.category != CatHomepage && catCounts[it.category] >= categoryPageCap(it.category, opts.MaxPerCategory) {
				res.SkippedByCap++
				res.addTruncation("category_cap")
				continue
			}
			if it.hostTier == HostSecondaryUseful {
				h := normalizedHostname(it.url)
				if res.SubdomainPagesFetched >= opts.MaxSubdomainPages || subHostCounts[h] >= opts.MaxPerSubdomainHost {
					res.SkippedByCap++
					res.addTruncation("subdomain_cap")
					continue
				}
			}
			visited[it.url] = true
			inFlight++
			return it, true, false
		}
		return crawlItem{}, false, inFlight == 0
	}

	for {
		if crawlCtx.Err() != nil {
			stateMu.Lock()
			if crawlCtx.Err() == context.DeadlineExceeded {
				res.addTruncation("site_budget_timeout")
			}
			stateMu.Unlock()
			break
		}

		item, ok, done := popNext()
		if !ok {
			if done {
				break
			}
			select {
			case <-wakeup:
				continue
			case <-crawlCtx.Done():
				stateMu.Lock()
				if crawlCtx.Err() == context.DeadlineExceeded {
					res.addTruncation("site_budget_timeout")
				}
				stateMu.Unlock()
				goto waitAll
			}
		}

		// Acquire worker slot before launching fetch goroutine.
		select {
		case sem <- struct{}{}:
		case <-crawlCtx.Done():
			stateMu.Lock()
			inFlight--
			if crawlCtx.Err() == context.DeadlineExceeded {
				res.addTruncation("site_budget_timeout")
			}
			stateMu.Unlock()
			goto waitAll
		}

		activeWG.Add(1)
		go func(it crawlItem) {
			defer func() {
				<-sem
				stateMu.Lock()
				inFlight--
				stateMu.Unlock()
				select {
				case wakeup <- struct{}{}:
				default:
				}
				activeWG.Done()
			}()

			// Mandatory per-origin robots check BEFORE fetching (including secondary subdomains).
			var delay time.Duration
			itemOrigin, oerr := OriginKey(it.url)
			if oerr != nil {
				return
			}
			if !opts.SkipRobots {
				allowed, pol := robotsCache.Allows(crawlCtx, it.url)
				recordOriginOutcome(pol)
				if !allowed {
					stateMu.Lock()
					res.SkippedByRobots++
					stateMu.Unlock()
					return
				}
				if pol != nil {
					delay = pol.CrawlDelay
				}
			}

			if delay > 0 {
				if err := pacer.wait(crawlCtx, itemOrigin, delay); err != nil {
					return
				}
			}

			stateMu.Lock()
			res.PagesAttempted++
			stateMu.Unlock()

			fetched := fetchCrawlPage(crawlCtx, f, it.url, opts)
			kept, links := processFetched(it, fetched)
			if kept && len(links) > 0 {
				stateMu.Lock()
				for _, l := range links {
					enqueueLocked(l.URL, l.Anchor, it.depth+1, l.HostTier)
				}
				stateMu.Unlock()
			}
		}(item)
	}

waitAll:
	activeWG.Wait()

	stateMu.Lock()
	if pq.Len() > 0 && len(res.Pages) >= opts.MaxPages {
		res.addTruncation("max_pages")
	}
	if depthLimitHit {
		res.addTruncation("max_depth")
	}
	stateMu.Unlock()

	res.Duration = time.Since(start)
	return res
}
