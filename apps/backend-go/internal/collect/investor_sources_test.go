package collect

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestLoadVCSeed(t *testing.T) {
	rows := LoadVCSeed()
	if len(rows) < 20 {
		t.Fatalf("expected curated pack >= 20, got %d", len(rows))
	}
	for _, r := range rows {
		if r.Name == "" || r.Website == "" {
			t.Fatalf("incomplete seed row: %+v", r)
		}
	}
}

func TestParseInvestorImportJSONAndCSV(t *testing.T) {
	rows, err := ParseInvestorImportJSON([]byte(`[{"name":"Acme Ventures","website":"https://acme.vc","geo":["India"],"stages":["Seed"],"sectors":["SaaS"],"tier":"india"}]`))
	if err != nil || len(rows) != 1 || rows[0].Name != "Acme Ventures" {
		t.Fatalf("json import: %+v err=%v", rows, err)
	}
	csv := "name,website,geo,stages,sectors,tier\nBeta Capital,https://beta.vc,\"India,US\",Seed,\"SaaS,AI\",india\n"
	rows, err = ParseInvestorImportCSV(strings.NewReader(csv))
	if err != nil || len(rows) != 1 || rows[0].Name != "Beta Capital" || len(rows[0].Geo) != 2 {
		t.Fatalf("csv import: %+v err=%v", rows, err)
	}
}

func TestSeedMatchesInvestorQuery(t *testing.T) {
	e := VCSeedEntry{Name: "Blume Ventures", Geo: []string{"India"}, Sectors: []string{"SaaS"}, Tier: "india"}
	if !seedMatchesQuery(e, "find investors in india saas") {
		t.Fatal("expected match")
	}
}

func TestClassifyLeadOrganizationPortfolioCrawl(t *testing.T) {
	l := NewLead(Lead{
		Company:     "WidgetAI",
		Description: "Portfolio company of Peak XV",
		Source:      "portfolio_crawl",
		SourceURL:   "https://peakxv.com/portfolio",
		TargetType:  "investor",
	})
	p := &searchprofile.SearchProfile{
		Objective:   searchprofile.ObjectiveInvestors,
		TargetTypes: []string{searchprofile.TargetRoleInvestor},
		ICPCriteria: searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
	}
	oc := classifyLeadOrganization(l, l.SourceURL, p)
	if oc.Class != searchprofile.ClassPortfolioCompany {
		t.Fatalf("portfolio crawl must emit portfolio_company, got %s (%s)", oc.Class, oc.Rationale)
	}
	if !searchprofile.ClassBlocksQualification(oc.Class, "investor") {
		t.Fatal("portfolio company must block investor qualification")
	}
	if searchprofile.IsInvestableClass(oc.Class) {
		t.Fatal("portfolio company must not be investable")
	}
}

func TestClassifyLeadOrganizationEDGARIssuer(t *testing.T) {
	l := NewLead(Lead{
		Company:     "Acme Robotics Inc",
		Description: "SEC Form D issuer raising capital (not an investor fund)",
		Source:      "sec_edgar",
		SourceURL:   "https://www.sec.gov/Archives/edgar/data/1/formd.htm",
		Notes:       "edgar_issuer=true",
		TargetType:  "investor",
	})
	p := &searchprofile.SearchProfile{
		Objective:   searchprofile.ObjectiveInvestors,
		TargetTypes: []string{searchprofile.TargetRoleInvestor},
		ICPCriteria: searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
	}
	oc := classifyLeadOrganization(l, l.SourceURL, p)
	if oc.Class != searchprofile.ClassPortfolioCompany {
		t.Fatalf("EDGAR issuer must not be investable fund class, got %s (%s)", oc.Class, oc.Rationale)
	}
	if searchprofile.IsInvestableClass(oc.Class) {
		t.Fatal("EDGAR issuer must not be investable")
	}
}

func TestStampNonInvestableEmit(t *testing.T) {
	l := NewLead(Lead{Company: "WidgetAI", Source: "portfolio_crawl"})
	stampNonInvestableEmit(l, searchprofile.ClassPortfolioCompany, "portfolio_crawl_emit", "source:portfolio_crawl")
	if !strings.Contains(l.FieldProvenance, `"org_class":"portfolio_company"`) &&
		!strings.Contains(l.FieldProvenance, `"org_class": "portfolio_company"`) {
		t.Fatalf("expected org_class stamped, got %s", l.FieldProvenance)
	}
}
