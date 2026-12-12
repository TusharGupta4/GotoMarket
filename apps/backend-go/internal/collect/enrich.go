package collect

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// The enrichment modules the pipeline runs in process: website contact scraping
// (enrichment/website_scraper.py), decision-maker search (enrichment/decision_maker_finder.py) and
// the email finder (enrichment/email_finder.py).

// ── website_scraper.enrich_leads_from_websites ──────────────────────────────

// WebsiteEnrichProgress reports progress after each batch of EnrichFromWebsites.
type WebsiteEnrichProgress struct {
	Completed    int
	Total        int
	Batch        int
	TotalBatches int
}

// EnrichFromWebsites scrapes the site (home, /contact, /contact-us, /about) of every lead that has
// a website but lacks a phone or an email, batchSize leads at a time in parallel. The website is
// reduced to scheme://host first; found values only fill empty fields. Optional progress callbacks
// receive a WebsiteEnrichProgress update after each completed batch.
func EnrichFromWebsites(ctx context.Context, w Web, leads []*Lead, batchSize int, onProgress ...func(WebsiteEnrichProgress)) {
	if batchSize <= 0 {
		batchSize = 5
	}
	var report func(WebsiteEnrichProgress)
	for _, fn := range onProgress {
		if fn != nil {
			report = fn
		}
	}
	var needs []*Lead
	for _, l := range leads {
		if !l.HasWebsite() {
			continue
		}
		p := effectiveLeadProfile(l)
		active := p != nil && !p.IsLegacyDefault
		if !l.HasPhone() || !l.HasEmail() || (active && (!strings.Contains(l.FieldProvenance, `"student_strength"`) || !strings.Contains(l.FieldProvenance, `"erp_detection"`))) {
			needs = append(needs, l)
		}
	}
	total := len(needs)
	if total == 0 {
		return
	}
	totalBatches := (total + batchSize - 1) / batchSize
	for i := 0; i < total; i += batchSize {
		if ctx.Err() != nil {
			return
		}
		batch := needs[i:min(i+batchSize, total)]
		res := make([]leadweb.SiteContacts, len(batch))
		var wg sync.WaitGroup
		homeHTML := make([]string, len(batch))
		for k, l := range batch {
			l.Website = NormalizeURL(l.Website)
			site := l.Website
			idx := k
			needContacts := !l.HasPhone() || !l.HasEmail()
			goSafe(&wg, "website scan "+site, func() {
				if needContacts {
					res[idx] = leadweb.ScanSite(site, func(page string) (string, bool) {
						return w.Fetch(ctx, page, 2, 12*time.Second)
					})
				}
				// Homepage HTML for student_strength + ERP fingerprint (no extra paid APIs).
				if html, ok := w.Fetch(ctx, site, 1, 10*time.Second); ok {
					homeHTML[idx] = html
				}
			}, func(error) { res[idx] = leadweb.SiteContacts{} })
		}
		wg.Wait()
		for k, l := range batch {
			r := res[k]
			if len(r.Phones) > 0 && !l.HasPhone() {
				l.Phone = r.Phones[0]
			}
			if len(r.Emails) > 0 && !l.HasEmail() {
				l.Email = r.Emails[0]
			}
			if l.SearchProfile != nil && !l.SearchProfile.IsLegacyDefault {
				recordContactProvenance(l, "emails", r.EmailProvenance...)
				recordContactProvenance(l, "phones", r.PhoneProvenance...)
				if strings.TrimSpace(l.Phone) != "" {
					stampPhoneClassification(l)
				}
			}
			if r.Social.LinkedIn != "" && !l.HasLinkedin() {
				l.LinkedinURL = r.Social.LinkedIn
			}
			if r.Social.Twitter != "" && l.TwitterURL == "" {
				l.TwitterURL = r.Social.Twitter
			}
			if r.Description != "" && l.Description == "" {
				l.Description = r.Description
			}
			if p := effectiveLeadProfile(l); p != nil && !p.IsLegacyDefault {
				site := l.Website
				fetch := PageFetcher(func(u string) (string, bool) {
					return w.Fetch(ctx, u, 1, 8*time.Second)
				})
				blob := homeHTML[k]
				if r.ExtraText != "" {
					if blob != "" {
						blob += "\n"
					}
					blob += r.ExtraText
				}
				if strings.TrimSpace(blob) != "" {
					ApplyHigherEdFingerprint(l, blob, site, fetch)
				} else if r.Description != "" {
					ApplyStudentStrengthFromText(l, r.Description, site, "official_website", false)
				}
			}
		}
		if report != nil && ctx.Err() == nil {
			report(WebsiteEnrichProgress{
				Completed:    min(i+len(batch), total),
				Total:        total,
				Batch:        i/batchSize + 1,
				TotalBatches: totalBatches,
			})
		}
	}
}

// ── decision_maker_finder ───────────────────────────────────────────────────

// dmTitles is TARGET_TITLES, ordered by decision-making authority.
var dmTitles = []string{"Founder", "CEO", "Managing Director", "CHRO", "HR Director", "CTO", "COO", "VP HR"}
var eduDmTitles = []string{"Registrar", "Director", "Dean", "Principal", "Vice Chancellor"}

type decisionMaker struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	Linkedin string `json:"linkedin"`
	Role     string `json:"role,omitempty"` // investor-team: partner | principal | gp | other
}

var nonPersonRoleWords = map[string]bool{
	"principal": true, "director": true, "dean": true, "registrar": true, "chancellor": true,
	"professor": true, "president": true, "manager": true, "admin": true, "office": true,
	"department": true, "college": true, "university": true, "institute": true, "dcms": true,
	"hod": true, "head": true, "student": true, "alumni": true, "admission": true,
	"admissions": true, "enquiry": true, "contact": true, "support": true, "ceo": true,
	"cto": true, "cfo": true, "campus": true, "faculty": true, "ventures": true, "capital": true,
}

func isValidPersonName(name string) bool {
	s := pyStrip(name)
	if n := runeLen(s); n < 3 || n > 60 {
		return false
	}
	words := strings.Fields(s)
	if len(words) < 2 || len(words) > 5 {
		return false
	}
	for _, w := range words {
		clean := strings.NewReplacer(".", "", "'", "", "-", "").Replace(strings.ToLower(w))
		if clean == "" {
			continue
		}
		if nonPersonRoleWords[clean] {
			return false
		}
		for _, r := range clean {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
				return false
			}
		}
	}
	return true
}

func searchDecisionMaker(ctx context.Context, w Web, company, title, geoHint string, strictProfile bool) *decisionMaker {
	return searchDecisionMakerOpts(ctx, w, company, title, geoHint, strictProfile, false)
}

func searchDecisionMakerOpts(ctx context.Context, w Web, company, title, geoHint string, strictProfile, requireOrgAssoc bool) *decisionMaker {
	loc := "India"
	if strictProfile {
		loc = geoHint
	} else if geoHint != "" {
		loc = geoHint
	}
	q := `site:linkedin.com/in "` + company + `" "` + title + `"`
	if loc != "" {
		q += " " + loc
	}
	tokens := leadweb.EntityTokens(company, nil)
	for _, r := range w.Search(ctx, q, 2) {
		if !strings.Contains(r.Href, "/in/") {
			continue
		}
		name := pyStrip(strings.Split(strings.Split(r.Title, " - ")[0], " | ")[0])
		if name == "" || pyLower(name) == "linkedin" {
			continue
		}
		if n := runeLen(name); n < 3 || n > 60 {
			continue
		}
		hay := strings.ToLower(r.Title + " " + r.Body)
		if strictProfile {
			if !isValidPersonName(name) {
				continue
			}
			if isStudentOrAlumniSnippet(hay) {
				continue
			}
			if len(tokens) > 0 {
				matched := false
				for _, tok := range tokens {
					if len(tok) >= 3 && strings.Contains(hay, tok) {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}
		}
		// Investor track: require organisation association even when SERP snippets are thin.
		if requireOrgAssoc {
			if len(tokens) == 0 {
				continue
			}
			titleHay := strings.ToLower(r.Title)
			matched := false
			for _, tok := range tokens {
				if len(tok) < 3 {
					continue
				}
				if leadweb.ContainsTokenBoundary(titleHay, tok) || leadweb.ContainsTokenBoundary(hay, tok) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
			// Exclude portfolio founders / operators unless they hold an investment role.
			if isPortfolioFounderMismatch(hay, title) {
				continue
			}
			if classifyInvestorTeamRole(title) == "" && classifyInvestorTeamRole(r.Title) == "" {
				continue
			}
		}
		linkedin := strings.TrimRight(strings.Split(r.Href, "?")[0], "/")
		if linkedin == "" {
			continue
		}
		role := classifyInvestorTeamRole(title)
		if role == "" {
			role = classifyInvestorTeamRole(r.Title)
		}
		return &decisionMaker{
			Name: name, Title: title,
			Linkedin: linkedin,
			Role:     role,
		}
	}
	return nil
}

// classifyInvestorTeamRole maps a title into Partner / Principal / GP (or "").
func classifyInvestorTeamRole(title string) string {
	low := strings.ToLower(strings.TrimSpace(title))
	if low == "" {
		return ""
	}
	switch {
	case strings.Contains(low, "general partner") || strings.Contains(low, "managing partner") ||
		strings.HasPrefix(low, "gp ") || strings.HasSuffix(low, " gp") || low == "gp":
		return "gp"
	case strings.Contains(low, "principal"):
		return "principal"
	case strings.Contains(low, "partner") && !strings.Contains(low, "partnerships manager"):
		return "partner"
	case strings.Contains(low, "investment director") ||
		(strings.Contains(low, "investor") && strings.Contains(low, "relations")):
		return "principal"
	default:
		return ""
	}
}

// isPortfolioFounderMismatch detects LinkedIn hits for portfolio-company founders/CEOs
// that lack an investment-role title at the fund.
func isPortfolioFounderMismatch(hay, searchedTitle string) bool {
	lowTitle := strings.ToLower(searchedTitle)
	if classifyInvestorTeamRole(searchedTitle) != "" {
		return false
	}
	founderCue := strings.Contains(hay, "founder") || strings.Contains(hay, "co-founder") ||
		strings.Contains(hay, "ceo") || strings.Contains(hay, "chief executive")
	if !founderCue {
		return false
	}
	// Founder/CEO without Partner/GP/Principal in the same snippet is a portfolio mismatch.
	if classifyInvestorTeamRole(hay) == "" {
		return true
	}
	_ = lowTitle
	return false
}

// prioritizeInvestorTeamTitles puts Partner / Principal / GP titles first while
// preserving relative order within each priority band.
func prioritizeInstitutionalTitles(titles []string) []string {
	preferred := institutionalPersonaTitles
	seen := map[string]bool{}
	var out []string
	push := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" || seen[strings.ToLower(t)] {
			return
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	for _, t := range preferred {
		push(t)
	}
	for _, t := range titles {
		push(t)
	}
	return out
}

func prioritizeInvestorTeamTitles(titles []string) []string {
	if len(titles) == 0 {
		return []string{"General Partner", "Managing Partner", "Partner", "Principal"}
	}
	var high, rest []string
	seen := map[string]bool{}
	push := func(dst *[]string, t string) {
		k := strings.ToLower(strings.TrimSpace(t))
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		*dst = append(*dst, t)
	}
	for _, t := range titles {
		switch classifyInvestorTeamRole(t) {
		case "gp", "partner", "principal":
			push(&high, t)
		default:
			push(&rest, t)
		}
	}
	for _, t := range []string{"General Partner", "Managing Partner", "Partner", "Principal"} {
		push(&high, t)
	}
	return append(high, rest...)
}

// FindDecisionMakersForLead is find_decision_makers_for_lead: up to maxContacts distinct people
// over the configured profile target titles (or legacy dmTitles), pausing between searches.
func FindDecisionMakersForLead(ctx context.Context, w Web, sleep func(context.Context, time.Duration) error, l *Lead, maxContacts int) {
	if l.Company == "" || runeLen(l.Company) < 3 {
		return
	}
	if l.DecisionMakers != "" {
		var existing []any
		if json.Unmarshal([]byte(l.DecisionMakers), &existing) == nil && len(existing) >= maxContacts {
			return
		}
	}
	titles := dmTitles
	sleepDur := 1500 * time.Millisecond
	strictProfile := false
	requireOrgAssoc := false
	geoHint := ""
	p := effectiveLeadProfile(l)
	if p != nil && !p.IsLegacyDefault {
		strictProfile = true
		sleepDur = 500 * time.Millisecond
		if len(p.DecisionMakerTitles) > 0 {
			titles = p.DecisionMakerTitles
		}
		// Phase 4: investor tracks prioritize Partner / Principal / GP discovery order.
		if searchprofile.EffectiveTargetRole(p) == searchprofile.TargetRoleInvestor {
			titles = prioritizeInvestorTeamTitles(titles)
			requireOrgAssoc = true
		}
		if len(p.Geography.Countries) > 0 {
			geoHint = p.Geography.Countries[0]
		} else if len(p.Geography.Cities) > 0 {
			geoHint = p.Geography.Cities[0]
		} else {
			switch strings.ToLower(strings.TrimSpace(p.Geography.Region)) {
			case "eu":
				geoHint = "Europe"
			case "uk":
				geoHint = "United Kingdom"
			case "us", "usa":
				geoHint = "United States"
			case "india", "in":
				geoHint = "India"
			}
		}
	} else if IsEducationQuery(l.Specialization) {
		titles = eduDmTitles
		sleepDur = 500 * time.Millisecond
		strictProfile = true
	}
	if p != nil && !p.IsLegacyDefault && p.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution {
		titles = prioritizeInstitutionalTitles(titles)
	}
	var found []decisionMaker
	for _, title := range titles {
		if len(found) >= maxContacts || ctx.Err() != nil {
			break
		}
		if r := searchDecisionMakerOpts(ctx, w, l.Company, title, geoHint, strictProfile, requireOrgAssoc); r != nil {
			dup := false
			for _, f := range found {
				if pyLower(f.Name) == pyLower(r.Name) {
					dup = true
					break
				}
			}
			if !dup {
				found = append(found, *r)
			}
		}
		if sleep(ctx, sleepDur) != nil {
			break
		}
	}
	if len(found) == 0 {
		return
	}
	l.DecisionMakers = pyDumps(dmList(found))
	if l.ContactPerson == "" {
		l.ContactPerson, l.ContactTitle = found[0].Name, found[0].Title
	}
	if l.LinkedinURL == "" && found[0].Linkedin != "" {
		l.LinkedinURL = found[0].Linkedin
	}
}

func dmList(ds []decisionMaker) []any {
	out := make([]any, len(ds))
	for i, d := range ds {
		row := dict{{"name", d.Name}, {"title", d.Title}, {"linkedin", d.Linkedin}}
		if d.Role != "" {
			row = append(row, kv{"role", d.Role})
		}
		out[i] = row
	}
	return out
}

// EnrichDecisionMakers is enrich_decision_makers: leads with a company and neither decision makers
// nor a contact person, concurrency at a time.
func EnrichDecisionMakers(ctx context.Context, w Web, sleep func(context.Context, time.Duration) error, leads []*Lead, concurrency, maxContacts int) {
	sem := make(chan struct{}, max(concurrency, 1))
	var wg sync.WaitGroup
	for _, l := range leads {
		if l.Company == "" || l.DecisionMakers != "" || l.ContactPerson != "" {
			continue
		}
		goSafe(&wg, "decision makers "+l.Company, func() {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			FindDecisionMakersForLead(ctx, w, sleep, l, maxContacts)
		}, nil)
	}
	wg.Wait()
}

// ── email_finder ────────────────────────────────────────────────────────────

var finderEmailRe = mustRx(`[\w\.\-]+@[\w\.\-]+\.\w{2,}`)

// DomainFromURL is email_finder._domain_from_url.
func DomainFromURL(u string) string {
	if u == "" {
		return ""
	}
	u = pyStrip(pyLower(u))
	if !strings.HasPrefix(u, "http") {
		u = "https://" + u
	}
	n := urlparse(u).Netloc
	if i := strings.LastIndex(n, "@"); i >= 0 {
		n = n[i+1:] // userinfo is not part of the host
	}
	return strings.TrimPrefix(n, "www.")
}

var honorificPrefixes = map[string]bool{
	"dr": true, "prof": true, "mr": true, "mrs": true, "ms": true,
	"miss": true, "shri": true, "smt": true, "er": true, "rev": true,
}

func sanitizeEmailNameToken(tok string) string {
	t := pyLower(strings.TrimSpace(tok))
	t = strings.Trim(t, "._-")
	var b strings.Builder
	for _, r := range t {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func splitName(full string) (string, string) {
	parts := pySplit(full)
	for len(parts) > 1 {
		head := strings.Trim(pyLower(parts[0]), ".,")
		if !honorificPrefixes[head] {
			break
		}
		parts = parts[1:]
	}
	switch len(parts) {
	case 0:
		return "", ""
	case 1:
		return sanitizeEmailNameToken(parts[0]), ""
	}
	return sanitizeEmailNameToken(parts[0]), sanitizeEmailNameToken(parts[len(parts)-1])
}

func isStudentOrAlumniSnippet(hay string) bool {
	for _, cue := range []string{
		"student", "alumni", "intern", "completed my", "diploma",
		"pursuing", "graduated from", "undergraduate", "postgraduate",
		"class of ", "batch of ", "ex-student", "former student",
		"b.tech", "m.tech", "b.e.",
	} {
		if strings.Contains(hay, cue) {
			return true
		}
	}
	return false
}

// PersonalPatterns is generate_personal_patterns.
func PersonalPatterns(first, last, domain string) []string {
	first = sanitizeEmailNameToken(first)
	last = sanitizeEmailNameToken(last)
	domain = strings.TrimSpace(strings.ToLower(domain))
	if first == "" || domain == "" {
		return nil
	}
	fi := string([]rune(first)[0])
	if last == "" {
		return []string{first + "@" + domain}
	}
	li := string([]rune(last)[0])
	return []string{first + "." + last + "@" + domain, first + last + "@" + domain, fi + last + "@" + domain,
		first + li + "@" + domain, first + "_" + last + "@" + domain, last + "." + first + "@" + domain,
		fi + "." + last + "@" + domain, last + fi + "@" + domain, first + "-" + last + "@" + domain, last + "@" + domain,
		first + "@" + domain, fi + li + "@" + domain, last + "_" + first + "@" + domain}
}

func personalViaSearch(ctx context.Context, w Web, name, company, domain string) string {
	if name == "" || domain == "" {
		return ""
	}
	first, last := splitName(name)
	if first == "" {
		return ""
	}
	q := `"` + name + `" email @` + domain
	if company != "" {
		q += ` "` + company + `"`
	}
	for _, r := range w.Search(ctx, q, 5) {
		for _, e := range finderEmailRe.FindAll(r.Title + " " + r.Body) {
			low := pyLower(e)
			if strings.Contains(low, pyLower(domain)) && (strings.Contains(low, first) || (last != "" && strings.Contains(low, last))) {
				return e
			}
		}
	}
	return ""
}

// FindPersonalEmail is find_personal_email: a search hit naming the person at the domain
// ("found": discovered, not verified); else, when the domain has MX, the SMTP-confirmed pattern ("smtp_verified" or what
// the probe says), nothing when the server rejected every pattern, else the most common pattern
// ("pattern").
func FindPersonalEmail(ctx context.Context, w Web, e Enrichers, name, company, domain string) (string, string) {
	if name == "" || domain == "" {
		return "", ""
	}
	if email := personalViaSearch(ctx, w, name, company, domain); email != "" {
		return email, "found" // searched, not verified (honesty rule)
	}
	if !e.HasMX(ctx, domain) {
		return "", ""
	}
	first, last := splitName(name)
	patterns := PersonalPatterns(first, last, domain)
	if len(patterns) == 0 {
		return "", ""
	}
	email, conf, deliverable := e.PickBestEmail(ctx, patterns)
	if email != "" && conf != "" {
		return email, conf
	}
	if deliverable != nil && !*deliverable {
		return "", ""
	}
	return patterns[0], "pattern"
}

// EnrichPersonalEmails is enrich_personal_emails: for leads with a contact person and a website
// whose email is not already personal ("found" / "verified" / "pattern"), find the person's address; it
// replaces the email (the old one is kept in secondary_emails) and is copied into the matching
// decision maker.
func EnrichPersonalEmails(ctx context.Context, w Web, e Enrichers, sleep func(context.Context, time.Duration) error, leads []*Lead, delay time.Duration) {
	for _, l := range leads {
		if ctx.Err() != nil {
			return
		}
		if l.ContactPerson == "" || l.Website == "" {
			continue
		}
		domain := DomainFromURL(l.Website)
		if domain == "" || l.EmailConfidence == "found" || l.EmailConfidence == "verified" ||
			l.EmailConfidence == "pattern" || l.EmailConfidence == "website_verified" || l.EmailConfidence == "smtp_verified" {
			continue
		}
		p := effectiveLeadProfile(l)
		profileActive := p != nil && !p.IsLegacyDefault
		if profileActive {
			if !isValidPersonName(l.ContactPerson) {
				continue
			}
			if leadweb.MatchesDomainList(domain, p.ExclusionRules.ExcludedDomains) || leadweb.IsPlatformOrDirectoryDomain(domain) {
				continue
			}
			// Never overwrite an institutional/corporate email already confirmed for the entity domain.
			if l.Email != "" && leadweb.SameOrganizationDomain(emailDomain(l.Email), domain) && l.EmailConfidence != "unverified" && l.EmailConfidence != "" {
				continue
			}
		}
		email, conf := FindPersonalEmail(ctx, w, e, l.ContactPerson, l.Company, domain)
		if profileActive && email != "" && !searchprofile.CleanEmailForProfile(email, l.Website, conf == "found" || conf == "smtp_verified", p) {
			email, conf = "", ""
		}
		if email != "" && conf != "" {
			old := l.Email
			if profileActive && old != "" && conf == "pattern" && leadweb.SameOrganizationDomain(emailDomain(old), domain) {
				if l.DecisionMakers != "" {
					if dms, ok := decodeDicts(l.DecisionMakers); ok {
						for _, dm := range dms {
							if n, _ := dm.get("name"); pyLower(pyStr(n)) == pyLower(l.ContactPerson) {
								dm.set("email", email)
								dm.set("email_confidence", conf)
							}
						}
						l.DecisionMakers = pyDumps(dictsAny(dms))
					}
				}
				continue
			}
			l.Email, l.EmailConfidence = email, conf
			if l.DecisionMakers != "" {
				if dms, ok := decodeDicts(l.DecisionMakers); ok {
					for _, dm := range dms {
						if n, _ := dm.get("name"); pyLower(pyStr(n)) == pyLower(l.ContactPerson) {
							dm.set("email", email)
							dm.set("email_confidence", conf)
						}
					}
					l.DecisionMakers = pyDumps(dictsAny(dms))
				}
			}
			if old != "" && old != email && !strings.Contains(l.SecondaryEmails, old) {
				if l.SecondaryEmails != "" {
					l.SecondaryEmails += "|" + old
				} else {
					l.SecondaryEmails = old
				}
			}
		}
		_ = sleep(ctx, delay)
	}
}

// FindEmailViaSearch is find_email_via_search: an address in the search hits, preferring the
// company's domain, skipping placeholder addresses.
func FindEmailViaSearch(ctx context.Context, w Web, company, city, domain string) string {
	q := company + " email contact"
	if city != "" {
		q += " " + city
	}
	if domain != "" {
		q += " @" + domain
	}
	for _, r := range w.Search(ctx, q, 5) {
		emails := finderEmailRe.FindAll(r.Title + " " + r.Body)
		for _, e := range emails {
			if domain != "" && strings.Contains(pyLower(e), domain) {
				return e
			}
		}
		for _, e := range emails {
			if !leadweb.IsPlausibleEmail(e) {
				continue
			}
			if low := pyLower(e); !anyIn(low, []string{"example", "domain", "email.com"}) &&
				!leadweb.IsPlatformOrDirectoryDomain(emailDomain(e)) && !leadweb.IsGenericSystemEmail(e) {
				return e
			}
		}
	}
	return ""
}

// EnrichEmails is enrich_emails for one lead (bulk "find_emails"): a searched address
// ("found" — discovered on a public page, NOT verified; honesty rule: a harvested address
// never carries a verification claim without evidence), else the SMTP-checked info@<domain>
// reception guess. Generic reception/pitch inboxes are always labeled "generic" (or
// "generic_deliverable" when SMTP answered) — never "smtp_verified" / "verified".
func EnrichEmails(ctx context.Context, w Web, e Enrichers, l *Lead) {
	if l.HasEmail() || l.Company == "" {
		return
	}
	domain := DomainFromURL(l.Website)
	if email := FindEmailViaSearch(ctx, w, l.Company, l.City, domain); email != "" {
		if e.Disposable(email) {
			return
		}
		if p := effectiveLeadProfile(l); p != nil && !p.IsLegacyDefault {
			if !searchprofile.CleanEmailForProfile(email, l.Website, false, p) {
				goto fallbackDomainGuess
			}
		}
		conf := "found"
		if isReceptionOrPitchInbox(email) {
			conf = "generic" // harvested reception inbox — not a decision-maker contact
		}
		l.Email, l.EmailConfidence = email, conf
		return
	}
fallbackDomainGuess:
	if domain == "" {
		return
	}
	guess := "info@" + domain
	d := e.VerifyEmail(ctx, guess)
	if d != nil && !*d {
		return
	}
	l.Email = guess
	l.EmailConfidence = "generic"
	if d != nil && *d {
		l.EmailConfidence = "generic_deliverable" // deliverable reception inbox, still not verified DM
	}
}

func isReceptionOrPitchInbox(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	at := strings.IndexByte(e, '@')
	if at <= 0 {
		return false
	}
	local := e[:at]
	for _, pfx := range []string{"info", "contact", "hello", "support", "admin", "office",
		"reception", "enquiry", "inquiry", "pitch", "deals", "team", "mail"} {
		if local == pfx {
			return true
		}
	}
	return false
}

// ── ordered JSON object lists (decision_makers) ─────────────────────────────

type odict struct{ d dict }

func (o *odict) get(k string) (any, bool) { return o.d.get(k) }

func (o *odict) set(k string, v any) {
	for i := range o.d {
		if o.d[i].K == k {
			o.d[i].V = v
			return
		}
	}
	o.d = append(o.d, kv{k, v})
}

// decodeDicts decodes a JSON array of objects keeping key order; ok false when the text is not
// such an array (legacy: json.loads raising or a non-list skips the update).
func decodeDicts(s string) ([]*odict, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var raw []json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return nil, false
	}
	out := make([]*odict, 0, len(raw))
	for _, r := range raw {
		d, ok := decodeOrdered(r)
		if !ok {
			return nil, false
		}
		out = append(out, &odict{d})
	}
	return out, true
}

func decodeOrdered(raw json.RawMessage) (dict, bool) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	t, err := dec.Token()
	if err != nil || t != json.Delim('{') {
		return nil, false
	}
	var d dict
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, false
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, false
		}
		d = append(d, kv{kt.(string), rawValue(v)})
	}
	return d, true
}

func rawValue(v json.RawMessage) any {
	if d, ok := decodeOrdered(v); ok {
		return d
	}
	dec := json.NewDecoder(strings.NewReader(string(v)))
	dec.UseNumber()
	var x any
	_ = dec.Decode(&x)
	switch n := x.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
		f, _ := n.Float64()
		return f
	case []any:
		for i := range n {
			b, _ := json.Marshal(n[i])
			n[i] = rawValue(b)
		}
		return n
	}
	return x
}

func dictsAny(ds []*odict) []any {
	out := make([]any, len(ds))
	for i, d := range ds {
		out[i] = d.d
	}
	return out
}
