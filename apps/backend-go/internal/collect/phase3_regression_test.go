package collect

import (
	"context"
	"errors"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collect/scrapers"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestPhase3PortfolioNoiseAndSeedPriorityRegression(t *testing.T) {
	// 1. Noisy timestamps/boilerplate and portal/login links must never be extracted as portfolio companies.
	noisyHTML := `
		<div>Last Published Tue Dec GMT+0000 Coordinated Universal Time</div>
		<a href="https://blume.vc/about">Global Venture Capital Firm</a>
		<a href="https://fiscloudservices.com">LP Login</a>
		<a href="https://portal.example.com">Investor Portal</a>
		<a href="https://unacademy.com">Unacademy</a>
		<a href="https://greyorange.com">GreyOrange</a>
	`
	rels := extractPortfolioRelationships(noisyHTML, "blume.vc", "Blume Ventures", "blume.vc", "https://blume.vc/portfolio", 10)
	if len(rels) != 2 {
		t.Fatalf("expected 2 clean portfolio relationships, got %d: %+v", len(rels), rels)
	}
	for _, r := range rels {
		if r.PortfolioCompany == "Last Published" || r.PortfolioCompany == "GMT+0000 Coordinated" {
			t.Fatalf("boilerplate extracted as portfolio company: %+v", r)
		}
		if r.InvestorName != "Blume Ventures" || r.InvestorID != "blume.vc" {
			t.Fatalf("missing parent investor attribution: %+v", r)
		}
	}

	// 2. Deterministic investor budget prioritization: investor_seed ahead of web, directory, sec_edgar.
	invProf := &searchprofile.SearchProfile{TargetTypes: []string{searchprofile.TargetRoleInvestor}}
	j := &job{
		query:    "venture capital investors India",
		profile:  invProf,
		plan:     DiscoveryPlan{TargetCount: 3},
		seenKeys: map[string]struct{}{},
	}
	in := []*Lead{
		NewLead(Lead{Company: "EDGAR Co", Website: "https://edgar.example", Source: "sec_edgar"}),
		NewLead(Lead{Company: "Dir Fund", Website: "https://dir.example", Source: "directory"}),
		NewLead(Lead{Company: "Web Fund", Website: "https://web.example", Source: "web_search"}),
		NewLead(Lead{Company: "Peak XV", Website: "https://peakxv.com", Source: "investor_seed"}),
	}
	got := j.applyDiscoveryBudget(in)
	if len(got) != 3 {
		t.Fatalf("expected 3 budgeted leads, got %d", len(got))
	}
	if got[0].Company != "Peak XV" || got[1].Company != "Web Fund" || got[2].Company != "Dir Fund" {
		t.Fatalf("unexpected priority order: %q, %q, %q", got[0].Company, got[1].Company, got[2].Company)
	}
}

func TestPhase3IndiaGeoAndMapsPartialRegression(t *testing.T) {
	indiaProfile := searchprofile.PresetEducationICloudEMS()
	indiaProfile.IsLegacyDefault = false
	indiaProfile.Geography.Countries = []string{"India"}
	indiaProfile.Geography.Cities = nil

	// 1. University of Bridgeport (bridgeport.edu + cylex.us.com, no Indian location) -> rejected.
	bridgeport := NewLead(Lead{
		Company:   "University Of Bridgeport",
		Website:   "https://bridgeport.edu",
		Source:    "registry:cylex",
		SourceURL: "https://cylex.us.com/company/university-of-bridgeport---mail-room-11189628.html",
	})
	if v := judgeLeadGeography(bridgeport, "Universities Higher Education India", indiaProfile); v.keep {
		t.Fatalf("expected University Of Bridgeport to be rejected for India-only search")
	}

	// 2. University of Phoenix (phoenix.edu + yellowpages.com/des-moines-ia/...) -> rejected.
	phoenix := NewLead(Lead{
		Company:   "University of Phoenix",
		Website:   "https://www.phoenix.edu",
		Source:    "registry:yellowpages",
		SourceURL: "https://yellowpages.com/des-moines-ia/mip/university-of-phoenix-des-moines-campus-473591928",
	})
	if v := judgeLeadGeography(phoenix, "Universities Higher Education India", indiaProfile); v.keep {
		t.Fatalf("expected University of Phoenix to be rejected for India-only search")
	}

	// 3. Spalding University (spalding.edu + Louisville + yellowpages.com/louisville-ky/...) -> rejected.
	spalding := NewLead(Lead{
		Company:   "Spalding University",
		Website:   "https://spalding.edu",
		City:      "Louisville",
		Source:    "registry:yellowpages",
		SourceURL: "https://yellowpages.com/louisville-ky/spalding-university",
	})
	if v := judgeLeadGeography(spalding, "Universities Higher Education India", indiaProfile); v.keep {
		t.Fatalf("expected Spalding University to be rejected for India-only search")
	}

	// 4. Indian .ac.in university found on foreign directory (even yellowpages US path) -> preserved.
	indianOnForeignDir := NewLead(Lead{
		Company:   "University of Delhi",
		Website:   "https://du.ac.in",
		Source:    "registry:yellowpages",
		SourceURL: "https://yellowpages.com/des-moines-ia/university-of-delhi",
	})
	if v := judgeLeadGeography(indianOnForeignDir, "Universities Higher Education India", indiaProfile); !v.keep {
		t.Fatalf("expected Indian .ac.in university on foreign directory to be kept, got reason=%q", v.reason)
	}

	// 5. Maps partial-result preservation: 1 city times out, other cities succeed -> partial results kept.
	j := &job{
		query:           "Universities Higher Education India",
		profile:         indiaProfile,
		r:               &Runner{Discovery: partialMapsDiscovery{}},
		strategyDetails: map[string]dict{},
	}
	leads := j.searchMapsForTrack(context.Background(), indiaProfile)
	if len(leads) != 2 {
		t.Fatalf("expected 2 partial Maps leads preserved despite Bangalore error, got %d", len(leads))
	}

	// 6. Maps all-cities-failed diagnostic: preserves cities + all_failed=true (not silently reported as empty success).
	jFail := &job{
		query:           "Universities Higher Education India",
		profile:         indiaProfile,
		r:               &Runner{Discovery: allFailMapsDiscovery{}},
		strategyDetails: map[string]dict{},
	}
	failLeads := jFail.searchMapsForTrack(context.Background(), indiaProfile)
	if len(failLeads) != 0 {
		t.Fatalf("expected 0 leads when all Maps cities fail, got %d", len(failLeads))
	}
	details := jFail.getStrategyDetails("maps")
	var hasCities, hasAllFailed bool
	for _, kv := range details {
		if kv.K == "cities" {
			hasCities = true
		}
		if kv.K == "all_failed" && kv.V == true {
			hasAllFailed = true
		}
	}
	if !hasCities || !hasAllFailed {
		t.Fatalf("expected maps details to record cities and all_failed=true, got %+v", details)
	}

	// 7. Directory-brand prefix normalization + dedup (ZaubaCorpBENNETT... -> BENNETT...).
	cleaned, _ := searchprofile.CleanEntityCandidate("ZaubaCorpBENNETT INSTITUTE OF HIGHER EDUCATION", "https://zaubacorp.com/x", "registry:zaubacorp")
	if cleaned != "BENNETT INSTITUTE OF HIGHER EDUCATION" {
		t.Fatalf("expected ZaubaCorp prefix stripped, got %q", cleaned)
	}
	l1 := NewLead(Lead{Company: "BENNETT INSTITUTE OF HIGHER EDUCATION", Website: "https://bennett.edu.in", Source: "registry:zaubacorp"})
	l2 := NewLead(Lead{Company: "ZaubaCorpBENNETT INSTITUTE OF HIGHER EDUCATION", Source: "registry:zaubacorp"})
	l1.SearchProfile = indiaProfile
	l2.SearchProfile = indiaProfile
	deduped := Dedupe([]*Lead{l1, l2}, DedupThreshold)
	if len(deduped) != 1 {
		t.Fatalf("expected prefixed and non-prefixed Bennett Institute to deduplicate to 1, got %d", len(deduped))
	}

	// 8. P0.1: SegmentWebQueriesForProfile generates generic educational .ac.in/.edu.in queries without product hardcoding.
	segQs := SegmentWebQueriesForProfile(indiaProfile, 4)
	if len(segQs) == 0 {
		t.Fatal("expected segment-aware web queries for educational institution profile")
	}
	if gotInv := SegmentWebQueriesForProfile(&searchprofile.SearchProfile{Objective: searchprofile.ObjectiveInvestors}, 4); len(gotInv) != 0 {
		t.Fatalf("expected nil segment queries for investor profile, got %v", gotInv)
	}

	// 9. P1.2: strategy_metrics tracks unique/duplicate attribution without double-counting.
	jm := &job{}
	jm.strategyMetric("web").RawResults = 1
	jm.strategyMetric("registry_sources").RawResults = 1
	lWeb := NewLead(Lead{Company: "Nirma University", Website: "https://nirmauni.ac.in", SourceStrategy: "web"})
	lReg := NewLead(Lead{Company: "Nirma University", SourceStrategy: "registry_sources"})
	u := Dedupe([]*Lead{lWeb, lReg}, DedupThreshold)
	keptSet := map[*Lead]bool{}
	for _, x := range u {
		keptSet[x] = true
		jm.strategyMetric(x.SourceStrategy).UniqueCandidates++
		jm.strategyMetric(x.SourceStrategy).NewUniqueYield++
	}
	for _, x := range []*Lead{lWeb, lReg} {
		if !keptSet[x] {
			jm.strategyMetric(x.SourceStrategy).InBatchDuplicates++
		}
	}
	if jm.strategyMetric("web").NewUniqueYield != 1 || jm.strategyMetric("registry_sources").InBatchDuplicates != 1 || jm.strategyMetric("registry_sources").NewUniqueYield != 0 {
		t.Fatalf("unexpected strategy metrics: web=%+v reg=%+v", jm.strategyMetric("web"), jm.strategyMetric("registry_sources"))
	}
}

type allFailMapsDiscovery struct{}

func (allFailMapsDiscovery) Maps(context.Context, string, string, int) ([]scrapers.Place, error) {
	return nil, errors.New("browser timeout")
}
func (allFailMapsDiscovery) DecisionMakers(context.Context, string, int) ([]scrapers.Person, error) {
	return nil, nil
}

type partialMapsDiscovery struct{}

func (partialMapsDiscovery) Maps(_ context.Context, _, city string, _ int) ([]scrapers.Place, error) {
	if city == "Bangalore" {
		return nil, errors.New("context deadline exceeded")
	}
	if city == "Delhi" || city == "Mumbai" {
		return []scrapers.Place{{Company: city + " University", Website: "https://" + city + ".ac.in", City: city, Source: "maps"}}, nil
	}
	return nil, nil
}
func (partialMapsDiscovery) DecisionMakers(context.Context, string, int) ([]scrapers.Person, error) {
	return nil, nil
}

func TestIssueABMapsNormalizationAndForeignOrgClassification(t *testing.T) {
	// Issue B: Promotional suffix stripped + raw_source_name preserved + deduped cleanly.
	pEdu := searchprofile.PresetB2BSaaSCustomers()
	pEdu.IsLegacyDefault = false
	pEdu.Geography.Countries = []string{"India"}
	pEdu.ICPCriteria.EntityMode = searchprofile.EntityEducationalInstitution

	lPromo := NewLead(Lead{Company: "REVA University offers 100+ programmes", Website: "https://reva.edu.in", City: "Bangalore", Source: "google_maps"})
	if ok, reason := validateProfileEntityAndContacts(lPromo, pEdu, false); !ok {
		t.Fatalf("expected REVA lead valid, got %s", reason)
	}
	if lPromo.Company != "REVA University" {
		t.Fatalf("expected normalized Company 'REVA University', got %q", lPromo.Company)
	}
	prov := parseFieldProvenance(lPromo.FieldProvenance)
	if prov["raw_source_name"] != "REVA University offers 100+ programmes" {
		t.Fatalf("expected raw_source_name preserved, got %#v", prov["raw_source_name"])
	}
	lPlain := NewLead(Lead{Company: "REVA University", Website: "https://reva.edu.in", City: "Bangalore", Source: "web_search"})
	if u := Dedupe([]*Lead{lPromo, lPlain}, DedupThreshold); len(u) != 1 {
		t.Fatalf("expected normalized REVA leads to dedupe to 1, got %d", len(u))
	}

	// Issue A: Foreign representative office vs domain-only vs Indian campus of foreign org vs Indian HQ.
	lRep := NewLead(Lead{
		Company:     "IE University - India & South Asia Office",
		Website:     "https://www.ie.edu",
		City:        "Mumbai",
		Description: "Admissions and regional office in Mumbai for IE University Spain.",
		Source:      "google_maps",
	})
	if scope, _ := ClassifyIndiaGeoEntityScope(lRep); scope != "foreign_rep_office" {
		t.Fatalf("expected foreign_rep_office, got %q", scope)
	}
	if v := judgeProfileGeography(lRep, pEdu); v.keep || v.reason != "foreign_rep_office" {
		t.Fatalf("expected foreign_rep_office rejection, got %+v", v)
	}

	// Domain alone must NOT classify as foreign_rep_office.
	lDomOnly := NewLead(Lead{Company: "Example Global Institute", Website: "https://example.edu", City: "Mumbai", Source: "google_maps"})
	if scope, _ := ClassifyIndiaGeoEntityScope(lDomOnly); scope == "foreign_rep_office" {
		t.Fatalf("must not classify foreign_rep_office from domain alone")
	}

	// Genuine Indian campus of a foreign institution must NOT be rejected.
	lCampus := NewLead(Lead{
		Company:     "University of Southampton Delhi Campus",
		Website:     "https://www.southampton.ac.uk",
		City:        "Delhi",
		Description: "UGC recognized India campus offering degree programmes in Delhi NCR.",
		Source:      "google_maps",
	})
	if scope, _ := ClassifyIndiaGeoEntityScope(lCampus); scope != "indian_campus_foreign_org" {
		t.Fatalf("expected indian_campus_foreign_org, got %q", scope)
	}
	if v := judgeProfileGeography(lCampus, pEdu); !v.keep {
		t.Fatalf("expected genuine Indian campus to be kept, got %+v", v)
	}

	// Indian-headquartered institution.
	lIndian := NewLead(Lead{Company: "Indian Institute of Technology Bombay", Website: "https://www.iitb.ac.in", City: "Mumbai", Source: "google_maps"})
	if scope, _ := ClassifyIndiaGeoEntityScope(lIndian); scope != "indian_hq" {
		t.Fatalf("expected indian_hq, got %q", scope)
	}

	// Investor discovery must NOT reject India offices of global funds as foreign_rep_office.
	pInv := searchprofile.PresetStartupInvestors()
	pInv.IsLegacyDefault = false
	pInv.Geography.Countries = []string{"India"}
	lInvOffice := NewLead(Lead{
		Company: "Sequoia Capital India Office",
		Website: "https://www.sequoiacap.com",
		City:    "Mumbai",
		Source:  "web_search",
	})
	if v := judgeProfileGeography(lInvOffice, pInv); !v.keep {
		t.Fatalf("expected investor office lead to be kept, got %+v", v)
	}
}
