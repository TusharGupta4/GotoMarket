package collect

import (
	"context"
	"html"
	"strconv"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// The JobRunner helpers (job_runner.py), byte-for-byte on the recorded vectors.

// targetCities is ICP["target_cities"] (leadgen/config.py), the first source of _extract_city.
var targetCities = []string{"Bangalore", "Mumbai", "Delhi", "Hyderabad", "Pune", "Chennai", "Noida", "Gurgaon",
	"Kolkata", "Ahmedabad"}

var fallbackCities = []struct{ key, val string }{
	{"bangalore", "Bangalore"}, {"mumbai", "Mumbai"}, {"delhi", "Delhi"}, {"hyderabad", "Hyderabad"},
	{"pune", "Pune"}, {"chennai", "Chennai"}, {"kolkata", "Kolkata"}, {"noida", "Noida"}, {"gurgaon", "Gurgaon"},
	{"ahmedabad", "Ahmedabad"}, {"bengaluru", "Bangalore"}, {"gurugram", "Gurgaon"},
}

var locationCities = []string{"bangalore", "mumbai", "delhi", "hyderabad", "pune", "chennai", "kolkata", "noida",
	"gurgaon", "ahmedabad", "bengaluru", "gurugram"}

// ExtractCity is _extract_city: the first ICP target city contained in the query (case-insensitive),
// else the fallback map, else "".
func ExtractCity(query string) string {
	low := pyLower(query)
	for _, c := range targetCities {
		if strings.Contains(low, pyLower(c)) {
			return c
		}
	}
	for _, kv := range fallbackCities {
		if strings.Contains(low, kv.key) {
			return kv.val
		}
	}
	return ""
}

// IsLocationQuery is _is_location_query.
func IsLocationQuery(query string) bool {
	low := pyLower(query)
	for _, c := range targetCities {
		if strings.Contains(low, pyLower(c)) {
			return true
		}
	}
	for _, c := range locationCities {
		if strings.Contains(low, c) {
			return true
		}
	}
	return false
}

var (
	indianCities = []string{"mumbai", "delhi", "bangalore", "bengaluru", "hyderabad", "chennai", "kolkata", "pune",
		"ahmedabad", "jaipur", "lucknow", "kanpur", "nagpur", "indore", "thane", "bhopal", "visakhapatnam", "patna",
		"vadodara", "ghaziabad", "ludhiana", "agra", "nashik", "faridabad", "meerut", "rajkot", "varanasi", "srinagar",
		"noida", "gurgaon", "gurugram", "coimbatore", "kochi", "chandigarh", "mysore", "mysuru", "surat", "ranchi",
		"bhubaneswar", "tiruchirappalli", "trivandrum", "thiruvananthapuram", "salem", "hubli", "mangalore"}
	indianKeywords = []string{"india", "indian", "pvt ltd", "private limited", "nse", "bse"}
	usCities       = []string{"new york", "los angeles", "chicago", "houston", "phoenix", "philadelphia", "san antonio",
		"san diego", "dallas", "san jose", "austin", "seattle", "denver", "boston", "nashville", "portland",
		"las vegas", "atlanta", "miami", "san francisco", "charlotte", "minneapolis", "louisville", "des moines", "oklahoma city"}
	euKeywords = []string{"london", "berlin", "paris", "amsterdam", "munich", "barcelona", "europe", "uk", "germany",
		"france"}
)

func anyIn(text string, subs []string) bool {
	for _, s := range subs {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// DetectRegion is _detect_region (substring matches, so "uk" also hits "Sukhumvit": legacy).
func DetectRegion(query, city string) string {
	text := pyLower(query + " " + city)
	switch {
	case anyIn(text, indianCities) || anyIn(text, indianKeywords):
		return "india"
	case anyIn(text, usCities) || strings.Contains(text, "usa") || strings.Contains(text, "united states"):
		return "us"
	case anyIn(text, euKeywords):
		return "eu"
	}
	return "global"
}

var sizeRe = mustRx(`(?i)(\d[\d,]+)\s*(?:employees|people|staff|workers)`)

// sizeBucket is the shared 1-50 / 51-200 / 201-500 / 500+ bucketing.
func sizeBucket(digits string) string {
	n, err := strconv.Atoi(strings.ReplaceAll(digits, ",", ""))
	if err != nil {
		return "500+" // an int() too large for Go is "500+" in Python as well
	}
	switch {
	case n < 50:
		return "1-50"
	case n < 200:
		return "51-200"
	case n < 500:
		return "201-500"
	}
	return "500+"
}

// ExtractSize is _extract_size.
func ExtractSize(text string) string {
	if m := sizeRe.FindFolded(text); m != nil {
		return sizeBucket(m[1])
	}
	return ""
}

// ExpandQuery is _expand_query: up to four search variations of the query.
func ExpandQuery(query string) []string {
	return ExpandQueryForProfile(query, nil)
}

// ExpandQueryForProfile generates targeted discovery variations tailored to a SearchProfile
// while preserving exact legacy non-profile behavior for recorded vector tests.
func ExpandQueryForProfile(query string, p *searchprofile.SearchProfile) []string {
	if p != nil && !p.IsLegacyDefault {
		city := ""
		if len(p.Geography.Cities) > 0 {
			city = p.Geography.Cities[0]
		} else {
			city = ExtractCity(query)
		}
		geoToken := ""
		switch {
		case city != "":
			geoToken = city
		case len(p.Geography.Countries) > 0:
			geoToken = p.Geography.Countries[0]
		case strings.EqualFold(p.Geography.Region, "eu"):
			geoToken = "Europe"
		case strings.EqualFold(p.Geography.Region, "us"):
			geoToken = "United States"
		case strings.EqualFold(p.Geography.Region, "uk"):
			geoToken = "United Kingdom"
		case strings.EqualFold(p.Geography.Region, "global"):
			geoToken = ""
		default:
			geoToken = cityDefault()
		}
		withGeo := func(prefix string) string {
			if geoToken == "" {
				return pyStrip(prefix)
			}
			return pyStrip(prefix + " " + geoToken)
		}
		cq := or(p.ConciseQuery, query)
		if p.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution {
			cBase := pyStrip(strings.ReplaceAll(pyLower(cq), pyLower(geoToken), ""))
			if cBase == "" {
				cBase = "engineering colleges universities"
			}
			if city == "" && strings.EqualFold(geoToken, "India") {
				return []string{
					cq,
					withGeo("deemed private universities colleges"),
					"site:.ac.in OR site:.edu.in universities colleges Delhi",
					"site:.ac.in OR site:.edu.in universities colleges Bangalore",
					"site:.ac.in OR site:.edu.in universities colleges Mumbai",
					"site:.ac.in OR site:.edu.in universities colleges Pune",
				}
			}
			return []string{
				cq,
				withGeo(cBase + " official website"),
				withGeo("site:.ac.in OR site:.edu.in " + cBase),
				withGeo("deemed private universities colleges"),
			}
		}
		if searchprofile.EffectiveTargetRole(p) == searchprofile.TargetRoleInvestor {
			stage := "seed venture capital"
			if len(p.InvestmentStage) > 0 {
				stage = strings.Join(p.InvestmentStage, " OR ")
			}
			ind := strings.Join(p.TargetIndustries, " ")
			if ind == "" {
				ind = "startup investors"
			}
			// Autonomous investor: prefer approved QueryTemplates + thesis/sector/stage/geo
			// expansions; never fall back to customer product phrasing.
			if strings.EqualFold(strings.TrimSpace(p.DiscoveryMode), "autonomous") {
				out := make([]string, 0, 5)
				addQ := func(s string) {
					s = pyStrip(s)
					if s == "" {
						return
					}
					for _, e := range out {
						if strings.EqualFold(e, s) {
							return
						}
					}
					out = append(out, s)
				}
				addQ(cq)
				for _, tmpl := range p.SourcePreferences.QueryTemplates {
					addQ(renderQueryTemplate(tmpl, p, "", cq, ind))
					if len(out) >= 4 {
						break
					}
				}
				if len(out) < 4 {
					addQ(withGeo(stage + " venture capital funds " + ind))
				}
				if len(out) < 4 {
					addQ(withGeo("angel syndicate OR micro vc " + ind + " " + stage))
				}
				if len(out) < 2 {
					addQ(withGeo(stage + " investors " + ind))
				}
				return out
			}
			return []string{
				cq,
				withGeo(stage + " venture capital funds " + ind),
				"venture capital portfolio Thesis " + cq,
				"angel syndicate OR micro vc " + cq,
			}
		}
		if searchprofile.EffectiveTargetRole(p) == searchprofile.TargetRoleCompetitor {
			return []string{
				cq,
				withGeo(cq + " official website"),
				withGeo(cq + " alternatives companies"),
				withGeo(cq + " product pricing"),
			}
		}
		if p.TargetRoleLabel() == searchprofile.TargetRolePartner {
			return []string{
				cq,
				withGeo(cq + " system integrator partner"),
				withGeo(cq + " official website contact"),
				withGeo(cq + " implementation consulting"),
			}
		}
		// Autonomous customer: prefer synthesized QueryTemplates; avoid careers/team
		// expansions that pull vendor/employer chrome rather than buyer institutions.
		if strings.EqualFold(strings.TrimSpace(p.DiscoveryMode), "autonomous") {
			out := make([]string, 0, 5)
			addQ := func(s string) {
				s = pyStrip(s)
				if s == "" {
					return
				}
				for _, e := range out {
					if strings.EqualFold(e, s) {
						return
					}
				}
				out = append(out, s)
			}
			addQ(cq)
			for _, tmpl := range p.SourcePreferences.QueryTemplates {
				addQ(renderQueryTemplate(tmpl, p, "", cq, ""))
				if len(out) >= 4 {
					break
				}
			}
			if len(out) < 2 {
				addQ(withGeo(cq + " official website"))
				addQ(withGeo(cq + " contact admissions"))
			}
			return out
		}
		return []string{
			cq,
			withGeo(cq + " official website"),
			withGeo(cq + " companies contact about"),
			withGeo(cq + " careers OR team"),
		}
	}
	city := ExtractCity(query)
	base := pyLower(query)
	if city != "" {
		base = pyStrip(strings.ReplaceAll(base, pyLower(city), ""))
	}
	orFn := func(s, d string) string {
		if s == "" {
			return d
		}
		return s
	}
	out := []string{query}
	if IsEducationQuery(query) {
		c := orFn(city, cityDefault())
		out = append(out,
			base+" colleges official website "+c,
			"site:.ac.in OR site:.edu.in "+base+" "+c,
			"deemed private universities "+base+" "+c,
		)
		return out
	}
	for _, s := range []string{"companies", "agencies", "firms", "consultancies"} {
		if !strings.Contains(base, s) {
			q := base + " " + s
			if city != "" {
				q += " " + city
			}
			out = append(out, q)
			break
		}
	}
	out = append(out, "top "+base+" "+orFn(city, cityDefault()), base+" list "+orFn(city, cityDefault())+" 2024")
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

func countryFirst(xs []string) string {
	if len(xs) > 0 {
		return xs[0]
	}
	return ""
}

var (
	articlePartRe = mustRx(`(?i)\b(top|best|guide|list|ranking)\s+\d*`)
	yearPartRe    = mustRx(`(?i)\b20(2[3-9]|3\d)\b`)
	titleSeps     = []string{" | ", " - ", " — ", " – ", " · "}
)

// ExtractBusinessName is _extract_business_name: the first title part (on the first separator the
// title contains) that does not look like an article, cleaned; else the whole title cleaned (when
// at most 60 characters).
func ExtractBusinessName(title string) string {
	if title == "" {
		return ""
	}
	for _, sep := range titleSeps {
		if !strings.Contains(title, sep) {
			continue
		}
		for _, part := range strings.Split(title, sep) {
			part = pyStrip(part)
			if articlePartRe.Match(part) || yearPartRe.Match(part) {
				continue
			}
			if n := runeLen(part); n > 60 || n < 3 {
				continue
			}
			return CleanName(part)
		}
	}
	cleaned := CleanName(title)
	if runeLen(cleaned) <= 60 {
		return cleaned
	}
	return ""
}

var noiseWords = []string{"Reviews", "Company Profile", "LinkedIn", "Glassdoor", "Clutch.co", "GoodFirms", "Careers",
	"Jobs", "Hiring", "| Clutch", "| GoodFirms", "Company", "Profile"}

var reLeadingCompanyProfileFundingName = mustRx(`(?i)^company\s+profile\s*(?:&|and)\s*funding\s*`)

// CleanName is _clean_name.
func CleanName(name string) string {
	name = html.UnescapeString(name)
	if stripped := strings.TrimSpace(reLeadingCompanyProfileFundingName.Sub(name, "")); stripped != "" && stripped != name {
		name = stripped
	}
	for _, n := range noiseWords {
		name = strings.ReplaceAll(name, n, "")
	}
	return truncRunes(leadweb.CollapseRepeatedPipeName(pyStrip(name)), 80)
}

var (
	tldSuffixes = []string{".co.in", ".com", ".in", ".net", ".org", ".io", ".co"}
	splitDashRe = mustRx(`[-_]`)
	camelRe     = mustRx(`([a-z])([A-Z])`)
	alphaNumRe  = mustRx(`([a-zA-Z])(\d)`)
	numAlphaRe  = mustRx(`(\d)([a-zA-Z])`)
)

// insertSpace is re.sub(r'(x)(y)', r'\1 \2', s) for the two-group patterns above.
func insertSpace(re pyRx, s string) string {
	f := re.fold(s)
	locs := re.re.FindAllStringSubmatchIndex(f.t, -1)
	if locs == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, l := range locs {
		b.WriteString(f.slice(last, l[0]))
		b.WriteString(f.slice(l[2], l[3]) + " " + f.slice(l[4], l[5]))
		last = l[1]
	}
	b.WriteString(f.src[f.at(last):])
	return b.String()
}

// CompanyFromDomain is _company_from_domain: "www.datamatics.com" -> "Datamatics".
func CompanyFromDomain(domain string) string {
	if domain == "" {
		return ""
	}
	domain = strings.TrimPrefix(domain, "www.")
	for _, tld := range tldSuffixes {
		if strings.HasSuffix(domain, tld) {
			domain = domain[:len(domain)-len(tld)]
			break
		}
	}
	if leadweb.IsSkipDomain(domain + ".com") {
		return ""
	}
	if domain == "" || runeLen(domain) < 3 {
		return ""
	}
	var parts []string
	f := splitDashRe.fold(domain)
	last := 0
	for _, loc := range splitDashRe.re.FindAllStringIndex(f.t, -1) {
		parts = append(parts, f.slice(last, loc[0]))
		last = loc[1]
	}
	parts = append(parts, f.src[f.at(last):])
	for i, p := range parts {
		p = insertSpace(camelRe, p)
		p = insertSpace(alphaNumRe, p)
		parts[i] = insertSpace(numAlphaRe, p)
	}
	return pyTitle(strings.Join(parts, " "))
}

// IsSkipDomain is _is_skip_domain (aggregators, social networks, directories).
func IsSkipDomain(domain string) bool { return leadweb.IsSkipDomain(domain) }

// marketTlds are the European ccTLDs the legacy TLD list misses. Stripping them
// is opt-in via CompanyFromDomainExtended: the recorded vectors pin the legacy
// behaviour of CompanyFromDomain (e.g. "cafe-münchen.de" -> "Cafe München.De").
var marketTlds = []string{".co.uk", ".nl", ".de", ".uk", ".fr", ".be", ".eu", ".ie", ".at", ".pl", ".es", ".it", ".se", ".dk",
	".ac.in", ".edu.in", ".org.in", ".res.in", ".gov.in", ".co.in", ".net.in"}

// CompanyFromDomainExtended is CompanyFromDomain with ccTLDs
// stripped first, so a tuv.nl lead is named "Tuv", not "Tuv.Nl".
func CompanyFromDomainExtended(domain string) string {
	d := strings.TrimPrefix(domain, "www.")
	for _, tld := range marketTlds {
		if strings.HasSuffix(strings.ToLower(d), tld) {
			d = d[:len(d)-len(tld)]
			break
		}
	}
	return CompanyFromDomain(d)
}

// IsEducationQuery reports whether a query dynamically resolves to the higher-education
// buyer profile (and is NOT seeking investors/VCs or non-education businesses).
func IsEducationQuery(query string) bool {
	p := searchprofile.AnalyzePrompt(context.Background(), query, nil)
	return p != nil && !p.IsLegacyDefault && p.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution
}

// EduEntityVerdict delegates to the shared higher-education validator in leadweb/searchprofile.
func EduEntityVerdict(company, website, description string) (bool, string) {
	if publisherNames[strings.ReplaceAll(pyLower(company), " ", "")] {
		return false, "directory_or_platform_title"
	}
	return leadweb.EduEntityVerdict(company, website, description)
}

// IsNonEducationalCommercialEntity checks if the entity fails higher-education qualification.
func IsNonEducationalCommercialEntity(company, website string) bool {
	ok, _ := EduEntityVerdict(company, website, "")
	return !ok
}

// IsEducationalInstitution returns true if the entity is a genuine individual educational institution.
func IsEducationalInstitution(company, website, description string) bool {
	ok, _ := EduEntityVerdict(company, website, description)
	return ok
}

// renderQueryTemplate expands {segment}, {sector}, {stage}, {city}, {q}, and {industry}
// placeholders from SearchProfile without leaving raw template tokens in search queries.
func renderQueryTemplate(tmpl string, p *searchprofile.SearchProfile, locOverride, qOverride, industryOverride string) string {
	seg, sector, stage, city, qVal, ind := "", "", "", locOverride, qOverride, industryOverride
	if p != nil {
		if qVal == "" {
			qVal = pyStrip(p.ConciseQuery)
		}
		if len(p.TargetTypes) > 0 {
			seg = pyStrip(p.TargetTypes[0])
		}
		if len(p.TargetIndustries) > 0 {
			sector = pyStrip(p.TargetIndustries[0])
		}
		if len(p.InvestmentStage) > 0 {
			stage = pyStrip(p.InvestmentStage[0])
		}
		if city == "" {
			switch {
			case len(p.Geography.Cities) > 0:
				city = pyStrip(p.Geography.Cities[0])
			case len(p.Geography.States) > 0:
				city = pyStrip(p.Geography.States[0])
			case len(p.Geography.Countries) > 0:
				city = pyStrip(p.Geography.Countries[0])
			case p.Geography.Region != "":
				city = pyStrip(p.Geography.Region)
			}
		}
	}
	if ind == "" {
		ind = sector
	}
	if sector == "" {
		sector = ind
	}
	if seg == "" {
		seg = qVal
	}
	if stage == "" && p != nil && p.TargetRoleLabel() == searchprofile.TargetRoleInvestor {
		stage = "seed"
	}
	repl := strings.NewReplacer(
		"{segment}", seg,
		"{sector}", sector,
		"{stage}", stage,
		"{city}", city,
		"{q}", qVal,
		"{industry}", ind,
	)
	return pyStrip(repl.Replace(tmpl))
}

// SegmentWebQueriesForProfile builds generic, segment-aware web discovery queries from
// SearchProfile metadata (TargetTypes, TargetIndustries, EntityMode, Geography) without
// hardcoding any product/workspace-specific names.
func SegmentWebQueriesForProfile(p *searchprofile.SearchProfile, max int) []string {
	if p == nil || p.IsLegacyDefault || max <= 0 {
		return nil
	}
	if p.TargetRoleLabel() == searchprofile.TargetRoleInvestor {
		return nil
	}
	if p.EffectiveEntityMode() != searchprofile.EntityEducationalInstitution {
		return nil
	}
	geo := ""
	if len(p.Geography.Cities) > 0 {
		geo = strings.TrimSpace(p.Geography.Cities[0])
	} else if len(p.Geography.States) > 0 {
		geo = strings.TrimSpace(p.Geography.States[0])
	} else if len(p.Geography.Countries) > 0 {
		geo = strings.TrimSpace(p.Geography.Countries[0])
	} else if strings.EqualFold(p.Geography.Region, "india") || strings.EqualFold(p.Geography.Region, "in") {
		geo = "India"
	}
	isIndia := strings.EqualFold(p.Geography.Region, "india") || strings.EqualFold(p.Geography.Region, "in") ||
		strings.EqualFold(geo, "India")
	for _, c := range p.Geography.Countries {
		if strings.EqualFold(strings.TrimSpace(c), "india") {
			isIndia = true
			break
		}
	}
	siteFilter := ""
	if isIndia {
		siteFilter = "(site:ac.in OR site:edu.in)"
	} else if strings.EqualFold(p.Geography.Region, "us") || strings.EqualFold(p.Geography.Region, "usa") {
		siteFilter = "site:edu"
	}

	var segments []string
	seenSeg := map[string]bool{}
	addSeg := func(s string) {
		s = strings.TrimSpace(strings.ReplaceAll(s, "_", " "))
		if s == "" || seenSeg[strings.ToLower(s)] {
			return
		}
		seenSeg[strings.ToLower(s)] = true
		segments = append(segments, s)
	}
	for _, t := range p.TargetTypes {
		if !strings.EqualFold(t, searchprofile.TargetRoleCustomer) {
			addSeg(t)
		}
	}
	for _, ind := range p.TargetIndustries {
		addSeg(ind)
	}
	for _, def := range []string{
		"central university",
		"state university",
		"private university",
		"deemed university",
		"autonomous college",
		"engineering college",
		"management institute",
	} {
		addSeg(def)
	}

	var out []string
	seenQ := map[string]bool{}
	for _, seg := range segments {
		if len(out) >= max {
			break
		}
		var parts []string
		parts = append(parts, `"`+seg+`"`)
		if geo != "" {
			parts = append(parts, geo)
		}
		if siteFilter != "" {
			parts = append(parts, siteFilter)
		}
		q := pyStrip(strings.Join(parts, " "))
		if q != "" && !seenQ[q] {
			seenQ[q] = true
			out = append(out, q)
		}
	}
	return out
}
