package scrape

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

// ── website_scraper_provider.py ────────────────────────────────────────────

type websiteScraper struct {
	gated
	providers.TargetSite
}

func (websiteScraper) Name() string { return "website_scraper" }

func (w websiteScraper) Enrich(ctx context.Context, c *http.Client, key func() (string, error), in providers.Input) (providers.Output, error) {
	website := ls(in.Lead, "website")
	if website == "" {
		return fail(in, "No website URL available"), nil
	}
	return websiteMemory.remember(ctx, normalizeWebsiteURL(website), in, func() (providers.Output, error) {
		return w.enrich(ctx, c, key, in)
	})
}

func (websiteScraper) enrich(ctx context.Context, _ *http.Client, _ func() (string, error), in providers.Input) (providers.Output, error) {
	website := ls(in.Lead, "website")
	fe := current().Fetch
	if fe == nil {
		return fail(in, errNoWeb), nil
	}
	site := normalizeWebsiteURL(website)
	data := leadweb.ScanSite(site, func(u string) (string, bool) {
		r := fe.Fetch(ctx, u, leadweb.FetchOptions{Tier: 2, Timeout: 12 * time.Second})
		return r.Text, r.OK()
	})
	if err := ctx.Err(); err != nil {
		return providers.Output{}, err
	}
	f := providers.NewObj()
	if len(data.Emails) > 0 {
		f.Set("email", data.Emails[0])
		f.Set("email_confidence", "discovered")
		if len(data.Emails) > 1 {
			f.Set("secondary_emails", strings.Join(data.Emails[1:min(3, len(data.Emails))], "|"))
		}
	}
	if len(data.Phones) > 0 {
		f.Set("phone", data.Phones[0])
		if len(data.Phones) > 1 {
			f.Set("secondary_phones", strings.Join(data.Phones[1:min(3, len(data.Phones))], "|"))
		}
	}
	if data.Social.LinkedIn != "" {
		f.Set("linkedin_url", data.Social.LinkedIn)
	}
	if data.Social.Twitter != "" {
		f.Set("twitter_url", data.Social.Twitter)
	}
	if data.Social.Facebook != "" {
		f.Set("facebook_url", data.Social.Facebook)
	}
	if data.Description != "" {
		f.Set("description", data.Description)
	}
	if f.Len() > 0 {
		return result(in, f, 0.65, ""), nil
	}
	return fail(in, "No contact info found on website"), nil
}

// ── deep_scraper.py ────────────────────────────────────────────────────────

var (
	// dsSeedPaths supplies fallback discovery paths to leadweb.CrawlSite for
	// sites without sitemaps or crawlable navigation menus. Legal/privacy
	// paths are intentionally omitted.
	dsSeedPaths = []string{
		"/about", "/about-us", "/contact", "/contact-us",
		"/team", "/our-team", "/leadership", "/people", "/management",
		"/careers", "/jobs",
		"/products", "/services", "/solutions", "/customers", "/case-studies", "/integrations",
	}
	dsSize = []struct {
		re   *regexp.Regexp
		kind string
	}{
		{pyRe(`(?i)(\d+)\s*-\s*(\d+)\s*(?:employees|people)`), "range"},
		{pyRe(`(?i)(\d[\d,]+)\+?\s*(?:employees|team members|people|staff|professionals)`), "count"},
		{pyRe(`(?i)(?:team|staff|employees?)\s*(?:of|:)\s*(\d[\d,]+)`), "count"},
		{pyRe(`(?i)(?:over|more than|approximately|about|~)\s*(\d[\d,]+)\s*(?:employees|people|team)`), "count"},
	}
	dsYear = []*regexp.Regexp{
		pyRe(`(?i)(?:founded|established|since|started|incorporated|est\.?)\s*(?:in\s*)?(\d{4})`),
		pyRe(`(?i)(?:since|est\.?)\s*(\d{4})`),
		pyRe(`(?i)©\s*(\d{4})`),
	}
	dsLeadership = []string{"ceo", "cto", "coo", "cfo", "cmo", "cio", "chro", "cpo", "founder", "co-founder", "cofounder",
		"president", "vice president", "vp", "director", "managing director", "head of", "head -", "chief", "partner", "principal", "owner"}
	dsNoise = []string{"explore", "learn", "discover", "see", "view", "our", "your", "read", "more", "find", "get", "try",
		"start", "click", "download", "subscribe", "join", "sign", "products", "services", "solutions", "contact",
		"flagship", "features", "platform"}
	dsCardSelectors = []*regexp.Regexp{
		regexp.MustCompile(`(?i)team|member|leader|executive|people|staff|person`),
		regexp.MustCompile(`(?i)card|profile|bio`),
	}
	dsTitleClass = regexp.MustCompile(`(?i)title|role|position|designation`)
	dsInlineRe   = regexp.MustCompile(`([A-Z][a-z]+ [A-Z][a-z]+)\s*[-–—|,]\s*((?:CEO|CTO|COO|CFO|CMO|Founder|Co-Founder|Director|VP|Vice President|Head of|Managing Director|Partner|Owner)[^<\n]{0,40})`)
	dsEmailRe    = pyRe(`(?i)[\w.\-+]+@[\w.\-]+\.(?:com|org|net|io|co|in|ai|dev|tech|biz|info|us|uk|eu)`)
	dsEmailJunk  = []string{"example.com", "domain.com", "email.com", ".png", ".jpg", ".css", ".js", "wixpress", "sentry.io", "webpack"}
	dsPhone1     = pyRe(`\+?(?:91|1|44|61|49|33|971)[\s\-.]?\(?\d{2,4}\)?[\s\-.]?\d{3,4}[\s\-.]?\d{3,4}`)
	dsPhone3     = pyRe(`1800[\s\-.]?\d{2,3}[\s\-.]?\d{4,6}`)
	dsTelKeep    = pyRe(`[^\d+\-\s()]`)
)

type deepScraper struct {
	providers.TargetSite
	gated
	MaxPages int           // 0 = 8
	Timeout  time.Duration // 0 = 10 s
}

func (deepScraper) Name() string { return "deep_scraper" }

type teamMember struct{ name, title string }

// jsonVal is a decoded JSON-LD value (UseNumber).
func jsonVal(m map[string]any, k string) any { return m[k] }

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case string:
		return t != ""
	case bool:
		return t
	case json.Number:
		f, err := t.Float64()
		return err != nil || f != 0
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}

// pyStrOf is str(v) of a decoded JSON value (strings and numbers; others as
// Python would print the common cases).
func pyStrOf(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		if strings.ContainsAny(string(t), ".eE") {
			f, _ := t.Float64()
			return floatRepr(f)
		}
		return string(t)
	case bool:
		if t {
			return "True"
		}
		return "False"
	case nil:
		return "None"
	}
	return pyDumps(v, false)
}

// structured is _extract_structured_data (keys in Python's insertion order).
func structured(doc *html.Node) *providers.Obj {
	data := providers.NewObj()
	setdefault := func(k string, v any) {
		if _, ok := data.Get(k); !ok {
			data.Set(k, v)
		}
	}
	for _, sc := range findAll(doc, func(n *html.Node) bool {
		if n.DataAtom != atom.Script {
			return false
		}
		t, ok := attr(n, "type")
		return ok && t == "application/ld+json"
	}) {
		src, _ := scriptString(sc)
		dec := json.NewDecoder(strings.NewReader(src))
		dec.UseNumber()
		var ld any
		if dec.Decode(&ld) != nil || dec.More() {
			continue
		}
		items := []any{ld}
		if l, ok := ld.([]any); ok {
			items = l
		}
		if m, ok := ld.(map[string]any); ok {
			if g, has := m["@graph"]; has {
				switch gt := g.(type) {
				case []any:
					items = gt
				case map[string]any:
					items = nil // iterating a dict yields its keys (never dicts)
				default:
					items = nil
				}
			}
		}
		for _, it := range items {
			item, ok := it.(map[string]any)
			if !ok {
				continue
			}
			// Deviation (fix): a non-string @type raised AttributeError and
			// failed the whole provider in Python; it is simply not a match here.
			typ, _ := item["@type"].(string)
			typ = strings.ToLower(typ)
			switch typ {
			case "organization", "corporation", "localbusiness", "store", "restaurant", "company":
				if truthy(item["name"]) {
					data.Set("legal_name", item["name"])
				}
				if truthy(item["description"]) {
					data.Set("description", trunc(pyStrOf(item["description"]), 500))
				}
				if truthy(item["email"]) {
					data.Set("email", item["email"])
				}
				if truthy(item["telephone"]) {
					data.Set("phone", item["telephone"])
				}
				if emp := item["numberOfEmployees"]; truthy(emp) {
					if em, ok := emp.(map[string]any); ok {
						if v, has := em["value"]; has {
							data.Set("employee_count", v)
						} else {
							data.Set("employee_count", pyStrOf(emp))
						}
					} else {
						data.Set("employee_count", pyStrOf(emp))
					}
				}
				if truthy(item["foundingDate"]) {
					data.Set("founding_year", trunc(pyStrOf(item["foundingDate"]), 4))
				}
				if truthy(item["industry"]) {
					data.Set("industry", item["industry"])
				}
				if addr, ok := item["address"].(map[string]any); ok {
					var parts []string
					for _, k := range []string{"streetAddress", "addressLocality", "addressRegion", "postalCode", "addressCountry"} {
						// Deviation (fix): Python joined raw values and a nested
						// object (addressCountry {"name": ...}) raised TypeError,
						// dropping the rest of the script; non-strings are skipped.
						if s, ok := addr[k].(string); ok && s != "" {
							parts = append(parts, s)
						}
					}
					if full := strings.Join(parts, ", "); full != "" {
						data.Set("address", full)
					}
				}
				var same []any
				switch sa := item["sameAs"].(type) {
				case string:
					same = []any{sa}
				case []any:
					same = sa
				}
				for _, l := range same {
					link, ok := l.(string)
					if !ok {
						continue
					}
					ll := strings.ToLower(link)
					switch {
					case strings.Contains(ll, "linkedin.com"):
						data.Set("linkedin", link)
					case strings.Contains(ll, "twitter.com") || strings.Contains(ll, "x.com"):
						data.Set("twitter", link)
					case strings.Contains(ll, "facebook.com"):
						data.Set("facebook", link)
					case strings.Contains(ll, "instagram.com"):
						data.Set("instagram", link)
					}
				}
			}
			_, hasCP := item["contactPoint"]
			if typ == "contactpoint" || hasCP {
				var cp any = item
				if typ != "contactpoint" {
					cp = item["contactPoint"]
					if cp == nil {
						cp = map[string]any{}
					}
				}
				if l, ok := cp.([]any); ok {
					if len(l) > 0 {
						cp = l[0]
					} else {
						cp = map[string]any{}
					}
				}
				if cm, ok := cp.(map[string]any); ok {
					if truthy(cm["email"]) {
						setdefault("email", cm["email"])
					}
					if truthy(cm["telephone"]) {
						setdefault("phone", cm["telephone"])
					}
				}
			}
		}
	}
	return data
}

// dsHeadingStopwords are common section heading, navigation, and marketing words
// that must never be treated as a person's name.
var dsHeadingStopwords = map[string]bool{
	"about": true, "behind": true, "blog": true, "build": true, "built": true, "careers": true,
	"code": true, "company": true, "contact": true, "discover": true, "explore": true, "features": true,
	"for": true, "from": true, "get": true, "how": true, "human": true, "humans": true, "in": true,
	"into": true, "join": true, "learn": true, "login": true, "meet": true, "more": true, "news": true,
	"of": true, "our": true, "platform": true, "press": true, "pricing": true, "privacy": true,
	"product": true, "products": true, "read": true, "see": true, "services": true, "sign": true,
	"solutions": true, "start": true, "support": true, "team": true, "terms": true, "the": true,
	"view": true, "welcome": true, "what": true, "when": true, "where": true, "why": true, "with": true,
	"your": true,
}

var dsNameParticles = map[string]bool{
	"al": true, "da": true, "de": true, "del": true, "di": true, "el": true,
	"la": true, "le": true, "mc": true, "van": true, "von": true,
}

// isPlausiblePersonName checks that s looks like a real person's name (2-4
// properly capitalized name tokens) rather than an HTML heading, navigation
// label, or marketing phrase (e.g. "Meet the teambehind Linear",
// "DigitalOcean in the news", "The Humans Behind the Code").
func isPlausiblePersonName(s string) bool {
	if s == "" || runeLen(s) > 60 || !strings.Contains(s, " ") {
		return false
	}
	parts := pySplit(s)
	if len(parts) < 2 || len(parts) > 4 {
		return false
	}
	if containsAny(strings.ToLower(s), dsNoise) {
		return false
	}
	for i, w := range parts {
		if runeLen(w) > 20 {
			return false
		}
		low := strings.ToLower(w)
		if dsHeadingStopwords[low] {
			return false
		}
		first, _ := utf8.DecodeRuneInString(w)
		if i > 0 && i < len(parts)-1 && dsNameParticles[low] {
			continue
		}
		if !unicode.IsUpper(first) {
			return false
		}
		for _, r := range w {
			if !unicode.IsLetter(r) && r != '-' && r != '\'' && r != '.' && r != '’' {
				return false
			}
		}
	}
	return true
}

// teamMembers is _extract_team_members.
func teamMembers(doc *html.Node, text string) []teamMember {
	var people []teamMember
	seen := map[string]bool{}
	for _, sel := range dsCardSelectors {
		for _, el := range findAll(doc, func(n *html.Node) bool {
			return tagIn(atom.Div, atom.Li, atom.Article, atom.Section)(n) && classMatches(n, sel)
		}) {
			nameEl := find(el, tagIn(atom.H2, atom.H3, atom.H4, atom.H5, atom.Strong))
			if nameEl == nil {
				continue
			}
			name := getText(nameEl, "", true)
			if !isPlausiblePersonName(name) {
				continue
			}
			title := ""
			if te := find(el, func(n *html.Node) bool {
				return tagIn(atom.P, atom.Span, atom.Small)(n) && classMatches(n, dsTitleClass)
			}); te != nil {
				title = getText(te, "", true)
			} else {
				for _, sib := range []*html.Node{find(el, tagIn(atom.P)), findNext(nameEl, tagIn(atom.P))} {
					if sib == nil {
						continue
					}
					t := getText(sib, "", true)
					if t != "" && runeLen(t) < 80 && containsAny(strings.ToLower(t), dsLeadership) {
						title = t
						break
					}
				}
			}
			// Require a supporting role/title so untitled section headings are
			// never promoted as contact people.
			if title == "" {
				continue
			}
			if !seen[strings.ToLower(name)] {
				seen[strings.ToLower(name)] = true
				people = append(people, teamMember{name, title})
			}
		}
	}
	if len(people) < 3 {
		for _, m := range dsInlineRe.FindAllStringSubmatch(text, -1) {
			name, title := pyStrip(m[1]), pyStrip(m[2])
			if isPlausiblePersonName(name) && title != "" && !seen[strings.ToLower(name)] {
				seen[strings.ToLower(name)] = true
				people = append(people, teamMember{name, title})
			}
		}
	}
	if len(people) > 10 {
		people = people[:10]
	}
	return people
}

func companySize(text string) string {
	for _, p := range dsSize {
		m := p.re.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		switch p.kind {
		case "count":
			if n, ok := pyInt(strings.ReplaceAll(m[1], ",", "")); ok && n >= 1 && n <= 1_000_000 {
				return itoa(n)
			}
		case "range":
			return m[1] + "-" + m[2]
		default:
			return p.kind
		}
	}
	return ""
}

func foundingYear(text string) string {
	for _, re := range dsYear {
		if m := re.FindStringSubmatch(text); m != nil {
			if y, ok := pyInt(m[1]); ok && y >= 1800 && y <= 2026 {
				return itoa(y)
			}
		}
	}
	return ""
}

func itoa(n int) string { return str(n) }

func industryFromMeta(doc *html.Node) string {
	for _, m := range findAll(doc, tagIn(atom.Meta)) {
		name, _ := attr(m, "name")
		if name == "" {
			name, _ = attr(m, "property")
		}
		name = strings.ToLower(name)
		content, _ := attr(m, "content")
		if name == "keywords" && content != "" {
			kw := strings.Split(content, ",")
			if len(kw) > 3 {
				kw = kw[:3]
			}
			for i := range kw {
				kw[i] = pyStrip(kw[i])
			}
			return strings.Join(kw, ", ")
		}
		if name == "article:section" && content != "" {
			return content
		}
	}
	return ""
}

const deepPageCap = 2 << 20

func urlPathOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Path == "" {
		return "/"
	}
	return strings.ToLower(u.Path)
}

func dsEmailRank(e string) int {
	switch {
	case containsAny(e, []string{"ceo@", "founder@", "director@"}):
		return 0
	case containsAny(e, []string{"info@", "contact@", "hello@", "sales@"}):
		return 1
	case containsAny(e, []string{"support@", "help@", "admin@"}):
		return 2
	}
	return 3
}

func dsTeamRank(t string) int {
	t = strings.ToLower(t)
	switch {
	case containsAny(t, []string{"ceo", "founder", "owner", "md"}):
		return 0
	case containsAny(t, []string{"cto", "coo", "cfo", "cmo", "cio"}):
		return 1
	case containsAny(t, []string{"vp", "vice president", "director"}):
		return 2
	case containsAny(t, []string{"head", "lead", "manager"}):
		return 3
	}
	return 4
}

// employeeCount is the company_size branch over a JSON-LD numberOfEmployees.
func employeeCount(v any) (string, bool) {
	var count int
	switch t := v.(type) {
	case json.Number:
		if n, err := t.Int64(); err == nil {
			count = int(n)
		} else if f, err := t.Float64(); err == nil && !math.IsInf(f, 0) {
			count = int(f)
		}
	case bool:
		if t {
			count = 1
		}
	case string:
		s := strings.ReplaceAll(t, ",", "")
		if s == "" || strings.IndexFunc(s, func(r rune) bool { return !unicode.IsDigit(r) }) >= 0 {
			return "", false
		}
		n, ok := pyInt(s)
		if !ok {
			return "", false
		}
		count = n
	default:
		return "", false
	}
	if count != 0 && count <= 500_000 {
		return itoa(count), true
	}
	return "", false
}

func (p deepScraper) Enrich(ctx context.Context, c *http.Client, key func() (string, error), in providers.Input) (providers.Output, error) {
	website := ls(in.Lead, "website")
	if website == "" {
		return fail(in, "No website URL available"), nil
	}
	if c == nil {
		if _, ok := current().Fetch.(*leadweb.Fetcher); !ok {
			return fail(in, errNoWeb), nil
		}
	}
	return deepMemory.remember(ctx, normalizeWebsiteURL(website), in, func() (providers.Output, error) {
		return p.enrich(ctx, c, key, in)
	})
}

func (p deepScraper) enrich(ctx context.Context, c *http.Client, _ func() (string, error), in providers.Input) (providers.Output, error) {
	website := ls(in.Lead, "website")
	maxPages, timeout := p.MaxPages, p.Timeout
	if maxPages <= 0 {
		maxPages = 8
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	base := normalizeWebsiteURL(website)
	domain := bareDomain(base, false)

	// Prefer the configured *leadweb.Fetcher (which carries browser-service
	// escalation, rate limiting, and egress allowlists); fall back to an
	// HTTP-only Fetcher backed by the caller's strict egress *http.Client.
	var fetcher *leadweb.Fetcher
	if fe, ok := current().Fetch.(*leadweb.Fetcher); ok && fe != nil {
		fetcher = fe
	} else if c != nil {
		fetcher = leadweb.NewFetcher(nil, nil, nil, "", nil)
		fetcher.SetRawHTTP(c)
	}
	if fetcher == nil {
		return fail(in, errNoWeb), nil
	}

	crawlCtx := leadweb.WithWorkspace(ctx, providers.WorkspaceFrom(ctx))
	siteBudget := max(45*time.Second, time.Duration(maxPages)*timeout)
	crawl := leadweb.CrawlSite(crawlCtx, fetcher, base, leadweb.CrawlOptions{
		MaxPages:       maxPages,
		MaxDepth:       2,
		MaxPerCategory: max(maxPages, 3),
		Concurrency:    2,
		PerPageTimeout: timeout,
		SiteBudget:     siteBudget,
		MaxPageBytes:   deepPageCap,
		SeedPaths:      dsSeedPaths,
	})
	if cerr := ctx.Err(); cerr != nil {
		return providers.Output{}, cerr
	}

	fields := providers.NewObj()
	setdefault := func(k string, v any) {
		if _, ok := fields.Get(k); !ok {
			fields.Set(k, v)
		}
	}
	var emails, phones []string
	social := map[string]string{}
	var team []teamMember
	st := providers.NewObj()
	var all strings.Builder
	fetched := len(crawl.Pages)

	for _, page := range crawl.Pages {
		doc := parseHTML(trunc(page.RawHTML, 300_000))
		pageText := getText(doc, " ", true)
		all.WriteString(" " + pageText)
		pagePath := urlPathOf(page.SourceURL)
		isHome := page.Depth == 0 || pagePath == "/"
		if isHome {
			sd := structured(doc)
			for _, k := range sd.Keys() {
				v, _ := sd.Get(k)
				st.Set(k, v)
			}
		}
		hrefs := anchorsWithHref(doc)
		// Legal/privacy pages frequently carry parent-company footers and social
		// links (e.g. ActiveCampaign on Postmark); never attribute those to the
		// target company.
		isLegalPage := strings.Contains(pagePath, "/privacy") || strings.Contains(pagePath, "/terms") || strings.Contains(pagePath, "/legal")
		for _, h := range hrefs {
			if strings.HasPrefix(h, "mailto:") {
				if isLegalPage {
					continue
				}
				e := pyStrip(strings.SplitN(strings.ReplaceAll(h, "mailto:", ""), "?", 2)[0])
				if leadweb.IsPlausibleEmail(e) {
					emails = append(emails, e)
				}
			} else if strings.HasPrefix(h, "tel:") {
				ph := dsTelKeep.ReplaceAllString(pyStrip(strings.ReplaceAll(h, "tel:", "")), "")
				if leadweb.IsPlausiblePhone(ph) {
					phones = append(phones, ph)
				}
			}
		}
		if !isLegalPage {
			for _, e := range dsEmailRe.FindAllString(pageText, -1) {
				if leadweb.IsPlausibleEmail(e) {
					emails = append(emails, e)
				}
			}
		}
		keepPhone := func(m string) {
			m = pyStrip(m)
			if leadweb.IsPlausiblePhone(m) {
				phones = append(phones, m)
			}
		}
		for _, m := range dsPhone1.FindAllString(pageText, -1) {
			keepPhone(m)
		}
		for _, m := range phone10(pageText) {
			keepPhone(m)
		}
		for _, m := range dsPhone3.FindAllString(pageText, -1) {
			keepPhone(m)
		}
		if !isLegalPage {
			for _, h := range hrefs {
				hl := strings.ToLower(h)
				key := ""
				switch {
				case strings.Contains(hl, "linkedin.com/company"):
					key = "linkedin"
				case (strings.Contains(hl, "twitter.com/") || strings.Contains(hl, "x.com/")) && !strings.Contains(hl, "/intent/"):
					key = "twitter"
				case strings.Contains(hl, "facebook.com/") && !strings.Contains(hl, "facebook.com/sharer"):
					key = "facebook"
				case strings.Contains(hl, "instagram.com/") && !strings.Contains(hl, "instagram.com/p/"):
					key = "instagram"
				}
				if _, has := social[key]; key != "" && !has {
					social[key] = h
				}
			}
		}
		if page.Category == leadweb.CatAbout || containsAny(pagePath, []string{"/team", "/leadership", "/people", "/management", "/about"}) {
			team = append(team, teamMembers(doc, pageText)...)
		}
		if isHome {
			if m := metaByAttr(doc, "name", "description"); m != nil {
				if c, _ := attr(m, "content"); c != "" {
					setdefault("description", trunc(c, 500))
				}
			}
			if m := metaByAttr(doc, "property", "og:description"); m != nil {
				if c, _ := attr(m, "content"); c != "" {
					setdefault("description", trunc(c, 500))
				}
			}
			if ind := industryFromMeta(doc); ind != "" {
				fields.Set("industry_tags", ind)
			}
		}
	}

	seenE := map[string]bool{}
	var uniqE []string
	for _, e := range emails {
		l := strings.TrimRight(strings.ToLower(e), ".")
		if !leadweb.IsPlausibleEmail(l) || seenE[l] {
			continue
		}
		// Avoid attributing parent-company or third-party emails (e.g.
		// info@activecampaign.com on postmarkapp.com) to the target company.
		if domain != "" {
			if _, edom, ok := strings.Cut(l, "@"); ok && !leadweb.SameOrganizationDomain(edom, domain) {
				continue
			}
		}
		seenE[l] = true
		uniqE = append(uniqE, l)
	}
	seenP := map[string]bool{}
	var uniqP []string
	for _, ph := range phones {
		if !seenP[ph] {
			seenP[ph] = true
			uniqP = append(uniqP, ph)
		}
	}
	get := func(k string) any { v, _ := st.Get(k); return v }
	if s, ok := get("email").(string); ok && leadweb.IsPlausibleEmail(s) {
		fields.Set("email", strings.TrimRight(strings.ToLower(pyStrip(s)), "."))
		fields.Set("email_confidence", "discovered")
	} else if len(uniqE) > 0 {
		ranked := append([]string(nil), uniqE...)
		sort.SliceStable(ranked, func(i, j int) bool { return dsEmailRank(ranked[i]) < dsEmailRank(ranked[j]) })
		fields.Set("email", strings.TrimRight(ranked[0], "."))
		fields.Set("email_confidence", "discovered")
	}
	if s, ok := get("phone").(string); ok && leadweb.IsPlausiblePhone(s) {
		fields.Set("phone", pyStrip(s))
	} else if len(uniqP) > 0 {
		fields.Set("phone", uniqP[0])
	}
	if truthy(get("employee_count")) {
		if s, ok := employeeCount(get("employee_count")); ok {
			fields.Set("company_size", s)
		}
	} else if s := companySize(all.String()); s != "" {
		fields.Set("company_size", s)
	}
	if truthy(get("founding_year")) {
		fields.Set("founding_year", get("founding_year"))
	} else if y := foundingYear(all.String()); y != "" {
		fields.Set("founding_year", y)
	}
	if truthy(get("address")) {
		fields.Set("address", get("address"))
	}
	if truthy(get("description")) {
		setdefault("description", get("description"))
	}
	if truthy(get("industry")) {
		fields.Set("industry_tags", get("industry"))
	}
	for _, k := range []string{"linkedin", "twitter", "facebook", "instagram"} {
		if v, ok := st.Get(k); ok {
			social[k], _ = v.(string)
		}
	}
	if social["linkedin"] != "" {
		fields.Set("linkedin_url", social["linkedin"])
	}
	if social["twitter"] != "" {
		fields.Set("twitter_url", social["twitter"])
	}
	if social["facebook"] != "" {
		fields.Set("facebook_url", social["facebook"])
	}
	seenT := map[string]bool{}
	var uniqT []teamMember
	for _, m := range team {
		if l := strings.ToLower(m.name); !seenT[l] {
			seenT[l] = true
			uniqT = append(uniqT, m)
		}
	}
	if len(uniqT) > 0 {
		sort.SliceStable(uniqT, func(i, j int) bool { return dsTeamRank(uniqT[i].title) < dsTeamRank(uniqT[j].title) })
		list := []any{}
		for _, m := range uniqT[:min(5, len(uniqT))] {
			o := providers.NewObj()
			o.Set("name", m.name)
			o.Set("title", m.title)
			list = append(list, o)
		}
		fields.Set("decision_makers", pyDumps(list, true))
		fields.Set("contact_person", uniqT[0].name)
		fields.Set("contact_title", uniqT[0].title)
		// Never fabricate or promote guessed emails (pattern_guess) into contact fields.
	}
	if fields.Len() > 0 {
		return result(in, fields, 0.70, ""), nil
	}
	return fail(in, "No data extracted from "+itoa(fetched)+" pages"), nil
}
