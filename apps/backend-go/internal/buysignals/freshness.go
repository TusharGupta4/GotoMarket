// Package buysignals implements Phase 3 unified buying-signal helpers:
// freshness decay, confidence scoring, and pricing-intent filters that
// exclude generic HTML website edits from buying-intent weight.
package buysignals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Signal kinds unified across ats_hiring / sec_edgar / tech_stack / pricing_page_change.
const (
	TypeHiring           = "hiring"
	TypeFunding          = "funding"
	TypeTechChange       = "tech_change"
	TypePricingChange    = "pricing_page_change"
	TypeWebsiteChange    = "website_change" // informational only; does not raise buying intent
	TypeATSHiring        = "ats_hiring"
	TypeSECEdgar         = "sec_edgar"
	TypeNewTechAdopted   = "new_tech_adopted"
)

// Meta is persisted as JSON inside signals.description when native columns are absent.
type Meta struct {
	Confidence   float64 `json:"confidence"`
	OccurredAt   string  `json:"occurred_at,omitempty"`
	FreshWeight  float64 `json:"fresh_weight"`
	BaseWeight   float64 `json:"base_weight"`
	IntentAffect bool    `json:"intent_affect"`
	EvidenceURL  string  `json:"evidence_url,omitempty"`
	Provider     string  `json:"provider,omitempty"`
	Note         string  `json:"note,omitempty"`
}

// HalfLifeDays is the exponential decay half-life for signal freshness.
const HalfLifeDays = 14.0

// Decay returns a multiplier in (0, 1] for a signal that occurred at occurred.
// Unknown/zero times return 1 (no decay penalty beyond confidence).
func Decay(now, occurred time.Time) float64 {
	if occurred.IsZero() || now.Before(occurred) {
		return 1
	}
	days := now.Sub(occurred).Hours() / 24
	if days <= 0 {
		return 1
	}
	return math.Exp(-math.Ln2 * days / HalfLifeDays)
}

// EffectiveWeight multiplies base weight by confidence and freshness decay.
func EffectiveWeight(baseWeight, confidence float64, now, occurred time.Time) float64 {
	if confidence < 0 {
		confidence = 0
	}
	if confidence > 1 {
		confidence = 1
	}
	if baseWeight < 0 {
		baseWeight = 0
	}
	return baseWeight * confidence * Decay(now, occurred)
}

// DefaultConfidence returns a baseline confidence for a signal type/provider.
func DefaultConfidence(signalType, provider string) float64 {
	switch strings.ToLower(signalType) {
	case TypePricingChange:
		return 0.85
	case TypeFunding, TypeSECEdgar:
		return 0.9
	case TypeHiring, TypeATSHiring:
		if strings.EqualFold(provider, "ats_hiring") || strings.EqualFold(provider, "greenhouse") ||
			strings.EqualFold(provider, "lever") || strings.EqualFold(provider, "ashby") {
			return 0.88
		}
		return 0.7 // jobspy / SERP-backed
	case TypeTechChange, TypeNewTechAdopted:
		return 0.75
	case TypeWebsiteChange:
		return 0.4
	default:
		return 0.5
	}
}

var (
	priceTokenRE = regexp.MustCompile(`(?i)(\$\s?\d|\bUSD\b|\bEUR\b|\bINR\b|\bper\s+(month|user|seat|year)\b|\bpricing\b|\bplans?\b|\bfree\s+trial\b|\bsubscribe\b|\bbilling\b|\b\d+(\.\d+)?\s?(/\s?)?(mo|yr|month|year)\b)`)
	genericNavRE = regexp.MustCompile(`(?i)\b(cookie|privacy|terms|newsletter|follow us|copyright|all rights reserved|menu|navbar|footer)\b`)
)

// IsPricingIntentChange reports whether a pricing-page text change should
// affect Buying Intent. Generic chrome/nav/footer edits return false.
func IsPricingIntentChange(beforeText, afterText string) bool {
	before := normalizeVisible(beforeText)
	after := normalizeVisible(afterText)
	if before == after {
		return false
	}
	// Require price/plan tokens in the new text (or newly introduced).
	if !priceTokenRE.MatchString(after) {
		return false
	}
	// If the only differences are generic chrome words, ignore.
	removed, added := diffTokens(before, after)
	if len(added) == 0 && len(removed) == 0 {
		return false
	}
	meaningful := 0
	for _, tok := range append(added, removed...) {
		if genericNavRE.MatchString(tok) {
			continue
		}
		if priceTokenRE.MatchString(tok) || looksCommercial(tok) {
			meaningful++
		}
	}
	return meaningful > 0
}

func looksCommercial(tok string) bool {
	low := strings.ToLower(tok)
	for _, k := range []string{"price", "plan", "tier", "pro", "starter", "enterprise", "seat", "license", "quota"} {
		if strings.Contains(low, k) {
			return true
		}
	}
	// Bare years / copyright numbers are chrome, not commercial tokens.
	if isBareYear(tok) {
		return false
	}
	for _, r := range tok {
		if unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func isBareYear(tok string) bool {
	if len(tok) != 4 {
		return false
	}
	for _, r := range tok {
		if r < '0' || r > '9' {
			return false
		}
	}
	return tok[0] == '1' || tok[0] == '2'
}

func normalizeVisible(s string) string {
	fields := strings.Fields(strings.ToLower(s))
	return strings.Join(fields, " ")
}

func diffTokens(before, after string) (removed, added []string) {
	bset := map[string]int{}
	aset := map[string]int{}
	for _, t := range strings.Fields(before) {
		bset[t]++
	}
	for _, t := range strings.Fields(after) {
		aset[t]++
	}
	for t, n := range bset {
		if aset[t] < n {
			removed = append(removed, t)
		}
	}
	for t, n := range aset {
		if bset[t] < n {
			added = append(added, t)
		}
	}
	return removed, added
}

// AffectsBuyingIntent is false for generic website_change and non-intent pricing diffs.
func AffectsBuyingIntent(signalType string, pricingIntentOK bool) bool {
	switch strings.ToLower(signalType) {
	case TypeWebsiteChange:
		return false
	case TypePricingChange:
		return pricingIntentOK
	case TypeHiring, TypeATSHiring, TypeFunding, TypeSECEdgar, TypeTechChange, TypeNewTechAdopted:
		return true
	default:
		return false
	}
}

// IntentFingerprint hashes only commercial/pricing tokens so generic HTML chrome
// edits do not change the fingerprint (and therefore do not raise buying intent).
func IntentFingerprint(visibleText string) string {
	toks := map[string]struct{}{}
	for _, t := range strings.Fields(normalizeVisible(visibleText)) {
		if genericNavRE.MatchString(t) {
			continue
		}
		if priceTokenRE.MatchString(t) || looksCommercial(t) {
			toks[t] = struct{}{}
		}
	}
	if len(toks) == 0 {
		return ""
	}
	list := make([]string, 0, len(toks))
	for t := range toks {
		list = append(list, t)
	}
	sort.Strings(list)
	sum := sha256.Sum256([]byte(strings.Join(list, " ")))
	return hex.EncodeToString(sum[:])
}

// MetaMarker prefixes JSON Meta embedded at the end of signals.description.
const MetaMarker = "\n<!--buysignals:"

// AttachMeta appends Meta JSON to a human description without breaking legacy readers.
func AttachMeta(description string, m Meta) string {
	raw, err := json.Marshal(m)
	if err != nil {
		return description
	}
	base := strings.TrimSpace(description)
	if i := strings.Index(base, MetaMarker); i >= 0 {
		base = strings.TrimSpace(base[:i])
	}
	return base + MetaMarker + string(raw) + "-->"
}

// ParseMeta extracts Meta from a description; ok=false when absent/invalid.
func ParseMeta(description string) (Meta, bool) {
	i := strings.Index(description, MetaMarker)
	if i < 0 {
		return Meta{}, false
	}
	rest := description[i+len(MetaMarker):]
	end := strings.Index(rest, "-->")
	if end < 0 {
		return Meta{}, false
	}
	var m Meta
	if err := json.Unmarshal([]byte(rest[:end]), &m); err != nil {
		return Meta{}, false
	}
	return m, true
}

// BuildMeta constructs Meta for a new signal emission.
func BuildMeta(signalType, provider, evidenceURL string, baseWeight float64, occurred time.Time, intentOK bool) Meta {
	conf := DefaultConfidence(signalType, provider)
	now := time.Now().UTC()
	occ := occurred
	if occ.IsZero() {
		occ = now
	}
	return Meta{
		Confidence:   conf,
		OccurredAt:   occ.Format(time.RFC3339),
		FreshWeight:  EffectiveWeight(baseWeight, conf, now, occ),
		BaseWeight:   baseWeight,
		IntentAffect: AffectsBuyingIntent(signalType, intentOK),
		EvidenceURL:  evidenceURL,
		Provider:     provider,
	}
}
