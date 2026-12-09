package leadweb

import (
	"regexp"
	"slices"
	"strings"
)

// NonInstitutionEduDomains lists regulatory bodies, accreditation agencies,
// statutory councils, exam portals, and government directories that must never
// qualify as individual higher-education institution leads.
var NonInstitutionEduDomains = []string{
	"ugc.gov.in", "ugc.ac.in", "aicte-india.org", "aicte.gov.in",
	"nbaind.org", "naac.gov.in", "aiu.ac.in", "aiuweb.org",
	"nta.ac.in", "nirfindia.org", "education.gov.in", "mhrd.gov.in",
	"nic.in", "nic.gov.in", "dtemaharashtra.gov.in", "mahacet.org",
	"aishe.gov.in", "swayam.gov.in", "nptel.ac.in", "nad.gov.in",
	"abc.gov.in", "studyinindia.gov.in", "scholarships.gov.in",
	"scholarship.gov.in", "india.gov.in", "mygov.in", "ncte.gov.in",
	"nmc.org.in", "coa.gov.in", "pci.nic.in", "barcouncilofindia.org",
	"icar.org.in", "icmr.gov.in", "dst.gov.in", "csir.res.in",
	"dbtindia.gov.in",
}

var academicDomainSuffixes = []string{
	".ac.in", ".edu.in", ".res.in", ".ernet.in", ".edu", ".ac.uk", ".edu.au", ".edu.sg",
}

// IsNonInstitutionEduDomain reports whether a host belongs to an education regulator,
// accreditation council, exam authority, or statutory govt portal.
func IsNonInstitutionEduDomain(rawURLOrDomain string) bool {
	return MatchesDomainList(rawURLOrDomain, NonInstitutionEduDomains)
}

// IsEduDirectoryOrPlatformDomain reports whether a host is a directory, aggregator,
// social platform, or edtech site rather than an individual institution's official site.
func IsEduDirectoryOrPlatformDomain(rawURLOrDomain string) bool {
	return IsPlatformOrDirectoryDomain(rawURLOrDomain)
}

// IsAcademicDomain reports whether a URL uses an academic domain suffix and is not a regulator portal.
func IsAcademicDomain(rawURLOrDomain string) bool {
	dom := ExtractHostDomain(rawURLOrDomain)
	if dom == "" || IsNonInstitutionEduDomain(dom) || IsPlatformOrDirectoryDomain(dom) {
		return false
	}
	for _, suf := range academicDomainSuffixes {
		if strings.HasSuffix(dom, suf) {
			return true
		}
	}
	return false
}

// SameInstitutionDomain reports whether two domains belong to the same institution domain family.
func SameInstitutionDomain(emailDom, siteDom string) bool {
	return SameOrganizationDomain(emailDom, siteDom)
}

// IsIrrelevantOrGenericEduEmail filters out COVID helpdesks, anti-ragging/grievance aliases,
// system/technical addresses, and education regulatory/aggregator domains.
func IsIrrelevantOrGenericEduEmail(email string) bool {
	if IsGenericSystemEmail(email) {
		return true
	}
	at := strings.IndexByte(strings.ToLower(strings.TrimSpace(email)), '@')
	if at < 0 {
		return true
	}
	dom := strings.ToLower(strings.TrimSpace(email[at+1:]))
	return IsNonInstitutionEduDomain(dom)
}

var preferredEduLocalPrefixes = []string{
	"coe", "controller", "examcell", "exam", "examination",
	"registrar", "principal", "director", "dean", "vc", "chancellor", "hod",
	"admissions", "admission", "info", "contact", "office", "admin",
	"enquiry", "inquiry", "desk", "support",
}

// SelectBestOfficialEmail picks the highest-priority valid institutional email found on an
// official institution website, rejecting generic junk and consumer webmail.
func SelectBestOfficialEmail(emails []string, siteDom string) string {
	var filtered []string
	for _, e := range emails {
		if !IsIrrelevantOrGenericEduEmail(e) {
			filtered = append(filtered, e)
		}
	}
	best := SelectBestDomainEmail(filtered, siteDom, preferredEduLocalPrefixes, false)
	if best != "" || siteDom == "" {
		return best
	}
	// Fallback: accept an institutional academic-TLD email if present on the verified site
	// (e.g., affiliate college listing parent university @siu.edu.in address directly on its page).
	for _, raw := range filtered {
		e := strings.ToLower(strings.TrimSpace(raw))
		at := strings.IndexByte(e, '@')
		if at <= 0 {
			continue
		}
		dom := e[at+1:]
		if !IsFreeWebmailDomain(dom) && IsAcademicDomain("https://"+dom) {
			return e
		}
	}
	return ""
}

var (
	reRegulatoryName = regexp.MustCompile(`(?i)\b(university grants commission|ugc|aicte|naac|nba|aiu|nirf|nta|national testing agency|association of indian universities|directorate of technical education|dte maharashtra|mahacet|cet cell|ministry of education|all india council|ncte|bar council|pharmacy council|medical council|national medical commission|nmc|department of higher education|admission regulatory|fee regulatory|accreditation council|grants commission|approved by|accredited by|affiliated to)\b`)
	reEduPlatform    = regexp.MustCompile(`(?i)\b(study in india|welcome to|about us|contact us|official website|admissions?\s+20\d{2}|admission open|top\s+\d*\s*(colleges|universit|deemed\s+universit|institutes)|best\s+\d*\s*(colleges|universit|deemed\s+universit)|list of\s+(colleges|universities|institutes|institutions)|colleges in|universities in|institutes in|near me|compare colleges|rankings?\s+20\d{2}|fee structure|cut[\s-]*off|placement report|mission,?\s+benefits|work culture|culture,?\s*salary|reviews,?\s+fees|on brownbook|on justdial|on shiksha|on collegedunia|ambitionbox|glassdoor|wikipedia|nirf ranking|qs ranking|times higher education)\b`)
	reEduJobOrCourse = regexp.MustCompile(`(?i)\b((assistant|associate)\s+professor|lecturer|faculty\s+(position|opening|recruitment|hiring|job|vacancy)|teaching\s+assistant|walk[\s-]*in[\s-]*interview|hiring for|vacancy|career\s+opportunities|our\s+recruiters|recruitment\s+20\d{2}|b\.?\s*tech\s+courses?|m\.?\s*tech\s+courses?|mba\s+courses?|courses?\s+in\b|degree\s+programmes?|syllabus|curriculum|entrance\s+exam|jee\s+main|neet|mht[\s-]*cet)\b`)
	reK12School      = regexp.MustCompile(`(?i)\b(high\s+school|secondary\s+school|public\s+school|international\s+school|convent\s+school|primary\s+school|kindergarten|play\s+school|preschool|pre-school|montessori|nursery|cbse\s+school|icse\s+school)\b`)
	reJuniorCollege  = regexp.MustCompile(`(?i)\bjunior\s+college\b`)
	reDegreeStream   = regexp.MustCompile(`(?i)\b(university|degree|arts|science|commerce|engineering|management|pharmacy|law|medical|autonomous|polytechnic)\b`)
	reCoachingOrEd   = regexp.MustCompile(`(?i)\b(coaching(?:\s+(?:class|classes|centre|center|institute|academy|for))?\b|tutorials?|tuition(?:\s+classes)?|test\s+prep|edtech|e-learning\s+platform|jam\s+coaching|neet\s+coaching|jee\s+coaching|ugc[\s-]?net\s+coaching|iit\s+academy|iit[\s-]*medical|raoiitmedical|urbanpro)\b`)
	reCommercialCo   = regexp.MustCompile(`(?i)\b(pvt\.?\s*ltd|private\s+limited|llp|ltd\.?|inc\.?|corp\.?|gmbh|industries|manufacturing|manufacturers?|traders|trading|exports?|imports?|machinery|castings?|forgings?|fabricators?|motors|enterprises|contractors|builders|developers|real\s+estate|logistics|freight|couriers|pharmaceuticals|chemicals|polymers|plastics|textiles|garments|jewellers|jewellery|consultants?|consultancy|staffing|recruitment\s+agency|placement\s+agency|software\s+solutions|engineering\s+(co|company|works|industries|products|solutions|services|systems|components)|okrummylive|rummy|casino|betting|gambling)\b|(?i)\bco\.?$`)
	reGenericPlural  = regexp.MustCompile(`(?i)\b(colleges|universities|institutes|institutions)\b`)
	reGroupOfInst    = regexp.MustCompile(`(?i)\bgroup\s+of\s+(colleges|institutes|institutions)\b`)
	reInstInCity     = regexp.MustCompile(`(?i)^((private|deemed|autonomous|aided|unaided|government|govt\.?|top|best|leading)?\s*)?(engineering|management|technical|medical|pharmacy|law|business|educational)?\s*(college|colleges|university|universities|institute|institutes|institution|institutions)\s+(in|at|near)\s+`)
	reBareGenericEdu = regexp.MustCompile(`(?i)^(?:(?:top|best|leading|premier|private|deemed|autonomous|govt\.?|government|aided|unaided|central|state|national|indian)\s+)*(?:(?:engineering|management|technical|medical|pharmacy|law|business|arts|science|commerce|educational|higher\s+education)\s+)*(?:college|university|institute|institution|school|polytechnic|academy)$`)
	reClassOnlyName  = regexp.MustCompile(`(?i)\b(govt\.?\s+aided|government\s+aided|unaided|self[\s-]*financed|private\s+colleges|private\s+universities|private\s+university|deemed\s+universities|autonomous\s+colleges|engineering\s+colleges|management\s+institutes|educational\s+institutions)\b`)
	reStrongEduWord  = regexp.MustCompile(`(?i)\b(university|vidyapeeth|vishwavidyalaya|mahavidyalaya|college|institute\s+of|institutes|polytechnic|conservatory|academy\s+of|school\s+of\s+(engineering|management|technology|business|law|architecture|design|pharmacy|medicine|science|computing|studies)|business\s+school|management\s+school|engineering\s+school|pgdm|coep|pict|vjti|mitaoe|mit\s+academy|mit\s+wpu|sit\s+pune|iim|iit|nit|iiit|bits|symbiosis)\b`)

	reNoisePrefix = regexp.MustCompile(`(?i)^(?:life\s+at|overview,?|working\s+at|reviews\s+of|about|welcome\s+to|shiksha\s*[-:]?\s*|(?:home\s*page|home|gallery|photo\s+gallery|about\s+us|contact\s+us|official\s+website)\s*[:|-–—]\s*)\s*`)
	reNoiseSuffix = regexp.MustCompile(`(?i)(:\s*culture.*|\s+reviews(\s+in\s+[a-z\s]+)?(\s*\(\d+\))?$|\s+overview$|\s+salary.*$)`)
)

var eduExtraStops = map[string]bool{
	"engineering": true, "management": true, "technology": true, "technological": true, "technical": true, "polytechnic": true,
	"science": true, "sciences": true, "arts": true, "commerce": true, "pharmacy": true, "medical": true, "law": true,
	"architecture": true, "design": true, "business": true, "studies": true, "research": true, "education": true, "educational": true, "higher": true,
	"govt": true, "government": true, "aided": true, "unaided": true, "self": true, "financed": true, "private": true, "public": true,
	"deemed": true, "autonomous": true, "affiliated": true, "accredited": true, "approved": true, "recognized": true, "recognised": true,
	"state": true, "central": true, "national": true, "indian": true, "best": true, "top": true, "leading": true, "premier": true,
	"list": true, "home": true, "official": true, "website": true, "portal": true, "trust": true, "society": true, "foundation": true,
	"new": true, "ahmedabad": true, "jaipur": true, "nagpur": true, "nashik": true, "maharashtra": true, "karnataka": true,
	"coaching": true, "tuition": true, "tutorial": true, "tutorials": true, "jam": true, "neet": true, "jee": true,
	"urbanpro": true,
	// Deemed-to-be-University residual tokens after phrase strip.
	"be": true,
}

// EduEntityVerdict checks whether a candidate represents an actual individual higher-education
// institution (no TLD bypass on commercial, regulatory, directory, K-12, or generic names).
func EduEntityVerdict(company, website, description string) (bool, string) {
	c := CleanTitleSegment(company)
	if len([]rune(c)) < 3 {
		return false, "empty_or_short_name"
	}
	if strings.Contains(c, "...") || strings.Contains(c, "…") {
		return false, "truncated_title"
	}
	dom := ExtractHostDomain(website)
	if dom != "" {
		if IsNonInstitutionEduDomain(dom) {
			return false, "regulatory_or_govt_domain"
		}
		if IsPlatformOrDirectoryDomain(dom) {
			return false, "directory_or_platform_domain"
		}
	}
	if reRegulatoryName.MatchString(c) {
		return false, "regulatory_or_accreditation_body"
	}
	if reEduPlatform.MatchString(c) {
		return false, "directory_or_platform_title"
	}
	if reEduJobOrCourse.MatchString(c) {
		return false, "job_or_course_title"
	}
	if reCoachingOrEd.MatchString(c) {
		return false, "coaching_or_edtech"
	}
	if reJuniorCollege.MatchString(c) && !reDegreeStream.MatchString(c) {
		return false, "k12_school"
	}
	if reK12School.MatchString(c) && !strings.Contains(strings.ToLower(c), "college") && !strings.Contains(strings.ToLower(c), "university") {
		return false, "k12_school"
	}
	if reCommercialCo.MatchString(c) && (!reStrongEduWord.MatchString(c) || strings.Contains(strings.ToLower(c), "engineering co")) {
		return false, "commercial_non_edu"
	}
	if reInstInCity.MatchString(c) {
		return false, "generic_category_or_plural"
	}
	if reClassOnlyName.MatchString(c) && len(DistinctiveEduTokens(c)) == 0 {
		return false, "generic_category_or_plural"
	}
	if reGenericPlural.MatchString(c) && !reGroupOfInst.MatchString(c) {
		return false, "generic_category_or_plural"
	}
	if reGroupOfInst.MatchString(c) && len(DistinctiveEduTokens(c)) == 0 {
		return false, "generic_category_or_plural"
	}
	if !reStrongEduWord.MatchString(c) {
		return false, "not_educational_institution"
	}
	if reBareGenericEdu.MatchString(c) {
		return false, "generic_category_or_plural"
	}
	return true, ""
}

// DistinctiveEduTokens returns distinctive lowercased brand tokens excluding generic edu adjectives and Indian cities.
func DistinctiveEduTokens(name string) []string {
	return EntityTokens(StripInstitutionalDescriptors(name), eduExtraStops)
}

// VerifyInstitutionWebsite verifies a live institution webpage against the institution name,
// delegating generic reachability/identity verification to site.go.
func VerifyInstitutionWebsite(company, website string, id PageIdentity) (bool, string, string) {
	ok, reason := VerifyWebsiteIdentity(company, website, id, NonInstitutionEduDomains, eduExtraStops)
	if !ok {
		return false, "", reason
	}
	headLower := strings.ToLower(id.Title + " " + id.OgTitle + " " + id.SiteName + " " + id.H1 + " " + id.OrgName)
	titleCand := cleanSERPTitleCandidate(id.Title)
	// "NMIMS | Official Website" must not fail when the cleaned title still carries
	// a distinctive institutional brand or strong edu word.
	if reEduPlatform.MatchString(id.Title) &&
		!reStrongEduWord.MatchString(titleCand) &&
		len(DistinctiveEduTokens(titleCand)) == 0 &&
		len(DistinctiveEduTokens(company)) == 0 {
		return false, "", "directory_or_platform_title"
	}
	if reRegulatoryName.MatchString(cleanSERPTitleCandidate(id.Title)) && !strings.Contains(headLower, "college") && !strings.Contains(headLower, "university") {
		return false, "", "regulatory_or_accreditation_body"
	}
	bodyLower := strings.ToLower(headLower + " " + id.Description + " " + id.PlainText)
	if !reStrongEduWord.MatchString(bodyLower) &&
		!strings.Contains(bodyLower, "admissions") &&
		!strings.Contains(bodyLower, "academics") &&
		!strings.Contains(bodyLower, "campus") &&
		!strings.Contains(bodyLower, "faculty") {
		return false, "", "website_not_educational"
	}
	canonical := PickCanonicalInstitutionName(company, id)
	return true, canonical, ""
}

// PickCanonicalInstitutionName selects a clean institutional name from verified page identity metadata.
func PickCanonicalInstitutionName(company string, id PageIdentity) string {
	candidates := []string{id.OrgName, cleanSERPTitleCandidate(id.Title), cleanSERPTitleCandidate(id.OgTitle), cleanSERPTitleCandidate(id.H1), id.SiteName}
	cleanedCompany := CleanEduEntityTitle(company)
	if cleanedCompany == "" {
		cleanedCompany = CleanTitleSegment(company)
	}
	compTokens := DistinctiveEduTokens(cleanedCompany)
	for _, cand := range candidates {
		cand = CleanEduEntityTitle(cand)
		if cand == "" || len([]rune(cand)) < 4 || len([]rune(cand)) > 110 {
			continue
		}
		if ok, _ := EduEntityVerdict(cand, "", ""); !ok {
			continue
		}
		if strings.Contains(company, "...") || strings.Contains(company, "…") {
			return cand
		}
		if len(compTokens) > 0 {
			candLower := strings.ToLower(cand)
			shares := false
			for _, tok := range compTokens {
				if strings.Contains(candLower, tok) {
					shares = true
					break
				}
			}
			ac := AcronymOf(cleanedCompany)
			if !shares && ac != "" && !strings.Contains(candLower, ac) {
				continue
			}
		}
		if len([]rune(cand)) > len([]rune(cleanedCompany)) && strings.Contains(strings.ToLower(cand), strings.ToLower(cleanedCompany)) {
			return cand
		}
	}
	return cleanedCompany
}

// CleanEduEntityTitle strips AmbitionBox/Shiksha/review-site title wrappers like "Life at <Inst>: Culture, Salary,"
// or "<Inst> Reviews in Pune" while leaving clean institutional names untouched.
func CleanEduEntityTitle(title string) string {
	s := CleanTitleSegment(title)
	if s == "" {
		return ""
	}
	s = reNoisePrefix.ReplaceAllString(s, "")
	s = reNoiseSuffix.ReplaceAllString(s, "")
	return CleanTitleSegment(s)
}

func cleanSERPTitleCandidate(title string) string {
	s := CleanTitleSegment(title)
	if s == "" {
		return ""
	}
	for _, sep := range []string{" | ", " — ", " – ", " - ", " :: ", " : "} {
		if idx := strings.Index(s, sep); idx > 0 {
			left := CleanEduEntityTitle(s[:idx])
			right := CleanEduEntityTitle(s[idx+len(sep):])
			if reStrongEduWord.MatchString(left) && !reEduPlatform.MatchString(left) && !reRegulatoryName.MatchString(left) {
				s = left
				break
			}
			if reStrongEduWord.MatchString(right) && !reEduPlatform.MatchString(right) && !reRegulatoryName.MatchString(right) {
				s = right
				break
			}
		}
	}
	return CleanEduEntityTitle(s)
}

// ExtractInstitutionName cleans a SERP title for an educational URL, avoiding tagline fragments
// and review/platform wrappers.
func ExtractInstitutionName(title, rawURL, fallbackDomainName string) string {
	t := CleanTitleSegment(title)
	if t != "" {
		seps := regexp.MustCompile(`\s*(?:\||::|—|–| - )\s*`)
		parts := seps.Split(t, -1)
		best := ""
		bestScore := -100
		for _, p := range parts {
			p = CleanEduEntityTitle(p)
			if p == "" || strings.Contains(p, "...") || strings.Contains(p, "…") {
				continue
			}
			sc := 0
			if reStrongEduWord.MatchString(p) {
				sc += 10
			}
			if reRegulatoryName.MatchString(p) {
				sc -= 20
			}
			if reEduPlatform.MatchString(p) {
				sc -= 20
			}
			if reInstInCity.MatchString(p) || reClassOnlyName.MatchString(p) {
				sc -= 15
			}
			if ok, _ := EduEntityVerdict(p, rawURL, ""); ok {
				sc += 15
			}
			if sc > bestScore {
				bestScore = sc
				best = p
			}
		}
		if bestScore > 0 && best != "" {
			return best
		}
		cleaned := cleanSERPTitleCandidate(t)
		if cleaned != "" {
			return cleaned
		}
	}
	return CleanTitleSegment(fallbackDomainName)
}

var eduPromptCities = []string{
	"pune", "mumbai", "bangalore", "bengaluru", "hyderabad", "chennai", "delhi", "new delhi",
	"ncr", "noida", "gurgaon", "gurugram", "kolkata", "ahmedabad", "jaipur", "nagpur", "nashik",
	"indore", "bhopal", "lucknow", "chandigarh", "coimbatore", "kochi", "surat", "vadodara",
	"maharashtra", "karnataka", "tamil nadu", "india",
}

// ConciseEduQuery condenses multi-line / instruction-heavy education prompts into a focused search query
// while leaving short single-line queries intact.
func ConciseEduQuery(query string) string {
	q := cleanWhitespace(query)
	if len([]rune(q)) <= 80 && !strings.ContainsAny(query, "\n\r") {
		return q
	}
	low := strings.ToLower(q)
	var terms []string
	addIfMissing := func(needle, label string) {
		if strings.Contains(low, needle) && !slices.Contains(terms, label) {
			terms = append(terms, label)
		}
	}
	addIfMissing("private university", "private universities")
	addIfMissing("private universities", "private universities")
	addIfMissing("deemed university", "deemed universities")
	addIfMissing("deemed universities", "deemed universities")
	addIfMissing("engineering college", "engineering colleges")
	addIfMissing("engineering colleges", "engineering colleges")
	addIfMissing("management institute", "management institutes")
	addIfMissing("management institutes", "management institutes")
	addIfMissing("business school", "business schools")
	addIfMissing("autonomous college", "autonomous colleges")
	if len(terms) == 0 {
		if strings.Contains(low, "university") || strings.Contains(low, "universities") {
			terms = append(terms, "universities")
		}
		if strings.Contains(low, "college") || strings.Contains(low, "colleges") {
			terms = append(terms, "colleges")
		}
	}
	if len(terms) == 0 {
		terms = append(terms, "higher education colleges universities")
	}
	cityOut := ""
	for _, c := range eduPromptCities {
		if strings.Contains(low, c) {
			words := strings.Fields(c)
			for i, w := range words {
				if len(w) > 0 {
					words[i] = strings.ToUpper(w[:1]) + w[1:]
				}
			}
			cityOut = strings.Join(words, " ")
			break
		}
	}
	res := strings.Join(terms, " ")
	if cityOut != "" {
		res += " " + cityOut
	}
	return cleanWhitespace(res)
}
