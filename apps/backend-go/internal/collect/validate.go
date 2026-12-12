package collect

import (
	"encoding/json"
	"strings"
	"unicode"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// The lead quality gate (lead_validator.py).

var articlePatterns = rxAll(
	`(?i)\btop\s+\d+`,
	`(?i)\bbest\s+\d+`,
	`(?i)\b\d+\s+best\b`,
	`(?i)\bguide\b`,
	`(?i)\bupdated\s+20\d{2}`,
	`(?i)\b20(2[3-9]|3\d)\b`,
	`(?i)\bhow\s+to\b`,
	`(?i)\bwhat\s+(is|are)\b`,
	`(?i)\bdiscover\s+the\b`,
	`(?i)\bcomplete\s+(list|guide)\b`,
	`(?i)\b(list|ranking|review)\s+of\b`,
	`(?i)\b(companies|businesses|websites|customers)\s+that\s+(use|uses|using)\b`,
	`(?i)\bwebsites\s+using\b`,
	`(?i)\b(customers|clients)\s+of\b`,
	`(?i)\b(working|work)\s+at\b`,
	`(?i)\b(jobs?|careers?|salaries)\s+(at|in|for)\b`,
)

var placeholderNames = setOf("results", "home", "about", "contact", "contact us", "search results", "page not found",
	"404", "untitled", "no title", "loading", "error", "recruitment firm", "staffing agency", "hr agency",
	"it company", "consulting firm", "human resources", "staffing", "recruitment", "consulting", "outsourcing",
	"manpower", "placement", "headhunting", "it services", "hr services", "hr solutions", "it solutions",
	"software development", "web development", "digital marketing", "business consulting", "management consulting")

var publisherNames = func() map[string]bool {
	out := map[string]bool{}
	for _, n := range []string{"clutch", "goodfirms", "g2", "capterra", "softwaresuggest", "ambitionbox", "glassdoor",
		"indeed", "naukri", "shine", "linkedin", "twitter", "facebook", "instagram", "youtube", "wikipedia", "quora",
		"reddit", "medium", "trustpilot", "geeksforgeeks", "justdial", "sulekha", "indiamart", "built in",
		"builtinhyderabad", "techbehemoths", "consultingcase101", "mordorintelligence", "placementindia",
		"placement india", "timesjobs", "monster", "foundit", "apna", "upwork", "freelancer", "fiverr", "mouthshut",
		"shiksha", "careers360", "collegedunia", "the manifest", "manifest", "aeroleads", "lusha", "apollo",
		"zoominfo", "hunter", "snov", "rocketreach", "clearbit", "freelistingindia", "free listing india",
		"fundoodata", "grotal", "tradeindia", "exportersindia", "dial4trade", "urbanpro", "bark", "thumbtack", "yelp",
		"yellowpages", "manta", "crunchbase", "owler", "tracxn", "wellfound", "angellist", "f6s", "startupindia",
		"yourstory", "theirstack", "builtwith", "bayt", "economic times", "times of india", "the times of india",
		"collegedekho", "findmycollege", "collegepune", "getmyuni", "targetadmission", "collegepravesh",
		"vidyavision", "collegesearch", "aglasem", "indiastudychannel", "minglebox", "collegedisha",
		"admission24", "sarvgyan", "eduvidya", "careermantra", "studyguideindia", "highereducationdigest",
		"jagranjosh", "embibe"} {
		out[strings.ReplaceAll(n, " ", "")] = true
	}
	return out
}()

var genericTitlePatterns = rxAll(
	`(?i)^(IT|HR|Software|Staffing|Recruitment|Consulting|Consultancy)\s+(Services?|Agency|Firms?)\s+(in|of)\s+`,
	`(?i)^(Best|Top)\s+.*(in|of|for)\s+\w+$`,
	`(?i)\bcompanies?\s+in\s+\w+`,
	`(?i)\b(staffing|recruitment|consulting)\s+\&?\s*(recruitment|staffing)?\s+agency\s+in\b`,
	`(?i)^(ERP|CRM|SAP|IT)\s+\w+\s+(In|Of)\s+`,
	`(?i)^find\s+`,
	`(?i)^looking\s+for\s+`,
	`(?i)^search\s+for\s+`,
	`(?i)^get\s+(quotes?|details?)\s+`,
	`(?i)^hire\s+`,
	`(?i)^browse\s+`,
	`(?i)^explore\s+`,
	`(?i)\bfree\s+classifieds?\b`,
	`(?i)\bads?\s+(in|buy|sell)\b`,
	`(?i)^(all|list of)\s+`,
	`(?i)^page\s+\d+`,
	`(?i)^multi\s+(recruit|search|find)\b`,
	`(?i)\b(verified|trusted)\s+(list|suppliers?|vendors?)\b`,
	`(?i)\b\d+\s+\w+\s*(companies|agencies|firms|suppliers|vendors|based)\b`,
	`(?i)^(placement|recruiting|staffing)\s+(services?|agencies?|companies?)\s+(in|near|at)\s+`,
	// Service-category SERP headlines: the WHOLE name is the service being searched for, so it
	// is a section title, not a company ("Cybersecurity Assessments", "Managed Detection and
	// Response", "B2b Cybersecurity Sales"). Full-name anchored so real brands that merely
	// contain the category ("Northwave Cyber Security", "Cybersecurity Bureau Veritas") pass.
	// NL cybersecurity benchmark: 5/12 stored rows were these headlines.
	`(?i)^(cyber\s*security|info(rmation)?\s+security|network\s+security|cloud\s+security|data\s+security|application\s+security|penetration\s+test(ing)?|red\s+team|incident\s+response|managed\s+detection(\s+and\s+response)?|vulnerability\s+(management|scanning|assessment)|security\s+(audit|assessment|testing|compliance))(?i)\s*(services?|solutions?|assessments?|audits?|tests?|companies|company)?\s*$`,
	`(?i)^(cyber\s*security|it\s+security|security)\s+in\s+`,
	`(?i)^b2b\b.*\bcyber`,
	`(?i)^(auditing|compliance|assessment|testing|monitoring)(\s+(and|&)\s+(auditing|compliance|assessment|testing|monitoring))?\s*(services?|solutions?)?\s*$`,
	`(?i)\b(directory|listing|catalogue|catalog)\b`,
	`(?i)^(HR|IT)\s+(consulting|staffing|outsourcing)\s+(service|firm|company|agency)\s+\w+$`,
	`(?i)^(HR|IT)\s+(staffing)\s+(\&|and)\s+(recruiting|recruitment)\s+`,
	`(?i)^top\s+.*(firms?|agencies?|companies?)\s+(in|of|for)\s+`,
	`(?i)\.com/`,
	`(?i)^(warehouse|construction|manufacturing)\s+(staffing|recruitment)\s+(agency|company|service)\s+(in|of)\s+`,
	`(?i)\bcompanies/agencies\b`,
	"(?i)^(HR|IT|BPO|KPO|RPO)\\s+(outsourcing|offshoring)\\s*[-–—]",
	`(?i)^(HR|IT|BPO|KPO)\s+(consulting|staffing|outsourcing|recruitment|solutions?)\s+(service|india|company|agency)s?$`,
	`(?i)^\w+\s+(staffing|recruitment|consulting|outsourcing)\s+(agency|service|firm|company)\s+(in|near|for)\s+`,
	`(?i)^(need|want|searching|seeking|require)\s+`,
	`(?i)^(compare|check|verify|view|see|read|know)\s+`,
	`(?i)\b(reviews?|ratings?|testimonials?)\s+(of|for|on)\b`,
	`(?i)^(next|prev|previous|back|home|menu|footer|header|sidebar)$`,
	`(?i)^(show|view|see)\s+(more|all|less)`,
	`(?i)^[a-z]+\.(com|co\.in|org|net|in)(/|$)`,
	`(?i)^(staffing|recruitment|consulting|consultancy|outsourcing|placement|manpower|headhunting)\s+(in|at|near|for)\s+`,
	`(?i)^(HR|IT)\s+.+\s+(in|at|near)\s+[A-Z]`,
	`(?i)\b(staffing|recruitment|consulting|consultancy|outsourcing|placement|manpower)\s+(services?\s+)?(in|at|near)\s+[A-Z]`,
	`(?i)\b\w+\s*[&]\s*.+\s+(in|at|near)\s+[A-Z]\w+$`,
	`[|:;]\s*$`,
	`(?i)\b(manufacturers?|suppliers?|wholesalers?|dealers?|distributors?|exporters?|importers?)\b`,
	`(?i)\bservices?\s+in\s+\w+\s+\w+\s+(manufacturers?|suppliers?)\b`,
	`(?i)\b(staffing|recruitment|consulting)\s+(agency\s+)?companies$`,
)

var publisherDomains = []string{"softwaresuggest.com", "goodfirms.co", "clutch.co", "ambitionbox.com", "glassdoor.com",
	"glassdoor.co.in", "indeed.com", "naukri.com", "linkedin.com", "twitter.com", "facebook.com", "instagram.com",
	"youtube.com", "wikipedia.org", "quora.com", "reddit.com", "medium.com", "mordorintelligence.com",
	"rankexdigital.com", "g2.com", "capterra.com", "trustpilot.com", "bing.com", "google.com", "google.co.in",
	"microsoft.com", "yahoo.com", "duckduckgo.com", "baidu.com", "yandex.com", "theirstack.com", "builtwith.com",
	"bayt.com", "indiatimes.com", "timesofindia.com", "economictimes.com", "themanifest.com", "techbehemoths.com",
	"placementindia.com", "timesjobs.com", "monster.com", "foundit.in", "apna.co",
	"collegedunia.com", "collegedekho.com", "careers360.com", "shiksha.com", "findmycollege.com",
	"collegepune.com", "getmyuni.com", "targetadmission.com", "collegepravesh.com", "vidyavision.com",
	"collegesearch.in", "aglasem.com", "indiastudychannel.com", "minglebox.com", "collegedisha.com",
	"admission24.com", "sarvgyan.com", "eduvidya.com", "careermantra.net", "studyguideindia.com",
	"highereducationdigest.com", "jagranjosh.com", "embibe.com"}

var jobTitleTerms = setOf("executive", "manager", "director", "officer", "president", "founder", "cofounder", "ceo",
	"cto", "coo", "cfo", "cmo", "cio", "vp", "svp", "evp", "head", "lead", "recruiter", "consultant", "analyst",
	"engineer", "developer", "designer", "intern", "associate", "specialist", "coordinator", "administrator",
	"representative", "agent", "principal", "supervisor", "strategist", "architect")

var searchEmailBrands = setOf("bing", "google", "microsoft", "yahoo", "outlook", "gmail", "hotmail", "duckduckgo",
	"baidu", "yandex", "rediffmail")

var knownEmailProviders = setOf("gmail.com", "yahoo.com", "hotmail.com", "outlook.com", "rediffmail.com",
	"ymail.com", "live.com", "aol.com")

var (
	nonIndiaPrefixes = []string{"+1", "+44", "+61", "+49", "+33", "+971"}
	assetExts        = []string{".png", ".jpg", ".svg", ".gif", ".webp", ".css", ".js", ".woff"}
)

func rxAll(ps ...string) []pyRx {
	out := make([]pyRx, len(ps))
	for i, p := range ps {
		out[i] = mustRx(p)
	}
	return out
}

func setOf(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// nameRejection is _name_rejection: pure job titles and search/email brands.
func nameRejection(name string) string {
	low := pyStrip(pyLower(name))
	words := strings.FieldsFunc(low, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
	if len(words) == 0 {
		return ""
	}
	if len(words) <= 3 && jobTitleTerms[words[len(words)-1]] {
		return "job_title_not_company"
	}
	if searchEmailBrands[strings.ReplaceAll(low, " ", "")] {
		return "search_or_email_brand"
	}
	return ""
}

func isPublisherDomain(domain string) bool {
	clean := strings.Trim(pyLower(domain), ".")
	for _, b := range publisherDomains {
		if clean == b || strings.HasSuffix(clean, "."+b) {
			return true
		}
	}
	return false
}

// nameVerdict is the name checks shared by validate_lead and validate_lead_light.
func nameVerdict(company string) string {
	name := pyStrip(company)
	switch n := runeLen(name); {
	case name == "":
		return "empty_name"
	case n < 2:
		return "name_too_short"
	case n > 60:
		return "name_too_long_likely_headline"
	}
	low := pyLower(name)
	if placeholderNames[low] {
		return "placeholder_name"
	}
	if publisherNames[strings.ReplaceAll(low, " ", "")] {
		return "publisher_name"
	}
	for _, p := range articlePatterns {
		if p.Match(name) {
			return "article_title_pattern"
		}
	}
	for _, p := range genericTitlePatterns {
		if p.Match(name) {
			return "generic_service_title"
		}
	}
	if nr := nameRejection(name); nr != "" {
		return nr
	}
	alpha := 0
	for _, r := range name {
		if isPyAlpha(r) {
			alpha++
		}
	}
	if alpha < 3 {
		return "insufficient_alpha_chars"
	}
	if words := pySplit(name); len(words) >= 5 {
		all := true
		for _, w := range words {
			if !pyIsAlphaStr(w) {
				continue
			}
			if !unicode.IsUpper([]rune(w)[0]) { // str.isupper() of the first character
				all = false
				break
			}
		}
		if all && runeLen(name) > 50 {
			return "likely_headline"
		}
	}
	return ""
}

func emailDomain(email string) string {
	if !strings.Contains(email, "@") {
		return ""
	}
	return pyLower(email[strings.LastIndex(email, "@")+1:])
}

func hasAssetExt(email string) bool {
	low := pyLower(email)
	for _, ext := range assetExts {
		if strings.Contains(low, ext) {
			return true
		}
	}
	return false
}

// extractDomain is lead_validator._extract_domain.
func extractDomain(u string) string {
	d := pyLower(urlparse(u).Netloc)
	return strings.TrimPrefix(d, "www.")
}

// NormalizeURL is _normalize_url / website_scraper.normalize_website_url: scheme://netloc.
func NormalizeURL(u string) string {
	if u == "" {
		return u
	}
	u = pyStrip(u)
	if !strings.HasPrefix(u, "http") {
		u = "https://" + u
	}
	p := urlparse(u)
	return p.Scheme + "://" + p.Netloc
}

func cleanPhone(l *Lead, rejectForeign bool) {
	if l.Phone == "" {
		return
	}
	phone := pyStrip(l.Phone)
	switch phone {
	case "1234567890", "0000000000", "9999999999":
		l.Phone = ""
		return
	}
	if rejectForeign && isForeignPhoneForIndia(phone) {
		l.Phone = ""
		return
	}
	digits := 0
	for _, r := range phone {
		if isPyDigitRune(r) {
			digits++
		}
	}
	if digits > 12 {
		l.Phone = ""
	}
}

// isForeignPhoneForIndia rejects US/AU/UK-style numbers in India-scoped discovery.
// Keeps Indian +91 / 10-digit mobiles; clears +1/+61 prefixes and NANP forms like 949-xxx-xxxx.
func isForeignPhoneForIndia(phone string) bool {
	p := pyStrip(phone)
	if p == "" {
		return false
	}
	for _, pref := range nonIndiaPrefixes {
		if strings.HasPrefix(p, pref) {
			return true
		}
	}
	// Explicit +91 / 0-trunk Indian numbers are never foreign.
	if strings.HasPrefix(p, "+91") || strings.HasPrefix(p, "91") && len(digitsOnly(p)) >= 12 {
		return false
	}
	d := digitsOnly(p)
	// Preserve Indian 1800/1860 toll-free numbers (11 digits starting with 1) before NANP check.
	if strings.HasPrefix(d, "1800") || strings.HasPrefix(d, "1860") {
		return false
	}
	// Check NANP 3-3-4 local form (e.g. 949-555-1234, (949) 555-1234) before 10-digit mobile check
	// because 949 area code starts with 9.
	if usNANPLocal.Match(p) {
		return true
	}
	if len(d) == 10 && d[0] >= '6' && d[0] <= '9' {
		return false // Indian mobile
	}
	// 11-digit NANP starting with 1
	if len(d) == 11 && d[0] == '1' {
		return true
	}
	return false
}

var usNANPLocal = mustRx(`(?i)^(?:\+?1[\s.-]?)?\(?[2-9]\d{2}\)?[\s.-]\d{3}[\s.-]\d{4}$`)

func isPyDigitRune(r rune) bool { return unicode.IsDigit(r) }

func cleanWebsite(l *Lead) {
	if l.Website == "" {
		return
	}
	l.Website = NormalizeURL(l.Website)
	if isPublisherDomain(extractDomain(l.Website)) {
		l.Website = ""
	}
}

func effectiveLeadProfile(l *Lead) *searchprofile.SearchProfile {
	if l == nil {
		return nil
	}
	if l.SearchProfile != nil {
		return l.SearchProfile
	}
	if l.Specialization != "" && IsEducationQuery(l.Specialization) {
		return searchprofile.PresetEducationICloudEMS()
	}
	return nil
}

func hasGovKeyword(prompt string) bool {
	low := strings.ToLower(prompt)
	return strings.Contains(low, "government") || strings.Contains(low, "public sector") || strings.Contains(low, "ministry") || strings.Contains(low, "municipality")
}

func validateProfileEntityAndContacts(l *Lead, p *searchprofile.SearchProfile, strict bool) (bool, string) {
	if clean, exCity := searchprofile.CleanEntityCandidate(l.Company, firstNonEmpty(l.Website, l.SourceURL), l.Source); clean != "" {
		if raw := strings.TrimSpace(l.Company); raw != "" && raw != clean {
			if prov := parseFieldProvenance(l.FieldProvenance); prov == nil || prov["raw_source_name"] == nil {
				setLeadFieldProvenance(l, map[string]any{"raw_source_name": raw})
			}
		}
		l.Company = clean
		if l.City == "" && exCity != "" {
			l.City = exCity
		}
	}
	if publisherNames[strings.ReplaceAll(pyLower(l.Company), " ", "")] {
		return false, "directory_or_platform_title"
	}
	if ok, reason := searchprofile.ValidateEntityCandidate(l.Company, l.Website, l.Description, p); !ok {
		return false, reason
	}
	if l.Website != "" {
		w := NormalizeURL(l.Website)
		if isPublisherDomain(extractDomain(w)) || leadweb.IsPlatformOrDirectoryDomain(w) ||
			leadweb.MatchesDomainList(w, p.ExclusionRules.ExcludedDomains) ||
			(p.EffectiveEntityMode() != searchprofile.EntityEducationalInstitution && !hasGovKeyword(p.RawPrompt) && leadweb.IsGovOrAcademicDomain(w)) {
			if l.SourceURL == "" {
				l.SourceURL = l.Website
			}
			l.Website = ""
		} else {
			l.Website = w
		}
	}
	if l.Email != "" {
		dom := emailDomain(l.Email)
		srcDom := extractDomain(l.SourceURL)
		if isPublisherDomain(dom) || leadweb.IsPlatformOrDirectoryDomain(dom) || leadweb.IsGenericSystemEmail(l.Email) ||
			(srcDom != "" && l.Website == "" && leadweb.SameOrganizationDomain(dom, srcDom)) ||
			(p.EffectiveEntityMode() != searchprofile.EntityEducationalInstitution && !hasGovKeyword(p.RawPrompt) && leadweb.IsGovOrAcademicDomain(dom)) {
			l.Email, l.EmailConfidence, l.EmailProvider = "", "", ""
		}
	}
	if strict && l.Phone != "" && l.PhoneProvider == "" && l.SourceURL != "" && l.Website == "" {
		l.PhoneProvider = "directory_unverified"
	}
	return true, ""
}

// ValidateLead is validate_lead: the name gate, then contact cleaning (publisher / asset /
// unrelated-domain emails, fake / foreign / over-long phones, publisher websites; the website is
// reduced to scheme://host), then at least one of website, email, phone or LinkedIn. It mutates l.
func ValidateLead(l *Lead) (bool, string) {
	p := effectiveLeadProfile(l)
	profileActive := p != nil && !p.IsLegacyDefault
	if profileActive {
		if ok, reason := validateProfileEntityAndContacts(l, p, true); !ok {
			return false, reason
		}
	}
	if r := nameVerdict(l.Company); r != "" {
		return false, r
	}
	if l.Email != "" {
		dom := emailDomain(l.Email)
		if isPublisherDomain(dom) {
			l.Email, l.EmailConfidence, l.EmailProvider = "", "", ""
		}
		if hasAssetExt(l.Email) {
			l.Email, l.EmailConfidence, l.EmailProvider = "", "", ""
		}
		// Only apply plausibility when the value looks like an address (contains @).
		// Legacy vectors may carry non-email tokens that cleaning leaves untouched.
		if l.Email != "" && strings.Contains(l.Email, "@") && !leadweb.IsPlausibleEmail(l.Email) {
			l.Email, l.EmailConfidence, l.EmailProvider = "", "", ""
		}
		if profileActive && l.Email != "" {
			cleanEmailForProfile(l, p)
		} else if l.Email != "" && l.Website != "" {
			wd := extractDomain(l.Website)
			if dom != "" && wd != "" && !strings.Contains(wd, dom) && !strings.Contains(dom, wd) && !knownEmailProviders[dom] {
				l.Email, l.EmailConfidence, l.EmailProvider = "", "", ""
			}
		}
	}
	sanitizeSecondaryEmails(l)
	sanitizeSecondaryPhones(l)
	sanitizeContactPersonName(l)
	cleanPhone(l, true)
	if l.Phone != "" && (isTruncatedPhoneFragment(l.Phone) || !leadweb.IsPlausiblePhone(l.Phone)) {
		l.Phone = ""
	}
	cleanWebsite(l)
	if profileActive && l.Website != "" {
		if leadweb.MatchesDomainList(l.Website, p.ExclusionRules.ExcludedDomains) ||
			(p.ExclusionRules.ExcludeDirectories && leadweb.IsPlatformOrDirectoryDomain(l.Website)) {
			l.Website = ""
		}
	}
	present := func(s string) bool { return s != "" && pyStrip(s) != "" && s != "N/A" }
	// Listicle / editorial headlines without durable org identity stay rejected (profile-active only).
	if profileActive && isListicleOrgTitle(l.Company) && !hasOrgIdentity(l) {
		return false, "listicle_title"
	}
	if !present(l.Website) && !present(l.Email) && !present(l.Phone) && !present(l.LinkedinURL) {
		// Profile-active: retain genuine Indian institutions with SourceURL, statutory
		// external_id, or verified identity — do not hard-reject for no_contact_data.
		if profileActive && retainWithoutContact(l) {
			StampInstitutionStatus(l)
			return true, ""
		}
		return false, "no_contact_data"
	}
	if profileActive {
		StampInstitutionStatus(l)
	}
	return true, ""
}

// isTruncatedPhoneFragment rejects regex debris like 001036888 / 010700500 that
// look digit-ish but are not complete Indian contact numbers.
func isTruncatedPhoneFragment(phone string) bool {
	d := onlyDigits(phone)
	n := len(d)
	if n == 0 {
		return true
	}
	// International-trunk debris or truncated STD fragments.
	if strings.HasPrefix(d, "00") {
		return true
	}
	// Bare 8–9 digit strings starting with 0 are almost always truncated landlines
	// (full STD+number is typically 10–11 digits).
	if n >= 8 && n <= 9 && d[0] == '0' {
		return true
	}
	if !leadweb.IsPlausiblePhone(phone) {
		return true
	}
	return false
}

// sanitizeSecondaryPhones drops truncated fragments and non-plausible numbers.
func sanitizeSecondaryPhones(l *Lead) {
	if l == nil || strings.TrimSpace(l.SecondaryPhones) == "" {
		return
	}
	var keep []string
	seen := map[string]bool{}
	primary := onlyDigits(l.Phone)
	for _, raw := range splitCSVTrim(l.SecondaryPhones) {
		p := strings.TrimSpace(raw)
		if p == "" || isTruncatedPhoneFragment(p) {
			continue
		}
		d := onlyDigits(p)
		if d == "" || seen[d] || (primary != "" && d == primary) {
			continue
		}
		seen[d] = true
		keep = append(keep, p)
	}
	l.SecondaryPhones = strings.Join(keep, ", ")
}

// sanitizeSecondaryEmails drops npm/CSS/JS version strings and other non-plausible
// addresses from SecondaryEmails (e.g. jquery-validation@1.22, bootstrap-icons@1.11).
func sanitizeSecondaryEmails(l *Lead) {
	if l == nil || strings.TrimSpace(l.SecondaryEmails) == "" {
		return
	}
	var keep []string
	for _, raw := range splitCSVTrim(l.SecondaryEmails) {
		e := strings.TrimSpace(raw)
		if e == "" || !leadweb.IsPlausibleEmail(e) || leadweb.IsGenericSystemEmail(e) {
			continue
		}
		keep = append(keep, e)
	}
	l.SecondaryEmails = strings.Join(keep, ", ")
}

// sanitizeContactPersonName strips trailing label noise ("Email") and Twitter/X
// handles like (@MAHE_Manipal) from contact_person fields.
func sanitizeContactPersonName(l *Lead) {
	if l == nil {
		return
	}
	name := strings.TrimSpace(l.ContactPerson)
	if name == "" {
		return
	}
	// Drop parenthetical Twitter/X handles and bare @handles.
	name = mustRx(`(?i)\(\s*@[A-Za-z0-9_\.]+\s*\)`).Sub(name, " ")
	name = mustRx(`(?i)(?:^|[\s,;])@[A-Za-z0-9_\.]+`).Sub(name, " ")
	// Trailing field labels accidentally concatenated from page text.
	name = mustRx(`(?i)[\s,;:\-–—]*(?:email|e-mail|phone|mobile|contact|linkedin)\s*$`).Sub(name, "")
	name = strings.Join(strings.Fields(name), " ")
	name = strings.Trim(name, " ,;:-–—")
	if name == "" || strings.EqualFold(name, "email") || strings.HasPrefix(name, "@") || isBogusContactPersonName(name) {
		l.ContactPerson = ""
		return
	}
	l.ContactPerson = name
}

// isBogusContactPersonName filters non-person lowercase phrases or UI/navigation
// labels accidentally extracted as decision-makers (e.g. "political polarities").
func isBogusContactPersonName(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" {
		return true
	}
	words := strings.Fields(s)
	if len(words) >= 2 && s == strings.ToLower(s) {
		return true
	}
	low := strings.ToLower(s)
	for _, bad := range []string{
		"political polarities", "privacy policy", "terms of use", "cookie policy",
		"read more", "learn more", "view all", "click here", "contact us", "about us",
		"admissions open", "apply now", "faculty login", "student login",
	} {
		if low == bad || strings.Contains(low, bad) {
			return true
		}
	}
	return false
}

// sanitizeInstitutionNamePunctuation strips leading/trailing separator junk
// (e.g. "::: PATLIPUTRA UNIVERSITY, PATNA", "Aryabhatta Knowledge University, Patna:.")
// without affecting legacy CleanName behaviour.
func sanitizeInstitutionNamePunctuation(l *Lead) {
	if l == nil {
		return
	}
	s := strings.TrimSpace(l.Company)
	if s == "" {
		return
	}
	s = strings.Trim(s, " :;·•|/–—\t\r\n")
	s = strings.TrimSuffix(s, ":.")
	s = strings.TrimSuffix(s, ".:")
	s = strings.Trim(s, " :;·•|/–—\t\r\n")
	s = strings.Join(strings.Fields(s), " ")
	if s != "" {
		l.Company = s
	}
}

// cleanEmailForProfile enforces configurable email hygiene against generic/system addresses,
// excluded domains, consumer webmail policies, and domain ownership, while preserving
// explicit provenance markings for unverified contacts.
func cleanEmailForProfile(l *Lead, p *searchprofile.SearchProfile) {
	if l == nil || l.Email == "" {
		return
	}
	verified := l.EmailProvider == "official_website" || l.EmailConfidence == "website_verified" || l.EmailConfidence == "smtp_verified"
	if !searchprofile.CleanEmailForProfile(l.Email, l.Website, verified, p) {
		l.Email, l.EmailConfidence, l.EmailProvider = "", "", ""
		return
	}
	if l.EmailConfidence == "" {
		if l.EmailProvider == "official_website" {
			l.EmailConfidence = "website_verified"
		} else {
			l.EmailConfidence = "unverified"
		}
	}
}

// ValidateLeadLight is validate_lead_light: the name gate and contact cleaning, without the
// contact-data requirement, the foreign-phone rule or the email/website domain cross-check.
func ValidateLeadLight(l *Lead) (bool, string) {
	p := effectiveLeadProfile(l)
	profileActive := p != nil && !p.IsLegacyDefault
	if profileActive {
		if ok, reason := validateProfileEntityAndContacts(l, p, false); !ok {
			return false, reason
		}
	}
	if r := nameVerdict(l.Company); r != "" {
		return false, r
	}
	if l.Email != "" {
		if isPublisherDomain(emailDomain(l.Email)) {
			l.Email = ""
		}
		if hasAssetExt(l.Email) {
			l.Email = ""
		}
		if profileActive && l.Email != "" {
			cleanEmailForProfile(l, p)
		}
	}
	cleanPhone(l, false)
	cleanWebsite(l)
	return true, ""
}

func firstNonEmpty(xs ...string) string {
	for _, s := range xs {
		if t := pyStrip(s); t != "" {
			return t
		}
	}
	return ""
}

func parseFieldProvenance(raw string) map[string]any {
	m := map[string]any{}
	if strings.TrimSpace(raw) != "" && strings.HasPrefix(strings.TrimSpace(raw), "{") {
		_ = json.Unmarshal([]byte(raw), &m)
	}
	return m
}

func setLeadFieldProvenance(l *Lead, patch map[string]any) {
	if l == nil {
		return
	}
	m := parseFieldProvenance(l.FieldProvenance)
	for k, v := range patch {
		m[k] = v
	}
	if b, err := json.Marshal(m); err == nil {
		l.FieldProvenance = string(b)
	}
}

// Rejected is a lead and the reason the validator gave.
type Rejected struct {
	Lead   *Lead
	Reason string
}

// ValidateAll is validate_and_clean_leads (full) or validate_and_clean_leads_light.
func ValidateAll(leads []*Lead, light bool) (valid []*Lead, rejected []Rejected) {
	for _, l := range leads {
		var ok bool
		var reason string
		if light {
			ok, reason = ValidateLeadLight(l)
		} else {
			ok, reason = ValidateLead(l)
		}
		if ok {
			valid = append(valid, l)
		} else {
			rejected = append(rejected, Rejected{l, reason})
		}
	}
	return valid, rejected
}
