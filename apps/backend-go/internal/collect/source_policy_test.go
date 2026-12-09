package collect

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestSourcePolicyAutonomousCustomerSkipsDirectories(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:       searchprofile.ObjectiveCustomers,
		DiscoveryMode:   "autonomous",
		IsLegacyDefault: false,
	}
	pol := SourcePolicy{}
	if pol.AllowStrategy("directories", p) {
		t.Fatal("autonomous customer must skip software-vendor directories")
	}
	if !pol.AllowStrategy("review_sites", p) {
		t.Fatal("generic autonomous customer may still use review sites")
	}
}

func TestSourcePolicyEducationalAutonomousSkipsReviewSites(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:       searchprofile.ObjectiveCustomers,
		DiscoveryMode:   "autonomous",
		IsLegacyDefault: false,
		TargetTypes:     []string{searchprofile.TargetRoleCustomer},
		ICPCriteria:     searchprofile.ICPCriteria{EntityMode: searchprofile.EntityEducationalInstitution},
		TargetEntityKind: searchprofile.EntityEducationalInstitution,
	}
	pol := SourcePolicy{}
	if pol.AllowStrategy("review_sites", p) {
		t.Fatal("educational autonomous customer must skip AmbitionBox/review_sites")
	}
	if pol.AllowStrategy("directories", p) {
		t.Fatal("educational autonomous customer must still skip vendor directories")
	}
}

func TestSourcePolicyAutonomousInvestorSkipsReviewSitesKeepsDirectories(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:       searchprofile.ObjectiveInvestors,
		DiscoveryMode:   "autonomous",
		IsLegacyDefault: false,
		TargetTypes:     []string{searchprofile.TargetRoleInvestor},
		ICPCriteria:     searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
	}
	pol := SourcePolicy{}
	if pol.AllowStrategy("review_sites", p) {
		t.Fatal("autonomous investor must skip AmbitionBox/review_sites")
	}
	if !pol.AllowStrategy("directories", p) {
		t.Fatal("autonomous investor must keep investor directories capability")
	}
}

func TestSourcePolicyExploratoryKeepsDirectories(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:       searchprofile.ObjectiveCustomers,
		DiscoveryMode:   "exploratory",
		IsLegacyDefault: false,
	}
	pol := SourcePolicy{}
	if !pol.AllowStrategy("directories", p) {
		t.Fatal("exploratory customer must keep directories")
	}
	if !pol.AllowStrategy("review_sites", p) {
		t.Fatal("exploratory must keep review_sites")
	}
}

func TestSourcePolicyEducationalExploratoryKeepsReviewSites(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveCustomers,
		DiscoveryMode:    "exploratory",
		IsLegacyDefault:  false,
		ICPCriteria:      searchprofile.ICPCriteria{EntityMode: searchprofile.EntityEducationalInstitution},
		TargetEntityKind: searchprofile.EntityEducationalInstitution,
	}
	pol := SourcePolicy{}
	if !pol.AllowStrategy("review_sites", p) {
		t.Fatal("exploratory educational must keep review_sites (autonomous-only exclusion)")
	}
}

func TestAllowsSourceEducationalExcludesB2BMarketplace(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective: searchprofile.ObjectiveCustomers,
		ICPCriteria: searchprofile.ICPCriteria{EntityMode: searchprofile.EntityEducationalInstitution},
		SourcePreferences: searchprofile.SourcePreferences{
			ExcludedCategories: []string{"b2b_marketplace", "saas_directory", "review"},
			ExcludedSources:    []string{"urbanpro", "bark", "thumbtack"},
		},
	}
	if p.AllowsSource("tradeindia", "b2b_marketplace") {
		t.Fatal("educational must exclude TradeIndia via category")
	}
	if p.AllowsSource("ambitionbox", "review") {
		t.Fatal("educational must exclude AmbitionBox via category")
	}
	if p.AllowsSource("urbanpro", "directory") {
		t.Fatal("educational must exclude UrbanPro coaching directory by source name")
	}
	// Registry educational sources (government / directory) remain allowed.
	if !p.AllowsSource("ugc", "government") {
		t.Fatal("government registry must remain allowed")
	}
	if !p.AllowsSource("generic_association", "directory") {
		t.Fatal("generic institutional directories must remain allowed")
	}
}

func TestAllowsSourceManufacturingKeepsB2BMarketplace(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:   searchprofile.ObjectiveCustomers,
		ICPCriteria: searchprofile.ICPCriteria{EntityMode: searchprofile.EntityGenericCompany},
	}
	if !p.AllowsSource("tradeindia", "b2b_marketplace") {
		t.Fatal("manufacturing/generic must allow TradeIndia")
	}
}
