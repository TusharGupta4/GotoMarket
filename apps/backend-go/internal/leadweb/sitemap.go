package leadweb

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultSitemapMaxIndexDepth      = 2
	defaultSitemapMaxChildSitemaps   = 10
	defaultSitemapMaxLowPriority     = 2
	defaultSitemapMaxDiscoveredURLs  = 500
	defaultSitemapConcurrency        = 2
	maxSitemapConcurrency            = 4
	defaultSitemapMaxCompressedBytes = 5 << 20  // 5 MiB
	defaultSitemapMaxUncompressed    = 10 << 20 // 10 MiB
	defaultSitemapCacheTTL           = 10 * time.Minute
	defaultSitemapCacheMax           = 256
)

var standardSitemapFallbacks = []string{
	"/sitemap.xml",
	"/sitemap_index.xml",
	"/sitemap-index.xml",
	"/wp-sitemap.xml",
}

// SitemapOptions bounds XML/gzip sitemap discovery and priority retention.
type SitemapOptions struct {
	MaxIndexDepth               int
	MaxChildSitemaps            int
	MaxLowPriorityChildSitemaps int
	MaxDiscoveredURLs           int
	Concurrency                 int
	MaxCompressedBytes          int
	MaxUncompressedBytes        int
	Timeout                     time.Duration
	UserAgent                   string
	CheckRobotsForURLs          bool // when true (default when unset via zero-value helper), filter URLs via robotsCache
}

func (o SitemapOptions) withDefaults() SitemapOptions {
	if o.MaxIndexDepth <= 0 {
		o.MaxIndexDepth = defaultSitemapMaxIndexDepth
	}
	if o.MaxChildSitemaps <= 0 {
		o.MaxChildSitemaps = defaultSitemapMaxChildSitemaps
	}
	if o.MaxLowPriorityChildSitemaps <= 0 {
		o.MaxLowPriorityChildSitemaps = defaultSitemapMaxLowPriority
	}
	if o.MaxDiscoveredURLs <= 0 {
		o.MaxDiscoveredURLs = defaultSitemapMaxDiscoveredURLs
	}
	if o.Concurrency <= 0 {
		o.Concurrency = defaultSitemapConcurrency
	}
	if o.Concurrency > maxSitemapConcurrency {
		o.Concurrency = maxSitemapConcurrency
	}
	if o.MaxCompressedBytes <= 0 {
		o.MaxCompressedBytes = defaultSitemapMaxCompressedBytes
	}
	if o.MaxUncompressedBytes <= 0 {
		o.MaxUncompressedBytes = defaultSitemapMaxUncompressed
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultRawTimeout
	}
	if o.UserAgent == "" {
		o.UserAgent = DefaultDiscoveryUA
	}
	return o
}

func (o SitemapOptions) digest() string {
	return fmt.Sprintf("d%d_c%d_l%d_u%d", o.MaxIndexDepth, o.MaxChildSitemaps, o.MaxLowPriorityChildSitemaps, o.MaxDiscoveredURLs)
}

// SitemapEntry is one normalized, prioritized URL discovered from a sitemap.
type SitemapEntry struct {
	URL           string       `json:"url"`
	LastMod       string       `json:"lastmod,omitempty"`
	Category      PageCategory `json:"category"`
	Priority      int          `json:"priority"`
	HostTier      HostTier     `json:"host_tier"`
	SourceSitemap string       `json:"source_sitemap,omitempty"`
}

// SitemapDiscoveryResult reports discovered URLs along with explicit
// truncation and robots provenance metadata.
type SitemapDiscoveryResult struct {
	Origin                 string         `json:"origin"`
	RobotsOutcome          RobotsOutcome  `json:"robots_outcome"`
	SitemapsChecked        []string       `json:"sitemaps_checked"`
	ChildSitemapsFound     int            `json:"child_sitemaps_found"`
	ChildSitemapsFetched   int            `json:"child_sitemaps_fetched"`
	TotalURLsSeen          int            `json:"total_urls_seen"`
	KeptURLs               []SitemapEntry `json:"kept_urls"`
	TruncatedChildSitemaps bool           `json:"truncated_child_sitemaps"`
	TruncatedURLs          bool           `json:"truncated_urls"`
	TruncatedPayload       bool           `json:"truncated_payload"`
}

func (r SitemapDiscoveryResult) Clone() SitemapDiscoveryResult {
	cp := r
	if len(r.SitemapsChecked) > 0 {
		cp.SitemapsChecked = append([]string(nil), r.SitemapsChecked...)
	}
	if len(r.KeptURLs) > 0 {
		cp.KeptURLs = append([]SitemapEntry(nil), r.KeptURLs...)
	}
	return cp
}

// SitemapCache is a workspace-isolated, schema-versioned in-process cache for
// SitemapDiscoveryResult.
type SitemapCache struct {
	wsDefault  string
	ttl        time.Duration
	maxEntries int
	now        func() time.Time

	mu      sync.Mutex
	entries map[string]sitemapCacheEntry
}

type sitemapCacheEntry struct {
	res SitemapDiscoveryResult
	exp time.Time
}

// NewSitemapCache constructs a bounded, versioned SitemapCache.
func NewSitemapCache(wsDefault string, ttl time.Duration, maxEntries int) *SitemapCache {
	if ttl <= 0 {
		ttl = defaultSitemapCacheTTL
	}
	if maxEntries <= 0 {
		maxEntries = defaultSitemapCacheMax
	}
	return &SitemapCache{
		wsDefault:  wsDefault,
		ttl:        ttl,
		maxEntries: maxEntries,
		now:        time.Now,
		entries:    map[string]sitemapCacheEntry{},
	}
}

func (c *SitemapCache) key(ctx context.Context, origin string, opts SitemapOptions) string {
	ws := WorkspaceFrom(ctx)
	if ws == "" {
		ws = c.wsDefault
	}
	return ws + "\x00v" + strconv.Itoa(DiscoveryCacheVersion) + "\x00" + origin + "\x00" + opts.digest()
}

// Get returns a deep-cloned cached discovery result if present and live.
func (c *SitemapCache) Get(ctx context.Context, origin string, opts SitemapOptions) (SitemapDiscoveryResult, bool) {
	if c == nil {
		return SitemapDiscoveryResult{}, false
	}
	k := c.key(ctx, origin, opts.withDefaults())
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if !ok || !c.now().Before(e.exp) {
		delete(c.entries, k)
		return SitemapDiscoveryResult{}, false
	}
	return e.res.Clone(), true
}

// Put stores a deep-cloned discovery result under the workspace+version+origin key.
func (c *SitemapCache) Put(ctx context.Context, origin string, opts SitemapOptions, res SitemapDiscoveryResult) {
	if c == nil {
		return
	}
	k := c.key(ctx, origin, opts.withDefaults())
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= c.maxEntries {
		for ek, ev := range c.entries {
			if !now.Before(ev.exp) {
				delete(c.entries, ek)
			}
		}
		for ek := range c.entries {
			if len(c.entries) < c.maxEntries {
				break
			}
			delete(c.entries, ek)
		}
	}
	c.entries[k] = sitemapCacheEntry{res: res.Clone(), exp: now.Add(c.ttl)}
}

var (
	sitemapHighPriorityTokens = []string{
		"product", "products", "service", "services", "solution", "solutions",
		"platform", "feature", "features", "capabilities", "company", "about",
		"page", "pages", "customer", "customers", "client", "clients",
		"case-stud", "case_stud", "integration", "partner", "security",
		"trust", "compliance", "certif", "pricing",
	}
	sitemapLowPriorityTokens = []string{
		"blog", "post", "news", "press", "article", "tag", "category",
		"archive", "author", "contributor", "image", "video", "media",
		"attachment", "forum", "community", "event",
	}
)

// scoreSitemapURL scores a child sitemap <loc> per V3 §6.3:
//   - Tier 1 (90-100): product/service/solution/company/page/customer/case-study/integration/trust/pricing
//   - Tier 2 (50): generic core / localized sitemaps
//   - Tier 3 (10-20): blog/post/news/tag/author/image/video/media sitemaps
func scoreSitemapURL(loc string) int {
	u, err := url.Parse(loc)
	path := strings.ToLower(loc)
	if err == nil && u != nil {
		path = strings.ToLower(u.Path)
	}
	highHits := 0
	for _, tok := range sitemapHighPriorityTokens {
		if strings.Contains(path, tok) {
			highHits++
		}
	}
	if highHits > 0 {
		score := 90 + min(highHits*2, 10)
		return score
	}
	for _, tok := range sitemapLowPriorityTokens {
		if strings.Contains(path, tok) {
			if strings.Contains(path, "image") || strings.Contains(path, "video") || strings.Contains(path, "media") || strings.Contains(path, "author") || strings.Contains(path, "tag") {
				return 10
			}
			return 20
		}
	}
	return 50
}

type parsedSitemap struct {
	isIndex       bool
	childSitemaps []string
	urls          []rawSitemapURL
}

type rawSitemapURL struct {
	loc     string
	lastmod string
}

// parseSitemapStream streams XML tokens from r and parses either a
// <sitemapindex> or a <urlset>. Rejects HTML/non-XML documents cleanly.
func parseSitemapStream(r io.Reader) (parsedSitemap, error) {
	var out parsedSitemap
	dec := xml.NewDecoder(r)
	dec.Strict = false

	var rootSeen bool
	var inSitemap, inURL bool
	var curField string
	var curLoc, curLastMod string

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if !rootSeen {
				rootSeen = true
				switch name {
				case "sitemapindex":
					out.isIndex = true
				case "urlset":
					out.isIndex = false
				default:
					return out, fmt.Errorf("unexpected root element <%s>", t.Name.Local)
				}
				continue
			}
			switch name {
			case "sitemap":
				inSitemap = true
				curLoc, curLastMod = "", ""
			case "url":
				inURL = true
				curLoc, curLastMod = "", ""
			case "loc", "lastmod":
				if inSitemap || inURL {
					curField = name
				}
			}
		case xml.CharData:
			if curField == "loc" {
				curLoc += string(t)
			} else if curField == "lastmod" {
				curLastMod += string(t)
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			switch name {
			case "loc", "lastmod":
				curField = ""
			case "sitemap":
				if inSitemap {
					if loc := strings.TrimSpace(curLoc); loc != "" {
						out.childSitemaps = append(out.childSitemaps, loc)
					}
					inSitemap = false
					curLoc, curLastMod = "", ""
				}
			case "url":
				if inURL {
					if loc := strings.TrimSpace(curLoc); loc != "" {
						out.urls = append(out.urls, rawSitemapURL{
							loc:     loc,
							lastmod: strings.TrimSpace(curLastMod),
						})
					}
					inURL = false
					curLoc, curLastMod = "", ""
				}
			}
		}
	}
	if !rootSeen {
		return out, fmt.Errorf("empty sitemap document")
	}
	return out, nil
}

func isGzipSitemap(rawURL, contentEncoding string, body []byte) bool {
	if len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b {
		return true
	}
	if strings.Contains(strings.ToLower(contentEncoding), "gzip") {
		return true
	}
	u, err := url.Parse(rawURL)
	if err == nil && u != nil && strings.HasSuffix(strings.ToLower(u.Path), ".gz") {
		return len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b
	}
	return false
}

func looksLikeSitemapXML(b []byte) bool {
	trimmed := bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	trimmed = bytes.TrimSpace(trimmed)
	if len(trimmed) == 0 || trimmed[0] != '<' {
		return false
	}
	head := strings.ToLower(string(trimmed[:min(len(trimmed), 256)]))
	if strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html") {
		return false
	}
	return strings.HasPrefix(head, "<?xml") || strings.Contains(head, "<urlset") || strings.Contains(head, "<sitemapindex")
}

// DiscoverSitemapURLs discovers, prioritizes, and filters sitemap URLs for
// seedURL's origin via robots.txt Sitemap directives and standard fallbacks.
// It supports XML sitemaps, <sitemapindex> recursion, and .xml.gz compression,
// prioritizes high-value sitemaps/URLs over blog/media feeds, and reports all
// truncation explicitly.
func DiscoverSitemapURLs(ctx context.Context, f *Fetcher, robotsCache *OriginRobotsCache, seedURL string, opts SitemapOptions) SitemapDiscoveryResult {
	opts = opts.withDefaults()
	origin, err := OriginKey(seedURL)
	if err != nil {
		return SitemapDiscoveryResult{Origin: seedURL, RobotsOutcome: RobotsBlockedURL}
	}
	res := SitemapDiscoveryResult{Origin: origin}
	if f == nil {
		res.RobotsOutcome = RobotsUnreachableTimeout
		return res
	}

	var robotsPol *RobotsPolicy
	if robotsCache != nil {
		robotsPol = robotsCache.EvaluateOrigin(ctx, seedURL)
		res.RobotsOutcome = robotsPol.Outcome
		if !robotsPol.AllowedToCrawl {
			return res
		}
	}

	var initialSitemaps []string
	usedFallbacks := false
	if robotsPol != nil && len(robotsPol.Sitemaps) > 0 {
		initialSitemaps = append(initialSitemaps, robotsPol.Sitemaps...)
	} else {
		usedFallbacks = true
		for _, p := range standardSitemapFallbacks {
			initialSitemaps = append(initialSitemaps, origin+p)
		}
	}

	type fetchTask struct {
		url   string
		depth int
	}

	var mu sync.Mutex
	checkedSet := map[string]bool{}
	seenURLs := map[string]SitemapEntry{}
	lowPrioFetched := 0
	childFetched := 0

	fetchOne := func(smURL string) (parsedSitemap, bool, bool) {
		mu.Lock()
		if checkedSet[smURL] {
			mu.Unlock()
			return parsedSitemap{}, false, false
		}
		checkedSet[smURL] = true
		res.SitemapsChecked = append(res.SitemapsChecked, smURL)
		mu.Unlock()

		raw := f.FetchRaw(ctx, smURL, RawFetchOptions{
			MaxBytes:     opts.MaxCompressedBytes,
			Timeout:      opts.Timeout,
			MaxRedirects: DefaultRawMaxRedirects,
			UserAgent:    opts.UserAgent,
			Accept:       "application/xml,text/xml,application/gzip,application/x-gzip,*/*;q=0.5",
		})
		if raw.Truncated {
			mu.Lock()
			res.TruncatedPayload = true
			mu.Unlock()
		}
		if !raw.OK() || len(raw.Body) == 0 {
			return parsedSitemap{}, false, false
		}

		payload := raw.Body
		if isGzipSitemap(raw.FinalURL, raw.ContentEncoding, payload) {
			gz, gerr := gzip.NewReader(bytes.NewReader(payload))
			if gerr != nil {
				return parsedSitemap{}, false, false
			}
			decompressed, derr := io.ReadAll(io.LimitReader(gz, int64(opts.MaxUncompressedBytes)+1))
			_ = gz.Close()
			if derr != nil && len(decompressed) == 0 {
				return parsedSitemap{}, false, false
			}
			if len(decompressed) > opts.MaxUncompressedBytes {
				mu.Lock()
				res.TruncatedPayload = true
				mu.Unlock()
				decompressed = decompressed[:opts.MaxUncompressedBytes]
			}
			payload = decompressed
		}

		if !looksLikeSitemapXML(payload) {
			return parsedSitemap{}, false, false
		}
		parsed, perr := parseSitemapStream(bytes.NewReader(bytes.TrimPrefix(payload, []byte{0xef, 0xbb, 0xbf})))
		if perr != nil && len(parsed.urls) == 0 && len(parsed.childSitemaps) == 0 {
			return parsedSitemap{}, false, false
		}
		return parsed, true, true
	}

	ingestURLs := func(sourceSitemap string, rawURLs []rawSitemapURL) {
		for _, item := range rawURLs {
			canon, parsed, ok := NormalizePageURL(item.loc)
			if !ok {
				continue
			}
			tier := ClassifyHostBoundary(canon, seedURL)
			if tier == HostExcluded || IsExcludedCrawlPath(canon) {
				continue
			}
			// Enforce origin robots.txt for same-origin URLs immediately (never making
			// unbudgeted robots calls to unrelated origins during bulk sitemap parsing).
			if robotsPol != nil {
				if uOrigin, oerr := OriginKey(canon); oerr == nil && uOrigin == origin {
					if !robotsPol.Allows(opts.UserAgent, canon) {
						continue
					}
				}
			}
			cat, prio := ClassifyPageURL(parsed, "", tier)
			entry := SitemapEntry{
				URL:           canon,
				LastMod:       item.lastmod,
				Category:      cat,
				Priority:      prio,
				HostTier:      tier,
				SourceSitemap: sourceSitemap,
			}
			mu.Lock()
			res.TotalURLsSeen++
			if prev, exists := seenURLs[canon]; !exists || entry.Priority > prev.Priority {
				seenURLs[canon] = entry
			}
			mu.Unlock()
		}
	}

	var processLevel func(tasks []fetchTask, stopOnFirstValid bool)
	processLevel = func(tasks []fetchTask, stopOnFirstValid bool) {
		if len(tasks) == 0 || ctx.Err() != nil {
			return
		}
		var nextChildCandidates []struct {
			url   string
			depth int
			score int
			order int
		}

		if stopOnFirstValid {
			for _, tk := range tasks {
				if ctx.Err() != nil {
					break
				}
				parsed, ok, _ := fetchOne(tk.url)
				if !ok {
					continue
				}
				if parsed.isIndex {
					if tk.depth < opts.MaxIndexDepth {
						for idx, child := range parsed.childSitemaps {
							nextChildCandidates = append(nextChildCandidates, struct {
								url   string
								depth int
								score int
								order int
							}{url: child, depth: tk.depth + 1, score: scoreSitemapURL(child), order: idx})
						}
					} else if len(parsed.childSitemaps) > 0 {
						res.TruncatedChildSitemaps = true
					}
				} else {
					ingestURLs(tk.url, parsed.urls)
				}
				break // Found a valid fallback sitemap on this origin.
			}
		} else {
			sem := make(chan struct{}, opts.Concurrency)
			var wg sync.WaitGroup
			var nextMu sync.Mutex

			for _, tk := range tasks {
				if ctx.Err() != nil {
					break
				}
				tk := tk
				wg.Add(1)
				go func() {
					defer wg.Done()
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-ctx.Done():
						return
					}
					parsed, ok, _ := fetchOne(tk.url)
					if !ok {
						return
					}
					if parsed.isIndex {
						if tk.depth < opts.MaxIndexDepth {
							nextMu.Lock()
							for idx, child := range parsed.childSitemaps {
								nextChildCandidates = append(nextChildCandidates, struct {
									url   string
									depth int
									score int
									order int
								}{url: child, depth: tk.depth + 1, score: scoreSitemapURL(child), order: idx})
							}
							nextMu.Unlock()
						} else if len(parsed.childSitemaps) > 0 {
							mu.Lock()
							res.TruncatedChildSitemaps = true
							mu.Unlock()
						}
						return
					}
					ingestURLs(tk.url, parsed.urls)
				}()
			}
			wg.Wait()
		}

		if len(nextChildCandidates) == 0 {
			return
		}

		// Deduplicate and prioritize child sitemaps so product/company/customer
		// sitemaps are fetched before blog/image/author sitemaps.
		dedup := map[string]bool{}
		filtered := nextChildCandidates[:0]
		for _, c := range nextChildCandidates {
			if dedup[c.url] {
				continue
			}
			dedup[c.url] = true
			filtered = append(filtered, c)
		}
		res.ChildSitemapsFound += len(filtered)

		sort.Slice(filtered, func(i, j int) bool {
			if filtered[i].score != filtered[j].score {
				return filtered[i].score > filtered[j].score
			}
			return filtered[i].order < filtered[j].order
		})

		var chosen []fetchTask
		for _, c := range filtered {
			if childFetched >= opts.MaxChildSitemaps {
				res.TruncatedChildSitemaps = true
				continue
			}
			isLow := c.score <= 20
			if isLow && lowPrioFetched >= opts.MaxLowPriorityChildSitemaps {
				res.TruncatedChildSitemaps = true
				continue
			}
			if isLow {
				lowPrioFetched++
			}
			childFetched++
			res.ChildSitemapsFetched++
			chosen = append(chosen, fetchTask{url: c.url, depth: c.depth})
		}

		processLevel(chosen, false)
	}

	rootTasks := make([]fetchTask, 0, len(initialSitemaps))
	for _, sm := range initialSitemaps {
		rootTasks = append(rootTasks, fetchTask{url: sm, depth: 0})
	}
	processLevel(rootTasks, usedFallbacks)

	// Priority-rank all discovered URLs rather than blindly keeping the first N.
	all := make([]SitemapEntry, 0, len(seenURLs))
	for _, e := range seenURLs {
		all = append(all, e)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Priority != all[j].Priority {
			return all[i].Priority > all[j].Priority
		}
		if all[i].HostTier != all[j].HostTier {
			return all[i].HostTier == HostPrimary
		}
		return all[i].URL < all[j].URL
	})
	if len(all) > opts.MaxDiscoveredURLs {
		res.TruncatedURLs = true
		all = all[:opts.MaxDiscoveredURLs]
	}
	res.KeptURLs = all
	return res
}
