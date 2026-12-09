package companyintel

import (
	"strings"
	"time"
	"unicode"
)

const (
	// ProductFitCacheField is enrichment_cache.field_name for workspace-scoped Product Fit.
	ProductFitCacheField = "product_fit:v1"
	// ThesisAlignmentCacheField is enrichment_cache.field_name for Thesis Alignment.
	ThesisAlignmentCacheField = "thesis_alignment:v1"
	// FitSchemaVersion versions Product Fit / Thesis Alignment payloads.
	FitSchemaVersion = 1
)

// EvidenceStatus mirrors blueprint criterion states for fit sub-assessments.
type EvidenceStatus string

const (
	EvidenceVerified     EvidenceStatus = "verified"
	EvidenceInferred     EvidenceStatus = "inferred"
	EvidenceUnknown      EvidenceStatus = "unknown"
	EvidenceContradicted EvidenceStatus = "contradicted"
)

// FitPins pins a fit assessment to the discovery context so cache entries stay
// interpretable after Business/Product/Strategy edits (V4.1 §3.1).
type FitPins struct {
	BusinessProfileVersion int    `json:"business_profile_version,omitempty"`
	ProductID              string `json:"product_id,omitempty"`
	ModuleID               string `json:"module_id,omitempty"`
	TargetStrategyID       string `json:"target_strategy_id,omitempty"`
	TargetStrategyVersion  int    `json:"target_strategy_version,omitempty"`
}

// ModuleFitInput is the seller-side module intelligence used for Product Fit.
// It must never be written into public company_intelligence payloads.
type ModuleFitInput struct {
	ProductID      string
	ModuleID       string
	ProductName    string
	ModuleName     string
	Description    string
	Capabilities   []string
	ProblemsSolved []string
	UseCases       []string
	Workflows      []string
	Personas       []string
	Keywords       []string
}

// FitMatch records one grounded or inferred overlap between module fact and org evidence.
type FitMatch struct {
	ModuleFact  string         `json:"module_fact"`
	MatchedText string         `json:"matched_text,omitempty"`
	SourceURL   string         `json:"source_url,omitempty"`
	Quote       string         `json:"quote,omitempty"`
	Status      EvidenceStatus `json:"status"`
	Category    string         `json:"category,omitempty"`
}

// ProductFitAssessment is the Phase 4 Customer Product Fit artifact.
// Score is nil when evidence is insufficient (unknown) — never fabricated 0.
type ProductFitAssessment struct {
	SchemaVersion  int            `json:"schema_version"`
	Status         string         `json:"status"` // complete | unknown | partial
	Score          *int           `json:"score"`  // null = unknown
	EvidenceStatus EvidenceStatus `json:"evidence_status"`
	Matches        []FitMatch     `json:"matches,omitempty"`
	UnknownFactors []string       `json:"unknown_factors,omitempty"`
	WhyRelevant    string         `json:"why_relevant,omitempty"`
	Pins           FitPins        `json:"pins"`
	Website        string         `json:"website,omitempty"`
	CompanyName    string         `json:"company_name,omitempty"`
	AssessedAt     string         `json:"assessed_at"`
	Cached         bool           `json:"cached,omitempty"`
}

// ThesisAlignmentAssessment is the Phase 4 Investor thesis / stage / geo artifact.
type ThesisAlignmentAssessment struct {
	SchemaVersion      int            `json:"schema_version"`
	Status             string         `json:"status"`
	ThesisAlignment    *int           `json:"thesis_alignment"`    // null = unknown
	StageAlignment     *int           `json:"stage_alignment"`     // null = unknown
	GeographyAlignment *int           `json:"geography_alignment"` // null = unknown
	EvidenceStatus     EvidenceStatus `json:"evidence_status"`
	Matches            []FitMatch     `json:"matches,omitempty"`
	UnknownFactors     []string       `json:"unknown_factors,omitempty"`
	WhyRelevant        string         `json:"why_relevant,omitempty"`
	Pins               FitPins        `json:"pins"`
	Website            string         `json:"website,omitempty"`
	FundName           string         `json:"fund_name,omitempty"`
	AssessedAt         string         `json:"assessed_at"`
	Cached             bool           `json:"cached,omitempty"`
}

// InvestorFitInput carries target-strategy expectations for thesis assessment.
type InvestorFitInput struct {
	BusinessSectors   []string
	ProductKeywords   []string
	InvestmentStages  []string
	TargetGeography   []string
	ValueProposition  string
	ProductSummary    string
}

type evidenceDoc struct {
	text     string
	url      string
	quote    string
	verified bool
	category string
}

// AssessProductFit compares company intelligence against module capabilities/problems.
// Missing public evidence yields Score=null (unknown), never numeric 0 as negative proof.
func AssessProductFit(intel CompanyIntelligenceResult, mod ModuleFitInput, pins FitPins, now time.Time) ProductFitAssessment {
	out := ProductFitAssessment{
		SchemaVersion:  FitSchemaVersion,
		Pins:           pinsWithModule(pins, mod.ProductID, mod.ModuleID),
		Website:        intel.Website,
		CompanyName:    intel.CompanyName,
		AssessedAt:     now.UTC().Format(time.RFC3339),
		EvidenceStatus: EvidenceUnknown,
		Status:         "unknown",
		Score:          nil,
	}
	facts := moduleFacts(mod)
	if len(facts) == 0 {
		out.UnknownFactors = []string{"no_module_intelligence"}
		return out
	}
	docs := companyEvidenceDocs(intel)
	if len(docs) == 0 {
		out.UnknownFactors = []string{"no_company_intelligence_evidence"}
		return out
	}

	var matches []FitMatch
	verifiedHits, inferredHits := 0, 0
	for _, fact := range facts {
		if m, ok := matchFactAgainstDocs(fact, docs); ok {
			matches = append(matches, m)
			if m.Status == EvidenceVerified {
				verifiedHits++
			} else {
				inferredHits++
			}
		}
	}
	out.Matches = matches
	if len(matches) == 0 {
		out.UnknownFactors = []string{"no_public_module_overlap"}
		out.WhyRelevant = "Institution researched; no public evidence yet linking operations to the selected module."
		return out
	}

	coverage := float64(len(matches)) / float64(len(facts))
	score := int(coverage*70.0 + float64(minInt(verifiedHits, 3))*8 + float64(minInt(inferredHits, 3))*4)
	if score < 15 {
		score = 15
	}
	if score > 100 {
		score = 100
	}
	out.Score = &score
	out.Status = "complete"
	if verifiedHits == 0 {
		out.EvidenceStatus = EvidenceInferred
		out.Status = "partial"
	} else {
		out.EvidenceStatus = EvidenceVerified
	}
	out.WhyRelevant = summarizeWhy(mod, matches)
	if len(matches) < len(facts) {
		out.UnknownFactors = append(out.UnknownFactors, "partial_module_coverage")
	}
	return out
}

// AssessThesisAlignment compares investor intelligence against business thesis expectations.
func AssessThesisAlignment(inv InvestorIntelligenceResult, in InvestorFitInput, pins FitPins, now time.Time) ThesisAlignmentAssessment {
	out := ThesisAlignmentAssessment{
		SchemaVersion:  FitSchemaVersion,
		Pins:           pins,
		Website:        inv.Website,
		FundName:       inv.FundName,
		AssessedAt:     now.UTC().Format(time.RFC3339),
		EvidenceStatus: EvidenceUnknown,
		Status:         "unknown",
	}
	thesisDocs := factsToDocs(inv.Thesis, true)
	thesisDocs = append(thesisDocs, factsToDocs(inv.Portfolio, false)...)
	stageDocs := factsToDocs(inv.Stages, true)
	geoDocs := factsToDocs(inv.Geography, true)

	wantThesis := append([]string{}, in.BusinessSectors...)
	wantThesis = append(wantThesis, in.ProductKeywords...)
	if strings.TrimSpace(in.ValueProposition) != "" {
		wantThesis = append(wantThesis, in.ValueProposition)
	}
	if strings.TrimSpace(in.ProductSummary) != "" {
		wantThesis = append(wantThesis, in.ProductSummary)
	}

	var matches []FitMatch
	if len(wantThesis) > 0 && len(thesisDocs) > 0 {
		for _, fact := range wantThesis {
			if m, ok := matchFactAgainstDocs(fact, thesisDocs); ok {
				m.Category = "thesis"
				matches = append(matches, m)
			}
		}
		if n := len(matches); n > 0 {
			cov := float64(n) / float64(maxInt(len(wantThesis), 1))
			s := clampFit(int(cov*80 + float64(minInt(n, 4))*5))
			out.ThesisAlignment = &s
		} else {
			out.UnknownFactors = append(out.UnknownFactors, "thesis_overlap_unknown")
		}
	} else {
		out.UnknownFactors = append(out.UnknownFactors, "thesis_inputs_or_evidence_missing")
	}

	if len(in.InvestmentStages) > 0 && len(stageDocs) > 0 {
		stageMatches := 0
		for _, st := range in.InvestmentStages {
			if m, ok := matchFactAgainstDocs(st, stageDocs); ok {
				m.Category = "stage"
				matches = append(matches, m)
				stageMatches++
			}
		}
		if stageMatches > 0 {
			s := clampFit(40 + stageMatches*20)
			out.StageAlignment = &s
		} else {
			out.UnknownFactors = append(out.UnknownFactors, "stage_overlap_unknown")
		}
	} else if len(in.InvestmentStages) > 0 {
		out.UnknownFactors = append(out.UnknownFactors, "investor_stage_evidence_missing")
	}

	if len(in.TargetGeography) > 0 && len(geoDocs) > 0 {
		geoMatches := 0
		for _, g := range in.TargetGeography {
			if m, ok := matchFactAgainstDocs(g, geoDocs); ok {
				m.Category = "geography"
				matches = append(matches, m)
				geoMatches++
			}
		}
		if geoMatches > 0 {
			s := clampFit(40 + geoMatches*20)
			out.GeographyAlignment = &s
		} else {
			out.UnknownFactors = append(out.UnknownFactors, "geography_overlap_unknown")
		}
	} else if len(in.TargetGeography) > 0 {
		out.UnknownFactors = append(out.UnknownFactors, "investor_geography_evidence_missing")
	}

	out.Matches = matches
	if out.ThesisAlignment == nil && out.StageAlignment == nil && out.GeographyAlignment == nil {
		out.Status = "unknown"
		out.WhyRelevant = "Investor researched; thesis/stage/geography alignment still unknown."
		return out
	}
	out.Status = "complete"
	verified := false
	for _, m := range matches {
		if m.Status == EvidenceVerified {
			verified = true
			break
		}
	}
	if verified {
		out.EvidenceStatus = EvidenceVerified
	} else {
		out.EvidenceStatus = EvidenceInferred
		out.Status = "partial"
	}
	out.WhyRelevant = "Thesis/stage/geography compared against grounded investor intelligence."
	return out
}

func pinsWithModule(pins FitPins, productID, moduleID string) FitPins {
	if pins.ProductID == "" {
		pins.ProductID = productID
	}
	if pins.ModuleID == "" {
		pins.ModuleID = moduleID
	}
	return pins
}

func moduleFacts(mod ModuleFitInput) []string {
	var out []string
	add := func(xs []string) {
		for _, x := range xs {
			x = strings.TrimSpace(x)
			if x != "" {
				out = append(out, x)
			}
		}
	}
	add(mod.Capabilities)
	add(mod.ProblemsSolved)
	add(mod.UseCases)
	add(mod.Workflows)
	add(mod.Keywords)
	if d := strings.TrimSpace(mod.Description); d != "" {
		out = append(out, d)
	}
	return out
}

func companyEvidenceDocs(intel CompanyIntelligenceResult) []evidenceDoc {
	var out []evidenceDoc
	addFields := func(f IntelligenceFields, verified bool) {
		addList := func(list []SourcedFact, cat string) {
			for _, fact := range list {
				text := strings.TrimSpace(fact.Value + " " + fact.Details)
				if text == "" {
					continue
				}
				out = append(out, evidenceDoc{
					text: text, url: fact.SourceURL, quote: fact.Quote,
					verified: verified || fact.IsVerified(), category: cat,
				})
			}
		}
		addList(f.CompanyOverview, "company_overview")
		addList(f.BusinessModel, "business_model")
		addList(f.Products, "products")
		addList(f.Services, "services")
		addList(f.TargetIndustries, "target_industries")
		addList(f.CustomerSegments, "customer_segments")
		addList(f.IntegrationsAndPartners, "integrations")
		addList(f.CaseStudies, "case_studies")
	}
	addFields(intel.Verified, true)
	addFields(intel.Unverified, false)
	for _, fact := range intel.Supplementary.Capabilities {
		text := strings.TrimSpace(fact.Value + " " + fact.Details)
		if text == "" {
			continue
		}
		out = append(out, evidenceDoc{
			text: text, url: fact.SourceURL, quote: fact.Quote,
			verified: fact.IsVerified(), category: "capabilities",
		})
	}
	return out
}

func factsToDocs(facts []SourcedFact, preferVerified bool) []evidenceDoc {
	out := make([]evidenceDoc, 0, len(facts))
	for _, f := range facts {
		text := strings.TrimSpace(f.Value + " " + f.Details)
		if text == "" {
			continue
		}
		out = append(out, evidenceDoc{
			text: text, url: f.SourceURL, quote: f.Quote,
			verified: preferVerified || f.IsVerified(),
		})
	}
	return out
}

func matchFactAgainstDocs(fact string, docs []evidenceDoc) (FitMatch, bool) {
	fact = strings.TrimSpace(fact)
	if fact == "" || len(docs) == 0 {
		return FitMatch{}, false
	}
	tokens := distinctiveTokens(fact)
	lowFact := strings.ToLower(fact)
	// Short labels (Seed, India, Series A) must match as whole phrases even when
	// tokens are stop-filtered or shorter than the product-fit token threshold.
	shortPhrase := len([]rune(lowFact)) >= 3 && len([]rune(lowFact)) <= 24

	bestIdx := -1
	bestHits := 0
	bestVerified := false
	for i, d := range docs {
		low := strings.ToLower(d.text)
		hits := 0
		if len(lowFact) >= 8 && strings.Contains(low, lowFact) {
			hits = maxInt(hits, len(tokens)+1)
		}
		if shortPhrase && containsWordOrPhrase(low, lowFact) {
			hits = maxInt(hits, 2)
		}
		for _, tok := range tokens {
			if strings.Contains(low, tok) {
				hits++
			}
		}
		need := 2
		if len(tokens) <= 1 || shortPhrase {
			need = 1
		}
		if hits < need {
			continue
		}
		if hits > bestHits || (hits == bestHits && d.verified && !bestVerified) {
			bestHits = hits
			bestIdx = i
			bestVerified = d.verified
		}
	}
	if bestIdx < 0 {
		return FitMatch{}, false
	}
	d := docs[bestIdx]
	st := EvidenceInferred
	if d.verified {
		st = EvidenceVerified
	}
	return FitMatch{
		ModuleFact:  fact,
		MatchedText: trimRunesFit(d.text, 160),
		SourceURL:   d.url,
		Quote:       trimRunesFit(d.quote, 200),
		Status:      st,
		Category:    d.category,
	}, true
}

func containsWordOrPhrase(hay, needle string) bool {
	hay = strings.ToLower(strings.TrimSpace(hay))
	needle = strings.ToLower(strings.TrimSpace(needle))
	if hay == "" || needle == "" {
		return false
	}
	if strings.Contains(hay, needle) {
		return true
	}
	// Word-boundary fallback for short tokens like "seed" inside "seed and series a".
	for _, f := range strings.FieldsFunc(hay, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if f == needle {
			return true
		}
	}
	return false
}

func distinctiveTokens(s string) []string {
	stops := fitStopWords
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := strings.ToLower(cur.String())
		cur.Reset()
		if len(tok) < 4 || stops[tok] {
			return
		}
		for _, x := range out {
			if x == tok {
				return
			}
		}
		out = append(out, tok)
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

var fitStopWords = map[string]bool{
	"that": true, "this": true, "with": true, "from": true, "have": true, "will": true,
	"your": true, "their": true, "about": true, "into": true, "than": true, "then": true,
	"them": true, "they": true, "what": true, "when": true, "where": true, "which": true,
	"while": true, "would": true, "could": true, "should": true, "software": true,
	"platform": true, "system": true, "systems": true, "solution": true, "solutions": true,
	"management": true, "module": true, "product": true, "service": true, "services": true,
	"company": true, "business": true, "india": true, "using": true, "based": true,
}

func summarizeWhy(mod ModuleFitInput, matches []FitMatch) string {
	label := strings.TrimSpace(mod.ProductName)
	if mod.ModuleName != "" {
		if label != "" {
			label += " / "
		}
		label += mod.ModuleName
	}
	if label == "" {
		label = "selected module"
	}
	nVer, nInf := 0, 0
	for _, m := range matches {
		if m.Status == EvidenceVerified {
			nVer++
		} else {
			nInf++
		}
	}
	return trimRunesFit(
		"Public evidence overlaps "+label+" on "+itoa(len(matches))+
			" module facts ("+itoa(nVer)+" verified, "+itoa(nInf)+" inferred).",
		200,
	)
}

func clampFit(n int) int {
	if n < 0 {
		return 0
	}
	if n > 100 {
		return 100
	}
	return n
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func trimRunesFit(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
