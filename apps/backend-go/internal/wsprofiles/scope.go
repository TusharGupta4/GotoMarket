package wsprofiles

import (
	"fmt"
	"strings"
)

const (
	// ModeUserDefined is a manually authored Target Strategy.
	ModeUserDefined = "user_defined"
	// ModeAIRecommended is an AI-drafted Target Strategy (never auto-approved).
	ModeAIRecommended = "ai_recommended"
)

// BuildScopeKey returns the persistence scope for a profile kind.
//
// Customer strategies are independently selectable per product/module
// (any number of modules — never hardcoded). Investor (and other non-customer
// targets) default to company-level scope_key "".
func BuildScopeKey(kind, productID, moduleID string) string {
	productID = strings.TrimSpace(productID)
	moduleID = strings.TrimSpace(moduleID)
	switch kind {
	case KindCustomerICP:
		if productID == "" {
			return ""
		}
		if moduleID == "" {
			return "product:" + productID
		}
		return "product:" + productID + ":module:" + moduleID
	default:
		// business, investor_target, partner_target, competitor_target → company-level
		return ""
	}
}

// NormalizeScopeFields validates and fills ScopeKey / ProductID / ModuleID for a draft upsert.
func NormalizeScopeFields(kind, scopeKey, productID, moduleID string) (string, string, string, error) {
	productID = strings.TrimSpace(productID)
	moduleID = strings.TrimSpace(moduleID)
	scopeKey = strings.TrimSpace(scopeKey)

	switch kind {
	case KindCustomerICP:
		if moduleID != "" && productID == "" {
			return "", "", "", fmt.Errorf("%w: customer module_id requires product_id", ErrInvalidKind)
		}
		built := BuildScopeKey(kind, productID, moduleID)
		if scopeKey != "" && scopeKey != built {
			return "", "", "", fmt.Errorf("%w: scope_key does not match product_id/module_id", ErrInvalidKind)
		}
		return built, productID, moduleID, nil
	case KindInvestorTarget, KindPartnerTarget, KindCompetitorTarget, KindBusiness:
		if scopeKey != "" && scopeKey != BuildScopeKey(kind, productID, moduleID) {
			// Allow only company-level for these kinds in Phase 2.
			return "", "", "", fmt.Errorf("%w: %s strategies are company-level (empty scope_key)", ErrInvalidKind, kind)
		}
		return "", "", "", nil
	default:
		return "", "", "", ErrInvalidKind
	}
}
