package leadweb

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/browserclient"
)

type rawRTFunc func(*http.Request) (*http.Response, error)

func (f rawRTFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newRawTestFetcher(rt http.RoundTripper) (*Fetcher, *atomic.Int32) {
	var browserCalls atomic.Int32
	fb := &fakeBrowser{render: func(browserclient.RenderRequest) (browserclient.RenderResult, error) {
		browserCalls.Add(1)
		return browserclient.RenderResult{}, &browserclient.Error{Code: "should_not_call_browser"}
	}}
	f := NewFetcher(fb, NewRateLimiter(), nil, "test", nil)
	f.SetRawHTTP(&http.Client{Transport: rt})
	return f, &browserCalls
}

func TestFetchRawRedirectsSizeLimitsContentTypeTimeoutAndSSRF(t *testing.T) {
	t.Run("follows_valid_redirect_and_never_calls_browser_on_tiny_body", func(t *testing.T) {
		rt := rawRTFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.String() {
			case "https://acme.example/robots.txt":
				return &http.Response{
					StatusCode: http.StatusMovedPermanently,
					Header:     http.Header{"Location": {"https://www.acme.example/robots.txt"}},
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			case "https://www.acme.example/robots.txt":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/plain; charset=utf-8"}},
					Body:       io.NopCloser(strings.NewReader("User-agent: *\nDisallow: /private\n")),
				}, nil
			default:
				return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})
		f, browserCalls := newRawTestFetcher(rt)
		res := f.FetchRaw(context.Background(), "https://acme.example/robots.txt", RawFetchOptions{
			AllowedContentTypes: []string{"text/plain"},
		})
		if !res.OK() || res.FinalURL != "https://www.acme.example/robots.txt" || res.RedirectHops != 1 {
			t.Fatalf("unexpected raw fetch result: %+v", res)
		}
		if !strings.Contains(string(res.Body), "Disallow: /private") {
			t.Fatalf("unexpected body: %q", string(res.Body))
		}
		if browserCalls.Load() != 0 {
			t.Fatalf("FetchRaw must never invoke browser engine, got %d calls", browserCalls.Load())
		}
	})

	t.Run("blocks_ssrf_on_initial_url_and_on_redirect_hop", func(t *testing.T) {
		var dialCount atomic.Int32
		rt := rawRTFunc(func(r *http.Request) (*http.Response, error) {
			dialCount.Add(1)
			if r.URL.String() == "https://acme.example/redir" {
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": {"http://169.254.169.254/latest/meta-data/"}},
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
			t.Errorf("should not dial blocked redirect target %s", r.URL.String())
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("secret"))}, nil
		})
		f, _ := newRawTestFetcher(rt)

		if r1 := f.FetchRaw(context.Background(), "http://127.0.0.1/robots.txt", RawFetchOptions{}); r1.Error != "blocked url" {
			t.Fatalf("expected initial loopback blocked, got %+v", r1)
		}
		if dialCount.Load() != 0 {
			t.Fatalf("initial SSRF URL must not be dialed")
		}
		if r2 := f.FetchRaw(context.Background(), "https://acme.example/redir", RawFetchOptions{}); r2.Error != "blocked url" {
			t.Fatalf("expected redirect to metadata IP blocked, got %+v", r2)
		}
		if dialCount.Load() != 1 {
			t.Fatalf("expected only 1 dial (pre-redirect), got %d", dialCount.Load())
		}
	})

	t.Run("enforces_response_size_cap_strict_and_truncate_modes", func(t *testing.T) {
		big := strings.Repeat("x", 2048)
		rt := rawRTFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/xml"}},
				Body:       io.NopCloser(strings.NewReader(big)),
			}, nil
		})
		f, _ := newRawTestFetcher(rt)

		strict := f.FetchRaw(context.Background(), "https://acme.example/big.xml", RawFetchOptions{MaxBytes: 512})
		if strict.OK() || !strict.Truncated || strict.Error != "response too large" || len(strict.Body) != 512 {
			t.Fatalf("strict limit mismatch: %+v (len=%d)", strict, len(strict.Body))
		}

		prefix := f.FetchRaw(context.Background(), "https://acme.example/big.xml", RawFetchOptions{MaxBytes: 512, TruncateOnLimit: true})
		if !prefix.OK() || !prefix.Truncated || len(prefix.Body) != 512 {
			t.Fatalf("truncate limit mismatch: %+v (len=%d)", prefix, len(prefix.Body))
		}
	})

	t.Run("rejects_disallowed_content_type_and_excessive_redirects", func(t *testing.T) {
		rt := rawRTFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasPrefix(r.URL.Path, "/loop") {
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": {"/loop"}},
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader("<html>not xml</html>")),
			}, nil
		})
		f, _ := newRawTestFetcher(rt)

		ct := f.FetchRaw(context.Background(), "https://acme.example/sitemap.xml", RawFetchOptions{
			AllowedContentTypes: []string{"application/xml", "text/xml"},
		})
		if ct.OK() || ct.Error != "disallowed content type" {
			t.Fatalf("expected disallowed content type error, got %+v", ct)
		}

		loop := f.FetchRaw(context.Background(), "https://acme.example/loop", RawFetchOptions{MaxRedirects: 2})
		if loop.OK() || loop.Error != "too many redirects" {
			t.Fatalf("expected too many redirects, got %+v", loop)
		}
	})

	t.Run("enforces_timeout", func(t *testing.T) {
		rt := rawRTFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		f, _ := newRawTestFetcher(rt)
		res := f.FetchRaw(context.Background(), "https://slow.example/robots.txt", RawFetchOptions{Timeout: 40 * time.Millisecond})
		if res.OK() || !res.TimedOut || res.Error != "timeout" {
			t.Fatalf("expected timeout result, got %+v", res)
		}
	})
}
