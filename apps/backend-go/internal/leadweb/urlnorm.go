package leadweb

import (
	"context"
	"net/url"
	"sort"
	"strings"
)

// DiscoveryCacheVersion versions in-process discovery caches (robots & sitemap)
// so schema or policy changes never serve stale entries.
const DiscoveryCacheVersion = 1

type discoveryWSKey struct{}

// WithWorkspace records the calling workspace ID on ctx so process-local
// discovery caches (robots, sitemaps) remain isolated across workspaces.
func WithWorkspace(ctx context.Context, ws string) context.Context {
	return context.WithValue(ctx, discoveryWSKey{}, ws)
}

// WorkspaceFrom returns the workspace ID set by WithWorkspace ("" when unset).
func WorkspaceFrom(ctx context.Context) string {
	s, _ := ctx.Value(discoveryWSKey{}).(string)
	return s
}

// HostTier classifies a candidate host against a seed company host under
// Blueprint V3's three-tier subdomain policy.
type HostTier string

const (
	HostPrimary         HostTier = "primary"
	HostSecondaryUseful HostTier = "secondary_useful"
	HostExcluded        HostTier = "excluded"
)

var (
	// Curated marketing/analytics tracking query keys stripped by NormalizePageURL.
	// Generic "ref" and all unknown query parameters are intentionally preserved.
	trackingQueryExact = map[string]bool{
		"fbclid":      true,
		"gclid":       true,
		"gbraid":      true,
		"wbraid":      true,
		"dclid":       true,
		"msclkid":     true,
		"mc_cid":      true,
		"mc_eid":      true,
		"_hsenc":      true,
		"_hsmi":       true,
		"mkt_tok":     true,
		"yclid":       true,
		"twclid":      true,
		"igshid":      true,
		"_ga":         true,
		"_gl":         true,
		"oly_enc_id":  true,
		"oly_anon_id": true,
		"vero_id":     true,
	}

	// Tier 2 (V3 §6.4): useful same-org subdomains eligible under a dedicated page cap.
	secondaryUsefulSubdomains = map[string]bool{
		"blog":       true,
		"docs":       true,
		"developer":  true,
		"developers": true,
		"support":    true,
		"help":       true,
		"kb":         true,
		"careers":    true,
		"jobs":       true,
		"customers":  true,
		"partners":   true,
		"trust":      true,
		"security":   true,
	}

	// Tier 3 (V3 §6.4): auth, infrastructure, staging, and non-content subdomains.
	excludedSubdomains = map[string]bool{
		"login":     true,
		"auth":      true,
		"signin":    true,
		"sign-in":   true,
		"accounts":  true,
		"account":   true,
		"sso":       true,
		"oauth":     true,
		"webmail":   true,
		"mail":      true,
		"cdn":       true,
		"static":    true,
		"assets":    true,
		"media":     true,
		"img":       true,
		"images":    true,
		"api":       true,
		"dev":       true,
		"staging":   true,
		"stage":     true,
		"sandbox":   true,
		"test":      true,
		"status":    true,
		"admin":     true,
		"portal":    true,
		"dashboard": true,
		"billing":   true,
		"checkout":  true,
		"pay":       true,
	}

	excludedPathPrefixes = []string{
		"/login", "/signin", "/sign-in", "/signup", "/sign-up", "/register",
		"/auth", "/oauth", "/sso", "/logout", "/forgot-password", "/reset-password",
		"/account", "/cart", "/checkout", "/wp-login", "/wp-admin", "/cdn-cgi", "/feed",
	}
)

func isTrackingQueryParam(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	if strings.HasPrefix(k, "utm_") || strings.HasPrefix(k, "hsa_") {
		return true
	}
	return trackingQueryExact[k]
}

// NormalizePageURL canonicalizes an http/https URL for discovery and
// deduplication without destructive over-normalization:
//   - Accepts only http/https schemes; rejects mailto:, tel:, javascript:, data:.
//   - Lowercases scheme and hostname; strips default ports (:80, :443).
//   - Strips #fragment completely.
//   - Preserves internal path exactness (does NOT collapse repeated slashes "//");
//     only trims a single optional trailing "/" on non-root paths that do not end in "//".
//   - Removes only curated tracking query parameters (utm_*, hsa_*, fbclid, gclid, etc.);
//     explicitly preserves "ref" and all unknown query parameters, sorted deterministically.
func NormalizePageURL(rawURL string) (string, *url.URL, bool) {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return "", nil, false
	}
	u, err := url.Parse(s)
	if err != nil || u == nil {
		return "", nil, false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", nil, false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return "", nil, false
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	netloc := host
	if strings.Contains(host, ":") {
		netloc = "[" + host + "]"
	}
	if port != "" {
		netloc += ":" + port
	}

	// Preserve exact path (including internal "//" segments) without collapsing slashes.
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	} else if len(path) > 1 && strings.HasSuffix(path, "/") && !strings.HasSuffix(path, "//") {
		path = strings.TrimSuffix(path, "/")
	}

	var rawQuery string
	if u.RawQuery != "" {
		vals, qerr := url.ParseQuery(u.RawQuery)
		if qerr != nil {
			rawQuery = u.RawQuery
		} else {
			keys := make([]string, 0, len(vals))
			for k := range vals {
				if isTrackingQueryParam(k) {
					continue
				}
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if len(keys) > 0 {
				var qb strings.Builder
				first := true
				for _, k := range keys {
					vs := append([]string(nil), vals[k]...)
					sort.Strings(vs)
					for _, v := range vs {
						if !first {
							qb.WriteByte('&')
						}
						first = false
						qb.WriteString(url.QueryEscape(k))
						qb.WriteByte('=')
						qb.WriteString(url.QueryEscape(v))
					}
				}
				rawQuery = qb.String()
			}
		}
	}

	out := scheme + "://" + netloc + path
	if rawQuery != "" {
		out += "?" + rawQuery
	}
	parsed, err := url.Parse(out)
	if err != nil {
		return "", nil, false
	}
	return out, parsed, true
}

// ClassifyHostBoundary evaluates candidateURL against seedURL under V3's
// three-tier subdomain policy:
//   - HostPrimary: seed host and www. equivalence (example.com <-> www.example.com)
//   - HostSecondaryUseful: same registrable org domain + allowlisted useful subdomain
//     (blog, docs, developer(s), support, help, kb, careers, jobs, customers, partners, trust, security)
//   - HostExcluded: auth/infra subdomains, unrelated domains, platform/directory domains,
//     and non-allowlisted arbitrary subdomains.
func ClassifyHostBoundary(candidateURL, seedURL string) HostTier {
	candHost := normalizedHostname(candidateURL)
	seedHost := normalizedHostname(seedURL)
	if candHost == "" || seedHost == "" {
		return HostExcluded
	}

	candBare := strings.TrimPrefix(candHost, "www.")
	seedBare := strings.TrimPrefix(seedHost, "www.")
	if candBare == seedBare {
		if IsPlatformOrDirectoryDomain(candHost) {
			return HostExcluded
		}
		return HostPrimary
	}

	if IsPlatformOrDirectoryDomain(candHost) || !SameOrganizationDomain(candHost, seedHost) {
		return HostExcluded
	}

	root := RegistrableDomain(seedHost)
	if root == "" {
		return HostExcluded
	}
	// Strip leading "www." before inspecting subdomain labels.
	if candBare == root {
		return HostPrimary
	}
	suffix := "." + root
	if !strings.HasSuffix(candBare, suffix) {
		return HostExcluded
	}
	subPart := strings.TrimSuffix(candBare, suffix)
	labels := strings.Split(subPart, ".")
	if len(labels) == 0 {
		return HostExcluded
	}

	hasUseful := false
	for _, lbl := range labels {
		if excludedSubdomains[lbl] {
			return HostExcluded
		}
		if secondaryUsefulSubdomains[lbl] {
			hasUseful = true
		}
	}
	if hasUseful {
		return HostSecondaryUseful
	}
	return HostExcluded
}

func normalizedHostname(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
}

// IsExcludedCrawlPath reports whether a normalized page URL points to an auth,
// checkout, admin, feed, or non-HTML asset path that should be excluded from
// discovery and crawling.
func IsExcludedCrawlPath(normalizedURL string) bool {
	if normalizedURL == "" || IsJunkURL(normalizedURL) {
		return true
	}
	u, err := url.Parse(normalizedURL)
	if err != nil || u == nil {
		return true
	}
	path := strings.ToLower(u.Path)
	if path == "" {
		return false
	}
	for _, pref := range excludedPathPrefixes {
		if path == pref || strings.HasPrefix(path, pref+"/") || strings.HasPrefix(path, pref+".") {
			return true
		}
	}
	return false
}

// DeduplicateURLs normalizes urls via NormalizePageURL and returns unique
// canonical URLs in first-seen order.
func DeduplicateURLs(urls []string) []string {
	seen := make(map[string]bool, len(urls))
	out := make([]string, 0, len(urls))
	for _, raw := range urls {
		canon, _, ok := NormalizePageURL(raw)
		if !ok || seen[canon] {
			continue
		}
		seen[canon] = true
		out = append(out, canon)
	}
	return out
}
