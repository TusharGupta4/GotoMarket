package leadweb

import (
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// PageIdentity holds extracted identity signals from an HTML document for
// verifying that a candidate website matches an entity's name and profile criteria.
type PageIdentity struct {
	Title       string
	Description string
	SiteName    string
	OgTitle     string
	H1          string
	OrgName     string
	PlainText   string
}

// ExtractPageIdentity extracts structured identity signals (title, og tags, H1,
// JSON-LD organization name, and truncated visible text) from raw HTML.
func ExtractPageIdentity(src string) PageIdentity {
	if strings.TrimSpace(src) == "" {
		return PageIdentity{}
	}
	title, desc := Meta(src)
	id := PageIdentity{
		Title:       title,
		Description: desc,
	}
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return id
	}
	var textParts []string
	textLen := 0
	var walk func(n *html.Node, skipText bool)
	walk = func(n *html.Node, skipText bool) {
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Script, atom.Style, atom.Noscript, atom.Svg:
				if n.DataAtom == atom.Script && strings.EqualFold(nodeAttr(n, "type"), "application/ld+json") {
					if name := extractJSONLDOrgName(nodeText(n)); name != "" && id.OrgName == "" {
						id.OrgName = name
					}
				}
				return
			case atom.Meta:
				prop := strings.ToLower(nodeAttr(n, "property"))
				nameAttr := strings.ToLower(nodeAttr(n, "name"))
				content := strings.TrimSpace(nodeAttr(n, "content"))
				if content != "" {
					switch {
					case prop == "og:site_name" && id.SiteName == "":
						id.SiteName = content
					case prop == "og:title" && id.OgTitle == "":
						id.OgTitle = content
					case nameAttr == "application-name" && id.SiteName == "":
						id.SiteName = content
					}
				}
			case atom.H1:
				if id.H1 == "" {
					if t := cleanWhitespace(nodeText(n)); t != "" {
						id.H1 = t
					}
				}
			}
		} else if n.Type == html.TextNode && !skipText && textLen < 10000 {
			if t := cleanWhitespace(n.Data); t != "" {
				textParts = append(textParts, t)
				textLen += len(t) + 1
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, skipText)
		}
	}
	walk(doc, false)
	id.PlainText = strings.Join(textParts, " ")
	return id
}

func nodeAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
			b.WriteByte(' ')
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func cleanWhitespace(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func extractJSONLDOrgName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var obj any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return ""
	}
	return findOrgNameInJSONLD(obj)
}

func findOrgNameInJSONLD(v any) string {
	switch val := v.(type) {
	case []any:
		for _, item := range val {
			if name := findOrgNameInJSONLD(item); name != "" {
				return name
			}
		}
	case map[string]any:
		if g, ok := val["@graph"]; ok {
			if name := findOrgNameInJSONLD(g); name != "" {
				return name
			}
		}
		typ := strings.ToLower(stringifyAny(val["@type"]))
		if strings.Contains(typ, "organization") || strings.Contains(typ, "corporation") ||
			strings.Contains(typ, "localbusiness") || strings.Contains(typ, "college") ||
			strings.Contains(typ, "university") || strings.Contains(typ, "school") {
			if name, _ := val["name"].(string); strings.TrimSpace(name) != "" {
				return cleanWhitespace(name)
			}
		}
	}
	return ""
}

func stringifyAny(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var out []string
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return strings.Join(out, " ")
	}
	return ""
}

var platformAndDirectoryDomains = []string{
	"linkedin.com", "justdial.com", "indiamart.com", "sulekha.com",
	"tradeindia.com", "exportersindia.com", "urbanpro.com", "dial4trade.com",
	"grotal.com", "fundoodata.com", "freelistingindia.com", "nasscom.in",
	"glassdoor.com", "glassdoor.co.in", "ambitionbox.com",
	"indeed.com", "indeed.co.in", "naukri.com", "foundit.in", "shine.com", "timesjobs.com",
	"cutshort.io", "apnajob.in", "apna.co", "instahyre.com", "hirist.tech", "iimjobs.com", "monsterindia.com",
	"ziprecruiter.com", "simplyhired.com", "careerbuilder.com", "workable.com", "greenhouse.io",
	"lever.co", "ashbyhq.com", "breezy.hr", "smartrecruiters.com", "icims.com", "myworkdayjobs.com",
	"jobvite.com", "bamboohr.com",
	"easyleadz.com", "tracxn.com", "zaubacorp.com", "tofler.in", "crunchbase.com", "pitchbook.com",
	"wikidata.org", "capterra.com", "g2.com", "trustpilot.com", "getapp.com", "softwareadvice.com",
	"saashub.com", "stackshare.io", "alternativeto.net", "sourceforge.net", "appsumo.com",
	"saasworthy.com", "crozdesk.com", "producthunt.com", "failory.com", "betalist.com",
	"seedtable.com", "upforge.org", "timesofstartups.com", "startupranking.com", "startupblink.com",
	"growthlist.co", "ycombinator.com", "builtin.com", "builtinnyc.com", "builtinsf.com",
	"builtinchicago.com", "builtinaustin.com", "builtinboston.com", "builtinla.com", "builtinseattle.com",
	"startupindia.gov.in", "indiaai.gov.in", "dealroom.co", "cbinsights.com",
	"signalhire.com", "rocketreach.co", "apollo.io", "lusha.com", "zoominfo.com", "hunter.io", "snov.io", "clearbit.com",
	"brownbook.net", "yellowpages.in", "yellowpages.com", "asklaila.com", "mouthshut.com", "quikr.com", "olx.in",
	"manta.com", "dnb.com", "opencorporates.com", "companieshouse.gov.uk", "kompass.com",
	"europages.co.uk", "europages.com", "thomasnet.com", "hotfrog.com", "foursquare.com", "cylex.us.com", "bbb.org", "yelp.com",
	"wikipedia.org", "reddit.com", "quora.com", "medium.com", "substack.com",
	"clutch.co", "goodfirms.co", "softwaresuggest.com", "techbehemoths.com",
	"economictimes.com", "indiatimes.com", "thehindubusinessline.com", "livemint.com", "business-standard.com",
	"yourstory.com", "inc42.com", "entrackr.com", "vccircle.com", "techcrunch.com", "forbes.com",
	"bloomberg.com", "reuters.com", "cnbc.com", "businessinsider.com", "venturebeat.com",
	"sifted.eu", "eu-startups.com", "tech.eu", "uktech.news",
	"collegedunia.com", "educationdunia.com", "collegedekho.com", "careers360.com",
	"shiksha.com", "getmyuni.com", "collegepravesh.com", "targetadmission.com",
	"zollege.in", "leverageedu.com", "yocket.com", "upgrad.com", "coursera.org", "udemy.com", "edx.org",
	"findmycollege.com", "collegepune.com", "vidyavision.com", "collegesearch.in",
	"aglasem.com", "indiastudychannel.com", "minglebox.com", "collegedisha.com",
	"admission24.com", "sarvgyan.com", "eduvidya.com", "careermantra.net",
	"studyguideindia.com", "highereducationdigest.com", "jagranjosh.com", "embibe.com",
	"mycollegebuddy.com", "admissionjankari.com", "way2college.com", "ibef.org",
	"topuniversities.com", "timeshighereducation.com", "edurank.org", "unirank.org", "4icu.org", "webometrics.info",
	"angel.co", "wellfound.com", "openvc.app", "signal.nfx.com", "vcsheet.com", "f6s.com",
}

var multiPartSuffixes = map[string]bool{
	"ac.in": true, "edu.in": true, "gov.in": true, "res.in": true, "co.in": true, "org.in": true, "net.in": true, "ernet.in": true,
	"ac.uk": true, "co.uk": true, "org.uk": true, "gov.uk": true, "me.uk": true, "net.uk": true, "ltd.uk": true,
	"edu.au": true, "com.au": true, "net.au": true, "org.au": true,
	"edu.sg": true, "com.sg": true, "co.nz": true, "co.za": true, "com.br": true, "com.hk": true,
}

var freeWebmailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "yahoo.com": true, "yahoo.co.in": true, "yahoo.in": true,
	"outlook.com": true, "hotmail.com": true, "live.com": true, "msn.com": true,
	"rediffmail.com": true, "rediff.com": true, "aol.com": true, "icloud.com": true, "me.com": true,
	"protonmail.com": true, "proton.me": true, "zoho.com": true, "yandex.com": true, "gmx.com": true, "mail.com": true,
}

// ExtractHostDomain parses a raw URL or hostname and returns its lowercased host without "www." or port.
func ExtractHostDomain(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	h = strings.TrimPrefix(h, "www.")
	return h
}

// RegistrableDomain reduces subdomains (including multi-part SLDs like ac.in, co.uk, co.in)
// to their organizational root domain.
func RegistrableDomain(domain string) string {
	d := ExtractHostDomain(domain)
	if d == "" {
		return ""
	}
	parts := strings.Split(d, ".")
	if len(parts) <= 2 {
		return d
	}
	tail2 := parts[len(parts)-2] + "." + parts[len(parts)-1]
	if multiPartSuffixes[tail2] && len(parts) >= 3 {
		return parts[len(parts)-3] + "." + tail2
	}
	return tail2
}

// IsPlatformOrDirectoryDomain reports whether a host is a social site, directory, aggregator,
// review site, job portal, or database portal rather than an organization's own official site.
func IsPlatformOrDirectoryDomain(rawURLOrDomain string) bool {
	dom := ExtractHostDomain(rawURLOrDomain)
	if dom == "" {
		return false
	}
	if IsSkipDomain(dom) {
		return true
	}
	for _, d := range platformAndDirectoryDomains {
		if dom == d || strings.HasSuffix(dom, "."+d) {
			return true
		}
	}
	return false
}

// MatchesDomainList checks if rawURLOrDomain matches any entry (or subdomain) in list.
func MatchesDomainList(rawURLOrDomain string, domains []string) bool {
	dom := ExtractHostDomain(rawURLOrDomain)
	if dom == "" {
		return false
	}
	for _, blocked := range domains {
		b := strings.ToLower(strings.TrimSpace(blocked))
		if b == "" {
			continue
		}
		if dom == b || strings.HasSuffix(dom, "."+b) {
			return true
		}
	}
	return false
}

// IsFreeWebmailDomain reports whether a domain is a consumer webmail provider.
func IsFreeWebmailDomain(dom string) bool {
	return freeWebmailDomains[strings.ToLower(strings.TrimPrefix(strings.TrimSpace(dom), "www."))]
}

// SameOrganizationDomain reports whether two domains belong to the same organizational domain family.
func SameOrganizationDomain(a, b string) bool {
	ra := RegistrableDomain(a)
	rb := RegistrableDomain(b)
	if ra == "" || rb == "" {
		return false
	}
	return ra == rb || strings.HasSuffix(ra, "."+rb) || strings.HasSuffix(rb, "."+ra)
}

var genericSystemLocalPrefixes = []string{
	"covid", "corona", "antiragging", "anti-ragging", "grievance", "helpline", "helpdesk",
	"rti", "webmaster", "postmaster", "hostmaster", "mailer-daemon", "noreply", "no-reply",
	"donotreply", "do-not-reply", "unsubscribe", "privacy", "abuse", "security",
	"example", "test", "demo", "sample", "someone", "yourname", "youremail",
}

// IsGenericSystemEmail detects non-contact system addresses, test placeholders, pandemic helpdesks,
// and platform/directory email domains.
func IsGenericSystemEmail(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	at := strings.IndexByte(e, '@')
	if at <= 0 || at == len(e)-1 {
		return true
	}
	local := e[:at]
	dom := e[at+1:]
	if dom == "" || !strings.Contains(dom, ".") {
		return true
	}
	if IsPlatformOrDirectoryDomain(dom) {
		return true
	}
	for _, p := range genericSystemLocalPrefixes {
		if local == p || strings.HasPrefix(local, p+".") || strings.HasPrefix(local, p+"_") ||
			strings.HasPrefix(local, p+"-") || strings.Contains(local, "covid") || strings.Contains(local, "corona") {
			return true
		}
	}
	return false
}

// SelectBestDomainEmail selects the highest-priority valid contact email for an organization,
// preferring addresses on the organization's own domain and ranked by preferredPrefixes.
func SelectBestDomainEmail(emails []string, siteDom string, preferredPrefixes []string, allowFreeWebmail bool) string {
	best := ""
	bestRank := -1
	for _, raw := range emails {
		e := strings.ToLower(strings.TrimSpace(raw))
		if IsGenericSystemEmail(e) {
			continue
		}
		at := strings.IndexByte(e, '@')
		local, dom := e[:at], e[at+1:]
		if !allowFreeWebmail && IsFreeWebmailDomain(dom) {
			continue
		}
		rank := 0
		if siteDom != "" {
			if SameOrganizationDomain(dom, siteDom) {
				rank += 100
			} else {
				continue
			}
		} else if !IsFreeWebmailDomain(dom) {
			rank += 40
		}
		for i, pref := range preferredPrefixes {
			if local == pref || strings.HasPrefix(local, pref+".") || strings.HasPrefix(local, pref+"_") || strings.HasPrefix(local, pref+"-") {
				rank += 50 - i
				break
			}
		}
		if rank > bestRank {
			bestRank = rank
			best = e
		}
	}
	return best
}

var (
	reGenericParkedOrError   = regexp.MustCompile(`(?i)(domain\s+(is\s+)?for\s+sale|buy\s+this\s+domain|404\s+not\s+found|page\s+not\s+found|403\s+forbidden|access\s+denied|under\s+construction|coming\s+soon|parked\s+domain|site\s+not\s+configured|just\s+a\s+moment\.\.\.|attention\s+required!\s*\|\s*cloudflare)`)
	reEditorialOrListingPage = regexp.MustCompile(`(?i)(?:^(?:top|best|list\s+of)\s+\d*\s*|\b\d+\s+(?:best|top|startup|saas|ai|tech)\s+(?:jobs?|vacancies|companies|concepts|startups)|\bjob\s+vacancies\b|\bjob\s+posting\s+website\b|\bfree\s+listing\b|\bcompare\s+pricing\s+and\s+reviews\b|\bdirectory\s+of\s+(?:companies|startups|firms)|\braises?\s+\$?\d|\bfunding\s+(?:news|round|story)\b|\bbreaking\b)`)
	reCareersOrJobPageTitle  = regexp.MustCompile(`(?i)(?:^(?:careers?|jobs?|openings?|we're\s+hiring|we\s+are\s+hiring)(?:\s|$)|(?:careers?|jobs?)\s+(?:at|with|·|-|:)|join\s+our\s+team|open\s+positions|current\s+openings)`)
	reInvestorPageArtifact   = regexp.MustCompile(`(?i)(?:^(?:submit\s+)?pitch(?:\s+deck)?$|^invest(?:ment)?\s+thesis$|^our\s+portfolio$|^portfolio\s+companies$|^dealflow$|^lp\s+login$|^apply\s+for\s+funding$)`)
	reServiceCategoryPage    = regexp.MustCompile(`(?i)^(?:software|web|mobile|cloud|ai|ml|it|digital)?\s*(?:development|design|engineering|consulting|staffing|recruitment)?\s*(?:services|solutions|companies|providers|agencies)(?:\s+in\s+[a-z\s]+)?$`)
	reBareHostLikeName       = regexp.MustCompile(`(?i)^(?:https?://)?(?:[a-z0-9-]+\.)+(?:com|org|net|in|co|io|ai|gov|edu)(?:/.*)?$`)
	rePitchPath              = regexp.MustCompile(`(?i)/pitch(?:/|$|\?)`)
	genericIdentityStops     = map[string]bool{
		"of": true, "in": true, "at": true, "for": true, "and": true, "the": true, "to": true, "on": true, "with": true, "by": true,
		"a": true, "an": true, "or": true, "from": true,
		"co": true, "ltd": true, "pvt": true, "private": true, "limited": true, "llp": true, "inc": true, "corp": true, "group": true,
		"company": true, "companies": true, "services": true, "solutions": true, "systems": true, "technologies": true, "technology": true,
		"software": true, "saas": true, "ai": true, "ml": true, "crm": true, "erp": true, "analytics": true,
		"logistics": true, "freight": true, "cybersecurity": true, "cyber": true, "security": true, "infosec": true,
		"healthcare": true, "healthtech": true, "fintech": true, "edtech": true,
		"staffing": true, "recruitment": true, "recruiting": true, "consulting": true, "consultancy": true, "consultants": true,
		"ventures": true, "venture": true, "capital": true, "partners": true, "fund": true, "funds": true, "management": true,
		"college": true, "colleges": true, "university": true, "universities": true, "institute": true, "institutes": true,
		"institution": true, "institutions": true, "academy": true, "school": true, "schools": true, "campus": true,
		"india": true, "usa": true, "uk": true, "global": true, "international": true,
		"pune": true, "mumbai": true, "delhi": true, "bangalore": true, "bengaluru": true, "hyderabad": true, "chennai": true,
	}
)

// EntityTokens extracts distinctive lowercased alphanumeric tokens from an organization name.
func EntityTokens(name string, extraStops map[string]bool) []string {
	name = StripInstitutionalDescriptors(name)
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := strings.ToLower(cur.String())
		cur.Reset()
		if len(tok) >= 2 && !genericIdentityStops[tok] && !(extraStops != nil && extraStops[tok]) && !isAllDigits(tok) {
			if !slices.Contains(out, tok) {
				out = append(out, tok)
			}
		}
	}
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

// AcronymOf computes initials of significant words in a name (at least 3 letters).
func AcronymOf(name string) string {
	name = StripInstitutionalDescriptors(name)
	var b, cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		w := strings.ToLower(cur.String())
		cur.Reset()
		switch w {
		case "of", "and", "the", "in", "for", "at", "to", "on", "a", "an", "dr", "be":
			return
		}
		b.WriteByte(w[0])
	}
	for _, r := range name {
		if unicode.IsLetter(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	if b.Len() >= 3 {
		return b.String()
	}
	return ""
}

func containsWord(hay, word string) bool {
	if hay == "" || word == "" {
		return false
	}
	for _, f := range strings.FieldsFunc(hay, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if f == word {
			return true
		}
	}
	return false
}

// ContainsTokenBoundary reports whether tok occurs in hay on alphanumeric word
// boundaries for short tokens (preventing "ai" matching "retail" or "email").
func ContainsTokenBoundary(hay, tok string) bool {
	h := strings.ToLower(strings.TrimSpace(hay))
	k := strings.ToLower(strings.TrimSpace(tok))
	if h == "" || k == "" {
		return false
	}
	if len(k) <= 4 && !strings.ContainsAny(k, " -./") {
		return containsWord(h, k)
	}
	return strings.Contains(h, k)
}

var platformNameSet = func() map[string]bool {
	m := map[string]bool{
		"seedtable": true, "upforge": true, "inc42": true, "timesofstartups": true,
		"ycombinator": true, "indiaai": true, "cutshort": true, "apnajob": true,
		"yourstory": true, "entrackr": true, "vccircle": true, "techcrunch": true,
		"thehindubusinessline": true, "economictimes": true, "livemint": true,
		"businessstandard": true, "dealroom": true, "cbinsights": true, "tracxn": true,
		"tofler": true, "zaubacorp": true, "indiamart": true, "exportersindia": true,
		"tradeindia": true, "dial4trade": true, "grotal": true, "justdial": true,
		"sulekha": true, "shine": true, "naukri": true, "foundit": true, "indeed": true,
		"glassdoor": true, "ambitionbox": true, "clutch": true, "goodfirms": true,
		"capterra": true, "g2": true, "trustpilot": true, "producthunt": true,
		"saashub": true, "alternativeto": true, "softwaresuggest": true,
		"crunchbase": true, "wellfound": true, "angellist": true, "signalhire": true,
		"rocketreach": true, "zoominfo": true, "apollo": true, "lusha": true,
		"fundoodata": true, "freelistingindia": true, "startupindia": true,
		"instahyre": true, "hirist": true, "iimjobs": true, "ziprecruiter": true,
	}
	for _, d := range platformAndDirectoryDomains {
		if base := strings.Split(d, ".")[0]; len(base) >= 3 {
			m[base] = true
		}
	}
	return m
}()

// IsPlatformOrDirectoryName reports whether a candidate title is merely the brand name
// or hostname of a known directory, aggregator, job portal, or media publisher.
func IsPlatformOrDirectoryName(name string) bool {
	s := strings.TrimSpace(strings.ToLower(name))
	if s == "" {
		return false
	}
	if reBareHostLikeName.MatchString(s) {
		return true
	}
	collapsed := strings.NewReplacer(" ", "", "-", "", "_", "", ".", "").Replace(s)
	return platformNameSet[collapsed]
}

// IsGovOrAcademicDomain reports whether a domain uses a government or academic suffix
// (e.g. .gov, .gov.in, .nic.in, .ac.in, .edu), useful for filtering off-target portals
// out of commercial company searches while preserving educational institution searches.
func IsGovOrAcademicDomain(rawURLOrDomain string) bool {
	dom := ExtractHostDomain(rawURLOrDomain)
	if dom == "" {
		return false
	}
	for _, suf := range []string{".gov", ".gov.in", ".nic.in", ".gov.uk", ".gov.au", ".ac.in", ".edu", ".edu.in", ".edu.au", ".ac.uk", ".edu.sg", ".res.in"} {
		if strings.HasSuffix(dom, suf) {
			return true
		}
	}
	return false
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return s != ""
}

// VerifyWebsiteIdentity checks generically that a fetched webpage is reachable, non-parked,
// not on a platform/directory/excluded host, and matches the candidate entity's identity tokens
// or acronym in title/metadata/headings/About-Contact focus — never body-only mentions.
// Returns ok=false and reason ("website_unfetched", "website_name_mismatch", etc.) otherwise.
func VerifyWebsiteIdentity(company, website string, id PageIdentity, excludedDomains []string, extraStops map[string]bool) (bool, string) {
	dom := ExtractHostDomain(website)
	if dom == "" {
		return false, "missing_website"
	}
	// Malformed institutional lookalikes (unipuneac.in ≈ unipune.ac.in): never treat as official.
	// Callers may surface the suggested official host as a review hint; we do not rewrite here.
	if lookalike, _, reason := LookalikeInstitutionDomain(website); lookalike {
		return false, reason
	}
	if MatchesDomainList(dom, excludedDomains) {
		return false, "excluded_domain"
	}
	if IsPlatformOrDirectoryDomain(dom) {
		return false, "directory_or_platform_domain"
	}
	if LooksLikeListingPage(website, id) {
		return false, "website_listing_or_directory_page"
	}
	hasHTML := cleanWhitespace(id.Title+id.OgTitle+id.SiteName+id.H1+id.OrgName+id.PlainText) != ""
	if !hasHTML {
		return false, "website_unfetched"
	}
	headLower := strings.ToLower(id.Title + " " + id.OgTitle + " " + id.SiteName + " " + id.H1 + " " + id.OrgName)
	if reGenericParkedOrError.MatchString(headLower) {
		return false, "website_unreachable_or_parked"
	}
	titleOnlyLower := strings.ToLower(strings.TrimSpace(id.Title))
	if id.OrgName == "" {
		switch {
		case reEditorialOrListingPage.MatchString(titleOnlyLower):
			return false, "website_directory_or_article_page"
		case reCareersOrJobPageTitle.MatchString(titleOnlyLower):
			return false, "website_careers_or_job_page"
		case reInvestorPageArtifact.MatchString(titleOnlyLower):
			return false, "website_investor_page_artifact"
		case reServiceCategoryPage.MatchString(titleOnlyLower):
			return false, "website_service_category_page"
		}
	}
	if rePitchPath.MatchString(website) && id.OrgName == "" && id.SiteName == "" &&
		(reInvestorPageArtifact.MatchString(titleOnlyLower) || titleOnlyLower == "" || strings.Contains(titleOnlyLower, "pitch")) {
		return false, "website_pitch_path_artifact"
	}
	bodyLower := strings.ToLower(headLower + " " + id.Description + " " + id.PlainText)
	domLabel := strings.ToLower(strings.Split(RegistrableDomain(dom), ".")[0])

	// Strong identity focus: structured name, head tags, domain label, About/Contact window.
	// Meta description and full-page body alone never establish an official website —
	// listing pages often mention the org in description/body without being canonical.
	identityFocus := headLower
	if id.OrgName != "" {
		identityFocus = strings.ToLower(id.OrgName + " " + id.SiteName + " " + domLabel)
	}
	strongFocus := strings.ToLower(identityFocus + " " + aboutContactFocus(id.PlainText))

	tokens := EntityTokens(company, extraStops)
	acronym := AcronymOf(company)
	matchedStrong := 0
	matchedBodyOnly := 0
	for _, tok := range tokens {
		if len(tok) < 3 {
			if len(tok) == 2 && (containsWord(identityFocus, tok) || containsWord(headLower, tok) || (len(tokens) == 1 && strings.HasPrefix(domLabel, tok))) {
				matchedStrong++
			}
			continue
		}
		// Short tokens must not substring-match inside longer labels ("iit" inside "iiitp"),
		// but may prefix-match concatenated brands ("mit" → "mitwpu").
		inDomain := false
		if len(tok) <= 4 {
			inDomain = domLabel == tok || strings.HasPrefix(domLabel, tok)
		} else {
			inDomain = strings.Contains(domLabel, tok)
		}
		inStrong := inDomain || ContainsTokenBoundary(identityFocus, tok) || ContainsTokenBoundary(strongFocus, tok)
		if !inStrong && len(tok) > 4 {
			inStrong = strings.Contains(identityFocus, tok)
		}
		inBody := strings.Contains(bodyLower, tok)
		if inStrong {
			matchedStrong++
		} else if inBody {
			matchedBodyOnly++
		}
	}
	// Acronym matches: exact label, domain prefix, or word-boundary in head — never
	// mid-string "iit" inside "iiitp" (Contains would false-positive).
	acronymMatch := acronym != "" && (domLabel == acronym || strings.HasPrefix(domLabel, acronym) ||
		ContainsTokenBoundary(identityFocus, acronym) || ContainsTokenBoundary(headLower, acronym))
	// Soft academic acronym typo (HSCU vs hsncu) — only on official institution domains.
	softAcronym := SoftAcronymDomainMatch(company, website)
	if softAcronym && !acronymMatch {
		acronymMatch = true
	}
	if len(tokens) > 0 && matchedStrong == 0 && !acronymMatch {
		if matchedBodyOnly > 0 {
			return false, "website_body_only_mention"
		}
		return false, "website_name_mismatch"
	}
	if len(tokens) == 0 {
		compLow := strings.ToLower(cleanWhitespace(company))
		if !strings.Contains(strongFocus, compLow) && !strings.Contains(identityFocus, compLow) && !acronymMatch {
			if strings.Contains(bodyLower, compLow) {
				return false, "website_body_only_mention"
			}
			return false, "website_name_mismatch"
		}
	}
	return true, ""
}

// ContactEmailOwnedBySite reports whether an email belongs to the same organization as siteDom.
// Regional local-part prefixes (india@, asia@, europe@) on the org domain are treated as owned.
func ContactEmailOwnedBySite(email, siteDom string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	at := strings.IndexByte(e, '@')
	if at <= 0 || at == len(e)-1 {
		return false
	}
	if IsGenericSystemEmail(e) || IsPlatformOrDirectoryDomain(e[at+1:]) {
		return false
	}
	return SameOrganizationDomain(e[at+1:], siteDom)
}

// CollapseRepeatedPipeName collapses identical pipe-separated segments
// (e.g. "Pillai University | Pillai University" -> "Pillai University") while
// preserving distinct segments.
func CollapseRepeatedPipeName(s string) string {
	if !strings.Contains(s, "|") {
		return s
	}
	parts := strings.Split(s, "|")
	var nonEmpty []string
	for _, p := range parts {
		if t := cleanWhitespace(p); t != "" {
			nonEmpty = append(nonEmpty, t)
		}
	}
	if len(nonEmpty) <= 1 {
		return s
	}
	first := nonEmpty[0]
	for _, p := range nonEmpty[1:] {
		if !strings.EqualFold(first, p) {
			return s
		}
	}
	return first
}

// CleanTitleSegment strips trailing punctuation and boilerplate title prefixes/suffixes
// observed on directories, review platforms, and company homepages.
func CleanTitleSegment(raw string) string {
	s := html.UnescapeString(raw)
	s = cleanWhitespace(s)
	s = strings.TrimRight(s, " ,;:|/-–—")
	s = CollapseRepeatedPipeName(s)
	return cleanWhitespace(s)
}
