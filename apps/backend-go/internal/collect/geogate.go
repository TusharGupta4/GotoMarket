package collect

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// Geo-relevance gate: when the query/ICP explicitly names a market (Netherlands,
// Germany, ...), leads with concrete evidence from ANOTHER market are dropped
// before scoring. This is the fix for narrow-geo ICPs (e.g. "Netherlands ...
// cybersecurity") returning India/US companies: the legacy pipeline had no
// geographic relevance check at all, and the India-biased strategies actively
// produced India leads. Evidence rules (conservative — unknown stays):
//
//   - the lead's domain ccTLD belongs to a different market -> drop
//     (m.rbi.org.in for an NL ICP),
//   - the lead's city belongs to a different market or is the legacy "India"
//     default -> drop,
//   - no geo evidence -> keep (scoring decides).

const (
	GeoConfirmedInState    = "confirmed_in_state"
	GeoConfirmedOutOfState = "confirmed_out_of_state"
	GeoUnknown             = "unknown"
)

type geoVerdict struct {
	keep   bool
	reason string
}

func (m *marketSpec) judge(l *Lead) geoVerdict {
	if l.Email != "" {
		// email domains of free providers are not company-geo evidence
		if !emailProviderFree(l.Email) {
			if cc := domainCC(l.Email[strings.LastIndex(l.Email, "@")+1:]); cc != "" && cc != m.cc && cc != "com" {
				if otherMarket(cc) != nil {
					return geoVerdict{false, "email domain ." + cc}
				}
			}
		}
	}
	if cc := domainCC(DomainFromURL(l.Website)); cc != "" && cc != m.cc && cc != "com" {
		if otherMarket(cc) != nil {
			return geoVerdict{false, "website ." + cc}
		}
	}
	if l.LinkedinURL != "" {
		if cc := domainCC(hostOf(l.LinkedinURL)); cc != "" && cc != m.cc && cc != "com" && otherMarket(cc) != nil {
			return geoVerdict{false, "linkedin ." + cc}
		}
	}
	if m.contradictsCity(l.City) {
		return geoVerdict{false, "city " + l.City}
	}
	if m.contradictsCity(l.State) {
		return geoVerdict{false, "state " + l.State}
	}
	return geoVerdict{true, ""}
}

// otherMarket maps a ccTLD to a known market ("in" -> the legacy India market).
func otherMarket(cc string) *marketSpec {
	for i := range marketSpecs {
		if marketSpecs[i].cc == cc {
			return &marketSpecs[i]
		}
	}
	if cc == "in" {
		return &legacyIndiaMarket
	}
	return nil
}

// legacyIndiaMarket lets contradictsCity reason about India as a market even
// though it is the (unspecifiable) legacy default.
var legacyIndiaMarket = marketSpec{label: "India", key: "in", cc: "in", region: "india"}

// emailProviderFree reports free mail providers (gmail etc.) whose domain says
// nothing about the company's geography.
func emailProviderFree(email string) bool {
	d := strings.ToLower(email[strings.LastIndex(email, "@")+1:])
	return knownEmailProviders[d]
}

// geoStage is the geo_relevance pipeline stage: enforces explicit market geo rules
// from the query or active SearchProfile (dropping foreign-market and out-of-state
// contradictions conservatively while keeping records with no geo contradiction).
func (j *job) geoStage(ctx context.Context, leads []*Lead) ([]*Lead, error) {
	return j.runGeoGate(ctx, leads, "geo_relevance")
}

// postEnrichGeoStage re-evaluates state-level geographic relevance after enrichment
// fills structured city/state/address and website descriptions.
func (j *job) postEnrichGeoStage(ctx context.Context, leads []*Lead) ([]*Lead, error) {
	hasCities := j.profile != nil && !j.profile.IsLegacyDefault && len(j.profile.Geography.Cities) > 0
	if len(targetIndianStates(j.query, j.profile)) == 0 && !hasCities {
		return leads, nil
	}
	return j.runGeoGate(ctx, leads, "post_enrich_geo_relevance")
}

func (j *job) runGeoGate(ctx context.Context, leads []*Lead, stageName string) ([]*Lead, error) {
	m := geoNamed(j.query)
	targetStates := targetIndianStates(j.query, j.profile)
	target := ""
	switch {
	case len(targetStates) > 0:
		target = strings.Join(targetStates, ", ")
	case m != nil:
		target = m.label
	case j.profile != nil && !j.profile.IsLegacyDefault:
		target = profileMarketLabel(j.profile)
	}
	if target == "" {
		return leads, nil
	}
	id, err := j.createStage(ctx, stageName)
	if err != nil {
		return nil, err
	}
	var keep []*Lead
	var reasons counter
	for _, l := range leads {
		if v := judgeLeadGeography(l, j.query, j.profile); v.keep {
			if len(targetStates) > 0 {
				status, matchedState, _ := classifyLeadStateGeography(l, targetStates)
				stampGeoProvenance(l, status, matchedState)
			}
			if isIndiaOnlyProfile(j.query, j.profile) {
				if scope, _ := ClassifyIndiaGeoEntityScope(l); scope != "" {
					setLeadFieldProvenance(l, map[string]any{"geo_entity_scope": scope})
				}
			}
			keep = append(keep, l)
		} else {
			reasons.add(v.reason)
		}
	}
	if len(keep) == 0 {
		keep = []*Lead{}
	}
	if err := j.completeStage(ctx, id, StageResult{InputCount: len(leads), OutputCount: len(keep),
		RejectedCount: len(leads) - len(keep),
		Details:       pyDumps(dict{{"market", target}, {"reasons", reasons.dict()}})}); err != nil {
		return nil, err
	}
	if dropped := len(leads) - len(keep); dropped > 0 {
		j.progress(stageName, fmt.Sprintf("🌍 Geo gate (%s): dropped %d leads outside target geography", target, dropped))
	}
	return keep, nil
}

var reUSStateCity = regexp.MustCompile(`^[A-Za-z.\s]{2,35},\s*(?:AL|AK|AZ|AR|CA|CO|CT|DE|FL|GA|HI|ID|IL|IN|IA|KS|KY|LA|ME|MD|MA|MI|MN|MS|MO|MT|NE|NV|NH|NJ|NM|NY|NC|ND|OH|OK|OR|PA|RI|SC|SD|TN|TX|UT|VT|VA|WA|WV|WI|WY|DC)$`)
var reUSAddressCue = regexp.MustCompile(`\b(?:AL|AK|AZ|AR|CA|CO|CT|DE|FL|GA|HI|ID|IL|IN|IA|KS|KY|LA|ME|MD|MA|MI|MN|MS|MO|MT|NE|NV|NH|NJ|NM|NY|NC|ND|OH|OK|OR|PA|RI|SC|SD|TN|TX|UT|VT|VA|WA|WV|WI|WY|DC)\s+\d{5}\b|,\s*(?:Connecticut|California|Massachusetts|New York|Texas|Illinois|Pennsylvania|Virginia|Washington|Florida|New Jersey)\b`)
var reYellowPagesUSPath = regexp.MustCompile(`(?i)^/[a-z0-9-]+-(?:al|ak|az|ar|ca|co|ct|de|fl|ga|hi|id|il|in|ia|ks|ky|la|me|md|ma|mi|mn|ms|mo|mt|ne|nv|nh|nj|nm|ny|nc|nd|oh|ok|or|pa|ri|sc|sd|tn|tx|ut|vt|va|wa|wv|wi|wy|dc)(?:/|$)`)

func profileMarketLabel(p *searchprofile.SearchProfile) string {
	if p == nil {
		return ""
	}
	if len(p.Geography.Countries) > 0 {
		return p.Geography.Countries[0]
	}
	switch strings.ToLower(strings.TrimSpace(p.Geography.Region)) {
	case "india", "in":
		return "India"
	case "us", "usa":
		return "United States"
	case "uk":
		return "United Kingdom"
	case "eu":
		return "Europe"
	}
	return ""
}

func judgeLeadGeography(l *Lead, query string, p *searchprofile.SearchProfile) geoVerdict {
	if m := geoNamed(query); m != nil {
		if v := m.judge(l); !v.keep {
			return v
		}
	}
	if p != nil && !p.IsLegacyDefault && profileMarketLabel(p) != "" {
		if v := judgeProfileGeography(l, p); !v.keep {
			return v
		}
	}
	if states := targetIndianStates(query, p); len(states) > 0 {
		return judgeIndianStateGeography(l, states)
	}
	if p != nil && !p.IsLegacyDefault && len(p.Geography.Cities) > 0 {
		if v := judgeProfileCityGeography(l, p.Geography.Cities); !v.keep {
			return v
		}
	}
	return geoVerdict{true, ""}
}

func targetIndianStates(query string, p *searchprofile.SearchProfile) []string {
	var states []string
	if p != nil && !p.IsLegacyDefault {
		for _, s := range p.Geography.States {
			if c := searchprofile.CanonicalIndianState(s); c != "" {
				states = append(states, c)
			}
		}
	}
	if len(states) == 0 {
		states = searchprofile.ExtractIndianStates(query)
	}
	return states
}

func judgeIndianStateGeography(l *Lead, targetStates []string) geoVerdict {
	status, _, reason := classifyLeadStateGeography(l, targetStates)
	if status == GeoConfirmedOutOfState {
		return geoVerdict{false, reason}
	}
	return geoVerdict{true, ""}
}

func classifyLeadStateGeography(l *Lead, targetStates []string) (status, matchedState, reason string) {
	if l == nil || len(targetStates) == 0 {
		return GeoUnknown, "", ""
	}
	targetSet := make(map[string]bool, len(targetStates))
	for _, s := range targetStates {
		targetSet[s] = true
	}

	// 1. Positive target-state evidence (including a campus in target state even if HQ is elsewhere).
	if st := searchprofile.CanonicalIndianState(l.State); st != "" && targetSet[st] {
		return GeoConfirmedInState, st, ""
	}
	if st := searchprofile.IndianStateForCity(l.City); st != "" && targetSet[st] {
		return GeoConfirmedInState, st, ""
	}
	structuredLoc := strings.TrimSpace(strings.Join([]string{l.Address, l.City, l.State}, " "))
	for _, st := range searchprofile.FindIndianStatesInText(structuredLoc) {
		if targetSet[st] {
			return GeoConfirmedInState, st, ""
		}
	}
	textEvidence := strings.TrimSpace(strings.Join([]string{l.Company, l.Description, l.Notes}, " "))
	for _, st := range searchprofile.FindIndianStatesInText(textEvidence) {
		if targetSet[st] {
			return GeoConfirmedInState, st, ""
		}
	}

	// 2. Contradicting Indian state/city evidence with no target-state campus evidence.
	if st := searchprofile.CanonicalIndianState(l.State); st != "" && !targetSet[st] {
		return GeoConfirmedOutOfState, "", "state_mismatch_" + strings.ToLower(strings.ReplaceAll(st, " ", "_"))
	}
	if st := searchprofile.IndianStateForCity(l.City); st != "" && !targetSet[st] {
		return GeoConfirmedOutOfState, "", "state_mismatch_" + strings.ToLower(strings.ReplaceAll(st, " ", "_"))
	}
	for _, st := range searchprofile.FindIndianStatesInText(structuredLoc) {
		if !targetSet[st] {
			return GeoConfirmedOutOfState, "", "state_mismatch_" + strings.ToLower(strings.ReplaceAll(st, " ", "_"))
		}
	}
	for _, st := range searchprofile.FindIndianStatesInText(textEvidence) {
		if !targetSet[st] {
			return GeoConfirmedOutOfState, "", "state_mismatch_" + strings.ToLower(strings.ReplaceAll(st, " ", "_"))
		}
	}

	// 3. Unknown location: retain conservatively as unknown, never as geographically verified.
	return GeoUnknown, "", ""
}

func judgeProfileCityGeography(l *Lead, targetCities []string) geoVerdict {
	if l == nil || len(targetCities) == 0 {
		return geoVerdict{true, ""}
	}
	allowedCities := map[string]bool{}
	allowedStates := map[string]bool{}
	addCity := func(c string) {
		cl := strings.ToLower(strings.TrimSpace(c))
		if cl == "" {
			return
		}
		allowedCities[cl] = true
		if st := searchprofile.IndianStateForCity(cl); st != "" {
			allowedStates[st] = true
		}
	}
	for _, c := range targetCities {
		cl := strings.ToLower(strings.TrimSpace(c))
		addCity(cl)
		switch cl {
		case "mumbai", "bombay":
			addCity("mumbai")
			addCity("bombay")
			addCity("thane")
			addCity("navi mumbai")
		case "delhi", "new delhi":
			addCity("delhi")
			addCity("new delhi")
			addCity("noida")
			addCity("gurgaon")
			addCity("gurugram")
			addCity("faridabad")
			addCity("ghaziabad")
		case "bangalore", "bengaluru":
			addCity("bangalore")
			addCity("bengaluru")
		case "kolkata", "calcutta":
			addCity("kolkata")
			addCity("calcutta")
		case "chennai", "madras":
			addCity("chennai")
			addCity("madras")
		case "mysore", "mysuru":
			addCity("mysore")
			addCity("mysuru")
		case "trivandrum", "thiruvananthapuram":
			addCity("trivandrum")
			addCity("thiruvananthapuram")
		}
	}

	locText := strings.ToLower(strings.TrimSpace(strings.Join([]string{l.Address, l.City, l.State}, " ")))
	bodyText := strings.ToLower(strings.TrimSpace(strings.Join([]string{l.Company, l.Description, l.Notes}, " ")))
	combined := strings.TrimSpace(locText + " " + bodyText)
	for c := range allowedCities {
		if containsWord(combined, c) {
			return geoVerdict{true, ""}
		}
	}

	cityLow := strings.ToLower(strings.TrimSpace(l.City))
	if cityLow != "" && !allowedCities[cityLow] {
		if inList(indianCities, cityLow) || inList(usCities, cityLow) {
			return geoVerdict{false, "city_mismatch_" + strings.ReplaceAll(cityLow, " ", "_")}
		}
	}
	if len(allowedStates) > 0 {
		if st := searchprofile.CanonicalIndianState(l.State); st != "" && !allowedStates[st] {
			return geoVerdict{false, "state_mismatch_" + strings.ToLower(strings.ReplaceAll(st, " ", "_"))}
		}
		if st := searchprofile.IndianStateForCity(l.City); st != "" && !allowedStates[st] {
			return geoVerdict{false, "state_mismatch_" + strings.ToLower(strings.ReplaceAll(st, " ", "_"))}
		}
		for _, st := range searchprofile.FindIndianStatesInText(locText + " " + bodyText) {
			if !allowedStates[st] {
				return geoVerdict{false, "state_mismatch_" + strings.ToLower(strings.ReplaceAll(st, " ", "_"))}
			}
		}
	}
	for _, known := range indianCities {
		if !allowedCities[known] && containsWord(locText+" "+strings.ToLower(l.Company), known) {
			return geoVerdict{false, "city_mismatch_" + strings.ReplaceAll(known, " ", "_")}
		}
	}
	return geoVerdict{true, ""}
}

func stampGeoProvenance(l *Lead, status, matchedState string) {
	if l == nil || status == "" {
		return
	}
	m := map[string]any{}
	if strings.TrimSpace(l.FieldProvenance) != "" {
		_ = json.Unmarshal([]byte(l.FieldProvenance), &m)
	}
	m["geo_status"] = status
	if status == GeoConfirmedInState && matchedState != "" {
		m["verified_state"] = matchedState
		delete(m, "geo_location_unknown")
	} else if status == GeoUnknown {
		delete(m, "verified_state")
		m["geo_location_unknown"] = true
	}
	if b, err := json.Marshal(m); err == nil {
		l.FieldProvenance = string(b)
	}
}

func judgeProfileGeography(l *Lead, p *searchprofile.SearchProfile) geoVerdict {
	if l == nil || p == nil {
		return geoVerdict{true, ""}
	}
	reg := strings.ToLower(strings.TrimSpace(p.Geography.Region))
	hasCountry := func(name string) bool {
		for _, c := range p.Geography.Countries {
			if strings.EqualFold(strings.TrimSpace(c), name) {
				return true
			}
		}
		return false
	}
	isIndia := reg == "india" || reg == "in" || hasCountry("India")
	isUS := reg == "us" || reg == "usa" || hasCountry("United States")
	isUK := reg == "uk" || hasCountry("United Kingdom")
	isEU := reg == "eu" || hasCountry("Germany") || hasCountry("Netherlands") || hasCountry("France")
	for _, c := range p.Geography.Cities {
		cl := pyLower(c)
		if inList(indianCities, cl) {
			isIndia = true
		}
		if inList(usCities, cl) {
			isUS = true
		}
		for i := range marketSpecs {
			if marketSpecs[i].hasCity(c) {
				if marketSpecs[i].key == "uk" {
					isUK = true
				} else {
					isEU = true
				}
			}
		}
	}

	// Never contradict markets explicitly included in a multi-geography search (e.g. Bangalore AND San Francisco).
	ccWeb := domainCC(DomainFromURL(l.Website))
	ccMail := ""
	if l.Email != "" && strings.Contains(l.Email, "@") && !emailProviderFree(l.Email) {
		ccMail = domainCC(l.Email[strings.LastIndex(l.Email, "@")+1:])
	}
	cityLow := pyLower(l.City)
	stateLow := pyLower(l.State)
	locCombo := strings.TrimSpace(l.City + ", " + l.State)

	hasPositiveIndia := ccWeb == "in" || ccMail == "in" ||
		cityLow == "india" || inList(indianCities, cityLow) || inList(indianCities, stateLow) ||
		searchprofile.CanonicalIndianState(l.State) != "" || searchprofile.IndianStateForCity(l.City) != ""

	if !isIndia {
		if ccWeb == "in" || ccMail == "in" {
			return geoVerdict{false, "foreign_domain_.in"}
		}
		if cityLow == "india" || inList(indianCities, cityLow) || inList(indianCities, stateLow) {
			return geoVerdict{false, "foreign_city_" + l.City}
		}
	}
	if !isUS && (isIndia || isEU || isUK) {
		if ccWeb == "us" || ccMail == "us" {
			return geoVerdict{false, "foreign_website_.us"}
		}
		if reUSStateCity.MatchString(l.Company) || reUSStateCity.MatchString(locCombo) {
			return geoVerdict{false, "foreign_us_location"}
		}
		if inList(usCities, cityLow) || inList(usCities, stateLow) {
			return geoVerdict{false, "foreign_city_" + l.City}
		}
		if !hasPositiveIndia {
			if reUSAddressCue.MatchString(l.Description + " " + l.Notes) {
				return geoVerdict{false, "foreign_us_address_cue"}
			}
			srcHost := pyLower(hostOf(l.SourceURL))
			webHost := pyLower(DomainFromURL(l.Website))
			if strings.HasSuffix(srcHost, ".us.com") && strings.HasSuffix(webHost, ".edu") {
				return geoVerdict{false, "foreign_us_source_and_edu"}
			}
			if strings.Contains(srcHost, "yellowpages.com") && reYellowPagesUSPath.MatchString(urlparse(l.SourceURL).Path) {
				return geoVerdict{false, "foreign_us_yellowpages_path"}
			}
		}
	}
	if isIndia && !isUS && !isEU && !isUK && searchprofile.EffectiveTargetRole(p) != searchprofile.TargetRoleInvestor {
		scope, reason := ClassifyIndiaGeoEntityScope(l)
		if scope == "foreign_rep_office" {
			return geoVerdict{false, reason}
		}
		if scope == "indian_campus_foreign_org" {
			return geoVerdict{true, ""}
		}
	}
	if !isUK && !isEU && (isIndia || isUS) {
		for _, foreignCC := range []string{"uk", "de", "nl", "fr"} {
			if ccWeb == foreignCC || ccMail == foreignCC {
				return geoVerdict{false, "foreign_domain_." + foreignCC}
			}
		}
		for i := range marketSpecs {
			if marketSpecs[i].hasCity(l.City) {
				return geoVerdict{false, "foreign_city_" + l.City}
			}
		}
	}
	if isIndia && !isUS && !isEU && !isUK {
		for _, foreignCC := range []string{"ca", "au"} {
			if ccWeb == foreignCC || ccMail == foreignCC {
				return geoVerdict{false, "foreign_domain_." + foreignCC}
			}
		}
	}
	return geoVerdict{true, ""}
}

var (
	reIndianCampusCue = regexp.MustCompile(`(?i)\b(?:india\s+campus|delhi\s+campus|ncr\s+campus|mumbai\s+campus|bengaluru\s+campus|bangalore\s+campus|pune\s+campus|hyderabad\s+campus|chennai\s+campus|gift\s+city\s+campus|campus\s+in\s+india|approved\s+by\s+ugc|ugc\s+recognized|ugc\s+recognised|aicte\s+approved)\b`)
	reForeignRepOffice = regexp.MustCompile(`(?i)\b(?:india\s*(?:&|and)\s*south\s*asia\s+office|india\s+office|south\s+asia\s+office|country\s+office|regional\s+office|liaison\s+office|representative\s+office|india\s+admissions?\s+office|admissions?\s+office\s+in\s+india|overseas\s+office)\b`)
	reForeignCampusTitle = regexp.MustCompile(`(?i)\b(?:university\s+of\s+[a-z]+\s+(?:india|delhi|mumbai|bangalore|bengaluru|gift\s+city)\s+campus|foreign\s+university\s+campus)\b`)
)

func isIndiaOnlyProfile(query string, p *searchprofile.SearchProfile) bool {
	if p != nil && searchprofile.EffectiveTargetRole(p) == searchprofile.TargetRoleInvestor {
		return false
	}
	if m := geoNamed(query); m != nil && m.key != "in" {
		return false
	}
	if p == nil || p.IsLegacyDefault {
		return DetectRegion(query, "") == "india"
	}
	reg := strings.ToLower(strings.TrimSpace(p.Geography.Region))
	hasCountry := func(name string) bool {
		for _, c := range p.Geography.Countries {
			if strings.EqualFold(strings.TrimSpace(c), name) {
				return true
			}
		}
		return false
	}
	isIndia := reg == "india" || reg == "in" || hasCountry("India")
	isUS := reg == "us" || reg == "usa" || hasCountry("United States")
	isUK := reg == "uk" || hasCountry("United Kingdom")
	isEU := reg == "eu" || hasCountry("Germany") || hasCountry("Netherlands") || hasCountry("France")
	return isIndia && !isUS && !isEU && !isUK
}

// ClassifyIndiaGeoEntityScope distinguishes Indian-headquartered institutions,
// genuine Indian campuses of foreign institutions, and foreign representative offices
// using organization name, website domain, and crawled website evidence together.
func ClassifyIndiaGeoEntityScope(l *Lead) (scope string, reason string) {
	if l == nil {
		return "", ""
	}
	ccWeb := domainCC(DomainFromURL(l.Website))
	ccMail := ""
	if l.Email != "" && strings.Contains(l.Email, "@") && !emailProviderFree(l.Email) {
		ccMail = domainCC(l.Email[strings.LastIndex(l.Email, "@")+1:])
	}
	indianDomain := ccWeb == "in" || ccMail == "in"
	nameText := strings.TrimSpace(l.Company)
	crawledText := strings.TrimSpace(l.Description + " " + l.Notes)
	combined := strings.TrimSpace(nameText + " " + crawledText)

	// Genuine Indian campus of a foreign institution (e.g., Southampton Delhi Campus, Deakin GIFT City Campus).
	if reIndianCampusCue.MatchString(combined) || reForeignCampusTitle.MatchString(nameText) {
		if !indianDomain || reForeignCampusTitle.MatchString(nameText) {
			return "indian_campus_foreign_org", ""
		}
		return "indian_hq", ""
	}

	// Foreign representative/admissions/liaison office requires explicit office evidence
	// in name or crawled text AND non-Indian domain (never domain alone).
	if !indianDomain && (reForeignRepOffice.MatchString(nameText) || reForeignRepOffice.MatchString(crawledText)) {
		return "foreign_rep_office", "foreign_rep_office"
	}

	cityLow := pyLower(l.City)
	stateLow := pyLower(l.State)
	hasPositiveIndia := indianDomain || cityLow == "india" || inList(indianCities, cityLow) || inList(indianCities, stateLow) ||
		searchprofile.CanonicalIndianState(l.State) != "" || searchprofile.IndianStateForCity(l.City) != ""
	if hasPositiveIndia {
		return "indian_hq", ""
	}
	return "", ""
}
