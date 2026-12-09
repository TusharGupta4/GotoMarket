package leadweb

import (
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/browserclient"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/egress"
)

// FetchResult is one page fetch (legacy leadgen/http.py FetchResult).
// TierUsed: 2 TLS-impersonating HTTP, 3 headless browser, 4 FlareSolverr.
type FetchResult struct {
	URL        string
	FinalURL   string
	StatusCode int
	Text       string
	TierUsed   int
	ProxyUsed  string // may carry credentials: never log
	Error      string
}

// OK is a 2xx/3xx answer without an error.
func (r FetchResult) OK() bool { return r.StatusCode >= 200 && r.StatusCode < 400 && r.Error == "" }

// Emails is FetchEmails over the body.
func (r FetchResult) Emails() []string { return FetchEmails(r.Text) }

// Phones is FetchPhones over the body.
func (r FetchResult) Phones() []string { return FetchPhones(r.Text) }

// Fetcher is the legacy StealthClient: per-domain rate limiting and circuit
// breaker, PROXY_LIST rotation, then the browser service's impersonate
// engine, escalating to a real browser on a challenge / JS-only page and to
// FlareSolverr when still challenged. Every URL is checked with the Go egress
// guard first; the service re-checks every hop.
type Fetcher struct {
	browser Browser
	limiter DomainLimiter
	pool    *ProxyPool
	appEnv  string
	allow   []string

	rawMu   sync.Mutex
	rawHTTP *http.Client
}

// SetRawHTTP configures the egress-guarded HTTP client used by FetchRaw.
func (f *Fetcher) SetRawHTTP(c *http.Client) {
	f.rawMu.Lock()
	f.rawHTTP = c
	f.rawMu.Unlock()
}

func (f *Fetcher) getRawHTTP() *http.Client {
	f.rawMu.Lock()
	defer f.rawMu.Unlock()
	if f.rawHTTP == nil {
		f.rawHTTP = egress.NewClientForEnv(f.appEnv, f.allow)
	}
	return f.rawHTTP
}

// FetchOptions: Tier <= 2 (default) starts with HTTP and escalates, >= 3
// goes straight to the browser. Timeout zero is 15 s (the browser tier gets
// 10 s more).
type FetchOptions struct {
	Tier    int
	NoProxy bool
	Timeout time.Duration
}

// NewFetcher wires a fetcher. allowHosts are the bench/test egress allow-list
// (honoured only when appEnv is test or bench).
func NewFetcher(b Browser, limiter DomainLimiter, pool *ProxyPool, appEnv string, allowHosts []string) *Fetcher {
	return &Fetcher{browser: b, limiter: limiter, pool: pool, appEnv: appEnv, allow: allowHosts}
}

// Fetch fetches rawURL; it never returns an error, the result carries it.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string, o FetchOptions) FetchResult {
	res := FetchResult{URL: rawURL}
	if err := egress.CheckURLFor(f.appEnv, f.allow, rawURL, true); err != nil {
		res.Error = "blocked url"
		return res
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		res.Error = "blocked url"
		return res
	}
	domain := u.Host
	tier := o.Tier
	if tier == 0 {
		tier = 2
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	if f.limiter != nil {
		if f.limiter.IsBlocked(domain) {
			res.Error = "Circuit breaker tripped for " + domain
			return res
		}
		if err := f.limiter.Acquire(ctx, domain); err != nil {
			if errors.Is(err, ErrCircuitBreakerTripped) {
				res.Error = "Circuit breaker tripped for " + domain
			} else {
				res.Error = "cancelled"
			}
			return res
		}
	}
	proxy := ""
	if !o.NoProxy && f.pool != nil && f.pool.Len() > 0 {
		proxy = f.pool.Get(domain, tier)
	}
	if tier <= 2 {
		res = f.render(ctx, rawURL, "impersonate", 2, proxy, timeout)
		if res.OK() && !IsChallenge(res.StatusCode, res.Text) {
			f.reportOK(domain, proxy)
			return res
		}
		if IsChallenge(res.StatusCode, res.Text) {
			bproxy := proxy
			if proxy != "" {
				bproxy = f.pool.Get(domain, 3)
			}
			br := f.render(ctx, rawURL, "browser", 3, bproxy, timeout+10*time.Second)
			if br.OK() || res.Text == "" {
				res = br
			}
			proxy = bproxy
		}
	} else {
		res = f.render(ctx, rawURL, "browser", 3, proxy, timeout+10*time.Second)
	}
	if !res.OK() && IsChallenge(res.StatusCode, res.Text) {
		if fs := f.render(ctx, rawURL, "flaresolverr", 4, proxy, timeout+10*time.Second); fs.Error == "" {
			if fs.StatusCode == 0 {
				fs.StatusCode = 200
			}
			res = fs
		}
	}
	if res.OK() {
		f.reportOK(domain, proxy)
	} else {
		if f.limiter != nil {
			f.limiter.ReportFailure(domain)
		}
		if proxy != "" && f.pool != nil {
			f.pool.ReportBlocked(proxy, domain)
		}
	}
	return res
}

func (f *Fetcher) reportOK(domain, proxy string) {
	if f.limiter != nil {
		f.limiter.ReportSuccess(domain)
	}
	if proxy != "" && f.pool != nil {
		f.pool.ReportSuccess(proxy, domain)
	}
}

func (f *Fetcher) render(ctx context.Context, rawURL, engine string, tier int, proxy string, timeout time.Duration) FetchResult {
	res := FetchResult{URL: rawURL, TierUsed: tier, ProxyUsed: proxy}
	out, err := f.browser.Render(ctx, browserclient.RenderRequest{URL: rawURL, Engine: engine, IncludeHTML: true,
		UpstreamProxy: browserclient.ProxyURL(proxy), Timeout: timeout})
	if err != nil {
		var be *browserclient.Error
		if errors.As(err, &be) {
			res.Error = be.Code
		} else {
			res.Error = "unavailable"
		}
		return res
	}
	res.StatusCode, res.Text = out.Status, out.HTML
	if out.FinalURL != "" {
		res.FinalURL = out.FinalURL
	} else {
		res.FinalURL = rawURL
	}
	if tier == 4 && out.FinalURL != "" {
		res.URL = out.FinalURL // legacy: the FlareSolverr solution URL; other tiers keep the requested URL
	}
	return res
}

const (
	// DefaultRawMaxBytes caps FetchRaw responses (5 MiB, aligned with V3 compressed sitemap budget).
	DefaultRawMaxBytes = 5 << 20
	// DefaultRawTimeout is the total per-FetchRaw deadline across redirects.
	DefaultRawTimeout = 10 * time.Second
	// DefaultRawMaxRedirects matches browser-service MAX_REDIRECTS.
	DefaultRawMaxRedirects = 6
	// DefaultDiscoveryUA is the default User-Agent for robots/sitemap discovery fetches.
	DefaultDiscoveryUA = "OpenGTM/1.0 (+https://opengtm.dev)"
)

// RawFetchOptions configures FetchRaw for bounded non-HTML/raw retrieval
// (robots.txt, XML sitemaps, gzipped sitemaps) without browser escalation.
type RawFetchOptions struct {
	MaxBytes            int           // <=0 defaults to DefaultRawMaxBytes
	Timeout             time.Duration // <=0 defaults to DefaultRawTimeout
	MaxRedirects        int           // 0 defaults to DefaultRawMaxRedirects; <0 disables redirects
	UserAgent           string        // empty defaults to DefaultDiscoveryUA
	Accept              string
	AllowedContentTypes []string // optional MIME type or prefix allowlist for 2xx bodies
	TruncateOnLimit     bool     // when true, return bounded prefix with Truncated=true and Error=""
}

// RawFetchResult is the bounded outcome of FetchRaw.
type RawFetchResult struct {
	RequestedURL    string
	FinalURL        string
	StatusCode      int
	ContentType     string
	ContentEncoding string
	Body            []byte
	Truncated       bool
	RedirectHops    int
	Error           string
	TimedOut        bool
}

// OK reports a 2xx response with no transport/validation error.
func (r RawFetchResult) OK() bool {
	return r.StatusCode >= 200 && r.StatusCode < 300 && r.Error == ""
}

// FetchRaw performs a safe, bounded HTTP GET with per-hop SSRF/egress checks,
// manual redirect validation, timeout enforcement, optional content-type
// filtering, and strict response-size capping. It intentionally bypasses
// Playwright/browser escalation so small robots.txt and binary .xml.gz files
// are never wrapped in HTML or decoded through UTF-8 text pipelines.
func (f *Fetcher) FetchRaw(ctx context.Context, rawURL string, opts RawFetchOptions) RawFetchResult {
	res := RawFetchResult{RequestedURL: rawURL, FinalURL: rawURL}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultRawMaxBytes
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultRawTimeout
	}
	maxHops := opts.MaxRedirects
	if maxHops == 0 {
		maxHops = DefaultRawMaxRedirects
	} else if maxHops < 0 {
		maxHops = 0
	}
	ua := opts.UserAgent
	if ua == "" {
		ua = DefaultDiscoveryUA
	}

	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	baseClient := f.getRawHTTP()
	cc := *baseClient
	cc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	curURL := rawURL
	for hop := 0; hop <= maxHops; hop++ {
		if err := egress.CheckURLFor(f.appEnv, f.allow, curURL, true); err != nil {
			res.FinalURL = curURL
			res.Error = "blocked url"
			return res
		}
		u, err := url.Parse(curURL)
		if err != nil || u.Host == "" {
			res.FinalURL = curURL
			res.Error = "blocked url"
			return res
		}
		domain := u.Host
		if f.limiter != nil {
			if f.limiter.IsBlocked(domain) {
				res.FinalURL = curURL
				res.Error = "Circuit breaker tripped for " + domain
				return res
			}
			if err := f.limiter.Acquire(rctx, domain); err != nil {
				res.FinalURL = curURL
				if errors.Is(err, ErrCircuitBreakerTripped) {
					res.Error = "Circuit breaker tripped for " + domain
					return res
				}
				res.TimedOut = errors.Is(err, context.DeadlineExceeded) || errors.Is(rctx.Err(), context.DeadlineExceeded)
				if res.TimedOut {
					res.Error = "timeout"
				} else {
					res.Error = "cancelled"
				}
				return res
			}
		}

		req, err := http.NewRequestWithContext(rctx, http.MethodGet, curURL, nil)
		if err != nil {
			res.FinalURL = curURL
			res.Error = "invalid request"
			return res
		}
		req.Header.Set("User-Agent", ua)
		if opts.Accept != "" {
			req.Header.Set("Accept", opts.Accept)
		}

		resp, err := cc.Do(req)
		if err != nil {
			res.FinalURL = curURL
			res.TimedOut = isRawTimeout(err, rctx)
			if strings.Contains(err.Error(), "egress: blocked:") {
				res.Error = "blocked url"
			} else if res.TimedOut {
				res.Error = "timeout"
			} else if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				res.Error = "cancelled"
			} else {
				res.Error = "network error"
			}
			return res
		}

		res.FinalURL = curURL
		res.StatusCode = resp.StatusCode
		res.ContentType = strings.TrimSpace(resp.Header.Get("Content-Type"))
		res.ContentEncoding = strings.TrimSpace(resp.Header.Get("Content-Encoding"))
		res.RedirectHops = hop

		if isRedirectStatus(resp.StatusCode) {
			loc := strings.TrimSpace(resp.Header.Get("Location"))
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if loc == "" {
				return res
			}
			if hop == maxHops {
				res.Error = "too many redirects"
				return res
			}
			ref, perr := url.Parse(loc)
			if perr != nil {
				res.Error = "invalid redirect"
				return res
			}
			nextURL := u.ResolveReference(ref).String()
			if err := egress.CheckURLFor(f.appEnv, f.allow, nextURL, true); err != nil {
				res.FinalURL = nextURL
				res.Error = "blocked url"
				return res
			}
			curURL = nextURL
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 && len(opts.AllowedContentTypes) > 0 && res.ContentType != "" {
			if !matchesAllowedContentType(res.ContentType, opts.AllowedContentTypes) {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				resp.Body.Close()
				res.Error = "disallowed content type"
				return res
			}
		}

		body, rerr := io.ReadAll(io.LimitReader(resp.Body, int64(maxBytes)+1))
		resp.Body.Close()
		if rerr != nil {
			res.TimedOut = isRawTimeout(rerr, rctx)
			if res.TimedOut {
				res.Error = "timeout"
			} else if errors.Is(rerr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				res.Error = "cancelled"
			} else {
				res.Error = "read error"
			}
			return res
		}
		if len(body) > maxBytes {
			res.Truncated = true
			res.Body = body[:maxBytes]
			if !opts.TruncateOnLimit {
				res.Error = "response too large"
			}
			return res
		}
		res.Body = body
		return res
	}
	res.Error = "too many redirects"
	return res
}

func isRedirectStatus(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}

func isRawTimeout(err error, ctx context.Context) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func matchesAllowedContentType(rawCT string, allowed []string) bool {
	mediaType, _, err := mime.ParseMediaType(rawCT)
	if err != nil {
		mediaType = strings.TrimSpace(strings.SplitN(rawCT, ";", 2)[0])
	}
	mediaType = strings.ToLower(mediaType)
	for _, a := range allowed {
		a = strings.ToLower(strings.TrimSpace(a))
		if a == "" {
			continue
		}
		if strings.HasSuffix(a, "/") {
			if strings.HasPrefix(mediaType, a) {
				return true
			}
		} else if mediaType == a {
			return true
		}
	}
	return false
}
