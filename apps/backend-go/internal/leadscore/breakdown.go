package leadscore

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/buysignals"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// ScoreBreakdown holds Phase 4 separate scores + independent confidence/completeness.
// Stored under field_provenance["scores"] and field_provenance["score_meta"].
// ProductFit / ThesisAlignment / StageAlignment / GeographyAlignment stay nil (unknown)
// until enrichment produces grounded assessments — never fabricated as 0.
type ScoreBreakdown struct {
	ICPFit               *int     `json:"icp_fit,omitempty"`
	BuyingIntent         *int     `json:"buying_intent,omitempty"`
	InvestorFit          *int     `json:"investor_fit,omitempty"`
	ProductFit           *int     `json:"product_fit,omitempty"`
	ThesisAlignment      *int     `json:"thesis_alignment,omitempty"`
	StageAlignment       *int     `json:"stage_alignment,omitempty"`
	GeographyAlignment   *int     `json:"geography_alignment,omitempty"`
	Primary              int      `json:"primary"` // module-aware display score (also leads.score)
	PrimaryKind          string   `json:"primary_kind"`
	Confidence           float64  `json:"confidence"`
	Completeness         float64  `json:"data_completeness"`
	Unknowns             []string `json:"unknown_factors,omitempty"`
	Contradictions       []string `json:"contradictions,omitempty"`
}

// ComputeScoreBreakdown builds separate ICP Fit / Buying Intent / Investor Fit
// plus confidence and completeness. Missing data never invents positive evidence.
func ComputeScoreBreakdown(l Lead, p *searchprofile.SearchProfile, qa QualificationAssessment, blendedScore int) ScoreBreakdown {
	get := func(k string) any {
		if l == nil {
			return nil
		}
		v, _ := l.Get(k)
		return v
	}
	prov := parseScoreProvenance(get("field_provenance"))
	module := qa.Module
	if module == "" {
		module = qualificationModule(p)
	}

	unknowns, contradictions := criteriaLists(qa.CriteriaStatus)
	completeness := dataCompleteness(get, qa.CriteriaStatus)
	confidence := scoreConfidence(get, prov, completeness, len(unknowns), len(contradictions))

	bd := ScoreBreakdown{
		Confidence:     confidence,
		Completeness:   completeness,
		Unknowns:       unknowns,
		Contradictions: contradictions,
	}

	intent := buyingIntentScore(get, prov)
	bd.BuyingIntent = &intent

	switch module {
	case searchprofile.TargetRoleInvestor:
		fit := investorFitScore(get, p, prov)
		bd.InvestorFit = &fit
		bd.Primary = fit
		bd.PrimaryKind = "investor_fit"
	default:
		icp := icpFitScore(get, p, prov)
		bd.ICPFit = &icp
		bd.Primary = icp
		bd.PrimaryKind = "icp_fit"
		if module == searchprofile.TargetRolePartner || module == searchprofile.TargetRoleCompetitor || module == "general" {
			bd.PrimaryKind = "icp_fit"
		}
	}

	// Keep primary within blended range when blended is the only available signal
	// (legacy / no profile), so list sorting stays coherent.
	if p == nil || p.IsLegacyDefault {
		bd.Primary = blendedScore
		bd.PrimaryKind = "blended"
		if bd.ICPFit == nil {
			v := blendedScore
			bd.ICPFit = &v
		}
	}
	if bd.Primary < 0 {
		bd.Primary = 0
	}
	if bd.Primary > 100 {
		bd.Primary = 100
	}
	return bd
}

func criteriaLists(status map[string]CriterionStatus) (unknowns, contradictions []string) {
	for k, st := range status {
		switch st {
		case CriterionUnknown:
			unknowns = append(unknowns, k)
		case CriterionContradicted:
			contradictions = append(contradictions, k)
		}
	}
	return unknowns, contradictions
}

func dataCompleteness(get func(string) any, status map[string]CriterionStatus) float64 {
	total := 0
	known := 0
	check := func(present bool) {
		total++
		if present {
			known++
		}
	}
	check(hasValue(get("website")))
	email, _ := get("email").(string)
	check(strings.Contains(email, "@"))
	check(hasValue(get("phone")) || hasValue(get("linkedin_url")))
	check(hasValue(get("company_size")) || hasValue(get("description")))
	for _, st := range status {
		total++
		if st != CriterionUnknown {
			known++
		}
	}
	if total == 0 {
		return 0
	}
	return round2(float64(known) / float64(total))
}

func scoreConfidence(get func(string) any, prov map[string]any, completeness float64, nUnknown, nContra int) float64 {
	conf := 0.35 + 0.45*completeness
	if provBool(prov, "website_verified") {
		conf += 0.12
	}
	emailConf, _ := get("email_confidence").(string)
	switch emailConf {
	case "website_verified", "smtp_verified", "verified":
		conf += 0.08
	}
	conf -= 0.04 * float64(nUnknown)
	conf -= 0.1 * float64(nContra)
	if conf < 0 {
		conf = 0
	}
	if conf > 1 {
		conf = 1
	}
	return round2(conf)
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func emailConfVerified(get func(string) any) bool {
	switch strings.ToLower(strings.TrimSpace(strField(get, "email_confidence"))) {
	case "website_verified", "smtp_verified", "verified":
		return true
	}
	return false
}

func breakdownGeoScore(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile, weight int) int {
	if city, ok := get("city").(string); ok && city != "" {
		if g := scoreGeography(city, p, weight); g > 0 {
			return g
		}
	}
	if p != nil && (len(p.Geography.Cities) > 0 || len(p.Geography.States) > 0 || len(p.Geography.Countries) > 0 || strings.TrimSpace(p.Geography.Region) != "") {
		if geographyStatus(get, prov, p) == CriterionVerified {
			return weight
		}
	}
	return 0
}

// icpFitScore is relevance-focused (excludes buying-intent signal bonuses).
func icpFitScore(get func(string) any, p *searchprofile.SearchProfile, prov map[string]any) int {
	if p == nil {
		return 0
	}
	evidenceText := buildEvidenceText(get, prov)
	rawPromptLow := strings.ToLower(strings.TrimSpace(p.RawPrompt))
	pw := func(key string, def int) int {
		if v, ok := p.Scoring.Weights[key]; ok {
			return v
		}
		if v, ok := weights[key]; ok {
			return v
		}
		return def
	}
	pts, _ := scoreCustomerOrPartnerEvidenceWithHits(get, p, evidenceText, prov, rawPromptLow, pw)
	pts += breakdownGeoScore(get, prov, p, pw("tier1_city", 10))
	if provBool(prov, "website_verified") {
		pts += 15
	} else if hasValue(get("website")) && !leadweb.IsPlatformOrDirectoryDomain(strField(get, "website")) {
		pts += 6
	}
	if provBool(prov, "email_verified_on_site") || emailConfVerified(get) {
		pts += 10
	}
	if provBool(prov, "phone_verified_on_site") {
		pts += 5
	}
	return clampScore(pts)
}

func investorFitScore(get func(string) any, p *searchprofile.SearchProfile, prov map[string]any) int {
	if p == nil {
		return 0
	}
	identity := investorIdentityStatus(get, prov)
	if identity == CriterionContradicted {
		return 0
	}
	if identity != CriterionVerified {
		// Insufficient evidence: preserve lead for review but never award a strong fit
		// from article-snippet keyword matches.
		soft := 0
		if provBool(prov, "website_verified") {
			soft += 6
		}
		soft += min(8, breakdownGeoScore(get, prov, p, 8))
		if soft > 22 {
			soft = 22
		}
		return clampScore(soft)
	}
	evidenceText := buildEvidenceText(get, prov)
	pts, _ := scoreInvestorEvidenceWithHits(get, p, evidenceText, prov)
	pts += scoreDecisionMakerEvidence(get, p, 15)
	pts += breakdownGeoScore(get, prov, p, 10)
	if provBool(prov, "website_verified") {
		pts += 15
	} else if hasValue(get("website")) && !leadweb.IsPlatformOrDirectoryDomain(strField(get, "website")) {
		pts += 6
	}
	if provBool(prov, "email_verified_on_site") || emailConfVerified(get) {
		pts += 10
	}
	return clampScore(pts)
}

// buyingIntentScore aggregates Phase 3 intent-affecting signal weights from
// hiring_signals JSON and field_provenance signal summaries. Missing signals → 0.
func buyingIntentScore(get func(string) any, prov map[string]any) int {
	weight := 0.0

	if hs := strField(get, "hiring_signals"); hs != "" {
		var payload map[string]any
		if json.Unmarshal([]byte(hs), &payload) == nil {
			total := 0
			switch v := payload["total_jobs"].(type) {
			case float64:
				total = int(v)
			case json.Number:
				n, _ := v.Int64()
				total = int(n)
			case int:
				total = v
			}
			if total > 0 {
				w := float64(total)
				if w > 10 {
					w = 10
				}
				meta := buysignals.BuildMeta(buysignals.TypeHiring, "JobSpy", "", w, time.Now().UTC(), true)
				if meta.IntentAffect {
					weight += meta.FreshWeight
				}
			}
		}
	}

	// Optional pre-aggregated intent weight stamped by signal consumers.
	if v, ok := asFloat(prov["buying_intent_weight"]); ok && v > 0 {
		weight += v
	}

	// Scale soft sum into 0–100 (cap: ~3 strong signals ≈ 100).
	scaled := int(math.Round(weight * 4))
	return clampScore(scaled)
}

// LoadScoreBreakdownFromProvenance reconstructs an existing ScoreBreakdown from field_provenance
// without overwriting primary_kind when SearchProfile context is unavailable.
func LoadScoreBreakdownFromProvenance(existing string) (ScoreBreakdown, bool) {
	m := parseScoreProvenance(existing)
	if len(m) == 0 {
		return ScoreBreakdown{}, false
	}
	rawScores, ok := m["scores"].(map[string]any)
	if !ok {
		return ScoreBreakdown{}, false
	}
	pk, _ := rawScores["primary_kind"].(string)
	if pk == "" {
		return ScoreBreakdown{}, false
	}
	var bd ScoreBreakdown
	if b, err := json.Marshal(rawScores); err == nil {
		_ = json.Unmarshal(b, &bd)
	}
	if rawMeta, ok := m["score_meta"].(map[string]any); ok {
		if c, ok := asFloat(rawMeta["confidence"]); ok {
			bd.Confidence = c
		}
		if dc, ok := asFloat(rawMeta["data_completeness"]); ok {
			bd.Completeness = dc
		}
		if unk, ok := rawMeta["unknown_factors"].([]any); ok {
			for _, u := range unk {
				if s, ok := u.(string); ok && s != "" {
					bd.Unknowns = append(bd.Unknowns, s)
				}
			}
		}
		if con, ok := rawMeta["contradictions"].([]any); ok {
			for _, c := range con {
				if s, ok := c.(string); ok && s != "" {
					bd.Contradictions = append(bd.Contradictions, s)
				}
			}
		}
	}
	return bd, bd.PrimaryKind != ""
}

func clampScore(n int) int {
	if n < 0 {
		return 0
	}
	if n > 100 {
		return 100
	}
	return n
}

func asFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	default:
		return 0, false
	}
}
