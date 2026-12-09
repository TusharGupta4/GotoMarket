package collect

import (
	"context"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadscore"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

//go:embed data/vc_seed_india_global.json
var vcSeedJSON []byte

// VCSeedEntry is one curated India/Global VC directory row.
type VCSeedEntry struct {
	Name    string   `json:"name"`
	Website string   `json:"website"`
	Geo     []string `json:"geo"`
	Stages  []string `json:"stages"`
	Sectors []string `json:"sectors"`
	Tier    string   `json:"tier"` // india | global
	Source  string   `json:"source,omitempty"`
}

var (
	cachedVCSeed     []VCSeedEntry
	cachedVCSeedOnce sync.Once
)

func loadVCSeed() []VCSeedEntry {
	return LoadVCSeed()
}

// LoadVCSeed returns the curated India+Global VC directory (embedded pack).
func LoadVCSeed() []VCSeedEntry {
	cachedVCSeedOnce.Do(func() {
		var rows []VCSeedEntry
		if json.Unmarshal(vcSeedJSON, &rows) != nil {
			return
		}
		cachedVCSeed = rows
	})
	return cachedVCSeed
}

// ParseInvestorImportJSON accepts a JSON array of VCSeedEntry (or {investors:[...]}).
func ParseInvestorImportJSON(raw []byte) ([]VCSeedEntry, error) {
	var rows []VCSeedEntry
	if err := json.Unmarshal(raw, &rows); err == nil {
		return rows, nil
	}
	var wrap struct {
		Investors []VCSeedEntry `json:"investors"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return nil, fmt.Errorf("investor import: invalid JSON")
	}
	return wrap.Investors, nil
}

// ParseInvestorImportCSV expects headers: name,website,geo,stages,sectors,tier
func ParseInvestorImportCSV(r io.Reader) ([]VCSeedEntry, error) {
	cr := csv.NewReader(r)
	cr.TrimLeadingSpace = true
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("investor import: empty CSV")
	}
	header := map[string]int{}
	for i, h := range rows[0] {
		header[strings.ToLower(strings.TrimSpace(h))] = i
	}
	col := func(row []string, name string) string {
		i, ok := header[name]
		if !ok || i >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[i])
	}
	var out []VCSeedEntry
	for _, row := range rows[1:] {
		e := VCSeedEntry{
			Name:    col(row, "name"),
			Website: col(row, "website"),
			Tier:    col(row, "tier"),
			Source:  SourceTierImport,
		}
		if e.Name == "" {
			continue
		}
		if g := col(row, "geo"); g != "" {
			e.Geo = splitCSVList(g)
		}
		if s := col(row, "stages"); s != "" {
			e.Stages = splitCSVList(s)
		}
		if s := col(row, "sectors"); s != "" {
			e.Sectors = splitCSVList(s)
		}
		out = append(out, e)
	}
	return out, nil
}

func splitCSVList(s string) []string {
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func seedEntryToLead(e VCSeedEntry, tier string) *Lead {
	spec := "Investor"
	if len(e.Sectors) > 0 {
		spec = "Investor — " + strings.Join(e.Sectors, ", ")
	}
	l := NewLead(Lead{
		Company:        e.Name,
		Website:        e.Website,
		Specialization: spec,
		FundingStage:   strings.Join(e.Stages, ", "),
		Description:    "Curated venture investor (" + or(e.Tier, "seed") + ")",
		Source:         "investor_seed",
		SourceURL:      e.Website,
		City:           firstOr(e.Geo, ""),
		Notes:          "seed_curated=true",
		TargetType:     "investor",
	})
	StampSourceTier(l, tier)
	return l
}

func firstOr(ss []string, def string) string {
	if len(ss) > 0 {
		return ss[0]
	}
	return def
}

func (j *job) searchInvestorSeed(ctx context.Context) []*Lead {
	if ctx.Err() != nil {
		return nil
	}
	entries := loadVCSeed()
	if len(entries) == 0 {
		return nil
	}
	q := strings.ToLower(j.query)
	wantIndia := strings.Contains(q, "india") || strings.Contains(q, "indian")
	var out []*Lead
	for _, e := range entries {
		if ctx.Err() != nil {
			break
		}
		if wantIndia && e.Tier != "india" && !containsFold(e.Geo, "India") {
			// Still include global funds when query mentions India + global.
			if !strings.Contains(q, "global") {
				continue
			}
		}
		if q != "" && !seedMatchesQuery(e, q) && !wantIndia {
			// Loose filter: keep when query tokens appear in name/sectors/geo.
			continue
		}
		l := seedEntryToLead(e, SourceTierSeed)
		stampLeadProfile(l, j.profile, j.query)
		out = append(out, l)
		j.discovered("investor_seed", "company", l.Company, "website", l.Website)
	}
	return out
}

func seedMatchesQuery(e VCSeedEntry, q string) bool {
	blob := strings.ToLower(e.Name + " " + e.Website + " " + strings.Join(e.Sectors, " ") + " " + strings.Join(e.Geo, " ") + " " + e.Tier)
	for _, tok := range strings.Fields(q) {
		if len(tok) < 3 {
			continue
		}
		if strings.Contains(blob, tok) {
			return true
		}
	}
	// Investor-oriented queries without specific tokens still match the pack.
	for _, k := range []string{"investor", "vc", "venture", "fund", "angel", "capital"} {
		if strings.Contains(q, k) {
			return true
		}
	}
	return false
}

func containsFold(ss []string, want string) bool {
	for _, s := range ss {
		if strings.EqualFold(s, want) {
			return true
		}
	}
	return false
}

// searchEDGARDiscovery emits Form-D issuer signals as research edges.
// Form D issuers are companies raising capital — they are NOT investor funds.
// Downstream classification stamps portfolio_company / non-investable class.
func (j *job) searchEDGARDiscovery(ctx context.Context) []*Lead {
	if ctx.Err() != nil {
		return nil
	}
	queries := []string{
		j.query + " Form D SEC EDGAR",
		j.query + " site:sec.gov Form D",
	}
	var out []*Lead
	seen := map[string]struct{}{}
	for _, q := range queries {
		hits, _ := j.searchPaged(ctx, q, 10, 20, 0)
		for _, h := range hits {
			company := companyFromHit(h)
			if company == "" {
				continue
			}
			if isSECDocOrNewsNoise(company, h.Href) {
				continue
			}
			key := strings.ToLower(company)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			desc := strings.TrimSpace(h.Body)
			if desc == "" {
				desc = "SEC Form D issuer raising capital (not an investor fund)"
			} else {
				desc = "SEC Form D issuer raising capital (not an investor fund). " + desc
			}
			l := NewLead(Lead{
				Company:     company,
				Website:     h.Href,
				Description: desc,
				Source:      "sec_edgar",
				SourceURL:   h.Href,
				Notes:       "edgar_issuer=true",
				TargetType:  "investor",
			})
			StampSourceTier(l, SourceTierEDGAR)
			stampLeadProfile(l, j.profile, j.query)
			stampNonInvestableEmit(l, searchprofile.ClassPortfolioCompany, "edgar_issuer_not_investor", "source:sec_edgar")
			out = append(out, l)
			j.discovered("sec_edgar", "company", l.Company, "url", l.SourceURL)
		}
	}
	return out
}

func companyFromHit(h leadweb.Hit) string {
	t := strings.TrimSpace(h.Title)
	if t == "" {
		return ""
	}
	// Truncate common SERP suffixes.
	for _, sep := range []string{" | ", " - ", " – ", " — "} {
		if i := strings.Index(t, sep); i > 2 {
			t = t[:i]
		}
	}
	return strings.TrimSpace(t)
}

// PortfolioRelationship represents a structured investor -> portfolio company edge
// stored as portfolio intelligence (never submitted as an investor candidate).
type PortfolioRelationship struct {
	InvestorID       string  `json:"investor_id"`
	InvestorName     string  `json:"investor_name"`
	PortfolioCompany string  `json:"portfolio_company"`
	PortfolioDomain  string  `json:"portfolio_domain,omitempty"`
	SourceURL        string  `json:"source_url"`
	EvidenceExcerpt  string  `json:"evidence_excerpt,omitempty"`
	ExtractionMethod string  `json:"extraction_method"`
	Confidence       float64 `json:"confidence"`
}

func isSECDocOrNewsNoise(company, href string) bool {
	low := strings.ToLower(strings.TrimSpace(company))
	if low == "sec.gov" || strings.Contains(low, "accessing edgar") ||
		strings.Contains(low, "using edgar") || strings.Contains(low, "edgar data") ||
		strings.Contains(low, "full article") || strings.Contains(low, "correction") {
		return true
	}
	for _, verb := range []string{" raises ", " secures ", " closes ", " lands ", " stall at ", " why "} {
		if strings.Contains(low, verb) {
			return true
		}
	}
	_ = href
	return false
}

// searchPortfolioCrawl fetches fund portfolio pages for seed matches that have websites,
// extracting structured portfolio relationships into portfolio intelligence without
// emitting portfolio companies as investor candidates.
func (j *job) searchPortfolioCrawl(ctx context.Context) []*Lead {
	if ctx.Err() != nil || j.r == nil || j.r.Web == nil {
		return nil
	}
	entries := loadVCSeed()
	var rels []PortfolioRelationship
	seen := map[string]struct{}{}
	limit := 8
	for _, e := range entries {
		if ctx.Err() != nil || limit <= 0 {
			break
		}
		if e.Website == "" || !seedMatchesQuery(e, strings.ToLower(j.query)) {
			continue
		}
		limit--
		portfolioURL := strings.TrimRight(e.Website, "/") + "/portfolio"
		body, ok := j.fetch(ctx, portfolioURL, 12*time.Second)
		if !ok || body == "" {
			portfolioURL = e.Website
			body, ok = j.fetch(ctx, portfolioURL, 12*time.Second)
		}
		if !ok || body == "" {
			continue
		}
		parentHost := leadweb.RegistrableDomain(hostOf(e.Website))
		investorID := parentHost
		if investorID == "" {
			investorID = strings.ToLower(strings.TrimSpace(e.Name))
		}
		for _, rel := range extractPortfolioRelationships(body, investorID, e.Name, parentHost, portfolioURL, 8) {
			key := investorID + "::" + strings.ToLower(rel.PortfolioCompany)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			rels = append(rels, rel)
			j.discovered("portfolio_crawl", "company", rel.PortfolioCompany, "fund", e.Name)
		}
	}
	if len(rels) > 60 {
		rels = rels[:60]
	}
	j.addPortfolioRelationships(rels)
	j.setStrategyDetail("portfolio_crawl", "relationships_extracted", len(rels))
	j.setStrategyDetail("portfolio_crawl", "portfolio_relationships", rels)
	return nil
}

var (
	reHTMLPortfolioAnchor = regexp.MustCompile(`(?is)<a\s+[^>]*href=["'](https?://[^"'\s<>]+)["'][^>]*>([^<]{2,80})</a>`)
	rePortfolioStopToken  = regexp.MustCompile(`(?i)\b(last published|published\s+(?:mon|tue|wed|thu|fri|sat|sun)|gmt|utc|coordinated universal|universal time|cookie|privacy|terms|copyright|all rights|read more|learn more|sign in|log in|login|lp\s+login|investor\s+portal|lp\s+portal|founder\s+portal|member\s+portal|portal\s+login|contact us|about us|apply now|get in touch|follow us|linkedin|twitter|facebook|instagram|youtube|venture capital|capital firm|firm investing|global venture|press release|newsroom)\b`)
	rePortfolioDateToken  = regexp.MustCompile(`(?i)\b(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec|mon|tue|wed|thu|fri|sat|sun|monday|tuesday|wednesday|thursday|friday|saturday|sunday|\d{4}|\+\d{4})\b`)
)

func extractPortfolioRelationships(body, investorID, investorName, parentHost, sourceURL string, max int) []PortfolioRelationship {
	var out []PortfolioRelationship
	seen := map[string]struct{}{}
	for _, m := range reHTMLPortfolioAnchor.FindAllStringSubmatch(body, -1) {
		if len(out) >= max {
			break
		}
		href := strings.TrimSpace(m[1])
		label := strings.Join(strings.Fields(strings.TrimSpace(m[2])), " ")
		if !validPortfolioCompanyName(label) {
			continue
		}
		dom := leadweb.RegistrableDomain(hostOf(href))
		if dom == "" || dom == parentHost || leadweb.IsPlatformOrDirectoryDomain(dom) {
			continue
		}
		key := strings.ToLower(label)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, PortfolioRelationship{
			InvestorID:       investorID,
			InvestorName:     investorName,
			PortfolioCompany: label,
			PortfolioDomain:  dom,
			SourceURL:        sourceURL,
			EvidenceExcerpt:  "Portfolio link to " + label + " (" + dom + ") on " + investorName,
			ExtractionMethod: "structured_link",
			Confidence:       0.8,
		})
	}
	return out
}

func validPortfolioCompanyName(name string) bool {
	name = strings.TrimSpace(name)
	if len(name) < 2 || len(name) > 60 {
		return false
	}
	if rePortfolioStopToken.MatchString(name) || rePortfolioDateToken.MatchString(name) {
		return false
	}
	words := strings.Fields(name)
	if len(words) == 0 || len(words) > 5 {
		return false
	}
	return true
}

func extractPortfolioNames(htmlText string, max int) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, rel := range extractPortfolioRelationships(htmlText, "", "", "", "", max) {
		key := strings.ToLower(rel.PortfolioCompany)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, rel.PortfolioCompany)
	}
	return out
}

func isInvestorTrack(p *searchprofile.SearchProfile) bool {
	if p == nil || p.IsLegacyDefault {
		return false
	}
	role := searchprofile.EffectiveTargetRole(p)
	return role == searchprofile.TargetRoleInvestor || strings.EqualFold(p.Objective, searchprofile.ObjectiveInvestors)
}

// stampNonInvestableEmit records a source-attributed non-investable org class at emit time
// so portfolio crawl / EDGAR issuer rows cannot later be treated as investable funds.
func stampNonInvestableEmit(l *Lead, class, rationale, evidence string) {
	if l == nil {
		return
	}
	oc := searchprofile.OrgClassification{
		Class:     class,
		Rationale: rationale,
		Evidence:  []string{evidence},
		SourceURL: firstNonEmptyStr(l.SourceURL, l.Website),
	}
	l.FieldProvenance = leadscore.StampOrgClassification(l.FieldProvenance, oc)
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
