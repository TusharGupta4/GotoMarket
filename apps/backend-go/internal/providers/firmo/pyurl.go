package firmo

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

// pyURL is the (scheme, netloc) of Python 3.13's urllib.parse.urlsplit.
type pyURL struct{ scheme, netloc string }

var errIPv6 = errors.New("Invalid IPv6 URL")

const c0AndSpace = "\x00\x01\x02\x03\x04\x05\x06\x07\x08\t\n\x0b\x0c\r\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f "

var ipvFutureRE = regexp.MustCompile(`^v[a-fA-F0-9]+\..+$`)

func isSchemeChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'
}

// pySplitURL mirrors urlsplit: scheme, netloc and the validations that raise
// ValueError.
func pySplitURL(url string) (pyURL, error) {
	url = strings.TrimLeft(url, c0AndSpace)
	url = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(url)
	var out pyURL
	if i := strings.IndexByte(url, ':'); i > 0 && (url[0] >= 'a' && url[0] <= 'z' || url[0] >= 'A' && url[0] <= 'Z') {
		ok := true
		for j := 0; j < i; j++ {
			if !isSchemeChar(url[j]) {
				ok = false
				break
			}
		}
		if ok {
			out.scheme, url = strings.ToLower(url[:i]), url[i+1:]
		}
	}
	if strings.HasPrefix(url, "//") {
		end := len(url)
		for _, c := range "/?#" {
			if w := strings.IndexRune(url[2:], c); w >= 0 && w+2 < end {
				end = w + 2
			}
		}
		out.netloc = url[2:end]
		hasOpen, hasClose := strings.Contains(out.netloc, "["), strings.Contains(out.netloc, "]")
		if hasOpen != hasClose {
			return out, errIPv6
		}
		if hasOpen && hasClose {
			if err := checkBracketedNetloc(out.netloc); err != nil {
				return out, err
			}
		}
	}
	if err := checkNetloc(out.netloc); err != nil {
		return out, err
	}
	return out, nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func checkNetloc(netloc string) error {
	if netloc == "" || isASCII(netloc) {
		return nil
	}
	n := strings.NewReplacer("@", "", ":", "", "#", "", "?", "").Replace(netloc)
	n2 := norm.NFKC.String(n)
	if n == n2 {
		return nil
	}
	if strings.ContainsAny(n2, "/?#@:") {
		return errors.New("netloc '" + netloc + "' contains invalid characters under NFKC normalization")
	}
	return nil
}

func rpartition(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return "", s, false
}

func partition(s, sep string) (before, after string, found bool) {
	if i := strings.Index(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return s, "", false
}

func checkBracketedNetloc(netloc string) error {
	_, hp, _ := rpartition(netloc, "@")
	before, bracketed, open := partition(hp, "[")
	var host string
	if open {
		if before != "" {
			return errIPv6
		}
		var port string
		host, port, _ = partition(bracketed, "]")
		if port != "" && !strings.HasPrefix(port, ":") {
			return errIPv6
		}
	} else {
		host, _, _ = partition(hp, ":")
	}
	if strings.HasPrefix(host, "v") {
		if !ipvFutureRE.MatchString(host) {
			return errors.New("IPvFuture address is invalid")
		}
		return nil
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return errors.New("'" + host + "' does not appear to be an IPv4 or IPv6 address")
	}
	if ip.Is4() {
		return errors.New("An IPv4 address cannot be in brackets")
	}
	return nil
}

// hostname is SplitResult.hostname ("" for None).
func (u pyURL) hostname() string {
	_, hp, _ := rpartition(u.netloc, "@")
	_, bracketed, open := partition(hp, "[")
	var host string
	if open {
		host, _, _ = partition(bracketed, "]")
	} else {
		host, _, _ = partition(hp, ":")
	}
	if host == "" {
		return ""
	}
	h, zone, hasZone := partition(host, "%")
	h = strings.ToLower(h)
	if hasZone {
		return h + "%" + zone
	}
	return h
}

// normalizeWebsiteURL is website_scraper.normalize_website_url.
func normalizeWebsiteURL(raw string) string {
	if raw == "" {
		return raw
	}
	raw = providers.PyStrip(raw)
	if !strings.HasPrefix(raw, "http") {
		raw = "https://" + raw
	}
	u, err := pySplitURL(raw)
	if err != nil {
		return raw
	}
	return u.scheme + "://" + u.netloc
}

var trackingQueryParams = map[string]bool{
	"fbclid":  true,
	"gclid":   true,
	"gbraid":  true,
	"wbraid":  true,
	"msclkid": true,
	"mc_cid":  true,
	"mc_eid":  true,
	"igshid":  true,
}

func isTrackingParam(key string) bool {
	k := strings.ToLower(key)
	return strings.HasPrefix(k, "utm_") || trackingQueryParams[k]
}

// canonicalJSONLDURL canonicalizes a website URL for JSON-LD fetching and
// caching:
//   - lowercases scheme and hostname
//   - strips default ports (:80 for http, :443 for https), preserving custom ports
//   - preserves meaningful URL paths (collapsing root "/" to "" and trimming
//     trailing slashes on non-root paths) so companies on shared hosts do not
//     collide
//   - preserves unknown meaningful query parameters in deterministic sorted
//     order (stripping only known analytics/tracking parameters)
//   - strips fragments
func canonicalJSONLDURL(raw string) string {
	s := providers.PyStrip(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return normalizeWebsiteURL(raw)
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	netloc := host
	if port != "" {
		netloc += ":" + port
	}
	path := u.EscapedPath()
	if path == "/" {
		path = ""
	} else if len(path) > 1 {
		path = strings.TrimRight(path, "/")
	}
	var query string
	if u.RawQuery != "" {
		vals, qerr := url.ParseQuery(u.RawQuery)
		if qerr == nil {
			kept := make([]string, 0, len(vals))
			for k := range vals {
				if isTrackingParam(k) {
					continue
				}
				kept = append(kept, k)
			}
			sort.Strings(kept)
			if len(kept) > 0 {
				var qb strings.Builder
				first := true
				for _, k := range kept {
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
				query = qb.String()
			}
		} else {
			query = u.RawQuery
		}
	}
	out := scheme + "://" + netloc + path
	if query != "" {
		out += "?" + query
	}
	return out
}
