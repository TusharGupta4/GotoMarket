package collect

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// Institutional persona titles used for educational Customer discovery.
var institutionalPersonaTitles = []string{
	"Controller of Examinations",
	"Dean of Academics",
	"Registrar",
	"Principal",
	"Head of Department",
	"HOD",
	"Vice Chancellor",
	"Dean Academics",
	"Examination Controller",
}

// Common official administration / examination paths on university sites.
var institutionalContactPaths = []string{
	"/",
	"/contact",
	"/contact-us",
	"/contacts",
	"/administration",
	"/administrators",
	"/officers",
	"/office-bearers",
	"/authorities",
	"/examination",
	"/examinations",
	"/examination-cell",
	"/exam-cell",
	"/controller-of-examinations",
	"/coe",
	"/registrar",
	"/office-of-the-registrar",
	"/academics",
	"/dean-academics",
}

var (
	reRoleMailbox = regexp.MustCompile(`(?i)\b((?:coe|controller|registrar|exam(?:ination)?(?:cell|office)?|principal|admissions?|dean|vc|chancellor|hod|admin|info|office)[\w.\-]*)@([a-z0-9.\-]+\.[a-z]{2,})\b`)
	reNamedOfficer = regexp.MustCompile(`(?i)((?:dr\.?|prof\.?|mr\.?|ms\.?|mrs\.?)\s+)([A-Z][a-z]{1,20}(?:\s+[A-Z][a-z\.]{1,20}){0,2})\s*[,:\-–—]\s*(Controller of Examinations|Registrar|Principal|Dean(?:\s+of)?\s+Academics|Vice[\s-]?Chancellor|Head of the Department|HOD|Examination Controller)`)
	rePDFHref      = regexp.MustCompile(`(?i)href=["']([^"']+\.pdf[^"']*)["']`)
)

// InstitutionalContact is one role mailbox or named officer with provenance.
type InstitutionalContact struct {
	Name      string `json:"name,omitempty"`
	Title     string `json:"title,omitempty"`
	Email     string `json:"email,omitempty"`
	Phone     string `json:"phone,omitempty"`
	Persona   string `json:"persona,omitempty"`
	SourceURL string `json:"source_url,omitempty"`
	Quote     string `json:"quote,omitempty"`
}

// DiscoverInstitutionalContacts crawls official admin/exam/contact pages (and linked
// PDF circulars when fetchable as text) for role mailboxes and named officers.
func DiscoverInstitutionalContacts(ctx context.Context, fetch func(context.Context, string, time.Duration) (string, bool), site string, maxPages int) []InstitutionalContact {
	site = strings.TrimRight(NormalizeURL(site), "/")
	if site == "" || fetch == nil {
		return nil
	}
	if maxPages <= 0 {
		maxPages = 8
	}
	var out []InstitutionalContact
	seenEmail := map[string]bool{}
	seenPerson := map[string]bool{}
	pages := 0
	for _, path := range institutionalContactPaths {
		if ctx.Err() != nil || pages >= maxPages {
			break
		}
		pageURL := site + path
		if path == "/" {
			pageURL = site
		}
		html, ok := fetch(ctx, pageURL, 8*time.Second)
		pages++
		if !ok || strings.TrimSpace(html) == "" {
			continue
		}
		for _, c := range ExtractInstitutionalContacts(html, pageURL) {
			key := strings.ToLower(c.Email + "|" + c.Name + "|" + c.Title)
			if c.Email != "" && seenEmail[strings.ToLower(c.Email)] {
				continue
			}
			if c.Name != "" && seenPerson[strings.ToLower(c.Name+"|"+c.Title)] {
				continue
			}
			if c.Email != "" {
				seenEmail[strings.ToLower(c.Email)] = true
			}
			if c.Name != "" {
				seenPerson[strings.ToLower(c.Name+"|"+c.Title)] = true
			}
			out = append(out, c)
			_ = key
		}
		// Follow a small number of on-page PDF circular links (text extraction best-effort).
		for _, pdf := range pdfLinks(html, site) {
			if pages >= maxPages || ctx.Err() != nil {
				break
			}
			pdfHTML, ok := fetch(ctx, pdf, 8*time.Second)
			pages++
			if !ok {
				continue
			}
			for _, c := range ExtractInstitutionalContacts(pdfHTML, pdf) {
				if c.Email != "" && seenEmail[strings.ToLower(c.Email)] {
					continue
				}
				if c.Email != "" {
					seenEmail[strings.ToLower(c.Email)] = true
				}
				out = append(out, c)
			}
		}
	}
	return out
}

// ExtractInstitutionalContacts parses role mailboxes and named officers from HTML/text.
func ExtractInstitutionalContacts(html, sourceURL string) []InstitutionalContact {
	if strings.TrimSpace(html) == "" {
		return nil
	}
	text := leadweb.ExtractVisibleText(html)
	if text == "" {
		text = html
	}
	var out []InstitutionalContact
	seen := map[string]bool{}

	for _, m := range reRoleMailbox.FindAllStringSubmatch(html, -1) {
		if len(m) < 3 {
			continue
		}
		email := strings.ToLower(m[1] + "@" + m[2])
		if leadweb.IsIrrelevantOrGenericEduEmail(email) || leadweb.IsFreeWebmailDomain(m[2]) {
			continue
		}
		if seen[email] {
			continue
		}
		seen[email] = true
		title := mapRoleMailboxToPersona(m[1])
		out = append(out, InstitutionalContact{
			Title:     title,
			Email:     email,
			Persona:   title,
			SourceURL: sourceURL,
			Quote:     trimQuote(m[0], 120),
		})
	}

	for _, m := range reNamedOfficer.FindAllStringSubmatch(text, -1) {
		if len(m) < 4 {
			continue
		}
		name := strings.TrimSpace(strings.TrimSpace(m[1]) + " " + strings.TrimSpace(m[2]))
		name = strings.TrimSpace(name)
		title := strings.TrimSpace(m[3])
		key := strings.ToLower(name + "|" + title)
		if name == "" || seen[key] || !looksLikePersonOfficerName(name) {
			continue
		}
		seen[key] = true
		out = append(out, InstitutionalContact{
			Name:      name,
			Title:     title,
			Persona:   normalizePersona(title),
			SourceURL: sourceURL,
			Quote:     trimQuote(m[0], 160),
		})
	}
	return out
}

// ApplyInstitutionalContacts merges role-first contacts onto a lead without wiping
// existing evidence. Role mailboxes are first-class even without personal emails.
func ApplyInstitutionalContacts(l *Lead, contacts []InstitutionalContact) {
	if l == nil || len(contacts) == 0 {
		return
	}
	var dms []decisionMaker
	if l.DecisionMakers != "" {
		var existing []map[string]any
		_ = json.Unmarshal([]byte(l.DecisionMakers), &existing)
		for _, row := range existing {
			name, _ := row["name"].(string)
			title, _ := row["title"].(string)
			li, _ := row["linkedin"].(string)
			if li == "" {
				li, _ = row["linkedin_url"].(string)
			}
			dms = append(dms, decisionMaker{Name: name, Title: title, Linkedin: li})
		}
	}
	for _, c := range contacts {
		if c.Email != "" && !l.HasEmail() {
			l.Email = c.Email
			l.EmailProvider = "official_website"
			l.EmailConfidence = "website_verified"
		}
		if c.Phone != "" && l.Phone == "" {
			l.Phone = c.Phone
			l.PhoneProvider = "official_website"
		}
		// Only stamp named officers into decision_makers / contact_person.
		// Role mailboxes alone must not block LinkedIn/crosslink person enrichment.
		if c.Name != "" {
			dup := false
			for _, d := range dms {
				if strings.EqualFold(d.Name, c.Name) && strings.EqualFold(d.Title, c.Title) {
					dup = true
					break
				}
			}
			if !dup {
				dms = append(dms, decisionMaker{Name: c.Name, Title: or(c.Title, c.Persona)})
			}
			if l.ContactPerson == "" {
				l.ContactPerson = c.Name
				l.ContactTitle = c.Title
			}
		} else if l.ContactTitle == "" && c.Title != "" {
			l.ContactTitle = c.Title
		}
		if c.SourceURL != "" {
			method := "edu_institutional_page"
			if strings.HasSuffix(strings.ToLower(c.SourceURL), ".pdf") {
				method = "edu_pdf_notice"
			}
			if c.Email != "" {
				recordContactProvenance(l, "emails", leadweb.ContactEvidence{
					Value:     c.Email,
					SourceURL: c.SourceURL,
					Method:    method,
				})
			}
			setLeadFieldProvenance(l, map[string]any{
				"institutional_contact_source": c.SourceURL,
				"institutional_contact_quote":  trimQuote(c.Quote, 180),
				"institutional_persona":        c.Persona,
			})
		}
	}
	if len(dms) > 0 {
		l.DecisionMakers = pyDumps(dmList(dms))
	}
}

func enrichEducationalInstitutionContacts(ctx context.Context, j *job, l *Lead) {
	if j == nil || l == nil {
		return
	}
	p := effectiveLeadProfile(l)
	if p == nil || p.IsLegacyDefault || p.EffectiveEntityMode() != searchprofile.EntityEducationalInstitution {
		return
	}
	site := NormalizeURL(l.Website)
	if site == "" || !leadweb.IsOfficialInstitutionDomain(site) {
		return
	}
	fetch := func(ctx context.Context, u string, d time.Duration) (string, bool) {
		return j.fetch(ctx, u, d)
	}
	// Reuse the institutional homepage fetch for HEI fingerprint fields that
	// EnrichFromWebsites never sees on the profile-active path; also crawl
	// /about + top portal_urls for student strength / ERP vendor.
	pageFetch := PageFetcher(func(u string) (string, bool) {
		return fetch(ctx, u, 8*time.Second)
	})
	if home, ok := fetch(ctx, site, 10*time.Second); ok && strings.TrimSpace(home) != "" {
		ApplyHigherEdFingerprint(l, home, site, pageFetch)
	}
	contacts := DiscoverInstitutionalContacts(ctx, fetch, site, 8)
	ApplyInstitutionalContacts(l, contacts)
}

func mapRoleMailboxToPersona(local string) string {
	low := strings.ToLower(local)
	switch {
	case strings.Contains(low, "coe") || strings.Contains(low, "controller") || strings.Contains(low, "exam"):
		return "Controller of Examinations"
	case strings.Contains(low, "registrar"):
		return "Registrar"
	case strings.Contains(low, "principal"):
		return "Principal"
	case strings.Contains(low, "dean"):
		return "Dean of Academics"
	case strings.Contains(low, "hod"):
		return "HOD"
	case strings.Contains(low, "admission"):
		return "Admissions"
	case strings.Contains(low, "vc") || strings.Contains(low, "chancellor"):
		return "Vice Chancellor"
	default:
		return "Institutional Office"
	}
}

func looksLikePersonOfficerName(name string) bool {
	low := strings.ToLower(name)
	for _, bad := range []string{"university", "college", "institute", "school", "campus", "department", "office", "examination", "faculty", "technological"} {
		if strings.Contains(low, bad) {
			return false
		}
	}
	words := strings.Fields(name)
	if len(words) < 2 || len(words) > 5 {
		return false
	}
	return true
}

func normalizePersona(title string) string {
	low := strings.ToLower(title)
	for _, p := range institutionalPersonaTitles {
		if strings.Contains(low, strings.ToLower(p)) {
			return p
		}
	}
	return title
}

func pdfLinks(html, site string) []string {
	var out []string
	for _, m := range rePDFHref.FindAllStringSubmatch(html, 4) {
		if len(m) < 2 {
			continue
		}
		href := strings.TrimSpace(m[1])
		if strings.HasPrefix(href, "//") {
			href = "https:" + href
		} else if strings.HasPrefix(href, "/") {
			href = strings.TrimRight(site, "/") + href
		} else if !strings.HasPrefix(href, "http") {
			continue
		}
		out = append(out, href)
	}
	return out
}

func trimQuote(s string, n int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
