package firmo

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/egress"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

const (
	jsonldUA  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	jsonldCap = 300_000 // characters (runes) of page text parsed
	// Bounded byte prefix aligned to jsonldCap worst-case 4-byte UTF-8 runes
	// (300,000 * 4 = 1,200,000 bytes, ~1.14 MiB) so multi-MiB pages cannot OOM
	// and we do not read ~900 KiB of excess bytes only to discard them at jsonldCap.
	jsonldMaxBody = jsonldCap * utf8.UTFMax
	maxRedirects  = 6
	// httpx follow_redirects=True gives up after 20 redirects.
	httpxMaxRedirects = 20

	jsonldCacheTTL       = 2 * time.Minute
	jsonldDefaultMaxSize = 512
	jsonldFetchTimeout   = 30 * time.Second
)

var (
	jsonldNow      = time.Now
	jsonldCacheMax = jsonldDefaultMaxSize
)

var jsonldOrgTypes = map[string]bool{
	"organization": true, "corporation": true, "localbusiness": true, "company": true, "ngo": true,
	"educationalorganization": true, "governmentorganization": true, "professionalservice": true,
	"store": true, "itservice": true, "softwareapplication": true,
}

var socialMap = []struct{ dom, key string }{
	{"linkedin.com", "linkedin_url"}, {"twitter.com", "twitter_url"}, {"x.com", "twitter_url"}, {"facebook.com", "facebook_url"},
}

var (
	yearRE   = regexp.MustCompile(`(\p{Nd}{4})`)
	mailtoRE = regexp.MustCompile(`(?i)^mailto:`)
)

// jsonldFirmo ports providers/jsonld_firmographics.py.
type jsonldFirmo struct{ providers.TargetSite }

func (jsonldFirmo) Name() string { return "jsonld_firmographics" }

func (p jsonldFirmo) Enrich(ctx context.Context, c *http.Client, _ func() (string, error), in providers.Input) (providers.Output, error) {
	website := lead(in, "website")
	if website == "" {
		return fail("no_website"), nil
	}
	out, err := p.run(ctx, c, website, in)
	return finish(ctx, out, err, 200)
}

// jsonldResult captures both extracted fields and completeness/truncation
// metadata so cached hits preserve confidence downgrades and never silently
// promote truncated partial metadata as authoritative 0.85 JSON-LD.
type jsonldResult struct {
	fields         ofields
	hasOrgJSONLD   bool
	truncated      bool
	unclosedJSONLD bool
	unclosedMeta   bool
}

func cloneJSONLDResult(src jsonldResult) jsonldResult {
	src.fields = cloneOfields(src.fields)
	return src
}

// jsonldCacheEntry remembers extracted structured fields for one workspace +
// canonical URL so multi-column workbook enrichments against the same page
// share a single HTTP fetch without leaking across workspaces or shared hosts.
type jsonldCacheEntry struct {
	res jsonldResult
	exp time.Time
}

type jsonldInflight struct {
	done chan struct{}
	res  jsonldResult
	err  error
}

type jsonldCache struct {
	mu       sync.Mutex
	m        map[string]jsonldCacheEntry
	inflight map[string]*jsonldInflight
}

func (c *jsonldCache) reset() {
	c.mu.Lock()
	c.m = nil
	c.inflight = nil
	c.mu.Unlock()
}

func (c *jsonldCache) get(key string) (jsonldResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || !jsonldNow().Before(e.exp) {
		delete(c.m, key)
		return jsonldResult{}, false
	}
	return cloneJSONLDResult(e.res), true
}

func (c *jsonldCache) put(key string, res jsonldResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]jsonldCacheEntry{}
	}
	now := jsonldNow()
	maxSize := jsonldCacheMax
	if maxSize <= 0 {
		maxSize = jsonldDefaultMaxSize
	}
	if len(c.m) >= maxSize {
		for k, e := range c.m {
			if !now.Before(e.exp) {
				delete(c.m, k)
			}
		}
		for k := range c.m {
			if len(c.m) < maxSize {
				break
			}
			delete(c.m, k)
		}
	}
	c.m[key] = jsonldCacheEntry{res: cloneJSONLDResult(res), exp: now.Add(jsonldCacheTTL)}
}

func cloneValue(v any) any {
	switch t := v.(type) {
	case []any:
		cp := make([]any, len(t))
		for i, x := range t {
			cp[i] = cloneValue(x)
		}
		return cp
	case []string:
		cp := make([]string, len(t))
		copy(cp, t)
		return cp
	case map[string]any:
		cp := make(map[string]any, len(t))
		for k, x := range t {
			cp[k] = cloneValue(x)
		}
		return cp
	case *providers.Obj:
		if t == nil {
			return nil
		}
		cp := providers.NewObj()
		for _, k := range t.Keys() {
			val, _ := t.Get(k)
			cp.Set(k, cloneValue(val))
		}
		return cp
	case ofields:
		return cloneOfields(t)
	case jo:
		cp := make(jo, len(t))
		for i, e := range t {
			cp[i] = kv{k: e.k, v: cloneValue(e.v)}
		}
		return cp
	default:
		return v
	}
}

func cloneOfields(src ofields) ofields {
	if len(src) == 0 {
		return nil
	}
	cp := make(ofields, len(src))
	for i, e := range src {
		cp[i] = kv{k: e.k, v: cloneValue(e.v)}
	}
	return cp
}

var jsonldMemory jsonldCache

func resetJSONLDMemory() { jsonldMemory.reset() }

func jsonldCacheKey(ctx context.Context, canonURL string) string {
	return providers.WorkspaceFrom(ctx) + "\x00" + canonURL
}

// trimIncompleteTrailingUTF8 strips a partial multi-byte UTF-8 sequence cut at
// the end of a truncated byte buffer so UTF-8 decoding does not emit U+FFFD at
// the truncation boundary.
func trimIncompleteTrailingUTF8(b []byte) []byte {
	if len(b) == 0 {
		return b
	}
	// Walk back at most 3 bytes (utf8.UTFMax - 1) to find the start of the last rune.
	start := len(b) - 1
	for start > 0 && len(b)-start < utf8.UTFMax && (b[start]&0xC0) == 0x80 {
		start--
	}
	r, size := utf8.DecodeRune(b[start:])
	if r == utf8.RuneError && size == 1 && !utf8.FullRune(b[start:]) {
		return b[:start]
	}
	return b
}

func validateJSONLDFields(fields *ofields) {
	if v, ok := fields.get("email"); ok {
		if s, isStr := v.(string); !isStr || !leadweb.IsPlausibleEmail(s) {
			fields.remove("email")
		}
	}
	if v, ok := fields.get("phone"); ok {
		if s, isStr := v.(string); !isStr || !leadweb.IsPlausiblePhone(s) {
			fields.remove("phone")
		}
	}
}

func (p jsonldFirmo) fetchFields(ctx context.Context, c *http.Client, fetchURL, cacheKey string) (jsonldResult, error) {
	if res, ok := jsonldMemory.get(cacheKey); ok {
		return res, nil
	}
	jsonldMemory.mu.Lock()
	if e, ok := jsonldMemory.m[cacheKey]; ok && jsonldNow().Before(e.exp) {
		res := cloneJSONLDResult(e.res)
		jsonldMemory.mu.Unlock()
		return res, nil
	}
	call, joining := jsonldMemory.inflight[cacheKey]
	if !joining {
		call = &jsonldInflight{done: make(chan struct{})}
		if jsonldMemory.inflight == nil {
			jsonldMemory.inflight = map[string]*jsonldInflight{}
		}
		jsonldMemory.inflight[cacheKey] = call
		// Detach the shared fetch from the leader's cancellation so cancelling
		// one caller cannot fail unrelated active followers, while preserving
		// workspace context values and enforcing a bounded total fetch timeout.
		fetchCtx := context.WithoutCancel(ctx)
		go func() {
			fctx, cancel := context.WithTimeout(fetchCtx, jsonldFetchTimeout)
			defer cancel()
			resp, err := guardedGet(fctx, c, fetchURL, hopOpts{
				maxHops:      maxRedirects,
				maxBody:      jsonldMaxBody,
				truncateBody: true,
				header:       [][2]string{{"User-Agent", jsonldUA}, {"Accept", "text/html,application/xhtml+xml"}},
			})
			var res jsonldResult
			if err == nil {
				body := resp.Body
				if resp.Truncated {
					body = trimIncompleteTrailingUTF8(body)
				}
				decoded := decodeText(body)
				textTruncated := utf8.RuneCountInString(decoded) > jsonldCap
				text := decoded
				if textTruncated {
					text = truncChars(decoded, jsonldCap)
				}
				ext := extractFirmographicsMeta(text)
				validateJSONLDFields(&ext.fields)
				if v, ok := ext.fields.get("founded_year"); ok {
					ext.fields.set("founding_year", v)
				}
				res = jsonldResult{
					fields:         ext.fields,
					hasOrgJSONLD:   ext.hasOrgJSONLD,
					truncated:      resp.Truncated || textTruncated || ext.unclosedJSONLD || ext.unclosedMeta,
					unclosedJSONLD: ext.unclosedJSONLD,
					unclosedMeta:   ext.unclosedMeta,
				}
				jsonldMemory.put(cacheKey, res)
			}
			call.res = cloneJSONLDResult(res)
			call.err = err
			jsonldMemory.mu.Lock()
			delete(jsonldMemory.inflight, cacheKey)
			jsonldMemory.mu.Unlock()
			close(call.done)
		}()
	}
	jsonldMemory.mu.Unlock()

	select {
	case <-call.done:
		return cloneJSONLDResult(call.res), call.err
	case <-ctx.Done():
		return jsonldResult{}, ctx.Err()
	}
}

func (p jsonldFirmo) run(ctx context.Context, c *http.Client, website string, in providers.Input) (providers.Output, error) {
	canonURL := canonicalJSONLDURL(website)
	cacheKey := jsonldCacheKey(ctx, canonURL)
	res, err := p.fetchFields(ctx, c, canonURL, cacheKey)
	if err != nil {
		return providers.Output{}, err
	}
	fields := res.fields
	if lead(in, "company") != "" {
		fields.remove("company")
	}
	if len(fields) == 0 {
		return fail("no_structured_data"), nil
	}
	// Never silently promote partial/weak metadata from a truncated page (e.g.
	// early og:* meta tags when authoritative JSON-LD appeared after the cutoff
	// or was cut mid-script) as trusted canonical company data.
	if res.truncated && !res.hasOrgJSONLD {
		return fail("truncated_incomplete_metadata"), nil
	}
	f := newFields()
	for _, e := range fields {
		f.Set(e.k, e.v)
	}
	conf := 0.85
	if res.truncated {
		conf = 0.65
		f.Set("jsonld_truncated", true)
		if res.unclosedJSONLD || res.unclosedMeta {
			f.Set("jsonld_completeness", "truncated_partial")
		} else {
			f.Set("jsonld_completeness", "truncated_body")
		}
	}
	return success(in, f, conf), nil
}

// ordered string map (a Python dict of str -> str).
type ofields []kv

func (o *ofields) set(k string, v any) {
	for i := range *o {
		if (*o)[i].k == k {
			(*o)[i].v = v
			return
		}
	}
	*o = append(*o, kv{k, v})
}
func (o ofields) get(k string) (any, bool) {
	for _, e := range o {
		if e.k == k {
			return e.v, true
		}
	}
	return nil, false
}
func (o ofields) has(k string) bool { _, ok := o.get(k); return ok }
func (o *ofields) remove(k string) {
	for i := range *o {
		if (*o)[i].k == k {
			*o = append((*o)[:i], (*o)[i+1:]...)
			return
		}
	}
}

// decodeText is httpx's resp.text for a UTF-8 body: invalid bytes become U+FFFD.
func decodeText(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return string([]rune(string(b)))
}

// truncChars is s[:n] by characters.
func truncChars(s string, n int) string { return providers.TruncRunes(s, n) }

// ── guarded GET (core.url_guard.guarded_get) ──────────────────────────────

// hopOpts configures guardedGet.
type hopOpts struct {
	maxHops      int
	header       [][2]string
	query        [][2]string // first hop only (redirect targets carry their own)
	maxBody      int         // 0 = providers.MaxBody
	truncateBody bool        // return bounded prefix instead of failing when > maxBody
	// strict: a 3xx without Location ends the walk with "too many redirects"
	// (tech stack's `break`); otherwise it is returned as is (httpx and
	// guarded_get).
	strict bool
	// pre runs before every hop (rate limiters).
	pre func(context.Context) error
}

// guardedGet GETs u validating every hop with the egress URL check and
// following redirects manually, as Python's guarded_get does (and as httpx's
// follow_redirects does for the providers that use it, with its 20-hop cap).
// The client's dial-time check still applies to every connection.
func guardedGet(ctx context.Context, c *http.Client, u string, o hopOpts) (providers.Response, error) {
	cur := u
	for hop := 0; hop <= o.maxHops; hop++ {
		if err := checkURL(cur); err != nil {
			return providers.Response{}, err
		}
		if o.pre != nil {
			if err := o.pre(ctx); err != nil {
				return providers.Response{}, err
			}
		}
		req := providers.Req{Method: http.MethodGet, URL: cur, Header: o.header, MaxBody: o.maxBody, TruncateBody: o.truncateBody}
		if hop == 0 {
			req.Query = o.query
		}
		resp, err := providers.Do(ctx, c, req)
		if err != nil {
			return providers.Response{}, unwrapBlocked(err)
		}
		switch resp.Status {
		case 301, 302, 303, 307, 308:
			loc := resp.Header.Get("Location")
			if loc == "" {
				if o.strict {
					return providers.Response{}, &blockedErr{"too many redirects"}
				}
				return resp, nil
			}
			next, err := joinURL(cur, loc)
			if err != nil {
				return providers.Response{}, err
			}
			cur = next
			continue
		}
		return resp, nil
	}
	return providers.Response{}, &blockedErr{"too many redirects"}
}

// blockedErr is Python's BlockedUrlError.
type blockedErr struct{ msg string }

func (e *blockedErr) Error() string { return e.msg }

// checkURL is check_url(allow_http=True): a BlockedUrlError carries the Python
// message.
func checkURL(u string) error {
	if err := egress.CheckURL(u, true); err != nil {
		var be *egress.BlockedError
		if errors.As(err, &be) {
			return &blockedErr{be.Reason}
		}
		return err
	}
	return nil
}

// unwrapBlocked turns a dial-time egress rejection (reported by the transport
// as text) into the BlockedUrlError message Python raises.
func unwrapBlocked(err error) error {
	if msg, ok := strings.CutPrefix(err.Error(), "egress: blocked: "); ok {
		return &blockedErr{msg}
	}
	if i := strings.Index(err.Error(), "egress: blocked: "); i >= 0 {
		return &blockedErr{err.Error()[i+len("egress: blocked: "):]}
	}
	return err
}

func joinURL(base, ref string) (string, error) {
	b, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	r, err := url.Parse(ref)
	if err != nil {
		return "", err
	}
	return b.ResolveReference(r).String(), nil
}

// ── extraction ────────────────────────────────────────────────────────────

func str(v any) (string, bool) { s, ok := v.(string); return s, ok }

func nonBlankString(v any) (string, bool) {
	s, ok := str(v)
	if !ok || providers.PyStrip(s) == "" {
		return "", false
	}
	return providers.PyStrip(s), true
}

func typesOf(node map[string]any) []string {
	t, present := node["@type"]
	if !present {
		return []string{""}
	}
	if l, ok := t.([]any); ok {
		out := make([]string, len(l))
		for i, x := range l {
			out[i] = strings.ToLower(pyStr(x))
		}
		return out
	}
	return []string{strings.ToLower(pyStr(t))}
}

// iterJSONLD yields the JSON objects of the ld+json blocks in Python's order
// (LIFO stack) until yield returns false.
func iterJSONLD(blocks []string, yield func(map[string]any) bool) {
	for _, block := range blocks {
		raw := providers.PyStrip(block)
		if raw == "" {
			continue
		}
		data, err := parseLenientJSON(raw)
		if err != nil {
			continue
		}
		stack := []any{data}
		for len(stack) > 0 {
			node := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch t := node.(type) {
			case []any:
				stack = append(stack, t...)
			case map[string]any:
				if g, ok := t["@graph"].([]any); ok {
					stack = append(stack, g...)
				}
				if !yield(t) {
					return
				}
			}
		}
	}
}

var (
	nanRE = regexp.MustCompile(`-?Infinity|NaN`)
)

// parseLenientJSON is json.loads: like ParseJSON but also accepting the NaN /
// Infinity / -Infinity literals Python allows.
func parseLenientJSON(raw string) (any, error) {
	v, err := providers.ParseJSON([]byte(raw))
	if err == nil || !nanRE.MatchString(raw) {
		return v, err
	}
	// Replace the literals outside strings, then retry.
	var b strings.Builder
	inStr, esc := false, false
	for i := 0; i < len(raw); {
		ch := raw[i]
		if inStr {
			b.WriteByte(ch)
			switch {
			case esc:
				esc = false
			case ch == '\\':
				esc = true
			case ch == '"':
				inStr = false
			}
			i++
			continue
		}
		switch {
		case ch == '"':
			inStr = true
			b.WriteByte(ch)
			i++
		case strings.HasPrefix(raw[i:], "-Infinity"):
			b.WriteString("-1e999")
			i += len("-Infinity")
		case strings.HasPrefix(raw[i:], "Infinity"):
			b.WriteString("1e999")
			i += len("Infinity")
		case strings.HasPrefix(raw[i:], "NaN"):
			b.WriteString("null")
			i += len("NaN")
		default:
			b.WriteByte(ch)
			i++
		}
	}
	return providers.ParseJSON([]byte(b.String()))
}

func flattenAddress(addr any) string {
	switch t := addr.(type) {
	case string:
		return providers.PyStrip(t)
	case []any:
		if len(t) > 0 {
			return flattenAddress(t[0])
		}
	case map[string]any:
		var parts []string
		for _, k := range []string{"streetAddress", "addressLocality", "addressRegion", "postalCode"} {
			if p := t[k]; providers.Truthy(p) {
				parts = append(parts, providers.PyStrip(pyStr(p)))
			}
		}
		if c, ok := t["addressCountry"].(string); ok && c != "" {
			parts = append(parts, providers.PyStrip(c))
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

func locality(addr any) (city, state string, ok bool) {
	if l, isList := addr.([]any); isList && len(l) > 0 {
		addr = l[0]
	}
	m, isMap := addr.(map[string]any)
	if !isMap {
		return "", "", false
	}
	s := func(k string) string {
		v := m[k]
		if !providers.Truthy(v) {
			return ""
		}
		return providers.PyStrip(pyStr(v))
	}
	return s("addressLocality"), s("addressRegion"), true
}

func yearOf(v any) string {
	s := ""
	if providers.Truthy(v) {
		s = pyStr(v)
	}
	return yearRE.FindString(s)
}

type jsonldExtraction struct {
	fields         ofields
	hasOrgJSONLD   bool
	unclosedJSONLD bool
	unclosedMeta   bool
}

// extractFirmographics is extract_firmographics.
func extractFirmographics(htmlText string) ofields {
	return extractFirmographicsMeta(htmlText).fields
}

func extractFirmographicsMeta(htmlText string) jsonldExtraction {
	var fields ofields
	var socials ofields
	meta := parseHTMLMeta(htmlText)

	var org map[string]any
	iterJSONLD(meta.jsonld, func(node map[string]any) bool {
		for _, t := range typesOf(node) {
			if jsonldOrgTypes[t] {
				org = node
				return false
			}
		}
		return true
	})
	hasOrg := len(org) > 0
	if hasOrg {
		name := org["name"]
		if !providers.Truthy(name) {
			name = org["legalName"]
		}
		if s, ok := nonBlankString(name); ok {
			fields.set("company", s)
		}
		for _, k := range []string{"telephone", "phone"} {
			if s, ok := nonBlankString(org[k]); ok {
				fields.set("phone", s)
				break
			}
		}
		cp := org["contactPoint"]
		if !fields.has("phone") {
			var cp0 any
			switch t := cp.(type) {
			case []any:
				if len(t) > 0 {
					cp0 = t[0]
				} else {
					cp0 = t
				}
			case map[string]any:
				cp0 = t
			}
			if m, ok := cp0.(map[string]any); ok && providers.Truthy(m["telephone"]) {
				fields.set("phone", providers.PyStrip(pyStr(m["telephone"])))
			}
		}
		if email, ok := org["email"].(string); ok && strings.Contains(email, "@") {
			fields.set("email", mailtoRE.ReplaceAllString(providers.PyStrip(email), ""))
		}
		if a := flattenAddress(org["address"]); a != "" {
			fields.set("address", a)
		}
		if city, state, ok := locality(org["address"]); ok {
			if city != "" {
				fields.set("city", city)
			}
			if state != "" {
				fields.set("state", state)
			}
		}
		fd := org["foundingDate"]
		if !providers.Truthy(fd) {
			fd = org["foundingdate"]
		}
		if fy := yearOf(fd); fy != "" {
			fields.set("founded_year", fy)
		}
		if d, ok := nonBlankString(org["description"]); ok {
			fields.set("description", truncChars(html.UnescapeString(d), 500))
		}
		same := org["sameAs"]
		if s, ok := same.(string); ok {
			same = []any{s}
		}
		if l, ok := same.([]any); ok {
			for _, u := range l {
				us, ok := u.(string)
				if !ok {
					continue
				}
				us = providers.PyStrip(us)
				pu, err := pySplitURL(us)
				if err != nil {
					continue
				}
				host := strings.TrimRight(pu.hostname(), ".")
				for _, sm := range socialMap {
					if (host == sm.dom || strings.HasSuffix(host, "."+sm.dom)) && !socials.has(sm.key) {
						socials.set(sm.key, us)
					}
				}
			}
		}
	}
	if !fields.has("company") && meta.og["site_name"] != "" {
		fields.set("company", providers.PyStrip(meta.og["site_name"]))
	}
	if !fields.has("description") && meta.og["description"] != "" {
		fields.set("description", truncChars(providers.PyStrip(meta.og["description"]), 500))
	}
	for _, e := range socials {
		fields.set(e.k, e.v)
	}
	var out ofields
	for _, e := range fields {
		if s, ok := e.v.(string); ok && s == "" {
			continue
		}
		out = append(out, e)
	}
	return jsonldExtraction{
		fields:         out,
		hasOrgJSONLD:   hasOrg,
		unclosedJSONLD: meta.unclosedJSONLD,
		unclosedMeta:   meta.unclosedMeta,
	}
}

// StructuredItem holds one conservative JSON-LD structured fact extracted from
// a crawled page.
type StructuredItem struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category,omitempty"`
	SourceURL   string `json:"source_url"`
	RawType     string `json:"raw_type,omitempty"`
}

// StructuredFacts holds conservatively mapped first-party JSON-LD facts.
// Conservative V3 rules:
//   - Only explicit Product / SoftwareApplication types populate Products.
//   - Only explicit Service / ProfessionalService / ITService types populate Services.
//   - knowsAbout populates Capabilities only (never Products or Integrations).
//   - award / awards populates Awards only (never Certifications).
//   - Generic audience fields are intentionally NOT mapped to CustomerSegments.
type StructuredFacts struct {
	CompanyName  string           `json:"company_name,omitempty"`
	Description  string           `json:"description,omitempty"`
	Industry     string           `json:"industry,omitempty"`
	Products     []StructuredItem `json:"products,omitempty"`
	Services     []StructuredItem `json:"services,omitempty"`
	Capabilities []StructuredItem `json:"capabilities,omitempty"`
	Awards       []StructuredItem `json:"awards,omitempty"`
	Truncated    bool             `json:"truncated,omitempty"`
}

var (
	structuredProductTypes = map[string]bool{
		"product": true, "softwareapplication": true, "webapplication": true,
		"mobileapplication": true, "productgroup": true,
	}
	structuredServiceTypes = map[string]bool{
		"service": true, "professionalservice": true, "itservice": true,
		"financialservice": true, "governmentservice": true,
	}
)

// ExtractStructuredFacts parses JSON-LD blocks from htmlText using conservative
// schema.org mapping for downstream company intelligence grounding.
func ExtractStructuredFacts(htmlText, pageURL string) StructuredFacts {
	meta := parseHTMLMeta(truncChars(htmlText, jsonldCap))
	out := StructuredFacts{
		Truncated: meta.unclosedJSONLD || meta.unclosedMeta,
	}

	seenProd := map[string]bool{}
	seenServ := map[string]bool{}
	seenCap := map[string]bool{}
	seenAward := map[string]bool{}

	addProduct := func(name, desc, cat, rawType string) {
		name = providers.PyStrip(html.UnescapeString(name))
		if name == "" || len(name) > 160 {
			return
		}
		k := strings.ToLower(name)
		if seenProd[k] {
			return
		}
		seenProd[k] = true
		out.Products = append(out.Products, StructuredItem{
			Name:        name,
			Description: truncChars(providers.PyStrip(html.UnescapeString(desc)), 400),
			Category:    providers.PyStrip(html.UnescapeString(cat)),
			SourceURL:   pageURL,
			RawType:     rawType,
		})
	}
	addService := func(name, desc, cat, rawType string) {
		name = providers.PyStrip(html.UnescapeString(name))
		if name == "" || len(name) > 160 {
			return
		}
		k := strings.ToLower(name)
		if seenServ[k] {
			return
		}
		seenServ[k] = true
		out.Services = append(out.Services, StructuredItem{
			Name:        name,
			Description: truncChars(providers.PyStrip(html.UnescapeString(desc)), 400),
			Category:    providers.PyStrip(html.UnescapeString(cat)),
			SourceURL:   pageURL,
			RawType:     rawType,
		})
	}
	addCap := func(v string) {
		v = providers.PyStrip(html.UnescapeString(v))
		if v == "" || len(v) > 160 {
			return
		}
		k := strings.ToLower(v)
		if seenCap[k] {
			return
		}
		seenCap[k] = true
		out.Capabilities = append(out.Capabilities, StructuredItem{
			Name:      v,
			SourceURL: pageURL,
			RawType:   "knowsAbout",
		})
	}
	addAward := func(v string) {
		v = providers.PyStrip(html.UnescapeString(v))
		if v == "" || len(v) > 200 {
			return
		}
		k := strings.ToLower(v)
		if seenAward[k] {
			return
		}
		seenAward[k] = true
		out.Awards = append(out.Awards, StructuredItem{
			Name:      v,
			SourceURL: pageURL,
			RawType:   "award",
		})
	}

	var inspectNode func(node map[string]any, depth int)
	inspectNode = func(node map[string]any, depth int) {
		if node == nil || depth > 4 {
			return
		}
		types := typesOf(node)
		name, _ := nonBlankString(node["name"])
		desc, _ := nonBlankString(node["description"])
		cat, _ := nonBlankString(node["category"])
		if cat == "" {
			cat, _ = nonBlankString(node["applicationCategory"])
		}
		if cat == "" {
			cat, _ = nonBlankString(node["serviceType"])
		}

		for _, t := range types {
			if jsonldOrgTypes[t] {
				if out.CompanyName == "" {
					if n, ok := nonBlankString(node["name"]); ok {
						out.CompanyName = html.UnescapeString(n)
					} else if ln, ok := nonBlankString(node["legalName"]); ok {
						out.CompanyName = html.UnescapeString(ln)
					}
				}
				if out.Description == "" && desc != "" {
					out.Description = truncChars(html.UnescapeString(desc), 500)
				}
				if out.Industry == "" {
					if ind, ok := nonBlankString(node["industry"]); ok {
						out.Industry = html.UnescapeString(ind)
					}
				}
			}
			if structuredProductTypes[t] && name != "" {
				addProduct(name, desc, cat, t)
			}
			if structuredServiceTypes[t] && name != "" {
				addService(name, desc, cat, t)
			}
		}

		// knowsAbout -> Capabilities ONLY (never Products or Integrations).
		for _, ka := range stringListOf(node["knowsAbout"]) {
			addCap(ka)
		}
		// award / awards -> Awards ONLY (never Certifications).
		for _, aw := range stringListOf(node["award"]) {
			addAward(aw)
		}
		for _, aw := range stringListOf(node["awards"]) {
			addAward(aw)
		}

		// Inspect nested offers / offer catalogs / itemOffered conservatively:
		// items are only promoted when their nested node carries an explicit
		// Product/SoftwareApplication or Service @type.
		for _, key := range []string{"hasOfferCatalog", "makesOffer", "offers", "itemListElement", "itemOffered"} {
			v, ok := node[key]
			if !ok {
				continue
			}
			switch child := v.(type) {
			case map[string]any:
				inspectNode(child, depth+1)
			case []any:
				for _, elem := range child {
					if m, ok := elem.(map[string]any); ok {
						inspectNode(m, depth+1)
					}
				}
			}
		}
	}

	iterJSONLD(meta.jsonld, func(node map[string]any) bool {
		inspectNode(node, 0)
		return true
	})
	return out
}

func stringListOf(v any) []string {
	switch t := v.(type) {
	case string:
		if s := providers.PyStrip(t); s != "" {
			return []string{s}
		}
	case map[string]any:
		if s, ok := nonBlankString(t["name"]); ok {
			return []string{s}
		}
	case []any:
		var out []string
		for _, x := range t {
			out = append(out, stringListOf(x)...)
		}
		return out
	}
	return nil
}
