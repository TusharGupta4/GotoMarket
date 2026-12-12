package leadweb

import (
	"hash/fnv"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// parseHTML parses like a browser with scripting off, so <noscript> content
// is markup (bs4's html.parser does not treat it as raw text either).
func parseHTML(src string) *html.Node {
	doc, err := html.ParseWithOptions(strings.NewReader(src), html.ParseOptionEnableScripting(false))
	if err != nil {
		return &html.Node{Type: html.DocumentNode}
	}
	return doc
}

// bs4 keeps the strings of these elements in their own string classes, which
// get_text() leaves out (html.parser builder string_containers).
var skipTextIn = map[atom.Atom]bool{atom.Script: true, atom.Style: true, atom.Template: true, atom.Rt: true, atom.Rp: true}

// ExtractVisibleText extracts readable page text plus any leading meta
// description from HTML, omitting scripts, styles, templates, noscript, and SVG.
func ExtractVisibleText(src string) string {
	doc := parseHTML(src)
	var parts []string
	var metaDesc string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.ElementNode:
			if skipTextIn[n.DataAtom] || n.DataAtom == atom.Noscript || n.DataAtom == atom.Svg {
				return
			}
			if n.DataAtom == atom.Meta {
				var name, content string
				for _, a := range n.Attr {
					switch strings.ToLower(a.Key) {
					case "name", "property":
						name = strings.ToLower(a.Val)
					case "content":
						content = strings.TrimSpace(a.Val)
					}
				}
				if (name == "description" || name == "og:description") && content != "" && metaDesc == "" {
					metaDesc = content
				}
				return
			}
		case html.TextNode:
			if t := strings.TrimSpace(n.Data); t != "" {
				parts = append(parts, t)
			}
			return
		case html.CommentNode, html.DoctypeNode:
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	body := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	if metaDesc != "" {
		return "Meta description: " + metaDesc + "\n" + body
	}
	return body
}

// getText is BeautifulSoup's tag.get_text(separator=sep): every text string
// under n in document order, joined with sep; comments and the strings of
// script/style/template/rt/rp are left out.
func getText(n *html.Node, sep string) string {
	var parts []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			parts = append(parts, n.Data)
			return
		case html.ElementNode:
			if skipTextIn[n.DataAtom] {
				return
			}
		case html.CommentNode, html.DoctypeNode:
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(parts, sep)
}

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// elements returns the element nodes under n (n included) in document order
// for which keep is true.
func elements(n *html.Node, keep func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && keep(n) {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return out
}

func anchorsWithHref(n *html.Node) []string {
	var out []string
	for _, a := range elements(n, func(e *html.Node) bool { return e.DataAtom == atom.A }) {
		if h, ok := attr(a, "href"); ok {
			out = append(out, h)
		}
	}
	return out
}

// ── enrichment/website_scraper.py (_scrape_via_http) ──

var (
	sitePhonePatterns = compileAll(
		`\+?91[\-\s]?\d{5}[\-\s]?\d{5}`,
		`\+?91[\-\s]?\d{10}`,
		`1800[\-\s]?\d{2,3}[\-\s]?\d{4,6}`,
		`0\d{2,4}[\-\s]?\d{6,8}`,
	)
	siteEmailRe   = pyRe(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,24}`)
	siteEmailJunk = []string{
		"example.com", "example.org", "example.net", "domain.com", "email.com", "test.com",
		"yoursite.com", "yourdomain.com", "company.com", "localhost",
		".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".css", ".js", ".woff", ".ico",
		"sentry.io", "wixpress", "webpack",
	}
	placeholderLocalParts = map[string]bool{
		"examplepublickey": true, "your-email": true, "youremail": true,
		"placeholder": true, "changeme": true, "user": true, "name": true,
	}
	hexLikeRe       = regexp.MustCompile(`^[0-9a-f]{24,}$`)
	alphaTLDRe      = regexp.MustCompile(`^[A-Za-z]{2,24}$`)
	hostLabelRe     = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9\-]{0,61}[A-Za-z0-9])?$`)
	dateLikePhoneRe = regexp.MustCompile(`^(?:19|20)\d{2}[\-\./]?(?:0[1-9]|1[0-2])[\-\./]?(?:0[1-9]|[12]\d|3[01])$`)
	ipLikePhoneRe   = regexp.MustCompile(`^\d{1,3}(?:\.\d{1,3}){3}$`)
	telKeep         = pyRe(`[^\d\+\-\s]`)
	footerAttrRe    = regexp.MustCompile(`(?i)footer|bottom|contact-bar`)
	sitePagesToScan = []string{"", "/contact", "/contact-us", "/about"}
)

// IsPlausibleEmail rejects technical identifiers (Sentry DSNs, package versions
// like pkg@2.3.12, image asset names), malformed addresses, and obvious
// placeholders while preserving real business and personal contact addresses.
func IsPlausibleEmail(email string) bool {
	e := strings.TrimRight(pyStrip(email), ".")
	if e == "" || len(e) > 254 || strings.ContainsAny(e, " \t\r\n<>\"'\\,;") {
		return false
	}
	low := strings.ToLower(e)
	if containsAny(low, siteEmailJunk) {
		return false
	}
	at := strings.IndexByte(low, '@')
	if at <= 0 || at != strings.LastIndexByte(low, '@') || at == len(low)-1 {
		return false
	}
	local, dom := low[:at], low[at+1:]
	if len(local) > 64 || len(dom) > 253 || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return false
	}
	if placeholderLocalParts[local] || hexLikeRe.MatchString(local) {
		return false
	}
	if strings.HasPrefix(local, "example") && strings.Contains(dom, "ingest.") {
		return false
	}
	labels := strings.Split(dom, ".")
	if len(labels) < 2 {
		return false
	}
	tld := labels[len(labels)-1]
	if !alphaTLDRe.MatchString(tld) {
		return false
	}
	for _, lbl := range labels {
		if !hostLabelRe.MatchString(lbl) {
			return false
		}
	}
	return true
}

// IsPlausiblePhone rejects tracking IDs, Unix timestamps, IP addresses, dates,
// all-zero/repeating placeholders (e.g. 0000-000000), and sequential dummy
// numbers while keeping legitimate international and local phone numbers.
func IsPlausiblePhone(phone string) bool {
	raw := pyStrip(phone)
	if raw == "" {
		return false
	}
	if ipLikePhoneRe.MatchString(raw) || dateLikePhoneRe.MatchString(raw) {
		return false
	}
	digits := pyDigits(raw)
	n := len(digits)
	if n < 7 || n > 15 {
		return false
	}
	// Reject all-zero, leading-quad-zero (e.g. 0000-000000), or low-entropy
	// repeating numbers (< 3 distinct digits).
	if strings.HasPrefix(digits, "0000") || strings.Count(digits, "0") >= n-1 {
		return false
	}
	distinct := map[byte]bool{}
	for i := 0; i < n; i++ {
		distinct[digits[i]] = true
	}
	if len(distinct) < 3 {
		return false
	}
	// Reject obvious sequential dummy runs.
	if strings.Contains("01234567890123456789", digits) || strings.Contains("98765432109876543210", digits) {
		return false
	}
	// Bare unformatted 10-digit integers (no +, -, space, parens) starting with
	// 0 or 1 are overwhelmingly Unix timestamps (1495738492, 1700000000) or
	// analytics/tracking IDs rather than telephone numbers.
	if raw == digits && n == 10 && (digits[0] == '0' || digits[0] == '1') {
		return false
	}
	// Truncated international / STD debris from HTML regex (001036888, 010700500).
	if strings.HasPrefix(digits, "00") {
		return false
	}
	if n <= 9 && digits[0] == '0' {
		return false
	}
	return true
}

// SocialLinks are the last matching profile link of each kind on the main page.
type SocialLinks struct {
	LinkedIn  string `json:"linkedin"`
	Twitter   string `json:"twitter"`
	Facebook  string `json:"facebook"`
	Instagram string `json:"instagram"`
}

// ContactEvidence records the exact source page URL and extraction method for a contact.
type ContactEvidence struct {
	Value     string `json:"value"`
	SourceURL string `json:"source_url"`
	Method    string `json:"method"`
}

// SiteContacts is what ScanSite found (legacy _scrape_via_http result).
type SiteContacts struct {
	Phones          []string          `json:"phones"`
	Emails          []string          `json:"emails"`
	PhoneProvenance []ContactEvidence `json:"phone_provenance,omitempty"`
	EmailProvenance []ContactEvidence `json:"email_provenance,omitempty"`
	Social          SocialLinks       `json:"social"`
	Description     string            `json:"description"`
	// ExtraText concatenates plain text from non-home pages (/about, /contact)
	// for student-strength / intel extractors without a second crawl.
	ExtraText string `json:"extra_text,omitempty"`
}

// sitePhones is website_scraper._extract_phones.
func sitePhones(text string) []string {
	var out []string
	keep := func(m string) {
		m = pyStrip(m)
		if n := runeLen(pyDigits(m)); n >= 7 && n <= 13 && IsPlausiblePhone(m) {
			out = append(out, m)
		}
	}
	for _, re := range sitePhonePatterns {
		for _, m := range re.FindAllString(text, -1) {
			keep(m)
		}
	}
	for _, m := range tenDigitWords(text) {
		keep(m)
	}
	return out
}

// siteEmails is website_scraper._extract_emails.
func siteEmails(text string) []string {
	var out []string
	for _, e := range siteEmailRe.FindAllString(text, -1) {
		e = strings.TrimRight(e, ".")
		if IsPlausibleEmail(e) {
			out = append(out, e)
		}
	}
	return out
}

func telPhones(n *html.Node) []string {
	var out []string
	for _, h := range anchorsWithHref(n) {
		if strings.HasPrefix(h, "tel:") {
			p := telKeep.ReplaceAllString(pyStrip(strings.ReplaceAll(h, "tel:", "")), "")
			if p != "" && IsPlausiblePhone(p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// ScanSite is the legacy website contact scan: the home page plus /contact,
// /contact-us and /about (fetch returns ok=false for a page that failed),
// phones from page text and tel: links (footer-like blocks only while nothing
// was found yet), emails from text and mailto: links, social links and the
// meta description from the home page. At most five phones and five emails.
func ScanSite(siteURL string, fetch func(pageURL string) (html string, ok bool)) SiteContacts {
	var res SiteContacts
	seenPhone := map[string]bool{}
	seenEmail := map[string]bool{}
	addPhone := func(val, pageURL, method string) {
		val = pyStrip(val)
		if val == "" {
			return
		}
		res.Phones = append(res.Phones, val)
		if !seenPhone[val] && len(res.PhoneProvenance) < 10 {
			seenPhone[val] = true
			res.PhoneProvenance = append(res.PhoneProvenance, ContactEvidence{Value: val, SourceURL: pageURL, Method: method})
		}
	}
	addEmail := func(val, pageURL, method string) {
		val = pyStrip(val)
		if val == "" {
			return
		}
		res.Emails = append(res.Emails, val)
		low := strings.ToLower(val)
		if !seenEmail[low] && len(res.EmailProvenance) < 10 {
			seenEmail[low] = true
			res.EmailProvenance = append(res.EmailProvenance, ContactEvidence{Value: val, SourceURL: pageURL, Method: method})
		}
	}
	for _, p := range sitePagesToScan {
		pageURL := siteURL
		if p != "" {
			pageURL = urljoin(siteURL, p)
		}
		src, ok := fetch(pageURL)
		if !ok {
			continue
		}
		doc := parseHTML(src)
		plain := getText(doc, " ")
		for _, ph := range sitePhones(plain) {
			addPhone(ph, pageURL, "text_regex")
		}
		for _, ph := range telPhones(doc) {
			addPhone(ph, pageURL, "tel_link")
		}
		if len(res.Phones) == 0 {
			for _, f := range footerBlocks(doc) {
				for _, ph := range sitePhones(getText(f, " ")) {
					addPhone(ph, pageURL, "footer_regex")
				}
				for _, ph := range telPhones(f) {
					addPhone(ph, pageURL, "footer_tel")
				}
			}
		}
		for _, em := range siteEmails(plain) {
			addEmail(em, pageURL, "text_regex")
		}
		for _, h := range anchorsWithHref(doc) {
			if strings.HasPrefix(h, "mailto:") {
				e := strings.ReplaceAll(h, "mailto:", "")
				e = pyStrip(strings.SplitN(e, "?", 2)[0])
				if IsPlausibleEmail(e) {
					addEmail(e, pageURL, "mailto_link")
				}
			}
		}
		if pageURL == siteURL {
			res.Social = socialLinks(doc)
			if d := firstMeta(doc, "name", "description"); d != nil {
				if c, _ := attr(d, "content"); c != "" {
					res.Description = truncRunes(c, 300)
				}
			}
		} else if plain = pyStrip(plain); plain != "" {
			if res.ExtraText != "" {
				res.ExtraText += "\n"
			}
			res.ExtraText += truncRunes(plain, 6000)
		}
	}
	res.Phones = head(uniq(res.Phones), 5)
	res.Emails = head(uniq(res.Emails), 5)
	return res
}

// footerBlocks: <footer> elements, then elements whose id, then class, looks
// like a footer / bottom bar (legacy order; duplicates by identity skipped).
func footerBlocks(doc *html.Node) []*html.Node {
	out := elements(doc, func(e *html.Node) bool { return e.DataAtom == atom.Footer })
	seen := map[*html.Node]bool{}
	for _, f := range out {
		seen[f] = true
	}
	for _, key := range []string{"id", "class"} {
		for _, e := range elements(doc, func(e *html.Node) bool {
			v, ok := attr(e, key)
			return ok && footerAttrRe.MatchString(v)
		}) {
			if !seen[e] {
				seen[e] = true
				out = append(out, e)
			}
		}
	}
	return out
}

func socialLinks(doc *html.Node) SocialLinks {
	var s SocialLinks
	for _, h := range anchorsWithHref(doc) {
		l := strings.ToLower(h)
		switch {
		case strings.Contains(l, "linkedin.com/company"):
			s.LinkedIn = h
		case strings.Contains(l, "linkedin.com/in/"):
			if !strings.Contains(strings.ToLower(s.LinkedIn), "linkedin.com/company") {
				s.LinkedIn = h
			}
		case strings.Contains(l, "twitter.com/") || strings.Contains(l, "x.com/"):
			s.Twitter = h
		case strings.Contains(l, "facebook.com/"):
			s.Facebook = h
		case strings.Contains(l, "instagram.com/"):
			s.Instagram = h
		}
	}
	return s
}

func firstMeta(doc *html.Node, key, val string) *html.Node {
	ms := elements(doc, func(e *html.Node) bool {
		if e.DataAtom != atom.Meta {
			return false
		}
		v, ok := attr(e, key)
		return ok && v == val
	})
	if len(ms) == 0 {
		return nil
	}
	return ms[0]
}

// Meta returns the page title (stripped, at most 1000 characters) and the
// meta description, falling back to og:description (at most 2000), as the
// browser service's page_meta does.
func Meta(src string) (title, description string) {
	doc := parseHTML(src)
	if ts := elements(doc, func(e *html.Node) bool { return e.DataAtom == atom.Title }); len(ts) > 0 {
		var parts []string
		for c := ts[0].FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.TextNode {
				if s := pyStrip(c.Data); s != "" {
					parts = append(parts, s)
				}
			}
		}
		title = truncRunes(strings.Join(parts, ""), 1000)
	}
	m := firstMeta(doc, "name", "description")
	if m == nil {
		m = firstMeta(doc, "property", "og:description")
	}
	if m != nil {
		c, _ := attr(m, "content")
		description = truncRunes(c, 2000)
	}
	return title, description
}

// Links returns the http(s) targets of the page's <a href> links resolved
// against base (Python urljoin semantics; <base href> is not applied, as in
// legacy), deduplicated in document order.
func Links(src, base string) []string {
	var out []string
	for _, h := range anchorsWithHref(parseHTML(src)) {
		u := urljoin(base, h)
		if s, _, ok := splitScheme(cleanURL(u)); ok && (s == "http" || s == "https") {
			out = append(out, u)
		}
	}
	return uniq(out)
}

// ── Blueprint V3 Discovery Foundation: Heading- & link-preserving cleaning ──

const DefaultCleanPageMaxChars = 12_000

// HeadingSection captures one <h1>..<h6> heading extracted from main content.
type HeadingSection struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
}

// InternalLink represents a normalized, boundary-checked internal link found on a page.
type InternalLink struct {
	URL      string       `json:"url"`
	Anchor   string       `json:"anchor"`
	Category PageCategory `json:"category"`
	Priority int          `json:"priority"`
	HostTier HostTier     `json:"host_tier"`
}

// CleanedPage holds heading-structured clean text, useful link context,
// normalized internal links, and a content hash for downstream intelligence.
type CleanedPage struct {
	URL           string           `json:"url"`
	Title         string           `json:"title"`
	MetaDesc      string           `json:"meta_description"`
	Headings      []HeadingSection `json:"headings"`
	CleanText     string           `json:"clean_text"`
	InternalLinks []InternalLink   `json:"internal_links"`
	ContentHash   uint64           `json:"content_hash"`
	Truncated     bool             `json:"truncated"`
}

var (
	consentAttrRe   = regexp.MustCompile(`(?i)\b(?:cookie|gdpr|consent|onetrust|cookiebot|cc-banner|cc-window|privacy-banner)\b`)
	dropHardSubtree = map[atom.Atom]bool{
		atom.Script: true, atom.Style: true, atom.Template: true,
		atom.Noscript: true, atom.Iframe: true, atom.Svg: true,
		atom.Rt: true, atom.Rp: true,
	}
	dropChromeSubtree = map[atom.Atom]bool{
		atom.Nav: true, atom.Footer: true, atom.Header: true,
	}
	blockBreakAtoms = map[atom.Atom]bool{
		atom.P: true, atom.Div: true, atom.Section: true, atom.Article: true,
		atom.Main: true, atom.Li: true, atom.Tr: true, atom.Br: true,
		atom.Blockquote: true, atom.Pre: true, atom.Dt: true, atom.Dd: true,
	}
)

func headingLevel(a atom.Atom) int {
	switch a {
	case atom.H1:
		return 1
	case atom.H2:
		return 2
	case atom.H3:
		return 3
	case atom.H4:
		return 4
	case atom.H5:
		return 5
	case atom.H6:
		return 6
	default:
		return 0
	}
}

func isConsentOverlay(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	// Never drop the whole <html> or <body> if a class happens to mention cookies.
	if n.DataAtom == atom.Html || n.DataAtom == atom.Body || n.DataAtom == atom.Main {
		return false
	}
	var isDialog bool
	var hint strings.Builder
	for _, a := range n.Attr {
		k := strings.ToLower(a.Key)
		switch k {
		case "role":
			if strings.EqualFold(a.Val, "dialog") || strings.EqualFold(a.Val, "alertdialog") {
				isDialog = true
			}
		case "id", "class", "aria-label":
			hint.WriteByte(' ')
			hint.WriteString(a.Val)
		}
	}
	s := hint.String()
	if s == "" {
		return false
	}
	if isDialog && consentAttrRe.MatchString(s) {
		return true
	}
	// Also match explicit cookie-banner IDs/classes (onetrust, cookiebot, gdpr, cookie-banner).
	low := strings.ToLower(s)
	return strings.Contains(low, "onetrust") || strings.Contains(low, "cookiebot") ||
		strings.Contains(low, "cookie-banner") || strings.Contains(low, "cookie_banner") ||
		strings.Contains(low, "gdpr-banner") || strings.Contains(low, "consent-banner") ||
		strings.Contains(low, "cc-banner")
}

func formatInlineLinkContext(anchor, resolvedURL, seedURL string) string {
	canon, parsed, ok := NormalizePageURL(resolvedURL)
	if !ok || IsExcludedCrawlPath(canon) || parsed == nil {
		return anchor
	}
	// Keep link context compact and high-signal: append (/path) for same-org
	// non-root links or (host/path) for informative external links.
	tier := ClassifyHostBoundary(canon, seedURL)
	if tier != HostExcluded {
		p := parsed.Path
		if p == "" || p == "/" {
			return anchor
		}
		if strings.Contains(strings.ToLower(anchor), strings.ToLower(p)) {
			return anchor
		}
		return anchor + " (" + p + ")"
	}
	// External link: include host + compact path for integration/partner/doc context.
	target := parsed.Hostname()
	if parsed.Path != "" && parsed.Path != "/" && len(parsed.Path) <= 48 {
		target += parsed.Path
	}
	if target == "" || strings.Contains(strings.ToLower(anchor), strings.ToLower(target)) {
		return anchor
	}
	return anchor + " (" + target + ")"
}

// ExtractCleanedPage parses rawHTML once and produces clean, heading-structured
// page text with inline link context, stripped nav/header/footer/cookie chrome,
// normalized internal links (including links found in nav/header/footer for
// discovery), and a 64-bit FNV-1a ContentHash for deduplication.
func ExtractCleanedPage(rawHTML, pageURL, seedURL string, maxChars int) CleanedPage {
	if maxChars <= 0 {
		maxChars = DefaultCleanPageMaxChars
	}
	if seedURL == "" {
		seedURL = pageURL
	}
	title, metaDesc := Meta(rawHTML)
	out := CleanedPage{
		URL:      pageURL,
		Title:    title,
		MetaDesc: metaDesc,
	}
	if strings.TrimSpace(rawHTML) == "" {
		return out
	}
	doc := parseHTML(rawHTML)

	// Pass 1: Collect normalized internal links across the full page (including
	// nav/header/footer so discovery finds /products, /services, /customers, etc.,
	// while still excluding script/style/consent overlays).
	linkIdx := map[string]int{}
	var collectLinks func(*html.Node)
	collectLinks = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if dropHardSubtree[n.DataAtom] || isConsentOverlay(n) {
				return
			}
			if n.DataAtom == atom.A {
				if href, ok := attr(n, "href"); ok {
					resolved := urljoin(pageURL, strings.TrimSpace(href))
					if canon, parsed, valid := NormalizePageURL(resolved); valid {
						tier := ClassifyHostBoundary(canon, seedURL)
						if tier != HostExcluded && !IsExcludedCrawlPath(canon) {
							anchor := cleanWhitespace(getText(n, " "))
							cat, prio := ClassifyPageURL(parsed, anchor, tier)
							il := InternalLink{
								URL:      canon,
								Anchor:   anchor,
								Category: cat,
								Priority: prio,
								HostTier: tier,
							}
							if idx, exists := linkIdx[canon]; exists {
								prev := out.InternalLinks[idx]
								if il.Priority > prev.Priority || (il.Priority == prev.Priority && prev.Anchor == "" && il.Anchor != "") {
									out.InternalLinks[idx] = il
								}
							} else {
								linkIdx[canon] = len(out.InternalLinks)
								out.InternalLinks = append(out.InternalLinks, il)
							}
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			collectLinks(c)
		}
	}
	collectLinks(doc)

	// Pass 2: Extract structured main content preserving <h1>..<h6> hierarchy
	// and useful inline link context while dropping nav/header/footer/overlays.
	var lines []string
	var curLine strings.Builder
	flushLine := func() {
		if s := cleanWhitespace(curLine.String()); s != "" {
			lines = append(lines, s)
		}
		curLine.Reset()
	}

	var walkContent func(*html.Node)
	walkContent = func(n *html.Node) {
		switch n.Type {
		case html.CommentNode, html.DoctypeNode:
			return
		case html.TextNode:
			if t := cleanWhitespace(n.Data); t != "" {
				if curLine.Len() > 0 {
					curLine.WriteByte(' ')
				}
				curLine.WriteString(t)
			}
			return
		case html.ElementNode:
			if dropHardSubtree[n.DataAtom] || dropChromeSubtree[n.DataAtom] || n.DataAtom == atom.Head || isConsentOverlay(n) {
				return
			}
			if lvl := headingLevel(n.DataAtom); lvl > 0 {
				flushLine()
				if htxt := cleanWhitespace(getText(n, " ")); htxt != "" {
					out.Headings = append(out.Headings, HeadingSection{Level: lvl, Text: htxt})
					lines = append(lines, strings.Repeat("#", lvl)+" "+htxt)
				}
				return
			}
			if n.DataAtom == atom.A {
				anchor := cleanWhitespace(getText(n, " "))
				if anchor != "" {
					if href, ok := attr(n, "href"); ok && strings.TrimSpace(href) != "" {
						resolved := urljoin(pageURL, strings.TrimSpace(href))
						anchor = formatInlineLinkContext(anchor, resolved, seedURL)
					}
					if curLine.Len() > 0 {
						curLine.WriteByte(' ')
					}
					curLine.WriteString(anchor)
				}
				return
			}
			isBlock := blockBreakAtoms[n.DataAtom]
			if isBlock {
				flushLine()
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walkContent(c)
			}
			if isBlock {
				flushLine()
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walkContent(c)
		}
	}
	walkContent(doc)
	flushLine()

	clean := strings.Join(lines, "\n")
	if utf8.RuneCountInString(clean) > maxChars {
		out.Truncated = true
		clean = truncRunes(clean, maxChars)
	}
	out.CleanText = clean

	if norm := strings.ToLower(cleanWhitespace(clean)); norm != "" {
		h := fnv.New64a()
		_, _ = h.Write([]byte(norm))
		out.ContentHash = h.Sum64()
	}
	return out
}
