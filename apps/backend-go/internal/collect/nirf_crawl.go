package collect

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/businessdocs"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

const (
	nirfMaxDocs       = 3
	nirfFetchTimeout  = 10 * time.Second
	nirfMaxPDFBytes   = 5 << 20 // 5 MiB
	heiExtraBudget    = 20 * time.Second
)

var (
	reNIRFHref = regexp.MustCompile(`(?i)href=["']([^"']+)["']`)
	reNIRFYear = regexp.MustCompile(`(?i)(?:nirf|naac).{0,40}(20\d{2})`)
)

var nirfFallbackPaths = []string{
	"/nirf", "/nirf-data", "/nirf-ranking", "/naac", "/naac-ssr",
	"/mandatory-disclosure", "/iqac/nirf", "/iqac/naac",
}

// discoverNIRFNAACLinks finds high-signal NIRF/NAAC/SSR/AQAR/disclosure URLs from homepage HTML.
func discoverNIRFNAACLinks(html, pageURL string) []string {
	base := strings.TrimRight(NormalizeURL(pageURL), "/")
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		u := resolveHEILink(raw, base)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}

	lowHTML := strings.ToLower(html)
	// Anchor text + href pairs via crude scan of <a ...>...</a>
	for _, m := range regexp.MustCompile(`(?is)<a\b[^>]*href=["']([^"']+)["'][^>]*>(.*?)</a>`).FindAllStringSubmatch(html, 80) {
		if len(m) < 3 {
			continue
		}
		href, anchor := m[1], stripTags(m[2])
		blob := strings.ToLower(href + " " + anchor)
		if nirfSignal(blob) {
			add(href)
		}
	}
	// Also catch bare PDF hrefs that mention nirf/naac in the path.
	for _, m := range reNIRFHref.FindAllStringSubmatch(html, 60) {
		if len(m) < 2 {
			continue
		}
		if nirfSignal(strings.ToLower(m[1])) {
			add(m[1])
		}
	}
	_ = lowHTML
	// Fallback probes when homepage has no links.
	if len(out) == 0 && base != "" {
		for _, p := range nirfFallbackPaths {
			add(base + p)
		}
	} else if base != "" {
		// Always include a couple of well-known paths as low-priority extras (capped later).
		for _, p := range []string{"/nirf", "/naac", "/nirf-data"} {
			add(base + p)
		}
	}
	// Prefer PDFs and paths containing nirf/naac.
	sortNIRFLinks(out)
	if len(out) > nirfMaxDocs*2 {
		out = out[:nirfMaxDocs*2]
	}
	return out
}

func nirfSignal(blob string) bool {
	keys := []string{
		"nirf", "naac", "mandatory disclosure", "mandatory-disclosure",
		"ssr", "aqar", "student strength", "student-strength", "data template",
	}
	for _, k := range keys {
		if strings.Contains(blob, k) {
			return true
		}
	}
	return false
}

func sortNIRFLinks(urls []string) {
	score := func(u string) int {
		low := strings.ToLower(u)
		s := 0
		if strings.HasSuffix(low, ".pdf") || strings.Contains(low, ".pdf") {
			s += 5
		}
		if strings.Contains(low, "nirf") {
			s += 4
		}
		if strings.Contains(low, "naac") {
			s += 3
		}
		if strings.Contains(low, "ssr") || strings.Contains(low, "aqar") {
			s += 2
		}
		if strings.Contains(low, "mandatory") {
			s += 1
		}
		return s
	}
	// Simple insertion sort by score desc (small N).
	for i := 1; i < len(urls); i++ {
		j := i
		for j > 0 && score(urls[j]) > score(urls[j-1]) {
			urls[j], urls[j-1] = urls[j-1], urls[j]
			j--
		}
	}
}

func resolveHEILink(raw, base string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "#") || strings.HasPrefix(strings.ToLower(raw), "javascript:") {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	if base == "" {
		return ""
	}
	if strings.HasPrefix(raw, "/") {
		return base + raw
	}
	u, err := url.Parse(base + "/")
	if err != nil {
		return ""
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.ResolveReference(ref).String()
}

func stripTags(s string) string {
	s = regexp.MustCompile(`(?is)<[^>]+>`).ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(s), " ")
}

func sourceTypeFromURL(u string) string {
	low := strings.ToLower(u)
	if strings.Contains(low, "naac") || strings.Contains(low, "ssr") || strings.Contains(low, "aqar") {
		return "naac"
	}
	return "nirf"
}

// fetchDocumentText retrieves HTML or PDF text for a NIRF/NAAC candidate URL.
// PDF bytes are parsed via businessdocs.ExtractText (stdlib PDF extractor already in-repo).
func fetchDocumentText(ctx context.Context, fetch PageFetcher, docURL string) (text string, ok bool) {
	if fetch == nil || strings.TrimSpace(docURL) == "" {
		return "", false
	}
	if ctx.Err() != nil {
		return "", false
	}
	raw, ok := fetch(docURL)
	if !ok || strings.TrimSpace(raw) == "" {
		return "", false
	}
	b := []byte(raw)
	if looksLikePDF(b) || strings.Contains(strings.ToLower(docURL), ".pdf") {
		if extracted, err := extractPDFText(b, docURL); err == nil && strings.TrimSpace(extracted) != "" {
			return extracted, true
		}
		// Browser/scraper may already have returned plain text from the PDF.
		if !looksLikePDF(b) {
			return leadweb.ExtractVisibleText(raw), true
		}
		return "", false
	}
	return leadweb.ExtractVisibleText(raw), true
}

func looksLikePDF(b []byte) bool {
	n := len(b)
	if n > 1024 {
		n = 1024
	}
	return strings.Contains(string(b[:n]), "%PDF")
}

func extractPDFText(data []byte, docURL string) (string, error) {
	if len(data) > nirfMaxPDFBytes {
		data = data[:nirfMaxPDFBytes]
	}
	name := "document.pdf"
	if u, err := url.Parse(docURL); err == nil {
		if base := strings.TrimSpace(u.Path); base != "" {
			parts := strings.Split(base, "/")
			if p := parts[len(parts)-1]; strings.HasSuffix(strings.ToLower(p), ".pdf") {
				name = p
			}
		}
	}
	text, _, err := businessdocs.ExtractText(name, data)
	return text, err
}

// enrichStudentStrengthFromNIRF follows up to nirfMaxDocs NIRF/NAAC pages/PDFs within ctx.
func enrichStudentStrengthFromNIRF(ctx context.Context, l *Lead, html, pageURL string, fetch PageFetcher) {
	if l == nil || fetch == nil {
		return
	}
	links := discoverNIRFNAACLinks(html, pageURL)
	followed := 0
	for _, link := range links {
		if ctx.Err() != nil || followed >= nirfMaxDocs {
			break
		}
		// Soft per-doc timeout via racing ctx deadline.
		docCtx := ctx
		cancel := func() {}
		if _, has := ctx.Deadline(); has {
			var c context.CancelFunc
			docCtx, c = context.WithTimeout(ctx, nirfFetchTimeout)
			cancel = c
		} else {
			var c context.CancelFunc
			docCtx, c = context.WithTimeout(ctx, nirfFetchTimeout)
			cancel = c
		}
		_ = docCtx
		text, ok := fetchDocumentText(ctx, fetch, link)
		cancel()
		followed++
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}
		srcType := sourceTypeFromURL(link)
		ss := ExtractNIRFStudentStrength(text, link, srcType)
		if ss.Status == StudentStrengthUnknown {
			// Also try generic extractor with nirf/naac hint.
			ss = ExtractStudentStrength(text, link, srcType)
		}
		if ss.Status == StudentStrengthUnknown {
			continue
		}
		StampStudentStrengthMerged(l, ss)
		if ss.Status == StudentStrengthVerified {
			return // good enough — stop early
		}
	}
}
