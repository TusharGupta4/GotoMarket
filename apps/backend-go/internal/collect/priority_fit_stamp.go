package collect

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// StampCollectPriorityFit writes a deterministic priority_fit onto every stored
// customer-track lead at quality_gate time so outreach recommendations are not
// gated solely on post_collect_intel Top-K completion.
func StampCollectPriorityFit(l *Lead) {
	if l == nil {
		return
	}
	p := effectiveLeadProfile(l)
	if p != nil && !p.IsLegacyDefault && p.TargetRoleLabel() == searchprofile.TargetRoleInvestor {
		return
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	// Do not clobber a richer postintel stamp if already present.
	if existing, ok := prov["priority_fit"].(map[string]any); ok {
		if tier, _ := existing["priority_tier"].(string); strings.TrimSpace(tier) != "" {
			if src, _ := existing["source"].(string); src == "post_collect_intel" {
				return
			}
		}
	}
	in := priorityInputFromLead(l, prov)
	pins := companyintel.FitPins{}
	if p != nil {
		pins.ProductID = p.ProductID
		pins.ModuleID = p.ModuleID
	}
	got := companyintel.ComputePriorityFit(in, pins, time.Now().UTC())
	setLeadFieldProvenance(l, map[string]any{
		"priority_fit": map[string]any{
			"priority_tier":           got.PriorityTier,
			"outreach_recommendation": got.OutreachRecommendation,
			"fit_explanation":         got.FitExplanation,
			"module_id":               got.ModuleID,
			"product_id":              got.ProductID,
			"assessed_at":             got.AssessedAt,
			"source":                  "collect_quality_gate",
		},
	})
}

func priorityInputFromLead(l *Lead, prov map[string]any) companyintel.PriorityFitInput {
	in := companyintel.PriorityFitInput{
		HasDecisionMaker: strings.TrimSpace(l.ContactPerson) != "" ||
			(strings.TrimSpace(l.DecisionMakers) != "" && l.DecisionMakers != "[]" && l.DecisionMakers != "null"),
		HasPhoneOrEmail: strings.TrimSpace(l.Email) != "" || strings.TrimSpace(l.Phone) != "",
	}
	if l.Score > 0 {
		s := l.Score
		in.FitScore = &s
	}
	if ss, ok := prov["student_strength"].(map[string]any); ok {
		if st, ok := ss["status"].(string); ok {
			in.StudentStrengthStatus = st
		}
		switch v := ss["value"].(type) {
		case float64:
			if v > 0 {
				iv := int(v)
				in.StudentStrengthValue = &iv
			}
		case json.Number:
			if n, err := v.Int64(); err == nil && n > 0 {
				iv := int(n)
				in.StudentStrengthValue = &iv
			}
		}
	}
	if erp, ok := prov["erp_detection"].(map[string]any); ok {
		if v, _ := erp["erp_vendor"].(string); strings.TrimSpace(v) != "" {
			in.HasERPPublic = true
		} else if v, _ := erp["vendor"].(string); strings.TrimSpace(v) != "" && !isLMSVendorName(v) {
			in.HasERPPublic = true
		} else if urls, ok := erp["portal_urls"].([]any); ok && len(urls) > 0 {
			// Portal URLs alone are weak evidence; only count when ERP vendor known
			// or portal host suggests erp/student (facilities already captured as vendor).
			if facs, ok := erp["facilities_detected"].([]any); ok {
				for _, f := range facs {
					fs, _ := f.(string)
					low := strings.ToLower(fs)
					if strings.Contains(low, "erp") || strings.Contains(low, "student") {
						in.HasERPPublic = true
						break
					}
				}
			}
		}
	}
	// unknown / checked_no_public_evidence must NOT be treated as confirmed gaps.
	if opps, ok := prov["active_opportunities"].([]any); ok {
		for _, raw := range opps {
			if m, ok := raw.(map[string]any); ok {
				if sig, _ := m["signal_type"].(string); strings.TrimSpace(sig) != "" {
					in.ActiveSignals = append(in.ActiveSignals, sig)
				}
			}
		}
	}
	return in
}
