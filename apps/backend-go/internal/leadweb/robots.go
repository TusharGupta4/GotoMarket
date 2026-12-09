package leadweb

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RobotsOutcome records the fetch/policy classification for an origin's robots.txt.
type RobotsOutcome string

const (
	RobotsAllowedParsed      RobotsOutcome = "allowed_parsed"
	RobotsUnavailable404     RobotsOutcome = "unavailable_404"
	RobotsRestricted403      RobotsOutcome = "restricted_403"
	RobotsServerError5xx     RobotsOutcome = "server_error_5xx"
	RobotsUnreachableTimeout RobotsOutcome = "unreachable_timeout"
	RobotsBlockedURL         RobotsOutcome = "blocked_url"
)

const (
	// RobotsMaxBytes follows RFC 9309 §2.5 (500 KiB minimum, 512 KiB cap).
	RobotsMaxBytes          = 512 << 10
	defaultRobotsCacheTTL   = 15 * time.Minute
	defaultRobotsDeferTTL   = 2 * time.Minute
	defaultRobotsTimeoutTTL = 1 * time.Minute
	defaultRobotsCacheMax   = 512
	defaultRobotsRetries    = 1
	defaultRobotsRetryDelay = 150 * time.Millisecond
	defaultRobotsFetchLimit = 15 * time.Second
	maxCrawlDelay           = 5 * time.Second
)

// OriginKey returns canonical scheme://hostname[:port] with lowercased scheme
// and hostname, omitting default ports (:80 for http, :443 for https) and
// preserving explicit non-default ports.
func OriginKey(rawURL string) (string, error) {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return "", errors.New("empty url")
	}
	u, err := url.Parse(s)
	if err != nil || u == nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return "", errors.New("missing hostname")
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return scheme + "://" + host + ":" + port, nil
	}
	return scheme + "://" + host, nil
}

type robotsRule struct {
	pattern string
	allow   bool
}

type robotsGroup struct {
	agents     []string
	rules      []robotsRule
	crawlDelay time.Duration
}

// RobotsPolicy is the evaluated crawling policy for a single origin
// (scheme://hostname[:port]).
type RobotsPolicy struct {
	Origin         string
	Outcome        RobotsOutcome
	AllowedToCrawl bool
	StatusCode     int
	Truncated      bool
	Sitemaps       []string
	CrawlDelay     time.Duration
	groups         []robotsGroup
}

// Clone returns an isolated copy safe for callers to inspect without racing
// cached slices.
func (p *RobotsPolicy) Clone() *RobotsPolicy {
	if p == nil {
		return nil
	}
	cp := *p
	if len(p.Sitemaps) > 0 {
		cp.Sitemaps = append([]string(nil), p.Sitemaps...)
	}
	if len(p.groups) > 0 {
		cp.groups = make([]robotsGroup, len(p.groups))
		for i, g := range p.groups {
			cp.groups[i] = robotsGroup{
				agents:     append([]string(nil), g.agents...),
				rules:      append([]robotsRule(nil), g.rules...),
				crawlDelay: g.crawlDelay,
			}
		}
	}
	return &cp
}

// ParseRobots parses a robots.txt payload for baseOrigin, collecting all
// User-agent rule groups, Crawl-delay values (clamped 0..5s), and Sitemap
// directives resolved safely against baseOrigin.
func ParseRobots(body, baseOrigin string) *RobotsPolicy {
	p := &RobotsPolicy{
		Origin:         baseOrigin,
		Outcome:        RobotsAllowedParsed,
		AllowedToCrawl: true,
		StatusCode:     200,
	}
	// Strip UTF-8 BOM if present.
	body = strings.TrimPrefix(body, "\xef\xbb\xbf")
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")

	baseURL, _ := url.Parse(baseOrigin)
	seenSitemaps := map[string]bool{}

	var current *robotsGroup
	sawNonAgent := false

	for _, rawLine := range strings.Split(body, "\n") {
		if idx := strings.IndexByte(rawLine, '#'); idx >= 0 {
			rawLine = rawLine[:idx]
		}
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		field := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])

		switch field {
		case "user-agent":
			if val == "" {
				continue
			}
			if current == nil || sawNonAgent {
				p.groups = append(p.groups, robotsGroup{})
				current = &p.groups[len(p.groups)-1]
				sawNonAgent = false
			}
			current.agents = append(current.agents, strings.ToLower(val))

		case "allow":
			if current == nil {
				continue
			}
			sawNonAgent = true
			if val == "" {
				continue
			}
			current.rules = append(current.rules, robotsRule{pattern: val, allow: true})

		case "disallow":
			if current == nil {
				continue
			}
			sawNonAgent = true
			// Per RFC 9309, an empty Disallow value means no restriction (allow all).
			if val == "" {
				continue
			}
			current.rules = append(current.rules, robotsRule{pattern: val, allow: false})

		case "crawl-delay":
			if current == nil {
				continue
			}
			sawNonAgent = true
			if secs, err := strconv.ParseFloat(val, 64); err == nil && secs > 0 {
				d := time.Duration(secs * float64(time.Second))
				if d > maxCrawlDelay {
					d = maxCrawlDelay
				}
				current.crawlDelay = d
			}

		case "sitemap":
			if val == "" {
				continue
			}
			resolved := val
			if ref, err := url.Parse(val); err == nil {
				if baseURL != nil && !ref.IsAbs() {
					resolved = baseURL.ResolveReference(ref).String()
				}
				if ru, rerr := url.Parse(resolved); rerr == nil {
					sc := strings.ToLower(ru.Scheme)
					if (sc == "http" || sc == "https") && ru.Host != "" && !seenSitemaps[resolved] {
						seenSitemaps[resolved] = true
						p.Sitemaps = append(p.Sitemaps, resolved)
					}
				}
			}
		}
	}

	if g := p.selectGroup("OpenGTM"); g != nil {
		p.CrawlDelay = g.crawlDelay
	}
	return p
}

// selectGroup picks the most specific matching user-agent group per RFC 9309
// (longest product-token match against userAgent, falling back to "*").
func (p *RobotsPolicy) selectGroup(userAgent string) *robotsGroup {
	if p == nil || len(p.groups) == 0 {
		return nil
	}
	ua := strings.ToLower(strings.TrimSpace(userAgent))
	if slash := strings.IndexByte(ua, '/'); slash > 0 {
		ua = ua[:slash]
	}
	var bestSpecific *robotsGroup
	bestLen := -1
	var wildcard *robotsGroup

	for i := range p.groups {
		g := &p.groups[i]
		for _, a := range g.agents {
			if a == "*" {
				if wildcard == nil {
					wildcard = g
				}
				continue
			}
			if ua != "" && (ua == a || strings.HasPrefix(ua, a) || strings.Contains(ua, a)) {
				if len(a) > bestLen {
					bestLen = len(a)
					bestSpecific = g
				}
			}
		}
	}
	if bestSpecific != nil {
		return bestSpecific
	}
	return wildcard
}

// Allows reports whether userAgent is permitted to fetch targetURL under this
// origin's robots policy. Follows RFC 9309 longest-match precedence with ties
// breaking in favor of Allow.
func (p *RobotsPolicy) Allows(userAgent, targetURL string) bool {
	if p == nil || !p.AllowedToCrawl {
		return false
	}
	g := p.selectGroup(userAgent)
	if g == nil || len(g.rules) == 0 {
		return true
	}
	targetPath := "/"
	if u, err := url.Parse(targetURL); err == nil && u != nil {
		targetPath = u.EscapedPath()
		if targetPath == "" {
			targetPath = "/"
		}
		if u.RawQuery != "" {
			targetPath += "?" + u.RawQuery
		}
	}

	bestLen := -1
	bestAllow := true
	for _, r := range g.rules {
		if robotsPatternMatch(r.pattern, targetPath) {
			plen := len(r.pattern)
			if plen > bestLen || (plen == bestLen && r.allow && !bestAllow) {
				bestLen = plen
				bestAllow = r.allow
			}
		}
	}
	return bestAllow
}

// robotsPatternMatch matches an RFC 9309 robots pattern supporting "*"
// wildcards and trailing "$" end-anchor against target (path[?query]).
func robotsPatternMatch(pattern, target string) bool {
	if pattern == "" {
		return true
	}
	endAnchor := false
	if strings.HasSuffix(pattern, "$") {
		endAnchor = true
		pattern = pattern[:len(pattern)-1]
	}
	parts := strings.Split(pattern, "*")
	pos := 0
	for i, part := range parts {
		if part == "" {
			continue
		}
		if i == 0 {
			if !strings.HasPrefix(target, part) {
				return false
			}
			pos = len(part)
			continue
		}
		idx := strings.Index(target[pos:], part)
		if idx < 0 {
			return false
		}
		pos += idx + len(part)
	}
	if endAnchor {
		if len(parts) == 1 {
			return target == parts[0]
		}
		last := parts[len(parts)-1]
		if last == "" {
			return true
		}
		return strings.HasSuffix(target, last) && pos <= len(target)
	}
	return true
}

// RobotsCacheOptions configures OriginRobotsCache.
type RobotsCacheOptions struct {
	WorkspaceID string // default workspace salt when ctx does not carry WithWorkspace
	UserAgent   string // default DefaultDiscoveryUA
	TTL         time.Duration
	DeferTTL    time.Duration
	MaxEntries  int
	MaxRetries  int
	RetryDelay  time.Duration
	Now         func() time.Time
}

type robotsCacheEntry struct {
	policy *RobotsPolicy
	exp    time.Time
}

type robotsInflight struct {
	done   chan struct{}
	policy *RobotsPolicy
}

// OriginRobotsCache caches evaluated robots.txt policies per
// (workspace, cache_version, origin) using OpenGTM's conservative crawling
// policy and leader-cancellation-safe singleflight deduplication.
type OriginRobotsCache struct {
	fetcher    *Fetcher
	wsDefault  string
	ua         string
	ttl        time.Duration
	deferTTL   time.Duration
	maxEntries int
	maxRetries int
	retryDelay time.Duration
	now        func() time.Time

	mu       sync.Mutex
	entries  map[string]robotsCacheEntry
	inflight map[string]*robotsInflight
}

// NewOriginRobotsCache constructs an OriginRobotsCache backed by f.FetchRaw.
func NewOriginRobotsCache(f *Fetcher, opts RobotsCacheOptions) *OriginRobotsCache {
	ua := opts.UserAgent
	if ua == "" {
		ua = DefaultDiscoveryUA
	}
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = defaultRobotsCacheTTL
	}
	deferTTL := opts.DeferTTL
	if deferTTL <= 0 {
		deferTTL = defaultRobotsDeferTTL
	}
	maxEntries := opts.MaxEntries
	if maxEntries <= 0 {
		maxEntries = defaultRobotsCacheMax
	}
	maxRetries := opts.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	} else if maxRetries == 0 {
		maxRetries = defaultRobotsRetries
	}
	retryDelay := opts.RetryDelay
	if retryDelay <= 0 {
		retryDelay = defaultRobotsRetryDelay
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &OriginRobotsCache{
		fetcher:    f,
		wsDefault:  opts.WorkspaceID,
		ua:         ua,
		ttl:        ttl,
		deferTTL:   deferTTL,
		maxEntries: maxEntries,
		maxRetries: maxRetries,
		retryDelay: retryDelay,
		now:        nowFn,
		entries:    map[string]robotsCacheEntry{},
		inflight:   map[string]*robotsInflight{},
	}
}

func (c *OriginRobotsCache) cacheKey(ctx context.Context, origin string) string {
	ws := WorkspaceFrom(ctx)
	if ws == "" {
		ws = c.wsDefault
	}
	return ws + "\x00v" + strconv.Itoa(DiscoveryCacheVersion) + "\x00" + origin
}

func (c *OriginRobotsCache) get(key string) (*RobotsPolicy, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || !c.now().Before(e.exp) {
		delete(c.entries, key)
		return nil, false
	}
	return e.policy.Clone(), true
}

func (c *OriginRobotsCache) put(key string, p *RobotsPolicy, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= c.maxEntries {
		for k, e := range c.entries {
			if !now.Before(e.exp) {
				delete(c.entries, k)
			}
		}
		for k := range c.entries {
			if len(c.entries) < c.maxEntries {
				break
			}
			delete(c.entries, k)
		}
	}
	c.entries[key] = robotsCacheEntry{policy: p.Clone(), exp: now.Add(ttl)}
}

// EvaluateOrigin fetches (or returns cached) the RobotsPolicy for the origin
// of rawURL under OpenGTM's conservative crawling policy:
//   - 200 OK: allowed_parsed (enforces Allow/Disallow + captures Sitemap directives)
//   - 404 / 410: unavailable_404 (proceed)
//   - 401 / 403: restricted_403 (halt crawling on that origin)
//   - 5xx: bounded retry, then server_error_5xx (defer/stop; never fail open)
//   - network/timeout: bounded retry, then unreachable_timeout (stop; never fail open)
func (c *OriginRobotsCache) EvaluateOrigin(ctx context.Context, rawURL string) *RobotsPolicy {
	origin, err := OriginKey(rawURL)
	if err != nil {
		return &RobotsPolicy{
			Origin:         rawURL,
			Outcome:        RobotsBlockedURL,
			AllowedToCrawl: false,
		}
	}
	key := c.cacheKey(ctx, origin)
	if p, ok := c.get(key); ok {
		return p
	}

	c.mu.Lock()
	if e, ok := c.entries[key]; ok && c.now().Before(e.exp) {
		p := e.policy.Clone()
		c.mu.Unlock()
		return p
	}
	call, joining := c.inflight[key]
	if !joining {
		call = &robotsInflight{done: make(chan struct{})}
		c.inflight[key] = call
		// Isolate shared fetch from individual caller cancellation while
		// preserving workspace context values and bounding total duration.
		fetchCtx := context.WithoutCancel(ctx)
		go func() {
			fctx, cancel := context.WithTimeout(fetchCtx, defaultRobotsFetchLimit)
			defer cancel()
			pol, ttl := c.fetchPolicy(fctx, origin)
			c.put(key, pol, ttl)
			call.policy = pol.Clone()
			c.mu.Lock()
			delete(c.inflight, key)
			c.mu.Unlock()
			close(call.done)
		}()
	}
	c.mu.Unlock()

	select {
	case <-call.done:
		return call.policy.Clone()
	case <-ctx.Done():
		return &RobotsPolicy{
			Origin:         origin,
			Outcome:        RobotsUnreachableTimeout,
			AllowedToCrawl: false,
		}
	}
}

func (c *OriginRobotsCache) fetchPolicy(ctx context.Context, origin string) (*RobotsPolicy, time.Duration) {
	if c.fetcher == nil {
		return &RobotsPolicy{
			Origin:         origin,
			Outcome:        RobotsUnreachableTimeout,
			AllowedToCrawl: false,
		}, defaultRobotsTimeoutTTL
	}
	robotsURL := origin + "/robots.txt"
	var last RawFetchResult
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(c.retryDelay * time.Duration(attempt))
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return &RobotsPolicy{
					Origin:         origin,
					Outcome:        RobotsUnreachableTimeout,
					AllowedToCrawl: false,
				}, defaultRobotsTimeoutTTL
			}
		}

		res := c.fetcher.FetchRaw(ctx, robotsURL, RawFetchOptions{
			MaxBytes:        RobotsMaxBytes,
			Timeout:         DefaultRawTimeout,
			MaxRedirects:    DefaultRawMaxRedirects,
			UserAgent:       c.ua,
			Accept:          "text/plain,*/*;q=0.5",
			TruncateOnLimit: true,
		})
		last = res

		if res.Error == "blocked url" {
			return &RobotsPolicy{
				Origin:         origin,
				Outcome:        RobotsBlockedURL,
				AllowedToCrawl: false,
			}, defaultRobotsTimeoutTTL
		}

		// Retry transient 5xx and network/timeout failures up to maxRetries.
		if res.Error != "" {
			if attempt < c.maxRetries {
				continue
			}
			return &RobotsPolicy{
				Origin:         origin,
				Outcome:        RobotsUnreachableTimeout,
				AllowedToCrawl: false,
			}, defaultRobotsTimeoutTTL
		}

		switch {
		case res.StatusCode >= 200 && res.StatusCode < 300:
			pol := ParseRobots(string(res.Body), origin)
			pol.StatusCode = res.StatusCode
			pol.Truncated = res.Truncated
			return pol, c.ttl

		case res.StatusCode == 404 || res.StatusCode == 410:
			return &RobotsPolicy{
				Origin:         origin,
				Outcome:        RobotsUnavailable404,
				AllowedToCrawl: true,
				StatusCode:     res.StatusCode,
			}, c.ttl

		case res.StatusCode == 401 || res.StatusCode == 403:
			return &RobotsPolicy{
				Origin:         origin,
				Outcome:        RobotsRestricted403,
				AllowedToCrawl: false,
				StatusCode:     res.StatusCode,
			}, c.ttl

		case res.StatusCode >= 500 && res.StatusCode <= 599:
			if attempt < c.maxRetries {
				continue
			}
			return &RobotsPolicy{
				Origin:         origin,
				Outcome:        RobotsServerError5xx,
				AllowedToCrawl: false,
				StatusCode:     res.StatusCode,
			}, c.deferTTL

		case res.StatusCode >= 400 && res.StatusCode < 500:
			// Conservative policy: unknown 4xx (e.g. 429) does not fail open.
			return &RobotsPolicy{
				Origin:         origin,
				Outcome:        RobotsRestricted403,
				AllowedToCrawl: false,
				StatusCode:     res.StatusCode,
			}, c.deferTTL

		default:
			// Unfollowed redirect without Location or non-standard status: conservative stop.
			return &RobotsPolicy{
				Origin:         origin,
				Outcome:        RobotsServerError5xx,
				AllowedToCrawl: false,
				StatusCode:     res.StatusCode,
			}, c.deferTTL
		}
	}

	return &RobotsPolicy{
		Origin:         origin,
		Outcome:        RobotsUnreachableTimeout,
		AllowedToCrawl: false,
		StatusCode:     last.StatusCode,
	}, defaultRobotsTimeoutTTL
}

// Allows evaluates targetURL's own origin robots.txt policy and checks whether
// this cache's User-Agent is permitted to fetch targetURL.
func (c *OriginRobotsCache) Allows(ctx context.Context, targetURL string) (bool, *RobotsPolicy) {
	pol := c.EvaluateOrigin(ctx, targetURL)
	return pol.Allows(c.ua, targetURL), pol
}
