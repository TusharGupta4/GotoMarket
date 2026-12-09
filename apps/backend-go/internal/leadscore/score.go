package leadscore

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// Lead is the accessor Score reads. Get returns the field's decoded value (nil, string, bool,
// json.Number / int / float64, []any, map[string]any) and false for an absent key. leadsread.Lead
// satisfies it; MapLead covers Lead.from_dict inline bodies (unknown keys are simply never read).
//
// Wrong-typed values are scored as a Python dataclass would: they are not validated at
// construction, so e.g. email=5 raises TypeError inside score_lead. ScoreE reports that as a
// *PyError; the inline-body route answers 422 for it.
type Lead interface {
	Get(key string) (any, bool)
}

// MapLead is a Lead over a decoded JSON object.
type MapLead map[string]any

// Get implements Lead.
func (m MapLead) Get(key string) (any, bool) { v, ok := m[key]; return v, ok }

// PyError is the Python exception score_lead would raise for a wrong-typed field.
type PyError struct{ Kind, Msg string }

func (e *PyError) Error() string { return e.Kind + ": " + e.Msg }

// Score is score_lead; a wrong-typed field (where Python raises) scores 0, use ScoreE to see the error.
func Score(l Lead, reliability *float64) int {
	n, _ := ScoreE(l, reliability)
	return n
}

// ScoreE is score_lead, returning *PyError where Python would raise.
func ScoreE(l Lead, reliability *float64) (int, error) {
	get := func(k string) any { v, _ := l.Get(k); return v }
	if sp := resolveScoringProfile(l, get); sp != nil && !sp.IsLegacyDefault {
		return scoreWithProfile(l, get, sp, reliability)
	}
	score := 0

	if hasValue(get("website")) {
		score += weights["has_website"]
	}
	hasEmail, err := emailPresent(get("email"))
	if err != nil {
		return 0, err
	}
	if hasEmail {
		score += weights["has_email"]
	}
	hasPhone := hasValue(get("phone"))
	if hasPhone {
		score += weights["has_phone"]
	}
	hasLinkedin := hasValue(get("linkedin_url"))
	if hasLinkedin {
		score += weights["has_linkedin"]
	}

	switch NormalizeBand(get("company_size")) {
	case "51-200", "201-500", "500+":
		score += weights["company_size_large"]
	}

	if pyTruthy(get("specialization")) {
		specLower, err := pyLowerOf(get("specialization"))
		if err != nil {
			return 0, err
		}
		matched := false
		for _, pref := range icp.PreferredSpecialization {
			p := pyLower(pref)
			if strings.Contains(specLower, p) || strings.Contains(p, specLower) {
				score += weights["specialization_match"]
				matched = true
				break
			}
		}
		if !matched {
			for _, ind := range icp.TargetIndustries {
				p := pyLower(ind)
				if strings.Contains(specLower, p) || strings.Contains(p, specLower) {
					score += weights["specialization_match"] / 2
					break
				}
			}
		}
	}

	if pyTruthy(get("industry_tags")) {
		tags, err := pyLowerOf(get("industry_tags"))
		if err != nil {
			return 0, err
		}
		matches := 0
		for _, pref := range icp.PreferredSpecialization {
			if strings.Contains(tags, pyLower(pref)) {
				matches++
			}
		}
		if matches >= 2 {
			score += 5
		}
	}

	if city, ok := get("city").(string); ok {
		if containsStr(icp.Tier1Cities, city) {
			score += weights["tier1_city"]
		} else if containsStr(icp.TargetCities, city) {
			score += weights["tier1_city"] / 2
		}
	}

	if hasValue(get("contact_person")) {
		score += weights["decision_maker_found"]
	}

	if dm, ok := get("decision_makers").(string); ok && dm != "" {
		if n, ok := jsonLen(dm); ok && n >= 2 {
			score += 5
		}
	}

	contacts := 0
	for _, b := range []bool{hasEmail, hasPhone, hasLinkedin, pyTruthy(get("twitter_url"))} {
		if b {
			contacts++
		}
	}
	if contacts >= 3 {
		score += weights["multiple_contacts"]
	}

	if pyTruthy(get("founded_year")) {
		score += 3
	}
	if pyTruthy(get("revenue_range")) {
		score += 3
	}
	if pyTruthy(get("glassdoor_rating")) {
		score += 2
	}

	if score > 100 {
		score = 100
	}
	return ApplyReliability(score, reliability), nil
}

// ApplyReliability is _apply_source_reliability: clamp(round(base + SWING*(r-0.5)), 0, 100) with
// Python's banker's round; nil is the identity.
func ApplyReliability(score int, r *float64) int {
	if r == nil {
		return score
	}
	// The explicit float64 conversion stops the compiler fusing this into an FMA on arm64,
	// which would round differently from Python at exact .5 ties.
	adjusted := math.RoundToEven(float64(score) + float64(ReliabilitySwing*(*r-0.5)))
	if adjusted < 0 {
		return 0
	}
	if adjusted > 100 {
		return 100
	}
	return int(adjusted)
}

// hasValue is `bool(x) and x not in ("N/A", "nan", "")`.
func hasValue(v any) bool {
	if !pyTruthy(v) {
		return false
	}
	if s, ok := v.(string); ok {
		return s != "N/A" && s != "nan"
	}
	return true
}

// emailPresent is Lead.has_email, whose `"@" in self.email` raises TypeError for a number.
func emailPresent(v any) (bool, error) {
	if !hasValue(v) {
		return false, nil
	}
	switch x := v.(type) {
	case string:
		return strings.Contains(x, "@"), nil
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok && s == "@" {
				return true, nil
			}
		}
		return false, nil
	case map[string]any:
		_, ok := x["@"]
		return ok, nil
	}
	return false, &PyError{"TypeError", fmt.Sprintf("argument of type '%s' is not iterable", pyTypeName(v))}
}

func pyTypeName(v any) string {
	switch v.(type) {
	case bool:
		return "bool"
	case json.Number:
		if strings.ContainsAny(v.(json.Number).String(), ".eE") {
			return "float"
		}
		return "int"
	case float64:
		return "float"
	}
	return "int"
}

func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case *string:
		return x != nil && *x != ""
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case json.Number:
		f, _ := strconv.ParseFloat(x.String(), 64)
		return f != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// pyLowerOf is `value.lower()`: AttributeError for anything but a str.
func pyLowerOf(v any) (string, error) {
	if s, ok := v.(string); ok {
		return pyLower(s), nil
	}
	return "", &PyError{"AttributeError", fmt.Sprintf("'%s' object has no attribute 'lower'", pyTypeNameAny(v))}
}

func pyTypeNameAny(v any) string {
	switch v.(type) {
	case []any:
		return "list"
	case map[string]any:
		return "dict"
	}
	return pyTypeName(v)
}

// pyLower is str.lower; Go's ToLower differs for U+0130 only among non-final-sigma cases.
func pyLower(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "İ", "i̇"))
}

func containsStr(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// jsonLen is len(json.loads(s)) with Python's json grammar (NaN/Infinity accepted, duplicate object
// keys collapse). ok is false for invalid JSON and for values without a len (number, bool, null).
func jsonLen(s string) (int, bool) {
	p := &jparser{s: s}
	p.ws()
	n, ok := p.value(0)
	if !ok {
		return 0, false
	}
	p.ws()
	if p.i != len(p.s) || n < 0 {
		return 0, false
	}
	return n, true
}

type jparser struct {
	s string
	i int
}

func (p *jparser) ws() {
	for p.i < len(p.s) && strings.IndexByte(" \t\n\r", p.s[p.i]) >= 0 {
		p.i++
	}
}

// value parses one value and returns its len(), or -1 when it has none.
func (p *jparser) value(depth int) (int, bool) {
	if depth > 900 || p.i >= len(p.s) {
		return 0, false
	}
	switch c := p.s[p.i]; {
	case c == '"':
		_, n, ok := p.str()
		return n, ok
	case c == '[':
		p.i++
		p.ws()
		if p.i < len(p.s) && p.s[p.i] == ']' {
			p.i++
			return 0, true
		}
		count := 0
		for {
			p.ws()
			if _, ok := p.value(depth + 1); !ok {
				return 0, false
			}
			count++
			p.ws()
			if p.i >= len(p.s) {
				return 0, false
			}
			if p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.s[p.i] == ']' {
				p.i++
				return count, true
			}
			return 0, false
		}
	case c == '{':
		p.i++
		p.ws()
		keys := map[string]bool{}
		if p.i < len(p.s) && p.s[p.i] == '}' {
			p.i++
			return 0, true
		}
		for {
			p.ws()
			if p.i >= len(p.s) || p.s[p.i] != '"' {
				return 0, false
			}
			k, _, ok := p.str()
			if !ok {
				return 0, false
			}
			p.ws()
			if p.i >= len(p.s) || p.s[p.i] != ':' {
				return 0, false
			}
			p.i++
			p.ws()
			if _, ok := p.value(depth + 1); !ok {
				return 0, false
			}
			keys[k] = true
			p.ws()
			if p.i >= len(p.s) {
				return 0, false
			}
			if p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.s[p.i] == '}' {
				p.i++
				return len(keys), true
			}
			return 0, false
		}
	}
	for _, lit := range []string{"true", "false", "null", "NaN", "Infinity", "-Infinity"} {
		if strings.HasPrefix(p.s[p.i:], lit) {
			p.i += len(lit)
			return -1, true
		}
	}
	return p.number()
}

func (p *jparser) number() (int, bool) {
	j := p.i
	if j < len(p.s) && p.s[j] == '-' {
		j++
	}
	digits := func() int {
		st := j
		for j < len(p.s) && p.s[j] >= '0' && p.s[j] <= '9' {
			j++
		}
		return j - st
	}
	if j < len(p.s) && p.s[j] == '0' {
		j++
	} else if digits() == 0 {
		return 0, false
	}
	if j+1 < len(p.s) && p.s[j] == '.' && p.s[j+1] >= '0' && p.s[j+1] <= '9' {
		j++
		digits()
	}
	if j < len(p.s) && (p.s[j] == 'e' || p.s[j] == 'E') {
		k := j + 1
		if k < len(p.s) && (p.s[k] == '+' || p.s[k] == '-') {
			k++
		}
		if k < len(p.s) && p.s[k] >= '0' && p.s[k] <= '9' {
			j = k
			digits()
		}
	}
	p.i = j
	return -1, true
}

// str parses a JSON string, returning a collision-free key and its length in code points
// (a valid surrogate pair counts once, as in Python).
func (p *jparser) str() (string, int, bool) {
	p.i++
	var units []rune
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '"':
			p.i++
			n := 0
			var key strings.Builder
			for i := 0; i < len(units); i++ {
				if units[i] >= 0xD800 && units[i] < 0xDC00 && i+1 < len(units) && units[i+1] >= 0xDC00 && units[i+1] < 0xE000 {
					fmt.Fprintf(&key, "%x,", 0x10000+(units[i]-0xD800)<<10+(units[i+1]-0xDC00))
					i++
				} else {
					fmt.Fprintf(&key, "%x,", units[i])
				}
				n++
			}
			return key.String(), n, true
		case c < 0x20:
			return "", 0, false
		case c == '\\':
			p.i++
			if p.i >= len(p.s) {
				return "", 0, false
			}
			e := p.s[p.i]
			switch e {
			case '"', '\\', '/':
				units = append(units, rune(e))
			case 'b':
				units = append(units, '\b')
			case 'f':
				units = append(units, '\f')
			case 'n':
				units = append(units, '\n')
			case 'r':
				units = append(units, '\r')
			case 't':
				units = append(units, '\t')
			case 'u':
				if p.i+4 >= len(p.s) {
					return "", 0, false
				}
				v, err := strconv.ParseUint(p.s[p.i+1:p.i+5], 16, 32)
				if err != nil || strings.ContainsAny(p.s[p.i+1:p.i+5], "+-_") {
					return "", 0, false
				}
				units = append(units, rune(v))
				p.i += 4
			default:
				return "", 0, false
			}
			p.i++
		default:
			r, sz := decodeRune(p.s[p.i:])
			units = append(units, r)
			p.i += sz
		}
	}
	return "", 0, false
}

func decodeRune(s string) (rune, int) { return utf8.DecodeRuneInString(s) }

func resolveScoringProfile(l Lead, get func(string) any) *searchprofile.SearchProfile {
	if raw := get("search_profile"); raw != nil {
		switch x := raw.(type) {
		case *searchprofile.SearchProfile:
			return x
		case string:
			if sp, err := searchprofile.DecodeJSON([]byte(x)); err == nil && sp != nil {
				return sp
			}
		case map[string]any:
			if b, err := json.Marshal(x); err == nil {
				if sp, err := searchprofile.DecodeJSON(b); err == nil && sp != nil {
					return sp
				}
			}
		}
	}
	prov := parseScoreProvenance(get("field_provenance"))
	if pid, _ := prov["profile_id"].(string); pid != "" {
		if pre := searchprofile.PresetByID(pid); pre != nil {
			if tt, _ := prov["target_type"].(string); tt != "" {
				switch tt {
				case searchprofile.TargetRoleInvestor:
					return searchprofile.PresetStartupInvestors()
				case searchprofile.TargetRolePartner:
					return searchprofile.PresetChannelPartners()
				}
			}
			return pre
		}
	}
	if tt, _ := prov["target_type"].(string); tt != "" {
		switch tt {
		case searchprofile.TargetRoleInvestor:
			return searchprofile.PresetStartupInvestors()
		case searchprofile.TargetRolePartner:
			return searchprofile.PresetChannelPartners()
		case searchprofile.TargetRoleCustomer:
			if pid, _ := prov["profile_id"].(string); pid == searchprofile.PresetIDEduICloudEMS {
				return searchprofile.PresetEducationICloudEMS()
			}
			p := searchprofile.PresetB2BSaaSCustomers()
			if spec, _ := get("specialization").(string); isEduSpecFallback(spec) {
				return searchprofile.PresetEducationICloudEMS()
			}
			return p
		}
	}
	if spec, _ := get("specialization").(string); isEduSpecFallback(spec) {
		return searchprofile.PresetEducationICloudEMS()
	}
	return nil
}

func isEduSpecFallback(spec string) bool {
	s := strings.ToLower(spec)
	if s == "" || strings.Contains(s, "investor") || strings.Contains(s, "vc ") || strings.Contains(s, "venture") {
		return false
	}
	for _, term := range []string{
		"university", "universities", "college", "colleges", "higher education",
		"engineering college", "management institute", "institute of technology",
		"business school", "polytechnic", "campus", "deemed university", "icloudems",
	} {
		if strings.Contains(s, term) {
			return true
		}
	}
	return false
}

func scoreWithProfile(l Lead, get func(string) any, p *searchprofile.SearchProfile, reliability *float64) (int, error) {
	company, _ := get("company").(string)
	website, _ := get("website").(string)
	desc, _ := get("description").(string)

	if ok, _ := searchprofile.ValidateEntity(company, website, desc, p); !ok {
		return 0, nil
	}
	if ok, _ := searchprofile.ValidateEntityCandidate(company, website, desc, p); !ok {
		return 0, nil
	}
	prov := parseScoreProvenance(get("field_provenance"))
	if provBool(prov, "website_mismatch") {
		return 0, nil
	}

	emailStr, err := strOrTypeErr(get("email"))
	if err != nil {
		return 0, err
	}
	hasEmail := strings.Contains(emailStr, "@")
	hasPhone := hasValue(get("phone"))
	hasLinkedin := hasValue(get("linkedin_url"))

	emailConf, _ := get("email_confidence").(string)
	emailProv, _ := get("email_provider").(string)
	phoneProv, _ := get("phone_provider").(string)

	emailVerified := hasEmail && (provBool(prov, "email_verified_on_site") ||
		emailConf == "website_verified" || emailConf == "smtp_verified" ||
		emailConf == "verified" || emailProv == "official_website")
	phoneVerified := hasPhone && (provBool(prov, "phone_verified_on_site") || phoneProv == "official_website")

	emailBad := false
	if hasEmail && !searchprofile.CleanEmailForProfile(emailStr, website, emailVerified, p) {
		emailBad = true
		emailVerified = false
	}

	rawLowPrompt := strings.ToLower(p.RawPrompt)
	hasGovHint := strings.Contains(rawLowPrompt, "government") || strings.Contains(rawLowPrompt, "public sector")
	_, hasWebVerKey := prov["website_verified"]
	hasValidWeb := hasValue(website) &&
		!leadweb.IsPlatformOrDirectoryDomain(website) &&
		!leadweb.MatchesDomainList(website, p.ExclusionRules.ExcludedDomains) &&
		!(p.EffectiveEntityMode() != searchprofile.EntityEducationalInstitution && !hasGovHint && leadweb.IsGovOrAcademicDomain(website))
	websiteVerified := provBool(prov, "website_verified") ||
		(!hasWebVerKey && hasValidWeb && (emailVerified || phoneVerified))

	pw := func(key string, def int) int {
		if v, ok := p.Scoring.Weights[key]; ok {
			return v
		}
		if v, ok := weights[key]; ok {
			return v
		}
		return def
	}

	score := 0
	if hasValidWeb {
		score += pw("has_website", 10)
		if websiteVerified {
			score += pw("verified_official_bonus", 8)
		}
		if p.ICPCriteria.RequireAcademicDomain && leadweb.IsAcademicDomain(website) && websiteVerified {
			score += 10
		}
	}

	if hasEmail && !emailBad {
		if emailVerified {
			bonus := p.Scoring.VerifiedEmailBonus
			if bonus == 0 {
				bonus = 5
			}
			score += pw("has_email", 10) + bonus
		} else {
			score += 3 // unverified/directory email earns small partial credit only
		}
	}
	if hasPhone {
		if phoneVerified {
			score += pw("has_phone", 10)
		} else {
			score += 4
		}
	}
	if hasLinkedin {
		score += pw("has_linkedin", 5)
	}

	evidenceText := buildEvidenceText(get, prov)
	rawPromptLow := strings.ToLower(strings.TrimSpace(p.RawPrompt))

	relevancePts, relevanceHits := 0, 0
	switch searchprofile.EffectiveTargetRole(p) {
	case searchprofile.TargetRoleInvestor:
		relevancePts, relevanceHits = scoreInvestorEvidenceWithHits(get, p, evidenceText, prov)
	case searchprofile.TargetRolePartner:
		relevancePts, relevanceHits = scoreCustomerOrPartnerEvidenceWithHits(get, p, evidenceText, prov, rawPromptLow, pw)
	default:
		relevancePts, relevanceHits = scoreCustomerOrPartnerEvidenceWithHits(get, p, evidenceText, prov, rawPromptLow, pw)
	}
	score += relevancePts

	if city, ok := get("city").(string); ok && city != "" {
		score += scoreGeography(city, p, pw("tier1_city", 10))
	}

	// Decision maker match against configured profile titles.
	dmPts := scoreDecisionMakerEvidence(get, p, pw("decision_maker_found", 15))
	score += dmPts

	verifiedContacts := 0
	if emailVerified {
		verifiedContacts++
	}
	if phoneVerified {
		verifiedContacts++
	}
	if hasLinkedin {
		verifiedContacts++
	}
	if pyTruthy(get("twitter_url")) {
		verifiedContacts++
	}
	if verifiedContacts >= 3 {
		score += pw("multiple_contacts", 5)
	}

	if pyTruthy(get("founded_year")) {
		score += 3
	}
	if pyTruthy(get("revenue_range")) {
		score += 3
	}

	if p.Scoring.MissingRequiredFieldPenalty > 0 && len(p.RequiredFields) > 0 {
		for _, rf := range p.RequiredFields {
			if !leadHasRequiredField(rf, hasValidWeb, hasEmail && !emailBad, hasPhone, dmPts > 0) {
				score -= p.Scoring.MissingRequiredFieldPenalty
			}
		}
	}

	hasTopicConstraints := len(p.ICPCriteria.Keywords) > 0 || len(p.TargetIndustries) > 0 || searchprofile.EffectiveTargetRole(p) == searchprofile.TargetRoleInvestor
	verifyReason, _ := prov["website_verify_reason"].(string)
	siteFailedCheck := hasWebVerKey && !websiteVerified && (verifyReason == "website_unfetched" || verifyReason == "website_unreachable_or_parked" || verifyReason == "website_directory_or_article_page")
	isDirOnly := provBool(prov, "directory_only") || (!websiteVerified && !emailVerified && !phoneVerified)
	unqualifiedUnverified := siteFailedCheck || ((hasWebVerKey || !hasValidWeb) && hasTopicConstraints && relevanceHits == 0) || (!hasValidWeb && (!hasEmail || emailBad) && !hasPhone && !hasLinkedin)
	if isDirOnly {
		capScore := p.UnverifiedScoreCap()
		// Off-target, unreachable, or unverified entries lacking real evidence or valid contacts stay unqualified (< 30).
		if unqualifiedUnverified && capScore > 24 {
			capScore = 24
		}
		if score > capScore {
			score = capScore
		}
	} else if websiteVerified && !emailVerified && score > 68 {
		score = 68
	}

	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	out := ApplyReliability(score, reliability)
	if isDirOnly {
		capScore := p.UnverifiedScoreCap()
		if unqualifiedUnverified && capScore > 24 {
			capScore = 24
		}
		if out > capScore {
			out = capScore
		}
	}
	return out, nil
}

func scoreInvestorEvidence(get func(string) any, p *searchprofile.SearchProfile, evidenceText string, prov map[string]any) int {
	pts, _ := scoreInvestorEvidenceWithHits(get, p, evidenceText, prov)
	return pts
}

func scoreInvestorEvidenceWithHits(get func(string) any, p *searchprofile.SearchProfile, evidenceText string, prov map[string]any) (int, int) {
	pts := 0
	thesisHits := 0
	// Weak generic keywords must not inflate Investor Fit (hygiene only — hard criteria unchanged).
	for _, kw := range searchprofile.FilterWeakICPKeywords(p.ICPCriteria.Keywords) {
		k := strings.ToLower(strings.TrimSpace(kw))
		if len(k) >= 2 && leadweb.ContainsTokenBoundary(evidenceText, k) {
			thesisHits++
		}
	}
	for _, ind := range p.TargetIndustries {
		for _, w := range strings.Fields(strings.ToLower(ind)) {
			if len(w) < 3 || w == "investors" || w == "venture" || w == "capital" {
				continue
			}
			if searchprofile.IsWeakICPKeyword(w) {
				continue
			}
			if leadweb.ContainsTokenBoundary(evidenceText, w) {
				thesisHits++
			}
		}
	}
	// matched_criteria: ignore website_verified chrome and weak keyword echoes.
	if mc, ok := prov["matched_criteria"].([]any); ok {
		for _, raw := range mc {
			tag, _ := raw.(string)
			tag = strings.ToLower(strings.TrimSpace(tag))
			if tag == "" || tag == "website_verified" || tag == "website_verified_investor" {
				continue
			}
			if strings.HasPrefix(tag, "keyword:") {
				kw := strings.TrimPrefix(tag, "keyword:")
				if searchprofile.IsWeakICPKeyword(kw) {
					continue
				}
			}
			thesisHits++
		}
	}
	switch {
	case thesisHits >= 3:
		pts += 20
	case thesisHits == 2:
		pts += 15
	case thesisHits == 1:
		pts += 8
	}

	fundingStage, _ := get("funding_stage").(string)
	stageHay := strings.ToLower(fundingStage + " " + evidenceText)
	stageMatched := false
	for _, st := range p.InvestmentStage {
		if s := strings.ToLower(strings.TrimSpace(st)); s != "" && leadweb.ContainsTokenBoundary(stageHay, s) {
			stageMatched = true
			break
		}
	}
	if stageMatched {
		pts += 15
		thesisHits++
	} else if len(p.InvestmentStage) == 0 && (strings.Contains(stageHay, "seed") || strings.Contains(stageHay, "series")) {
		pts += 10
	}
	return pts, thesisHits
}

func scoreCustomerOrPartnerEvidence(get func(string) any, p *searchprofile.SearchProfile, evidenceText string, prov map[string]any, rawPromptLow string, pw func(string, int) int) int {
	pts, _ := scoreCustomerOrPartnerEvidenceWithHits(get, p, evidenceText, prov, rawPromptLow, pw)
	return pts
}

func scoreCustomerOrPartnerEvidenceWithHits(get func(string) any, p *searchprofile.SearchProfile, evidenceText string, prov map[string]any, rawPromptLow string, pw func(string, int) int) (int, int) {
	pts := 0
	if p.TargetRoleLabel() == searchprofile.TargetRoleCustomer {
		switch NormalizeBand(get("company_size")) {
		case "51-200", "201-500", "500+":
			pts += pw("company_size_large", 15)
		}
	}
	if pyTruthy(get("hiring_signals")) {
		pts += 5
	}
	// Do NOT award specialization credit if Specialization is simply an echo of the user's raw search prompt.
	specStr, _ := get("specialization").(string)
	specLow := strings.ToLower(strings.TrimSpace(specStr))
	isPromptEcho := rawPromptLow != "" && (specLow == rawPromptLow || (len(specLow) > 40 && strings.Contains(rawPromptLow, specLow)))

	hits := 0
	realEvidenceHits := 0
	for _, kw := range searchprofile.FilterWeakICPKeywords(p.ICPCriteria.Keywords) {
		k := strings.ToLower(strings.TrimSpace(kw))
		if len(k) >= 2 && leadweb.ContainsTokenBoundary(evidenceText, k) {
			hits++
			realEvidenceHits++
		}
	}
	if !isPromptEcho && specLow != "" {
		// Do not count profile-stamped labels ("Customer · ...") as independent company relevance.
		isStampedPrefix := strings.HasPrefix(specLow, "customer ·") || strings.HasPrefix(specLow, "investor ·") || strings.HasPrefix(specLow, "partner ·")
		if !isStampedPrefix {
			for _, ind := range p.TargetIndustries {
				il := strings.ToLower(ind)
				if searchprofile.IsWeakICPKeyword(il) {
					continue
				}
				if strings.Contains(specLow, il) || strings.Contains(il, specLow) {
					hits += 2
					realEvidenceHits += 2
					break
				}
			}
		}
	}
	// matched_criteria may include auto tags like "website_verified" and keyword:* echoes.
	// Count only substantive non-generic keyword/stage/city evidence — never double-count
	// website_verified as ICP relevance.
	if mc, ok := prov["matched_criteria"].([]any); ok {
		for _, raw := range mc {
			tag, _ := raw.(string)
			tag = strings.ToLower(strings.TrimSpace(tag))
			if tag == "" || tag == "website_verified" || tag == "website_verified_investor" {
				continue
			}
			if strings.HasPrefix(tag, "keyword:") {
				kw := strings.TrimPrefix(tag, "keyword:")
				if searchprofile.IsWeakICPKeyword(kw) {
					continue
				}
			}
			hits++
			realEvidenceHits++
		}
	}
	specWeight := pw("specialization_match", 20)
	switch {
	case hits >= 3:
		pts += specWeight
	case hits == 2:
		pts += (specWeight * 3) / 4
	case hits == 1:
		pts += specWeight / 2
	}
	return pts, realEvidenceHits
}

func scoreGeography(city string, p *searchprofile.SearchProfile, cityWeight int) int {
	cl := strings.ToLower(strings.TrimSpace(city))
	if cl == "" {
		return 0
	}
	for _, tc := range p.Geography.Cities {
		if strings.EqualFold(strings.TrimSpace(tc), cl) {
			return cityWeight
		}
	}
	if containsStr(icp.Tier1Cities, city) {
		return cityWeight
	}
	if containsStr(icp.TargetCities, city) {
		return cityWeight / 2
	}
	return 0
}

func scoreDecisionMakerEvidence(get func(string) any, p *searchprofile.SearchProfile, dmWeight int) int {
	if !hasValue(get("contact_person")) {
		return 0
	}
	pts := dmWeight
	title, _ := get("contact_title").(string)
	if title != "" && len(p.DecisionMakerTitles) > 0 {
		tl := strings.ToLower(title)
		matched := false
		for _, want := range p.DecisionMakerTitles {
			if strings.Contains(tl, strings.ToLower(want)) {
				matched = true
				break
			}
		}
		if matched {
			pts += 3
		}
	}
	if dm, ok := get("decision_makers").(string); ok && dm != "" {
		if n, ok := jsonLen(dm); ok && n >= 2 {
			pts += 5
		}
	}
	return pts
}

func buildEvidenceText(get func(string) any, prov map[string]any) string {
	var parts []string
	// Exclude profile-stamped industry_tags from independent keyword evidence; rely on observed fields.
	for _, k := range []string{"company", "description", "technologies", "hiring_signals", "funding_stage", "investors"} {
		if s, ok := get(k).(string); ok && s != "" {
			parts = append(parts, s)
		}
	}
	if mc, ok := prov["matched_criteria"].([]any); ok {
		for _, x := range mc {
			if s, ok := x.(string); ok {
				parts = append(parts, s)
			}
		}
	}
	return strings.ToLower(strings.Join(parts, " "))
}

func strOrTypeErr(v any) (string, error) {
	if !hasValue(v) {
		return "", nil
	}
	switch x := v.(type) {
	case string:
		return x, nil
	case []any, map[string]any:
		ok, err := emailPresent(v)
		if err != nil {
			return "", err
		}
		if ok {
			return "@", nil
		}
		return "", nil
	}
	return "", &PyError{"TypeError", fmt.Sprintf("argument of type '%s' is not iterable", pyTypeName(v))}
}

func leadHasRequiredField(name string, hasWeb, hasEmail, hasPhone, hasDM bool) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "website":
		return hasWeb
	case "email":
		return hasEmail
	case "phone":
		return hasPhone
	case "decision_maker", "decision_makers", "contact_person":
		return hasDM
	}
	return true
}

func parseScoreProvenance(v any) map[string]any {
	out := map[string]any{}
	switch raw := v.(type) {
	case map[string]any:
		return raw
	case string:
		s := strings.TrimSpace(raw)
		if s != "" && strings.HasPrefix(s, "{") {
			_ = json.Unmarshal([]byte(s), &out)
		}
	}
	return out
}

func provBool(m map[string]any, key string) bool {
	v, ok := m[key].(bool)
	return ok && v
}
