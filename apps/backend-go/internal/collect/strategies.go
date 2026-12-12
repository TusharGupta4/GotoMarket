package collect

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadscore"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func (j *job) activeTracks() []*searchprofile.SearchProfile {
	if j.profile != nil {
		return j.profile.ExpandTracks()
	}
	return []*searchprofile.SearchProfile{searchprofile.AnalyzePrompt(context.Background(), j.query, nil)}
}

func trackAllowsStrategy(track *searchprofile.SearchProfile, name string) bool {
	if track == nil || len(track.SourcePreferences.PreferredStrategies) == 0 {
		return true
	}
	for _, s := range track.SourcePreferences.PreferredStrategies {
		if strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}

func stampLeadProfile(l *Lead, track *searchprofile.SearchProfile, rawPrompt string) {
	if l == nil || track == nil || track.IsLegacyDefault {
		return
	}
	l.SearchProfile = track
	l.TargetType = track.TargetRoleLabel()
	if l.Specialization == "" || strings.TrimSpace(l.Specialization) == strings.TrimSpace(rawPrompt) {
		l.Specialization = track.PrimarySpecialization()
	}
	if l.IndustryTags == "" {
		l.IndustryTags = track.IndustryTagsString()
	}
	setLeadFieldProvenance(l, map[string]any{
		"profile_id":  track.ProfileID,
		"target_type": track.TargetRoleLabel(),
	})
}

// The seven discovery strategies of JobRunner (job_runner.py _search_*). Each returns the leads
// it found; failures inside a strategy degrade to fewer leads, as legacy.

func (j *job) progress(stage, msg string, extra ...any) {
	j.emit("job_progress", append([]any{"job_id", j.id, "stage", stage, "message", msg}, extra...)...)
}

func (j *job) discovered(stage string, lead ...any) {
	j.emit("lead_discovered", "job_id", j.id, "stage", stage, "lead", obj(lead...))
}

func (j *job) search(ctx context.Context, q string, n int) []leadweb.Hit {
	return j.searchPage(ctx, q, n, 0)
}

func (j *job) searchPage(ctx context.Context, q string, n, offset int) []leadweb.Hit {
	ctx, cancel := context.WithTimeout(ctx, j.r.Knobs.SearchTimeout)
	defer cancel()
	if offset > 0 {
		if ps, ok := j.r.Web.(PageSearcher); ok {
			return ps.SearchPage(ctx, q, n, offset)
		}
		return nil
	}
	return j.r.Web.Search(ctx, q, n)
}

// searchPaged collects up to want hits across SERP pages (pageSize per request).
// startPage is the 0-based page index to begin at (resume). Returns hits and next page index.
func (j *job) searchPaged(ctx context.Context, q string, pageSize, want, startPage int) (hits []leadweb.Hit, nextPage int) {
	if pageSize <= 0 {
		pageSize = 10
	}
	if want <= 0 {
		want = pageSize
	}
	page := startPage
	if page < 0 {
		page = 0
	}
	seen := map[string]struct{}{}
	for len(hits) < want {
		if ctx.Err() != nil {
			break
		}
		batch := j.searchPage(ctx, q, pageSize, page*pageSize)
		if len(batch) == 0 {
			break
		}
		added := 0
		for _, h := range batch {
			k := strings.ToLower(strings.TrimSpace(h.Href))
			if k == "" {
				k = strings.ToLower(h.Title) + "|" + h.Body
			}
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			hits = append(hits, h)
			added++
			if len(hits) >= want {
				break
			}
		}
		page++
		if added == 0 || len(batch) < pageSize {
			break
		}
	}
	return hits, page
}

func (j *job) fetch(ctx context.Context, url string, timeout time.Duration) (string, bool) {
	return j.r.Web.Fetch(ctx, url, 2, timeout)
}

func (j *job) sleep(ctx context.Context, d time.Duration) error {
	if j.r.Sleep != nil {
		return j.r.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func hostOf(u string) string {
	n := pyLower(urlparse(u).Netloc)
	// strip userinfo: mailto-style or basic-auth prefixes are not part of the host
	// (a page linking "https://security@tuv.nl" must yield tuv.nl, not security@tuv.nl)
	if i := strings.LastIndex(n, "@"); i >= 0 {
		n = n[i+1:]
	}
	return n
}

// baseDomain is ".".join(domain.split(".")[-2:]).
func baseDomain(domain string) string {
	parts := strings.Split(domain, ".")
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
	}
	return strings.Join(parts, ".")
}

func first(xs []string) string {
	if len(xs) > 0 {
		return xs[0]
	}
	return ""
}

func slice(xs []string, a, b int) []string {
	if a > len(xs) {
		return nil
	}
	if b > len(xs) {
		b = len(xs)
	}
	return xs[a:b]
}

// ── Google Maps ─────────────────────────────────────────────────────────────

func (j *job) searchMaps(ctx context.Context) []*Lead {
	var all []*Lead
	for _, track := range j.activeTracks() {
		if !trackAllowsStrategy(track, "maps") {
			continue
		}
		all = append(all, j.searchMapsForTrack(ctx, track)...)
	}
	return all
}

// indiaCityRotationBase is the original Tier-1/2/3 rotation window (47 cities).
// Order is immutable so existing durable cursors (e.g. cursor=16) and deterministic
// tests for the first 47 cities stay valid. Pan-India expansions append after this.
var indiaCityRotationBase = []string{
	// Tier-1
	"Delhi", "Bangalore", "Mumbai", "Pune", "Hyderabad", "Chennai", "Kolkata", "Ahmedabad",
	// Tier-2
	"Jaipur", "Lucknow", "Chandigarh", "Indore", "Bhopal", "Coimbatore", "Nagpur", "Surat",
	"Vadodara", "Visakhapatnam", "Patna", "Bhubaneswar",
	// Tier-3 (core)
	"Mysore", "Madurai", "Ranchi", "Raipur", "Guwahati", "Dehradun", "Mangalore", "Trichy",
	"Warangal", "Jodhpur", "Amritsar", "Allahabad",
	// Major state/UT coverage (append-only relative to earlier Tier-1/2/3)
	"Kochi", "Thiruvananthapuram", "Goa", "Jammu", "Srinagar", "Shimla",
	"Imphal", "Shillong", "Agartala", "Aizawl", "Kohima", "Itanagar", "Gangtok",
	"Puducherry", "Port Blair",
}

// indiaCityRotationPool is the pan-India pool: fixed base + remaining unique
// MajorCities from all 28 states + 8 UTs (append-only expansion).
var indiaCityRotationPool = func() []string {
	out := append([]string(nil), indiaCityRotationBase...)
	seen := make(map[string]bool, len(out)+128)
	for _, c := range out {
		seen[strings.ToLower(strings.TrimSpace(c))] = true
	}
	for _, c := range searchprofile.AllIndianMajorCities() {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		key := strings.ToLower(c)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	return out
}()

// IndiaCityRotationBaseLen is the immutable prefix length of indiaCityRotationPool.
func IndiaCityRotationBaseLen() int { return len(indiaCityRotationBase) }

// indiaGeoLevel classifies 3-level India discovery resolution.
type indiaGeoLevel string

const (
	indiaGeoNone     indiaGeoLevel = ""
	indiaGeoCity     indiaGeoLevel = "city"
	indiaGeoState    indiaGeoLevel = "state"
	indiaGeoPanIndia indiaGeoLevel = "pan_india"
)

// indiaGeoScope is the resolved City → State → Pan-India discovery window.
type indiaGeoScope struct {
	Level         indiaGeoLevel
	Cities        []string
	ResearchState string // set for state-level; city-level may map city→state
}

func (s indiaGeoScope) UsesRotation() bool {
	return (s.Level == indiaGeoPanIndia || s.Level == indiaGeoState) &&
		len(s.Cities) > indiaCityRotationMaxN
}

func isIndiaGeography(track *searchprofile.SearchProfile, query string) bool {
	if track != nil && !track.IsLegacyDefault {
		for _, c := range track.Geography.Countries {
			if strings.EqualFold(strings.TrimSpace(c), "india") {
				return true
			}
		}
		if r := strings.ToLower(strings.TrimSpace(track.Geography.Region)); r == "india" || r == "in" {
			return true
		}
		if len(track.Geography.States) > 0 {
			for _, st := range track.Geography.States {
				if searchprofile.CanonicalIndianState(st) != "" {
					return true
				}
			}
		}
	}
	low := strings.ToLower(query)
	if strings.Contains(low, "india") {
		return true
	}
	return len(searchprofile.ExtractIndianStates(query)) > 0
}

func resolveIndiaState(track *searchprofile.SearchProfile, query string) string {
	if track != nil && !track.IsLegacyDefault {
		for _, st := range track.Geography.States {
			if canon := searchprofile.CanonicalIndianState(st); canon != "" {
				return canon
			}
		}
	}
	states := searchprofile.ExtractIndianStates(query)
	if len(states) == 1 {
		return states[0]
	}
	return ""
}

// resolveIndiaDiscovery implements City → State → Pan-India hierarchy.
func resolveIndiaDiscovery(track *searchprofile.SearchProfile, query string) indiaGeoScope {
	// Level 1: explicit city (query or track) — no cursor advance.
	if c := GeoCity(query); c != "" {
		return indiaGeoScope{
			Level:         indiaGeoCity,
			Cities:        []string{c},
			ResearchState: searchprofile.IndianStateForCity(c),
		}
	}
	if track != nil && !track.IsLegacyDefault && len(track.Geography.Cities) > 0 {
		cities := append([]string(nil), track.Geography.Cities...)
		st := ""
		if len(cities) == 1 {
			st = searchprofile.IndianStateForCity(cities[0])
		}
		if st == "" {
			st = resolveIndiaState(track, query)
		}
		return indiaGeoScope{Level: indiaGeoCity, Cities: cities, ResearchState: st}
	}

	// Level 2: Indian state → MajorCities with state-scoped rotation.
	if state := resolveIndiaState(track, query); state != "" {
		cities := searchprofile.MajorCitiesForState(state)
		if len(cities) > 0 {
			return indiaGeoScope{Level: indiaGeoState, Cities: cities, ResearchState: state}
		}
	}

	// Level 3: pan-India pool (base + append-only MajorCities expansion).
	if isIndiaGeography(track, query) {
		return indiaGeoScope{
			Level:  indiaGeoPanIndia,
			Cities: append([]string(nil), indiaCityRotationPool...),
		}
	}
	return indiaGeoScope{}
}

func indiaDiscoveryCities(track *searchprofile.SearchProfile, query string) []string {
	return resolveIndiaDiscovery(track, query).Cities
}

// IndiaDiscoveryCities is the exported City → State → Pan-India city window.
func IndiaDiscoveryCities(track *searchprofile.SearchProfile, query string) []string {
	return indiaDiscoveryCities(track, query)
}

// stampResearchGeo writes research_city / research_state separately from Lead.City/State.
func stampResearchGeo(l *Lead, researchCity, researchState string) {
	if l == nil {
		return
	}
	researchCity = strings.TrimSpace(researchCity)
	researchState = strings.TrimSpace(researchState)
	if researchState == "" && researchCity != "" {
		researchState = searchprofile.IndianStateForCity(researchCity)
	}
	if researchCity == "" && researchState == "" {
		return
	}
	patch := map[string]any{}
	if researchCity != "" {
		patch["research_city"] = researchCity
	}
	if researchState != "" {
		patch["research_state"] = researchState
	}
	setLeadFieldProvenance(l, patch)
}

// rotateIndiaCities returns up to maxN cities starting at cursor, skipping visited,
// and advances the resume cursor/visited set for durable cross-run coverage.
func rotateIndiaCities(pool []string, resume *DiscoveryResume, maxN int) []string {
	if maxN <= 0 {
		maxN = 4
	}
	if len(pool) == 0 {
		return nil
	}
	if resume == nil {
		if len(pool) > maxN {
			return append([]string(nil), pool[:maxN]...)
		}
		return append([]string(nil), pool...)
	}
	visited := map[string]bool{}
	for _, c := range resume.VisitedCities {
		visited[strings.ToLower(strings.TrimSpace(c))] = true
	}
	// Full cycle complete — clear visited and bump cycle before the next window.
	if len(visited) >= len(pool) {
		resume.VisitedCities = nil
		visited = map[string]bool{}
		resume.CycleNumber++
	}
	start := resume.CityCursor % len(pool)
	out := make([]string, 0, maxN)
	for i := 0; i < len(pool) && len(out) < maxN; i++ {
		idx := (start + i) % len(pool)
		city := pool[idx]
		key := strings.ToLower(city)
		if visited[key] {
			continue
		}
		out = append(out, city)
		visited[key] = true
		resume.VisitedCities = appendUniqueCity(resume.VisitedCities, city)
	}
	if len(out) == 0 {
		// Safety: empty selection after partial visited set — take from cursor.
		for i := 0; i < len(pool) && len(out) < maxN; i++ {
			idx := (start + i) % len(pool)
			city := pool[idx]
			out = append(out, city)
			resume.VisitedCities = appendUniqueCity(resume.VisitedCities, city)
		}
	}
	resume.CityCursor = (start + len(out)) % len(pool)
	return out
}

func appendUniqueCity(xs []string, city string) []string {
	city = strings.TrimSpace(city)
	if city == "" {
		return xs
	}
	low := strings.ToLower(city)
	for _, x := range xs {
		if strings.ToLower(x) == low {
			return xs
		}
	}
	return append(xs, city)
}

func (j *job) searchMapsForTrack(ctx context.Context, track *searchprofile.SearchProfile) []*Lead {
	j.progress("maps", "🗺️ Searching Google Maps...")
	qSrc := j.query
	if track != nil && !track.IsLegacyDefault {
		qSrc = or(track.ConciseQuery, j.query)
	}
	scope := resolveIndiaDiscovery(track, j.query)
	cities := scope.Cities
	if len(cities) == 0 {
		return nil
	}
	// Stateful city rotation: pan-India OR state-scoped (durable cursor).
	// City-level overrides (e.g. "Colleges in Mumbai") skip load/save entirely.
	if scope.UsesRotation() {
		stateScope := ""
		if scope.Level == indiaGeoState {
			stateScope = scope.ResearchState
		}
		j.loadIndiaCityRotation(ctx, stateScope)
		before := snapshotCityCursor(j.plan.Resume)
		poolSize := len(cities)
		cities = rotateIndiaCities(cities, &j.plan.Resume, indiaCityRotationMaxN)
		j.saveIndiaCityRotation(ctx, stateScope)
		cov := cityRotationCoverage(cities, before, j.plan.Resume, poolSize)
		cov["geo_level"] = string(scope.Level)
		if stateScope != "" {
			cov["research_state"] = stateScope
		}
		j.setStrategyDetail("maps", "city_rotation", cov)
		j.persistDiscoveryResume(ctx)
	}
	var leads []*Lead
	seenCompany := map[string]bool{}
	seenDomain := map[string]bool{}
	cityStatus := map[string]map[string]any{}
	failedCities := 0
	for _, city := range cities {
		if ctx.Err() != nil {
			cityStatus[city] = map[string]any{"status": "skipped", "count": 0, "error": ctx.Err().Error()}
			failedCities++
			continue
		}
		clean := pyStrip(strings.ReplaceAll(pyLower(qSrc), pyLower(city), ""))
		q := clean
		if q == "" {
			q = qSrc
		}
		perCityTimeout := 40 * time.Second
		if dl, ok := ctx.Deadline(); ok {
			rem := time.Until(dl) - 5*time.Second
			if rem <= 2*time.Second {
				cityStatus[city] = map[string]any{"status": "timeout", "count": 0, "error": "stage_deadline_near"}
				failedCities++
				continue
			}
			if rem < perCityTimeout {
				perCityTimeout = rem
			}
		}
		cctx, cancel := context.WithTimeout(ctx, perCityTimeout)
		places, err := j.r.Discovery.Maps(cctx, q, city, 10)
		cancel()
		if err != nil {
			status := "error"
			if cctx.Err() == context.DeadlineExceeded {
				status = "timeout"
			}
			cityStatus[city] = map[string]any{"status": status, "count": 0, "error": err.Error()}
			failedCities++
			j.progress("maps", "⚠️ Maps error: "+err.Error())
			continue
		}
		added := 0
		for _, p := range places {
			rawName := strings.TrimSpace(p.Company)
			companyName := rawName
			cityName := p.City
			if clean, exCity := searchprofile.CleanEntityCandidate(rawName, p.Website, p.Source); clean != "" {
				companyName = clean
				if cityName == "" && exCity != "" {
					cityName = exCity
				}
			}
			ck := strings.ToLower(strings.TrimSpace(companyName))
			if ck == "" || seenCompany[ck] {
				continue
			}
			dom := ""
			if p.Website != "" {
				dom = leadweb.RegistrableDomain(hostOf(p.Website))
				if dom != "" && seenDomain[dom] {
					continue
				}
			}
			l := NewLead(Lead{Company: companyName, Website: p.Website, Phone: p.Phone, City: cityName,
				Specialization: p.Specialization, Notes: p.Notes, Source: p.Source})
			if rawName != "" && rawName != companyName {
				setLeadFieldProvenance(l, map[string]any{"raw_source_name": rawName})
			}
			// research_* = search geography; Lead.City remains entity/HQ city from Maps.
			stampResearchGeo(l, city, scope.ResearchState)
			if track != nil && !track.IsLegacyDefault {
				stampLeadProfile(l, track, j.query)
				if ok, _ := ValidateLeadLight(l); !ok {
					continue
				}
				if l.Website != "" && (leadweb.MatchesDomainList(l.Website, track.ExclusionRules.ExcludedDomains) || leadweb.IsPlatformOrDirectoryDomain(l.Website)) {
					l.Website = ""
				}
				if l.Phone != "" && l.PhoneProvider == "" {
					l.PhoneProvider = "directory_unverified"
					if srcURL := firstNonEmptyStr(l.SourceURL, l.Website); srcURL != "" {
						recordContactProvenance(l, "phones", leadweb.ContactEvidence{
							Value:     l.Phone,
							SourceURL: srcURL,
							Method:    "maps_listing",
						})
					}
				}
			}
			seenCompany[ck] = true
			if dom != "" {
				seenDomain[dom] = true
			}
			leads = append(leads, l)
			added++
			j.discovered("maps", "company", l.Company, "email", l.Email, "phone", l.Phone)
		}
		cityStatus[city] = map[string]any{"status": "ok", "count": added}
	}
	if failedCities > 0 && len(leads) > 0 {
		j.setStrategyDetail("maps", "cities", cityStatus)
		j.setStrategyDetail("maps", "partial", true)
	} else if len(leads) == 0 && failedCities > 0 && failedCities == len(cities) && track != nil && !track.IsLegacyDefault {
		j.setStrategyDetail("maps", "cities", cityStatus)
		j.setStrategyDetail("maps", "all_failed", true)
	}
	return leads
}

// ── web search ──────────────────────────────────────────────────────────────

const aiBudget = 3

func (j *job) searchAndScrape(ctx context.Context) []*Lead {
	var all []*Lead
	for _, track := range j.activeTracks() {
		if !trackAllowsStrategy(track, "web") {
			continue
		}
		all = append(all, j.searchAndScrapeForTrack(ctx, track)...)
	}
	return all
}

func trackGeoContext(track *searchprofile.SearchProfile, query string) (city, queryLoc, region string) {
	city = GeoCity(query)
	if track == nil || track.IsLegacyDefault {
		return city, or(city, cityDefault()), DetectRegion(query, city)
	}
	if len(track.Geography.Cities) > 0 {
		city = track.Geography.Cities[0]
	}
	queryLoc = city
	if queryLoc == "" && len(track.Geography.States) > 0 {
		queryLoc = track.Geography.States[0]
	}
	if queryLoc == "" && len(track.Geography.Countries) > 0 {
		queryLoc = track.Geography.Countries[0]
	}
	region = strings.ToLower(strings.TrimSpace(track.Geography.Region))
	if queryLoc == "" {
		switch region {
		case "eu":
			queryLoc = "Europe"
		case "us", "usa":
			queryLoc = "United States"
		case "uk":
			queryLoc = "United Kingdom"
		case "india", "in":
			queryLoc = "India"
		case "global":
			queryLoc = ""
		default:
			queryLoc = cityDefault()
		}
	}
	if region == "" {
		region = DetectRegion(or(track.ConciseQuery, query), city)
	}
	return city, queryLoc, region
}

func isIndiaRegion(region, queryLoc string) bool {
	r := strings.ToLower(strings.TrimSpace(region))
	if r == "india" || r == "in" || r == "" {
		return true
	}
	return strings.EqualFold(queryLoc, "India")
}

func (j *job) searchAndScrapeForTrack(ctx context.Context, track *searchprofile.SearchProfile) []*Lead {
	var leads []*Lead
	legacy := track == nil || track.IsLegacyDefault
	city, _, _ := trackGeoContext(track, j.query)
	qForExpand := j.query
	if !legacy {
		qForExpand = or(track.ConciseQuery, j.query)
	}
	aiUsed := 0
	var expanded []string
	ectx, cancel := context.WithTimeout(ctx, 15*time.Second)
	expanded = AIExpandQueryForProfile(ectx, j.llm, qForExpand, track)
	timedOut := ectx.Err() != nil && ctx.Err() == nil
	cancel()
	if timedOut {
		expanded = ExpandQueryForProfile(qForExpand, track)
	} else {
		j.progress("web", fmt.Sprintf("🤖 AI generated %d search queries", len(expanded)))
	}
	if !legacy {
		seenQ := map[string]bool{}
		for _, q := range expanded {
			seenQ[strings.ToLower(strings.TrimSpace(q))] = true
		}
		for _, sq := range SegmentWebQueriesForProfile(track, 4) {
			if len(expanded) >= 6 {
				break
			}
			key := strings.ToLower(strings.TrimSpace(sq))
			if !seenQ[key] {
				seenQ[key] = true
				expanded = append(expanded, sq)
			}
		}
	}
	j.progress("web", fmt.Sprintf("🔍 Web search: %d queries...", len(expanded)))
	seen := map[string]bool{}
	softStopped := false
queryLoop:
	for i, q := range expanded {
		if ctx.Err() != nil || webSoftDeadlineExceeded(ctx) {
			softStopped = ctx.Err() == nil
			break
		}
		j.progress("web", fmt.Sprintf("🔎 [%d/%d] %s", i+1, len(expanded), pyRepr(q)))
		for _, r := range j.search(ctx, q, 15) {
			if ctx.Err() != nil || webSoftDeadlineExceeded(ctx) {
				softStopped = ctx.Err() == nil
				break queryLoop
			}
			if r.Href == "" {
				continue
			}
			if !legacy && leadweb.IsJunkURL(r.Href) {
				continue
			}
			domain := hostOf(r.Href)
			base := baseDomain(domain)
			if !legacy {
				if leadweb.MatchesDomainList(domain, track.ExclusionRules.ExcludedDomains) ||
					leadweb.IsPlatformOrDirectoryDomain(domain) ||
					(track.EffectiveEntityMode() != searchprofile.EntityEducationalInstitution && !hasGovKeyword(track.RawPrompt) && leadweb.IsGovOrAcademicDomain(r.Href)) {
					continue
				}
				base = leadweb.RegistrableDomain(domain)
			}
			if IsSkipDomain(domain) || seen[base] {
				continue
			}
			seen[base] = true
			page, ok := j.fetch(ctx, r.Href, 8*time.Second)
			if !ok {
				if !legacy {
					if cand := preserveTimedOutWebCandidate(r, domain, city, track, j.query); cand != nil {
						leads = append(leads, cand)
						j.discovered("web", "company", cand.Company, "source", "fetch_timeout_preserved")
					}
				}
				continue
			}
			emails := leadweb.EmailsFromHTML(page)
			phones := leadweb.PhonesFromHTML(page)
			name := CompanyFromDomainExtended(domain)
			if !legacy {
				id := leadweb.ExtractPageIdentity(page)
				rawTitle := firstNonEmpty(id.OrgName, id.Title, r.Title, id.H1)
				name = searchprofile.ExtractEntityName(rawTitle, r.Href, name, track)
				if clean, _ := searchprofile.CleanEntityCandidate(name, r.Href, "web_search"); clean != "" {
					name = clean
				}
				okSite, canonical, reason, ev := searchprofile.VerifyWebsite(name, r.Href, id, track)
				if !okSite && id.H1 != "" && id.H1 != rawTitle {
					altName := searchprofile.ExtractEntityName(id.H1, r.Href, name, track)
					if cleanAlt, _ := searchprofile.CleanEntityCandidate(altName, r.Href, "web_search"); cleanAlt != "" {
						altName = cleanAlt
					}
					if okAlt, canAlt, _, evAlt := searchprofile.VerifyWebsite(altName, r.Href, id, track); okAlt {
						name, canonical, okSite, ev = altName, canAlt, true, evAlt
						reason = ""
					}
				}
				ident := leadweb.AssessWebsiteIdentity(name, r.Href, id, track.ExclusionRules.ExcludedDomains, nil)
				if !okSite {
					// Preserve real organizations found through listing/directory pages:
					// keep identity + source provenance, leave canonical website unverified.
					if leadweb.IsListingIdentityFailure(reason) || ident.DirectoryOnly ||
						leadweb.IsPlatformOrDirectoryDomain(r.Href) || leadweb.LooksLikeListingPage(r.Href, id) {
						if clean, _ := searchprofile.CleanEntityCandidate(name, r.Href, "web_search"); clean != "" {
							name = clean
						}
						if name == "" || runeLen(name) < 3 {
							continue
						}
						l := NewLead(Lead{Company: name, Website: "", SourceURL: r.Href, City: city,
							Description: truncRunes(firstNonEmpty(id.Description, r.Body), 300),
							Source:      "web_search"})
						stampLeadProfile(l, track, j.query)
						if okV, _ := ValidateLeadLight(l); !okV {
							continue
						}
						ident.SourceURL = r.Href
						ident.DirectoryOnly = true
						ident.WebsiteVerified = false
						if ident.ListingDomain == "" {
							ident.ListingDomain = leadweb.RegistrableDomain(domain)
						}
						if ident.Confidence == "" || ident.Confidence == leadweb.IdentityConfidenceNone {
							ident.Confidence = leadweb.IdentityConfidenceLow
						}
						l.FieldProvenance = leadscore.StampIdentityAssessment(l.FieldProvenance, ident)
						setLeadFieldProvenance(l, map[string]any{
							"website_verified": false,
							"directory_only":   true,
							"listing_domain":   ident.ListingDomain,
							"source_domain":    ident.SourceDomain,
						})
						leads = append(leads, l)
						j.discovered("web", "company", l.Company, "source", "listing_preserved")
					}
					continue
				}
				if canonical != "" {
					if cleanCan, _ := searchprofile.CleanEntityCandidate(canonical, r.Href, "web_search"); cleanCan != "" {
						name = cleanCan
					} else {
						name = canonical
					}
				}
				l := NewLead(Lead{Company: name, Website: r.Href, City: city,
					Description: truncRunes(firstNonEmpty(id.Description, r.Body), 300),
					Source:      "web_search"})
				stampLeadProfile(l, track, j.query)
				if okV, _ := ValidateLeadLight(l); !okV {
					continue
				}
				bestEmail := searchprofile.SelectBestEmailForProfile(emails, domain, track)
				if bestEmail != "" {
					l.Email = bestEmail
					l.EmailProvider = "official_website"
					l.EmailConfidence = "website_verified"
				}
				var sec []string
				for _, e := range emails {
					if e != bestEmail && searchprofile.CleanEmailForProfile(e, r.Href, true, track) {
						sec = append(sec, e)
						if len(sec) >= 3 {
							break
						}
					}
				}
				if len(sec) > 0 {
					l.SecondaryEmails = strings.Join(sec, ", ")
				}
				if len(phones) > 0 {
					l.Phone = phones[0]
					l.PhoneProvider = "official_website"
				}
				if len(phones) > 1 {
					l.SecondaryPhones = strings.Join(slice(phones, 1, 3), ", ")
				}
				ident.OK = true
				ident.WebsiteVerified = true
				ident.CanonicalDomain = leadweb.RegistrableDomain(domain)
				ident.DirectoryOnly = false
				l.FieldProvenance = leadscore.StampIdentityAssessment(l.FieldProvenance, ident)
				setLeadFieldProvenance(l, map[string]any{
					"website_verified":       true,
					"official_domain":        leadweb.RegistrableDomain(domain),
					"canonical_domain":       leadweb.RegistrableDomain(domain),
					"email_verified_on_site": l.Email != "",
					"phone_verified_on_site": l.Phone != "",
					"matched_criteria":       ev,
					"directory_only":         false,
				})
				leads = append(leads, l)
				j.discovered("web", "company", l.Company, "email", l.Email, "phone", l.Phone)
				continue
			}
			switch {
			case name != "" && runeLen(name) >= 3 && (len(emails) > 0 || len(phones) > 0):
				l := NewLead(Lead{Company: name, Website: r.Href, Email: first(emails), Phone: first(phones), City: city,
					Description: truncRunes(r.Body, 300), Specialization: j.query, Source: "web_search"})
				if len(emails) > 1 {
					l.SecondaryEmails = strings.Join(slice(emails, 1, 4), ", ")
				}
				if len(phones) > 1 {
					l.SecondaryPhones = strings.Join(slice(phones, 1, 3), ", ")
				}
				leads = append(leads, l)
				j.discovered("web", "company", l.Company, "email", l.Email, "phone", l.Phone)
			case aiUsed < aiBudget:
				actx, acancel := context.WithTimeout(ctx, 20*time.Second)
				data := AIExtractCompany(actx, j.llm, page, r.Href)
				acancel()
				aiUsed++
				if data == nil || !pyTruthyDefault(data, "is_real_company", true) {
					break
				}
				l := aiLead(data, name, r.Href, r.Body, city, j.query)
				if l == nil {
					break
				}
				leads = append(leads, l)
				j.discovered("web", "company", l.Company, "email", l.Email)
			case name != "" && runeLen(name) >= 3:
				leads = append(leads, NewLead(Lead{Company: name, Website: r.Href, City: city,
					Description: truncRunes(r.Body, 300), Specialization: j.query, Source: "web_search"}))
			}
		}
		if j.sleep(ctx, 500*time.Millisecond) != nil {
			break
		}
	}
	if softStopped {
		j.setStrategyDetail("web", "soft_deadline_stop", true)
		j.setStrategyDetail("web", "soft_deadline_leads", len(leads))
		j.progress("web", fmt.Sprintf("⏱️ Web soft-deadline stop: keeping %d leads before stage timeout", len(leads)))
	}
	j.progress("web", fmt.Sprintf("🔍 Web search done: %d leads (%d AI calls)", len(leads), aiUsed))
	return leads
}

// webSoftDeadlineMargin leaves headroom before StrategyTimeout so partial results
// can be returned instead of racing the hard 180s abort.
const webSoftDeadlineMargin = 40 * time.Second

func webSoftDeadlineExceeded(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if ctx.Err() != nil {
		return true
	}
	dl, ok := ctx.Deadline()
	if !ok {
		return false
	}
	return time.Until(dl) <= webSoftDeadlineMargin
}

// preserveTimedOutWebCandidate retains credible unverified official-domain hits
// (e.g. *.ac.in, *.edu.in, *.edu) when the initial 8s fetch times out, so
// downstream verification can retry without weakening identity or directory guards.
func preserveTimedOutWebCandidate(r leadweb.Hit, domain, city string, track *searchprofile.SearchProfile, rawQuery string) *Lead {
	if track == nil || track.IsLegacyDefault || r.Href == "" || domain == "" {
		return nil
	}
	if leadweb.IsPlatformOrDirectoryDomain(domain) ||
		leadweb.MatchesDomainList(domain, track.ExclusionRules.ExcludedDomains) ||
		leadweb.LooksLikeListingPage(r.Href, leadweb.PageIdentity{Title: r.Title}) {
		return nil
	}
	eduMode := track.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution
	if eduMode && leadweb.IsNonInstitutionEduDomain(domain) {
		return nil
	}
	fallbackName := CompanyFromDomainExtended(domain)
	name := fallbackName
	if strings.TrimSpace(r.Title) != "" {
		name = searchprofile.ExtractEntityName(r.Title, r.Href, fallbackName, track)
		if clean, _ := searchprofile.CleanEntityCandidate(name, r.Href, "web_search"); clean != "" {
			name = clean
		}
	}
	if name == "" || runeLen(name) < 3 {
		return nil
	}
	isAcademic := leadweb.IsAcademicDomain(r.Href)
	if eduMode {
		if !isAcademic {
			if ok, _ := searchprofile.ValidateEntity(name, r.Href, r.Body, track); !ok {
				return nil
			}
		}
	} else {
		if ok, _ := searchprofile.ValidateEntity(name, r.Href, r.Body, track); !ok {
			return nil
		}
	}
	candURL := NormalizeURL(r.Href)
	l := NewLead(Lead{
		Company:     name,
		Website:     candURL,
		SourceURL:   r.Href,
		City:        city,
		Description: truncRunes(r.Body, 300),
		Source:      "web_search",
	})
	stampLeadProfile(l, track, rawQuery)
	if okV, _ := ValidateLeadLight(l); !okV {
		return nil
	}
	regDom := leadweb.RegistrableDomain(domain)
	ident := leadweb.IdentityAssessment{
		OK:              false,
		WebsiteVerified: false,
		DirectoryOnly:   false,
		Confidence:      leadweb.IdentityConfidenceLow,
		Reason:          "website_unfetched",
		SourceURL:       r.Href,
		SourceDomain:    regDom,
	}
	l.FieldProvenance = leadscore.StampIdentityAssessment(l.FieldProvenance, ident)
	setLeadFieldProvenance(l, map[string]any{
		"website_verified":      false,
		"website_verify_reason": "website_unfetched",
		"directory_only":        false,
		"identity_confidence":   string(leadweb.IdentityConfidenceLow),
	})
	return l
}

// pyTruthyDefault is bool(d.get(k, def)).
func pyTruthyDefault(d map[string]any, k string, def bool) bool {
	v, ok := d[k]
	if !ok {
		return def
	}
	return pyTruthy(v)
}

// ── directories ─────────────────────────────────────────────────────────────

var directoryHosts = []string{"clutch.co", "goodfirms.co", "g2.com", "softwaresuggest.com"}

func (j *job) searchDirectories(ctx context.Context) []*Lead {
	var all []*Lead
	for _, track := range j.activeTracks() {
		if !trackAllowsStrategy(track, "directories") {
			continue
		}
		// Autonomous institutional/customer discovery must not mine software-vendor
		// marketplaces (Clutch/G2/SoftwareSuggest). Exploratory and non-customer tracks keep directories.
		if !(SourcePolicy{}).AllowStrategy("directories", track) {
			j.progress("directories", "⏭ Skipping software-vendor marketplaces for autonomous buyer discovery")
			continue
		}
		all = append(all, j.searchDirectoriesForTrack(ctx, track)...)
	}
	return all
}

func (j *job) searchDirectoriesForTrack(ctx context.Context, track *searchprofile.SearchProfile) []*Lead {
	var leads []*Lead
	legacy := track == nil || track.IsLegacyDefault
	city, cityOr, _ := trackGeoContext(track, j.query)
	j.progress("directories", "📂 Searching directories...")
	coreSrc := j.query
	if !legacy {
		coreSrc = or(track.ConciseQuery, j.query)
	}
	core := pyLower(coreSrc)
	if city != "" {
		core = pyStrip(strings.ReplaceAll(strings.ReplaceAll(core, pyLower(city), ""), " in ", " "))
	}
	var queries []string
	if !legacy && len(track.SourcePreferences.QueryTemplates) > 0 {
		locTargets := []string{cityOr}
		if city == "" && len(track.Geography.States) > 0 {
			for i, mc := range searchprofile.MajorCitiesForState(track.Geography.States[0]) {
				if i >= 2 {
					break
				}
				locTargets = append(locTargets, mc)
			}
		}
		for li, loc := range locTargets {
			for ti, tmpl := range track.SourcePreferences.QueryTemplates {
				if li > 0 && ti >= 2 {
					break
				}
				if q := renderQueryTemplate(tmpl, track, loc, coreSrc, core); q != "" {
					queries = append(queries, q)
				}
			}
		}
	} else if !legacy && track.TargetRoleLabel() == searchprofile.TargetRoleInvestor {
		stage := "seed"
		if len(track.InvestmentStage) > 0 {
			stage = track.InvestmentStage[0]
		}
		queries = []string{
			pyStrip(`"` + stage + `" "venture capital" "` + core + `" portfolio ` + cityOr),
			pyStrip(`"` + core + `" "angel network" OR "seed fund" ` + cityOr),
			pyStrip(`site:crunchbase.com/organization "` + core + `" investors ` + cityOr),
			pyStrip(`"` + stage + `" investors "` + core + `" "submit pitch" OR "our portfolio"`),
		}
	} else if !legacy && searchprofile.EffectiveTargetRole(track) == searchprofile.TargetRoleCompetitor {
		queries = []string{
			pyStrip(`"` + coreSrc + `" ` + cityOr + ` official website`),
			pyStrip(coreSrc + ` alternatives vendors official site`),
			pyStrip(`"` + core + `" competitors ` + cityOr),
		}
	} else if !legacy {
		queries = []string{
			pyStrip(`"` + coreSrc + `" ` + orQuoted(cityOr) + ` official website`),
			pyStrip(`"` + coreSrc + `" ` + orQuoted(cityOr) + ` about contact`),
			pyStrip(core + " companies " + cityOr + " official site"),
		}
	} else {
		queries = []string{
			j.query + " site:clutch.co",
			j.query + " site:goodfirms.co",
			"site:clutch.co " + core + " companies " + cityOr,
			"site:goodfirms.co " + core + " companies " + cityOr,
			j.query + " companies list " + marketDefault(),
		}
		if city != "" {
			queries = append(queries, j.query+" top firms "+city, "site:justdial.com "+core+" "+city)
		} else {
			queries = append(queries, j.query+" top firms "+marketDefault())
		}
	}
	for _, dq := range queries {
		if ctx.Err() != nil {
			break
		}
		for _, r := range j.search(ctx, dq, 10) {
			if r.Href == "" || r.Title == "" {
				continue
			}
			if !legacy && leadweb.IsJunkURL(r.Href) {
				continue
			}
			domain := hostOf(r.Href)
			if !legacy && leadweb.MatchesDomainList(domain, track.ExclusionRules.ExcludedDomains) {
				continue
			}
			if anyIn(domain, directoryHosts) {
				leads = append(leads, j.companiesFromDirectoryForTrack(ctx, r.Href, domain, city, track)...)
				continue
			}
			if !legacy && leadweb.IsPlatformOrDirectoryDomain(domain) {
				continue
			}
			if !legacy {
				company := searchprofile.ExtractEntityName(r.Title, r.Href, CompanyFromDomainExtended(domain), track)
				if (strings.Contains(company, "...") || strings.Contains(company, "…") || runeLen(company) < 4) && !IsSkipDomain(domain) {
					if page, ok := j.fetch(ctx, r.Href, 6*time.Second); ok {
						id := leadweb.ExtractPageIdentity(page)
						company = searchprofile.ExtractEntityName(firstNonEmpty(id.OrgName, id.Title, id.H1), r.Href, company, track)
					}
				}
				cleanComp, exCity := searchprofile.CleanEntityCandidate(company, r.Href, "directory")
				if cleanComp != "" {
					company = cleanComp
				}
				if company == "" || runeLen(company) < 3 {
					continue
				}
				leadCity := city
				if leadCity == "" && exCity != "" {
					leadCity = exCity
				}
				l := NewLead(Lead{Company: company, Website: r.Href, City: leadCity, Description: truncRunes(r.Body, 300),
					Source: "directory"})
				stampLeadProfile(l, track, j.query)
				if ok, _ := ValidateLeadLight(l); !ok {
					continue
				}
				leads = append(leads, l)
				j.discovered("directories", "company", l.Company)
				continue
			}
			company := ExtractBusinessName(r.Title)
			if company == "" || runeLen(company) < 3 {
				continue
			}
			if ok, _ := ValidateLeadLight(&Lead{Company: company}); !ok {
				continue
			}
			l := NewLead(Lead{Company: company, Website: r.Href, City: city, Description: truncRunes(r.Body, 300),
				Source: "directory"})
			leads = append(leads, l)
			j.discovered("directories", "company", l.Company)
		}
		if j.sleep(ctx, 1500*time.Millisecond) != nil {
			break
		}
	}
	return leads
}

type dirCard struct{ name, link string }

// companiesFromDirectory is _extract_companies_from_directory: company cards of a Clutch,
// GoodFirms or G2 listing page (generic card patterns as a fallback), at most 30 per page.
func (j *job) companiesFromDirectory(ctx context.Context, url, domain, city string) []*Lead {
	return j.companiesFromDirectoryForTrack(ctx, url, domain, city, nil)
}

func (j *job) companiesFromDirectoryForTrack(ctx context.Context, url, domain, city string, track *searchprofile.SearchProfile) []*Lead {
	page, ok := j.fetch(ctx, url, 12*time.Second)
	if !ok {
		return nil
	}
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		j.progress("directories", "⚠️ Directory page parse error: "+err.Error())
		return nil
	}
	var found []dirCard
	cards := func(cardSel, nameSel, prefix string) {
		for _, card := range cssSelect(doc, cardSel) {
			el := cssSelectOne(card, nameSel)
			if el == nil {
				continue
			}
			link, _ := attrVal(el, "href")
			if link != "" && !strings.HasPrefix(link, "http") {
				link = prefix + link
			}
			found = append(found, dirCard{textStrip(el), link})
		}
	}
	switch {
	case strings.Contains(domain, "clutch.co"):
		cards("[data-url], .provider-row, .directory-list li", "h3 a, .company_info a, .company-name a, a[data-link_text]", "https://clutch.co")
	case strings.Contains(domain, "goodfirms.co"):
		cards(".company-profile-row, .firm-wrapper, .agency-list-card", "a.company-name, h3 a, .profile-name a", "https://www.goodfirms.co")
	case strings.Contains(domain, "g2.com"):
		for _, card := range cssSelect(doc, ".product-listing__card, [data-product-name]") {
			name, _ := attrVal(card, "data-product-name")
			if name == "" {
				if el := cssSelectOne(card, "a.product-listing__product-name, h3 a"); el != nil {
					name = textStrip(el)
				}
			}
			if name != "" {
				found = append(found, dirCard{name, ""})
			}
		}
	}
	if len(found) == 0 {
		for _, card := range cssSelect(doc, "li.company, .card, .listing-item, article") {
			if el := cssSelectOne(card, "h2, h3, h4, .title, .name"); el != nil {
				if name := textStrip(el); name != "" && runeLen(name) > 3 && runeLen(name) < 60 {
					found = append(found, dirCard{name, ""})
				}
			}
		}
	}
	if len(found) > 30 {
		found = found[:30]
	}
	var leads []*Lead
	for _, c := range found {
		name := CleanName(c.name)
		site := c.link
		srcURL := ""
		exCity := ""
		if track != nil && !track.IsLegacyDefault {
			if cn, ec := searchprofile.CleanEntityCandidate(name, c.link, "directory"); cn != "" {
				name, exCity = cn, ec
			}
			if site != "" && leadweb.IsPlatformOrDirectoryDomain(site) {
				srcURL = site
				site = ""
			}
		}
		if name == "" || runeLen(name) < 3 {
			continue
		}
		leadCity := or(city, exCity)
		l := NewLead(Lead{Company: name, Website: site, SourceURL: srcURL, City: leadCity, Source: "directory"})
		if track != nil && !track.IsLegacyDefault {
			stampLeadProfile(l, track, j.query)
			if ok, _ := ValidateLeadLight(l); !ok {
				continue
			}
			// Preserve directory card provenance until official website discovery/enrichment runs.
			if l.Website == "" && l.SourceURL == "" {
				l.SourceURL = url
			}
			if l.Website == "" && l.SourceURL != "" {
				listingDom := leadweb.RegistrableDomain(l.SourceURL)
				l.FieldProvenance = leadscore.StampIdentityAssessment(l.FieldProvenance, leadweb.IdentityAssessment{
					OK:              false,
					Reason:          "directory_listing_card",
					Confidence:      leadweb.IdentityConfidenceLow,
					Evidence:        []string{"directory_strategy_listing"},
					SourceURL:       l.SourceURL,
					SourceDomain:    listingDom,
					ListingDomain:   listingDom,
					WebsiteVerified: false,
					DirectoryOnly:   true,
				})
			}
		} else {
			l.Specialization = j.query
			if ok, _ := ValidateLead(l); !ok {
				continue
			}
		}
		leads = append(leads, l)
		j.discovered("directories", "company", l.Company)
	}
	return leads
}

// ── LinkedIn companies ──────────────────────────────────────────────────────

var followersRe = mustRx(`(?i)(\d[\d,]+)\s*(?:employees|followers)`)

func (j *job) searchLinkedin(ctx context.Context) []*Lead {
	var all []*Lead
	for _, track := range j.activeTracks() {
		if !trackAllowsStrategy(track, "linkedin") {
			continue
		}
		all = append(all, j.searchLinkedinForTrack(ctx, track)...)
	}
	return all
}

func orQuoted(s string) string {
	if s == "" {
		return ""
	}
	return `"` + s + `"`
}

func (j *job) searchLinkedinForTrack(ctx context.Context, track *searchprofile.SearchProfile) []*Lead {
	var leads []*Lead
	legacy := track == nil || track.IsLegacyDefault
	city, geoToken, _ := trackGeoContext(track, j.query)
	qText := j.query
	if !legacy {
		qText = or(track.ConciseQuery, j.query)
	}
	j.progress("linkedin", "🔗 Searching LinkedIn companies...")
	second := `site:linkedin.com/company "` + qText + `" ` + marketDefault()
	if !legacy {
		second = pyStrip(`site:linkedin.com/company "` + qText + `" ` + geoToken)
	} else if city != "" {
		second = `site:linkedin.com/company "` + qText + `" ` + city
	}
	queries := []string{`site:linkedin.com/company "` + qText + `"`, second}
	if !legacy && track.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution {
		c := or(city, geoToken)
		queries = []string{
			`site:linkedin.com/school "` + c + `" university OR college`,
			`site:linkedin.com/company "` + c + `" "engineering college" OR "university" OR "institute of"`,
		}
	}
	seen := map[string]bool{}
	for _, lq := range queries {
		if ctx.Err() != nil {
			break
		}
		for _, r := range j.search(ctx, lq, 10) {
			if !legacy && track.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution {
				if !strings.Contains(r.Href, "/company/") && !strings.Contains(r.Href, "/school/") {
					continue
				}
			} else if !strings.Contains(r.Href, "/company/") {
				continue
			}
			path := strings.TrimRight(urlparse(r.Href).Path, "/")
			liURL := "https://www.linkedin.com" + path
			if seen[liURL] {
				continue
			}
			seen[liURL] = true
			name := pyStrip(strings.Split(strings.Split(r.Title, " | ")[0], " - ")[0])
			if name == "" || pyLower(name) == "linkedin" {
				continue
			}
			size := ""
			if m := followersRe.FindFolded(r.Body); m != nil {
				size = sizeBucket(m[1])
			}
			desc := ""
			if r.Body != "" {
				desc = truncRunes(r.Body, 300)
			}
			spec := j.query
			leadCity := or(city, cityDefault())
			if !legacy {
				name = searchprofile.ExtractEntityName(r.Title, "", name, track)
				exCity := ""
				if cn, ec := searchprofile.CleanEntityCandidate(name, liURL, "linkedin"); cn != "" {
					name = cn
					exCity = ec
				} else {
					exCity = ec
				}
				spec = ""
				leadCity = exCity
			}
			l := NewLead(Lead{Company: name, City: leadCity, LinkedinURL: liURL, SourceURL: liURL,
				CompanySize: size, Description: desc, Specialization: spec, Source: "linkedin"})
			if !legacy {
				stampLeadProfile(l, track, j.query)
				if ok, _ := ValidateLeadLight(l); !ok {
					continue
				}
			}
			leads = append(leads, l)
			j.discovered("linkedin", "company", l.Company, "linkedin", liURL)
		}
		if j.sleep(ctx, 1500*time.Millisecond) != nil {
			break
		}
	}
	return leads
}

// ── job boards ──────────────────────────────────────────────────────────────

var (
	jobsSuffixRe       = mustRx(`-jobs?-?\d*$`)
	careersSuffixRe    = mustRx(`-careers?$`)
	overviewSuffixRe   = mustRx(`-(?:overview|reviews?|salary|benefits)(?:-.*)?$`)
	legalSuffixRe      = mustRx(`(?i)\s*(Pvt|Ltd|Private|Limited|India)\.?\s*$`)
	naukriSearchPathRe = mustRx(`(?i)(?:-jobs(?:-in-|$)|/jobs-in-|vacanc|startup-jobs|fresher-jobs|walkin|recruitment-in-)`)
	jobRoleWordRe      = mustRx(`(?i)\b(engineer|developer|manager|recruiter|analyst|scientist|architect|designer|director|head|lead|intern|specialist|consultant|executive|sales|sdr|bdr|marketing|product|opening|position|hire|hiring|job|jobs)\b`)
	jobBoardSkip       = setOf("naukri", "indeed", "jobs", "careers", "foundit", "hiring", "search", "results", "apply",
		"login", "register", "salary", "now", "top companies", "job posting website")
)

func extractEmployerFromJobResult(r leadweb.Hit, legacy bool) string {
	if !legacy {
		if r.Href != "" {
			p := urlparse(r.Href)
			path := strings.Trim(p.Path, "/")
			lowPath := strings.ToLower(path)
			switch {
			case strings.Contains(p.Netloc, "indeed") && strings.Contains(lowPath, "/cmp/"):
				idx := strings.Index(lowPath, "/cmp/")
				slug := strings.Split(path[idx+5:], "/")[0]
				return titleSlug(slug)
			case strings.Contains(p.Netloc, "wellfound") && strings.Contains(lowPath, "/company/"):
				idx := strings.Index(lowPath, "/company/")
				slug := strings.Split(path[idx+9:], "/")[0]
				return titleSlug(slug)
			case strings.Contains(p.Netloc, "naukri") && !naukriSearchPathRe.Match("/"+lowPath):
				parts := strings.Split(path, "/")
				if len(parts) > 0 && (strings.Contains(lowPath, "-overview") || (len(parts) >= 2 && strings.EqualFold(parts[0], "companies"))) {
					slug := overviewSuffixRe.Sub(parts[len(parts)-1], "")
					return titleSlug(slug)
				}
			}
		}
		// Only extract from job title when an explicit "<Role> at <Company>" or "<Company> Careers" pattern matches.
		t := pyStrip(strings.Split(strings.Split(r.Title, " - ")[0], " | ")[0])
		lowT := strings.ToLower(t)
		if idx := strings.LastIndex(lowT, " at "); idx > 3 {
			left := t[:idx]
			if jobRoleWordRe.Match(left) {
				cand := pyStrip(t[idx+4:])
				cand = pyStrip(legalSuffixRe.Sub(cand, ""))
				if clean, _ := searchprofile.CleanEntityCandidate(cand, r.Href, "job_board"); clean != "" {
					return clean
				}
				return cand
			}
		}
		if strings.Contains(lowT, " careers") || strings.Contains(lowT, " hiring") {
			if !strings.HasPrefix(lowT, "see ") && !strings.HasPrefix(lowT, "top ") && !regexpContainsLeadingDigit(lowT) {
				cand := strings.Split(strings.Split(t, " Careers")[0], " Hiring")[0]
				cand = pyStrip(legalSuffixRe.Sub(cand, ""))
				if clean, _ := searchprofile.CleanEntityCandidate(cand, r.Href, "job_board"); clean != "" {
					return clean
				}
				return cand
			}
		}
		return ""
	}
	name := ""
	if r.Href != "" {
		p := urlparse(r.Href)
		path := strings.Trim(p.Path, "/")
		switch {
		case strings.Contains(p.Netloc, "naukri"):
			slug := ""
			if path != "" {
				parts := strings.Split(path, "/")
				slug = parts[len(parts)-1]
			}
			slug = jobsSuffixRe.Sub(slug, "")
			slug = careersSuffixRe.Sub(slug, "")
			name = titleSlug(slug)
		case strings.Contains(p.Netloc, "indeed") && strings.Contains(path, "/cmp/"):
			parts := strings.Split(path, "/cmp/")
			name = titleSlug(strings.Split(parts[len(parts)-1], "/")[0])
		}
	}
	if name == "" || runeLen(name) < 3 {
		name = strings.Split(strings.Split(strings.Split(r.Title, " Jobs")[0], " Careers")[0], " Hiring")[0]
		name = pyStrip(strings.Split(strings.Split(name, " - ")[0], " | ")[0])
		name = pyStrip(legalSuffixRe.Sub(name, ""))
	}
	return name
}

func regexpContainsLeadingDigit(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && s[0] >= '0' && s[0] <= '9'
}

func titleSlug(slug string) string { return pyStrip(pyTitle(strings.ReplaceAll(slug, "-", " "))) }

func (j *job) searchJobBoards(ctx context.Context) []*Lead {
	var all []*Lead
	for _, track := range j.activeTracks() {
		if !trackAllowsStrategy(track, "job_boards") {
			continue
		}
		all = append(all, j.searchJobBoardsForTrack(ctx, track)...)
	}
	return all
}

func (j *job) searchJobBoardsForTrack(ctx context.Context, track *searchprofile.SearchProfile) []*Lead {
	var leads []*Lead
	legacy := track == nil || track.IsLegacyDefault
	city, geoToken, region := trackGeoContext(track, j.query)
	coreSrc := j.query
	if !legacy {
		coreSrc = or(track.ConciseQuery, j.query)
	}
	j.progress("job_boards", "💼 Searching job boards for employers...")
	core := pyLower(coreSrc)
	if city != "" {
		core = pyStrip(strings.ReplaceAll(strings.ReplaceAll(core, pyLower(city), ""), " in ", " "))
	}
	c := or(city, cityDefault())
	if !legacy {
		c = geoToken
	}
	var queries []string
	if legacy || isIndiaRegion(region, c) {
		queries = []string{
			pyStrip("site:naukri.com " + core + " jobs " + c),
			pyStrip("site:indeed.com " + core + " company " + c),
			pyStrip("naukri.com " + core + " employer " + c),
			pyStrip(core + " hiring " + c + " company"),
			pyStrip("site:foundit.in " + core + " " + c),
		}
	} else {
		queries = []string{
			pyStrip("site:indeed.com/cmp " + core + " " + c),
			pyStrip("site:wellfound.com/company " + core + " " + c),
			pyStrip(core + " careers " + c + " company"),
		}
	}
	seen := map[string]bool{}
	for _, bq := range queries {
		if ctx.Err() != nil {
			break
		}
		for _, r := range j.search(ctx, bq, 10) {
			name := extractEmployerFromJobResult(r, legacy)
			if name == "" || runeLen(name) < 3 {
				continue
			}
			low := pyLower(name)
			if jobBoardSkip[low] || seen[low] {
				continue
			}
			desc := ""
			if r.Body != "" {
				desc = truncRunes(r.Body, 200)
			}
			spec := j.query
			leadCity := c
			srcURL := ""
			if !legacy {
				spec = ""
				leadCity = ""
				srcURL = r.Href
			}
			l := NewLead(Lead{Company: name, City: leadCity, SourceURL: srcURL, CompanySize: ExtractSize(r.Body), Specialization: spec,
				Description: desc, Source: "job_board"})
			if !legacy {
				l.Company = searchprofile.ExtractEntityName(name, "", name, track)
				l.HiringSignals = "Active hiring observed on job board"
				stampLeadProfile(l, track, j.query)
				if ok, _ := ValidateLeadLight(l); !ok {
					continue
				}
			}
			seen[low] = true
			leads = append(leads, l)
			j.discovered("job_boards", "company", l.Company)
		}
		if j.sleep(ctx, time.Second) != nil {
			break
		}
	}
	return leads
}

// ── review sites ────────────────────────────────────────────────────────────

var (
	reviewSuffixRe    = mustRx(`-reviews?$`)
	glassdoorSuffixRe = mustRx(`-Reviews?-E\d+.*$`)
	listingTitleRes   = rxAll(`(?i)\b(companies|agencies|firms|jobs?)\s+(in|near|of|for)\s+`, `(?i)^\d+\s+\w+\s+jobs?\s+in`, `(?i)^top\s+`)
	listingKeywords   = []string{"hiring for", "companies in", "agencies in", "looking for"}
	ratingRe          = mustRx(`(?i)(\d\.\d)\s*(?:/5|out of 5|stars?|rating|★)`)
	reviewSkip        = setOf("ambitionbox", "glassdoor", "reviews", "review", "salary", "interview", "questions",
		"jobs", "login", "compare")
)

func (j *job) searchReviewSites(ctx context.Context) []*Lead {
	var all []*Lead
	for _, track := range j.activeTracks() {
		if !trackAllowsStrategy(track, "review_sites") {
			continue
		}
		all = append(all, j.searchReviewSitesForTrack(ctx, track)...)
	}
	return all
}

func (j *job) searchReviewSitesForTrack(ctx context.Context, track *searchprofile.SearchProfile) []*Lead {
	var leads []*Lead
	legacy := track == nil || track.IsLegacyDefault
	city, geoToken, region := trackGeoContext(track, j.query)
	coreSrc := j.query
	if !legacy {
		coreSrc = or(track.ConciseQuery, j.query)
	}
	j.progress("review_sites", "⭐ Searching review sites...")
	core := pyLower(coreSrc)
	if city != "" {
		core = pyStrip(strings.ReplaceAll(strings.ReplaceAll(core, pyLower(city), ""), " in ", " "))
	}
	c := or(city, cityDefault())
	if !legacy {
		c = geoToken
	}
	var queries []string
	if !legacy && track.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution {
		queries = []string{
			pyStrip("site:ambitionbox.com/overview/ " + core + " " + c),
			pyStrip("site:ambitionbox.com/reviews/ " + core + " " + c),
			pyStrip("site:glassdoor.co.in/Reviews/ " + core + " " + c),
		}
	} else if legacy || isIndiaRegion(region, c) {
		queries = []string{
			pyStrip("site:ambitionbox.com " + core + " " + c + " reviews"),
			pyStrip("ambitionbox.com " + core + " company reviews " + c),
			pyStrip("site:glassdoor.co.in " + core + " " + c),
			pyStrip(core + " company reviews " + c),
		}
	} else {
		queries = []string{
			pyStrip("site:glassdoor.com/Overview " + core + " " + c),
			pyStrip("site:g2.com/products " + core + " reviews"),
			pyStrip(core + " company reviews " + c),
		}
	}
	seen := map[string]bool{}
	for _, rq := range queries {
		if ctx.Err() != nil {
			break
		}
		for _, r := range j.search(ctx, rq, 10) {
			name := ""
			if r.Href != "" {
				p := urlparse(r.Href)
				path := strings.Trim(p.Path, "/")
				lowPath := strings.ToLower(path)
				switch {
				case !legacy && strings.Contains(p.Netloc, "ambitionbox"):
					for _, seg := range []string{"/reviews/", "/overview/", "/salary/", "/benefits/"} {
						if idx := strings.Index("/"+lowPath, seg); idx >= 0 {
							rest := strings.Split(path[idx+len(seg)-1:], "/")[0]
							rest = reviewSuffixRe.Sub(rest, "")
							rest = overviewSuffixRe.Sub(rest, "")
							name = titleSlug(rest)
							break
						}
					}
				case legacy && strings.Contains(p.Netloc, "ambitionbox") && strings.Contains(path, "/reviews/"):
					parts := strings.Split(path, "/reviews/")
					name = titleSlug(reviewSuffixRe.Sub(strings.Split(parts[len(parts)-1], "/")[0], ""))
				case !legacy && strings.Contains(p.Netloc, "glassdoor"):
					if idx := strings.Index("/"+lowPath, "/reviews/"); idx >= 0 {
						rest := strings.Split(path[idx+8:], "/")[0]
						name = titleSlug(glassdoorSuffixRe.Sub(rest, ""))
					} else if idx := strings.Index("/"+lowPath, "/overview/working-at-"); idx >= 0 {
						rest := strings.Split(path[idx+20:], "-ei_")[0]
						name = titleSlug(rest)
					}
				case legacy && strings.Contains(p.Netloc, "glassdoor") && strings.Contains(path, "/Reviews/"):
					parts := strings.Split(path, "/Reviews/")
					name = titleSlug(glassdoorSuffixRe.Sub(strings.Split(parts[len(parts)-1], "/")[0], ""))
				case !legacy && strings.Contains(p.Netloc, "g2.com") && strings.Contains(lowPath, "/products/"):
					idx := strings.Index(lowPath, "/products/")
					slug := strings.Split(path[idx+10:], "/")[0]
					name = titleSlug(slug)
				}
			}
			if name == "" || runeLen(name) < 3 {
				name = strings.Split(strings.Split(r.Title, " Reviews")[0], " Review")[0]
				name = pyStrip(strings.Split(strings.Split(name, " | ")[0], " - ")[0])
				name = pyStrip(legalSuffixRe.Sub(name, ""))
			}
			if !legacy {
				if cn, _ := searchprofile.CleanEntityCandidate(name, r.Href, "review_site"); cn != "" {
					name = cn
				}
			}
			if name == "" || runeLen(name) < 3 {
				continue
			}
			low := pyLower(name)
			if reviewSkip[low] || seen[low] {
				continue
			}
			listing := false
			for _, re := range listingTitleRes {
				if re.Match(name) {
					listing = true
					break
				}
			}
			if listing || anyIn(low, listingKeywords) {
				continue
			}
			if !legacy {
				name = searchprofile.ExtractEntityName(name, "", name, track)
				if cn, _ := searchprofile.CleanEntityCandidate(name, r.Href, "review_site"); cn != "" {
					name = cn
				}
			}
			rating := ""
			if m := ratingRe.Find(r.Body); m != nil {
				rating = m[1]
			}
			desc, notes := "", ""
			if r.Body != "" {
				desc = truncRunes(r.Body, 200)
			}
			if r.Href != "" {
				notes = "Review profile: " + r.Href
			}
			spec := j.query
			valWeb := r.Href
			leadCity := c
			srcURL := ""
			if !legacy {
				spec = ""
				valWeb = "" // r.Href is review platform URL, not entity official website
				leadCity = ""
				srcURL = r.Href
			}
			l := NewLead(Lead{Company: name, SourceURL: srcURL, City: leadCity, CompanySize: ExtractSize(r.Body), GlassdoorRating: rating,
				Specialization: spec, Description: desc, Notes: notes, Source: "review_site"})
			if !legacy {
				stampLeadProfile(l, track, j.query)
				if ok, _ := ValidateLeadLight(&Lead{Company: name, Website: valWeb, Description: desc, SearchProfile: track}); !ok {
					continue
				}
			} else if ok, _ := ValidateLeadLight(&Lead{Company: name, Specialization: j.query, Website: valWeb}); !ok {
				continue
			}
			seen[low] = true
			leads = append(leads, l)
			j.discovered("review_sites", "company", l.Company, "rating", rating)
		}
		if j.sleep(ctx, time.Second) != nil {
			break
		}
	}
	return leads
}

// ── registry sources ────────────────────────────────────────────────────────

var registryOverlap = setOf("clutch", "goodfirms", "ambitionbox", "linkedin_companies")

const registryBatch = 10

func (j *job) searchRegistrySources(ctx context.Context) []*Lead {
	var all []*Lead
	for _, track := range j.activeTracks() {
		if !trackAllowsStrategy(track, "registry_sources") {
			continue
		}
		all = append(all, j.searchRegistrySourcesForTrack(ctx, track)...)
	}
	return all
}

func (j *job) searchRegistrySourcesForTrack(ctx context.Context, track *searchprofile.SearchProfile) []*Lead {
	var leads []*Lead
	// Controlled reference-list / registry seeds from intent_details (generic CSV/JSON path).
	if seeds := j.referenceListSeedsFromJobIntent(); len(seeds) > 0 {
		for _, l := range seeds {
			stampLeadProfile(l, track, j.query)
		}
		leads = append(leads, seeds...)
		j.progress("registry_sources", fmt.Sprintf("📋 Injected %d reference-list seed(s)", len(seeds)))
	}
	legacy := track == nil || track.IsLegacyDefault
	city, _, region := trackGeoContext(track, j.query)
	if legacy {
		region = DetectRegion(j.query, city)
	} else if region == "uk" {
		region = "eu"
	}
	sources := AllSources(region, true)
	if region != "global" {
		names := map[string]bool{}
		for _, s := range sources {
			names[s.Name] = true
		}
		for _, g := range AllSources("global", true) {
			if !names[g.Name] {
				sources = append(sources, g)
			}
		}
	}
	var kept []Source
	for _, s := range sources {
		if !registryOverlap[s.Name] && j.r.Sources.Enabled(ctx, s.Name) {
			if !legacy {
				if !registrySourceAllowedForTrack(s, track) {
					continue
				}
				if leadweb.MatchesDomainList(s.Site(), track.ExclusionRules.ExcludedDomains) {
					continue
				}
			}
			kept = append(kept, s)
		}
	}
	sources = kept
	if disabled := j.r.Sources.HealthDisabled(ctx); len(disabled) > 0 {
		var removed []string
		kept = nil
		for _, s := range sources {
			if disabled[s.Name] {
				removed = append(removed, s.Name)
			} else {
				kept = append(kept, s)
			}
		}
		sources = kept
		if len(removed) > 0 {
			j.progress("registry_sources", fmt.Sprintf("🩺 Skipping %d auto-disabled (unhealthy) source(s): %s%s",
				len(removed), strings.Join(slice(removed, 0, 8), ", "), ellipsis(len(removed) > 8)))
		}
	}
	j.progress("registry_sources", fmt.Sprintf("🌐 Scanning %d enabled directories & marketplaces...", len(sources)))
	sorted := append([]Source(nil), sources...)
	stableByPriority(sorted)
	capN := j.r.Knobs.RegistrySourceCap
	var skipped []Source
	if capN < 0 { // a negative slice bound counts from the end in Python
		capN = max(len(sorted)+capN, 0)
	}
	if capN < len(sorted) {
		skipped, sources = sorted[capN:], sorted[:capN]
	} else {
		sources = sorted
	}
	if len(skipped) > 0 {
		var names []string
		for _, s := range slice2(skipped, 8) {
			names = append(names, s.Name)
		}
		j.progress("registry_sources", fmt.Sprintf("🌐 Running top %d of %d sources by priority (skipped %d: %s%s)",
			len(sources), len(sorted), len(skipped), strings.Join(names, ", "), ellipsis(len(skipped) > 8)))
	} else {
		j.progress("registry_sources", fmt.Sprintf("🌐 Running all %d sources by priority...", len(sources)))
	}
	for bi := 0; bi < len(sources); bi += registryBatch {
		if ctx.Err() != nil {
			break
		}
		batch := sources[bi:min(bi+registryBatch, len(sources))]
		results := make([][]*Lead, len(batch))
		var wg sync.WaitGroup
		for i, s := range batch {
			goSafe(&wg, "registry source "+s.Name, func() { results[i] = j.searchSourceForTrack(ctx, s, city, track) }, func(err error) {
				results[i] = nil
				j.progress("registry_sources", fmt.Sprintf("⚠️ %s failed: %v", s.Label, err))
			})
		}
		wg.Wait()
		count := 0
		for _, r := range results {
			leads = append(leads, r...)
			count += len(r)
		}
		if count > 0 {
			var labels []string
			for _, s := range slice2(batch, 3) {
				labels = append(labels, s.Label)
			}
			j.progress("registry_sources", fmt.Sprintf("📂 Batch %d: +%d leads from %s...", bi/registryBatch+1, count,
				strings.Join(labels, ", ")))
		}
		if j.sleep(ctx, time.Second) != nil {
			break
		}
	}
	j.progress("registry_sources", fmt.Sprintf("🌐 Registry sources done: %d leads from %d sources", len(leads), len(sources)))
	return leads
}

func ellipsis(b bool) string {
	if b {
		return "…"
	}
	return ""
}

func slice2[T any](xs []T, n int) []T {
	if len(xs) > n {
		return xs[:n]
	}
	return xs
}

func stableByPriority(ss []Source) {
	for i := 1; i < len(ss); i++ { // insertion sort: stable, tiny inputs
		for k := i; k > 0 && ss[k].Priority < ss[k-1].Priority; k-- {
			ss[k], ss[k-1] = ss[k-1], ss[k]
		}
	}
}

// searchSource is _search_single_source: one query per source.
func (j *job) searchSource(ctx context.Context, s Source, city string) []*Lead {
	return j.searchSourceForTrack(ctx, s, city, nil)
}

func (j *job) searchSourceForTrack(ctx context.Context, s Source, city string, track *searchprofile.SearchProfile) []*Lead {
	var out []*Lead
	legacy := track == nil || track.IsLegacyDefault
	qForBuild := j.query
	searchCity := city
	if !legacy {
		qForBuild = or(track.ConciseQuery, j.query)
		if searchCity == "" && len(track.Geography.States) > 0 {
			searchCity = track.Geography.States[0]
		}
	}
	qs := BuildQueries(s, qForBuild, searchCity)
	if len(qs) == 0 {
		return nil
	}
	site := s.Site()
	for _, r := range j.search(ctx, qs[0], 8) {
		if r.Href == "" || r.Title == "" || leadweb.IsJunkURL(r.Href) {
			continue
		}
		domain := hostOf(r.Href)
		if legacy {
			company := ""
			switch {
			case site != "" && !strings.Contains(domain, site):
				company = CompanyFromDomainExtended(domain)
			case site == "":
				if !IsSkipDomain(domain) {
					company = CompanyFromDomainExtended(domain)
				}
			}
			if (company == "" || runeLen(company) < 3) && !(s.ExtractFromListing && site != "" && strings.Contains(domain, site)) {
				company = ExtractBusinessName(r.Title)
			}
			if company == "" || runeLen(company) < 3 {
				continue
			}
			if ok, _ := ValidateLeadLight(&Lead{Company: company}); !ok {
				continue
			}
			l := NewLead(Lead{Company: company, Website: r.Href, City: city, Description: truncRunes(r.Body, 300),
				Source: "registry:" + s.Name, Specialization: j.query})
			if e := leadweb.EmailsFromHTML(r.Body); len(e) > 0 {
				l.Email = e[0]
			}
			if p := leadweb.PhonesFromHTML(r.Body); len(p) > 0 {
				l.Phone = p[0]
			}
			out = append(out, l)
			continue
		}
		if leadweb.MatchesDomainList(domain, track.ExclusionRules.ExcludedDomains) {
			continue
		}
		company, website := "", ""
		onAggregator := site != "" && strings.Contains(domain, site)
		isPlatform := leadweb.IsPlatformOrDirectoryDomain(domain)
		// Reject job-board/editorial listicle links even when the host domain isn't the query's site: domain.
		if s.Category == "jobs" || strings.Contains(strings.ToLower(urlparse(r.Href).Path), "/jobs") || strings.Contains(strings.ToLower(urlparse(r.Href).Path), "/vacancies") {
			titleHead := strings.Split(strings.Split(r.Title, " | ")[0], " - ")[0]
			if okTitle, _ := searchprofile.ValidateEntityCandidate(titleHead, r.Href, r.Body, track); !okTitle {
				continue
			}
		}
		switch {
		case site != "" && !strings.Contains(domain, site) && !isPlatform:
			company, website = CompanyFromDomainExtended(domain), r.Href
		case site == "":
			if !IsSkipDomain(domain) && !isPlatform {
				company, website = CompanyFromDomainExtended(domain), r.Href
			}
		}
		if onAggregator || isPlatform || company == "" || runeLen(company) < 3 {
			company = searchprofile.ExtractEntityName(r.Title, website, company, track)
		}
		cleanComp, exCity := searchprofile.CleanEntityCandidate(company, r.Href, "registry:"+s.Name)
		if cleanComp != "" {
			company = cleanComp
		}
		if company == "" || runeLen(company) < 3 {
			continue
		}
		if website == "" && !onAggregator && !isPlatform && (site == "" || !strings.Contains(domain, site)) {
			website = r.Href
		}
		if website != "" && track.EffectiveEntityMode() != searchprofile.EntityEducationalInstitution &&
			!hasGovKeyword(track.RawPrompt) && leadweb.IsGovOrAcademicDomain(website) {
			website = ""
		}
		srcURL := ""
		if website == "" {
			srcURL = r.Href
		}
		// Never populate City from the search parameter; use only location extracted from listing/source evidence.
		leadCity := exCity
		l := NewLead(Lead{Company: company, Website: website, SourceURL: srcURL, City: leadCity, Description: truncRunes(r.Body, 300),
			Source: "registry:" + s.Name})
		stampLeadProfile(l, track, j.query)
		if ok, _ := ValidateLeadLight(l); !ok {
			continue
		}
		if e := leadweb.EmailsFromHTML(r.Body); len(e) > 0 {
			for _, cand := range e {
				eDom := emailDomain(cand)
				if (onAggregator || isPlatform) && (leadweb.IsPlatformOrDirectoryDomain(eDom) || leadweb.SameOrganizationDomain(eDom, domain) || leadweb.IsGenericSystemEmail(cand)) {
					continue
				}
				l.Email = cand
				cleanEmailForProfile(l, track)
				if l.Email != "" {
					if l.EmailConfidence == "" {
						l.EmailConfidence = "unverified"
						l.EmailProvider = "directory_unverified"
					}
					if !legacy && r.Href != "" {
						recordContactProvenance(l, "emails", leadweb.ContactEvidence{
							Value:     l.Email,
							SourceURL: r.Href,
							Method:    "directory_snippet",
						})
					}
					break
				}
			}
		}
		if legacy || (!onAggregator && !isPlatform) {
			if p := leadweb.PhonesFromHTML(r.Body); len(p) > 0 {
				l.Phone = p[0]
				l.PhoneProvider = "directory_unverified"
				if !legacy && r.Href != "" {
					recordContactProvenance(l, "phones", leadweb.ContactEvidence{
						Value:     l.Phone,
						SourceURL: r.Href,
						Method:    "directory_snippet",
					})
				}
			}
		}
		out = append(out, l)
	}
	_ = j.sleep(ctx, 500*time.Millisecond)
	return out
}

// registrySourceAllowedForTrack gates registry sources by SearchProfile preferences,
// EffectiveEntityMode, and target role so educational/investor runs do not spend budget
// on mismatched startup, freelance, ecommerce, or local-SME directories.
func registrySourceAllowedForTrack(s Source, track *searchprofile.SearchProfile) bool {
	if track == nil {
		return true
	}
	if !track.AllowsSource(s.Name, s.Category) {
		return false
	}
	// Explicit caller whitelist overrides mode-level category pruning.
	if len(track.SourcePreferences.IncludedSources) > 0 {
		return true
	}
	cat := strings.ToLower(strings.TrimSpace(s.Category))
	name := strings.ToLower(strings.TrimSpace(s.Name))
	if searchprofile.EffectiveTargetRole(track) == searchprofile.TargetRoleInvestor ||
		track.EffectiveEntityMode() == searchprofile.EntityInvestor {
		switch cat {
		case "b2b_marketplace", "ecommerce", "freelance", "jobs", "review", "developer", "saas_directory":
			return false
		}
		switch name {
		case "justdial", "sulekha", "indiamart", "tradeindia", "exportersindia", "yellowpages_in", "urbanpro", "bark", "thumbtack":
			return false
		}
		return true
	}
	if track.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution {
		switch cat {
		case "b2b_marketplace", "saas_directory", "review", "ecommerce", "freelance", "developer", "startup":
			return false
		}
		switch name {
		case "yellowpages_in", "urbanpro", "bark", "thumbtack":
			return false
		}
	}
	return true
}
