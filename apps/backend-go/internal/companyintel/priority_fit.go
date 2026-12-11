package companyintel

import (
	"fmt"
	"strings"
	"time"
)

// Priority / outreach values stamped beside Product Fit assessments.
const (
	PriorityHigh   = "high"
	PriorityMedium = "medium"
	PriorityLow    = "low"

	OutreachContactFirst = "contact_first"
	OutreachContactLater = "contact_later"
	OutreachEnrichFirst  = "enrich_first"
)

// PriorityFitInput carries discovery-side signals for ranking (never invents missing facts).
type PriorityFitInput struct {
	StudentStrengthValue  *int
	StudentStrengthStatus string // verified|estimated|unknown
	HasERPPublic          bool
	MissingModules        []string // e.g. QPMS, QBMS not found publicly
	HasDecisionMaker      bool
	HasPhoneOrEmail       bool
	ActiveSignals         []string
	FitScore              *int // nil = unknown
}

// PriorityFitResult is stored under field_provenance / fit summary.
type PriorityFitResult struct {
	PriorityTier           string `json:"priority_tier"`
	OutreachRecommendation  string `json:"outreach_recommendation"`
	FitExplanation          string `json:"fit_explanation"`
	ModuleID                string `json:"module_id,omitempty"`
	ProductID               string `json:"product_id,omitempty"`
	AssessedAt              string `json:"assessed_at,omitempty"`
}

// ComputePriorityFit ranks outreach priority without treating unknown fit as zero.
func ComputePriorityFit(in PriorityFitInput, pins FitPins, now time.Time) PriorityFitResult {
	out := PriorityFitResult{
		PriorityTier:          PriorityLow,
		OutreachRecommendation: OutreachEnrichFirst,
		ModuleID:               pins.ModuleID,
		ProductID:              pins.ProductID,
		AssessedAt:             now.UTC().Format(time.RFC3339),
	}

	score := 0
	parts := []string{}

	switch strings.ToLower(strings.TrimSpace(in.StudentStrengthStatus)) {
	case "verified":
		if in.StudentStrengthValue != nil && *in.StudentStrengthValue >= 5000 {
			score += 3
			parts = append(parts, fmt.Sprintf("verified student strength %d", *in.StudentStrengthValue))
		} else if in.StudentStrengthValue != nil {
			score += 2
			parts = append(parts, fmt.Sprintf("verified student strength %d", *in.StudentStrengthValue))
		}
	case "estimated":
		score += 1
		if in.StudentStrengthValue != nil {
			parts = append(parts, fmt.Sprintf("estimated student strength ~%d", *in.StudentStrengthValue))
		} else {
			parts = append(parts, "estimated student strength")
		}
	default:
		parts = append(parts, "student strength unknown")
	}

	if in.HasERPPublic {
		score += 1
		parts = append(parts, "existing ERP/LMS visible publicly")
	}
	if len(in.MissingModules) > 0 {
		score += 2
		parts = append(parts, "public gap in modules: "+strings.Join(in.MissingModules, ", "))
	}
	if in.HasDecisionMaker {
		score += 2
		parts = append(parts, "decision-maker contact available")
	}
	if in.HasPhoneOrEmail {
		score += 2
		parts = append(parts, "phone/email available")
	}
	if len(in.ActiveSignals) > 0 {
		score += 1
		parts = append(parts, "active signals: "+strings.Join(in.ActiveSignals, ", "))
	}
	if in.FitScore != nil {
		if *in.FitScore >= 60 {
			score += 2
			parts = append(parts, fmt.Sprintf("product fit score %d", *in.FitScore))
		} else if *in.FitScore >= 30 {
			score += 1
			parts = append(parts, fmt.Sprintf("product fit score %d", *in.FitScore))
		} else {
			parts = append(parts, fmt.Sprintf("product fit score %d", *in.FitScore))
		}
	} else {
		parts = append(parts, "product fit unknown (not treated as zero)")
	}

	switch {
	case score >= 8:
		out.PriorityTier = PriorityHigh
	case score >= 4:
		out.PriorityTier = PriorityMedium
	default:
		out.PriorityTier = PriorityLow
	}

	switch {
	case in.HasDecisionMaker || in.HasPhoneOrEmail:
		if out.PriorityTier == PriorityHigh {
			out.OutreachRecommendation = OutreachContactFirst
		} else {
			out.OutreachRecommendation = OutreachContactLater
		}
	case in.FitScore == nil || strings.EqualFold(in.StudentStrengthStatus, "unknown"):
		out.OutreachRecommendation = OutreachEnrichFirst
	default:
		out.OutreachRecommendation = OutreachContactLater
	}

	out.FitExplanation = "Priority " + out.PriorityTier + ": " + strings.Join(parts, "; ") +
		". Recommendation: " + out.OutreachRecommendation + "."
	return out
}

// AssessProductFitWithPriority runs AssessProductFit then attaches priority ranking fields
// onto WhyRelevant-adjacent structured result via a companion PriorityFitResult.
func AssessProductFitWithPriority(intel CompanyIntelligenceResult, mod ModuleFitInput, pins FitPins, pri PriorityFitInput, now time.Time) (ProductFitAssessment, PriorityFitResult) {
	fit := AssessProductFit(intel, mod, pins, now)
	pri.FitScore = fit.Score
	return fit, ComputePriorityFit(pri, pinsWithModule(pins, mod.ProductID, mod.ModuleID), now)
}

// AssessAllModulesUnderProduct evaluates each module independently with isolated FitPins.ModuleID.
func AssessAllModulesUnderProduct(intel CompanyIntelligenceResult, productID string, modules []ModuleFitInput, base FitPins, pri PriorityFitInput, now time.Time) []struct {
	Fit      ProductFitAssessment
	Priority PriorityFitResult
} {
	out := make([]struct {
		Fit      ProductFitAssessment
		Priority PriorityFitResult
	}, 0, len(modules))
	for _, mod := range modules {
		mod.ProductID = productID
		pins := base
		pins.ProductID = productID
		pins.ModuleID = mod.ModuleID
		fit, pr := AssessProductFitWithPriority(intel, mod, pins, pri, now)
		out = append(out, struct {
			Fit      ProductFitAssessment
			Priority PriorityFitResult
		}{Fit: fit, Priority: pr})
	}
	return out
}
