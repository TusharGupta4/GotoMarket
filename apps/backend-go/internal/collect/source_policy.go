package collect

import (
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// SourcePolicy decides which collect strategies may run for a profile/track/mode.
// Customer and Investor rules stay independent — this is a shared dispatcher only.
type SourcePolicy struct{}

// AllowStrategy reports whether a named pipeline strategy should run for profile p.
func (SourcePolicy) AllowStrategy(name string, p *searchprofile.SearchProfile) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	if p == nil || p.IsLegacyDefault {
		return true
	}
	autonomous := strings.EqualFold(strings.TrimSpace(p.DiscoveryMode), "autonomous")
	role := searchprofile.EffectiveTargetRole(p)
	entityMode := p.EffectiveEntityMode()

	switch name {
	case "directories":
		// Autonomous customer buyer discovery skips software-vendor marketplaces.
		// Investor/competitor/partner/exploratory keep directory capabilities.
		if autonomous && role != searchprofile.TargetRoleInvestor &&
			role != searchprofile.TargetRoleCompetitor && role != searchprofile.TargetRolePartner {
			return false
		}
		return true
	case "review_sites":
		// Autonomous investor discovery must not mine AmbitionBox/review aggregators.
		if autonomous && role == searchprofile.TargetRoleInvestor {
			return false
		}
		// Autonomous customer educational discovery: review sites are not primary
		// institution sources (AmbitionBox culture/salary pages).
		if autonomous && role == searchprofile.TargetRoleCustomer &&
			entityMode == searchprofile.EntityEducationalInstitution {
			return false
		}
		return true
	default:
		return true
	}
}

// skipSoftwareVendorDirectories is retained as a thin wrapper for call sites.
func skipSoftwareVendorDirectories(track *searchprofile.SearchProfile) bool {
	return !(SourcePolicy{}).AllowStrategy("directories", track)
}
