package collect

import (
	"context"
	"slices"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadscore"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestStateLevelGeoRelevanceScenarios(t *testing.T) {
	ctx := context.Background()
	lg := newFakeLedger(-1)

	wbProfile := searchprofile.Resolve(ctx, "Private universities and deemed universities in West Bengal", nil, nil)
	mhProfile := searchprofile.Resolve(ctx, "Universities in Maharashtra", nil, nil)
	kaProfile := searchprofile.Resolve(ctx, "Universities in Karnataka", nil, nil)
	inProfile := searchprofile.Resolve(ctx, "Private universities in India", nil, nil)

	// A. Private universities in West Bengal: excludes Bengaluru, Hyderabad, Pune; keeps WB, unknown, and outside-HQ with WB campus.
	wbJob := &job{
		id:      "wb-1",
		query:   "Private universities and deemed universities in West Bengal",
		profile: wbProfile,
		ledger:  lg,
		store:   &fakeStore{},
	}
	wbLeads := []*Lead{
		{Company: "Brainware University", Website: "https://brainwareuniversity.org.in", City: "Kolkata", State: "West Bengal"},
		{Company: "Mount Carmel (Deemed to be University)", Website: "https://mccblr.edu.in", Description: "Located in Bengaluru, Karnataka."},
		{Company: "Deemed University Hyderabad", Website: "https://mrvv.edu.in", Description: "Hyderabad, Telangana."},
		{Company: "Symbiosis University", Website: "https://siu.edu.in", City: "Pune", State: "Maharashtra"},
		// E. Unknown institution location must not be automatically discarded.
		{Company: "Apex Institute of Higher Studies", Website: "https://apexstudies.edu.in"},
		// F. University headquartered outside WB but with a verified campus in WB.
		{Company: "Global Tech University", Website: "https://gtu.edu.in", Description: "Headquartered in Bangalore, Karnataka, with a verified campus in Kolkata, West Bengal."},
	}
	keptWB, err := wbJob.geoStage(ctx, wbLeads)
	if err != nil {
		t.Fatal(err)
	}
	var keptNames []string
	for _, l := range keptWB {
		keptNames = append(keptNames, l.Company)
	}
	if len(keptWB) != 3 ||
		!slices.Contains(keptNames, "Brainware University") ||
		!slices.Contains(keptNames, "Apex Institute of Higher Studies") ||
		!slices.Contains(keptNames, "Global Tech University") {
		t.Fatalf("West Bengal geoStage kept unexpected leads: %v", keptNames)
	}

	// B. Universities in Maharashtra.
	mhJob := &job{id: "mh-1", query: "Universities in Maharashtra", profile: mhProfile, ledger: lg, store: &fakeStore{}}
	keptMH, err := mhJob.geoStage(ctx, []*Lead{
		{Company: "MIT World Peace University", Website: "https://mitwpu.edu.in", City: "Pune"},
		{Company: "Brainware University", Website: "https://brainwareuniversity.org.in", City: "Kolkata"},
	})
	if err != nil || len(keptMH) != 1 || keptMH[0].Company != "MIT World Peace University" {
		t.Fatalf("Maharashtra geoStage failed: %+v err=%v", keptMH, err)
	}

	// C. Universities in Karnataka.
	kaJob := &job{id: "ka-1", query: "Universities in Karnataka", profile: kaProfile, ledger: lg, store: &fakeStore{}}
	keptKA, err := kaJob.geoStage(ctx, []*Lead{
		{Company: "RV University", Website: "https://rvu.edu.in", City: "Bengaluru"},
		{Company: "Symbiosis Pune", Website: "https://siu.edu.in", City: "Pune"},
	})
	if err != nil || len(keptKA) != 1 || keptKA[0].Company != "RV University" {
		t.Fatalf("Karnataka geoStage failed: %+v err=%v", keptKA, err)
	}

	// D. India-wide university discovery remains unaffected.
	inJob := &job{id: "in-1", query: "Private universities in India", profile: inProfile, ledger: lg, store: &fakeStore{}}
	keptIN, err := inJob.geoStage(ctx, wbLeads)
	if err != nil || len(keptIN) != len(wbLeads) {
		t.Fatalf("India-wide geoStage should keep all Indian leads, got %d/%d err=%v", len(keptIN), len(wbLeads), err)
	}

	// Post-enrichment validation drops out-of-state institutions once enrichment reveals their location.
	enriched := []*Lead{
		{Company: "Unknown Before Enrich", Website: "https://unknown-univ.edu.in", Description: "Campus in Hyderabad, Telangana."},
		{Company: "Siliguri Institute", Website: "https://sittechno.edu.in", Description: "Engineering college in Siliguri, West Bengal."},
	}
	postKept, err := wbJob.postEnrichGeoStage(ctx, enriched)
	if err != nil || len(postKept) != 1 || postKept[0].Company != "Siliguri Institute" {
		t.Fatalf("postEnrichGeoStage failed: %+v err=%v", postKept, err)
	}
}

func TestStateQueryGenerationUsesStateAndMajorCities(t *testing.T) {
	ctx := context.Background()
	wbProfile := searchprofile.Resolve(ctx, "Private universities and deemed universities in West Bengal", nil, nil)
	city, loc, reg := trackGeoContext(wbProfile, wbProfile.RawPrompt)
	if city != "" || loc != "West Bengal" || reg != "india" {
		t.Fatalf("expected trackGeoContext loc='West Bengal', got city=%q loc=%q reg=%q", city, loc, reg)
	}
}

func TestMaharashtraLocationAttributionAndQualification(t *testing.T) {
	ctx := context.Background()
	lg := newFakeLedger(-1)
	mhProfile := searchprofile.Resolve(ctx, "Private universities and deemed universities in Maharashtra", nil, nil)

	// 1. Registry search must NEVER stamp searched state/city onto entity City.
	sulekhaDom := "sulekha.com"
	fakeSearch := &profMockWeb{
		searches: func(q string) []leadweb.Hit {
			return []leadweb.Hit{
				{Title: "Nirma University in Gota, Ahmedabad-382481", Href: "https://www.sulekha.com/nirma-university", Body: "Nirma University is located in Ahmedabad, Gujarat."},
				{Title: "Poornima University", Href: "https://www.sulekha.com/poornima-university", Body: "Poornima University in Jaipur, Rajasthan."},
				{Title: "Manipal Academy of Higher Education", Href: "https://www.sulekha.com/manipal-university", Body: "Located in Manipal, Karnataka."},
				{Title: "DY Patil International University", Href: "https://www.sulekha.com/dy-patil-international-university", Body: "Private university offering engineering degrees in Akurdi, Pune, Maharashtra."},
				{Title: "Unknown Location University", Href: "https://www.sulekha.com/unknown-location-university", Body: "Private university offering engineering degrees."},
				{Title: "Amity University", Href: "https://www.sulekha.com/amity-university", Body: "Private university headquartered in Noida, Uttar Pradesh with a verified campus in Navi Mumbai, Maharashtra."},
			}
		},
	}
	j := &job{
		id:      "mh-reg-1",
		query:   "Private universities and deemed universities in Maharashtra",
		profile: mhProfile,
		ledger:  lg,
		store:   &fakeStore{},
		r:       &Runner{Web: fakeSearch, Sleep: noSleep, Knobs: DefaultKnobs()},
	}
	src := Source{
		Name:           "sulekha",
		Label:          "Sulekha",
		SiteDomain:     &sulekhaDom,
		Enabled:        true,
		QueryTemplates: []string{`"{q}" {city}`},
	}
	discovered := j.searchSourceForTrack(ctx, src, "", mhProfile)
	if len(discovered) != 6 {
		t.Fatalf("expected 6 discovered leads, got %d (queries=%v)", len(discovered), fakeSearch.queries)
	}
	for _, l := range discovered {
		if l.City == "Maharashtra" || l.State == "Maharashtra" {
			t.Fatalf("registry scraper stamped searched state onto entity %q: city=%q state=%q", l.Company, l.City, l.State)
		}
		l.FieldProvenance = `{"website_verified":true,"org_class":"potential_customer"}`
	}
	if len(mhProfile.TargetIndustries) == 0 {
		mhProfile.TargetIndustries = []string{"Higher Education"}
	}

	// 2. geoStage must reject Nirma (Gujarat), Poornima (Rajasthan), Manipal (Karnataka),
	//    and keep DY Patil (confirmed_in_state), Amity (confirmed_in_state via Navi Mumbai campus), and Unknown (unknown).
	kept, err := j.geoStage(ctx, discovered)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*Lead{}
	for _, l := range kept {
		byName[l.Company] = l
	}
	for _, rejected := range []string{"Nirma University in Gota, Ahmedabad-382481", "Poornima University", "Manipal Academy of Higher Education"} {
		if _, ok := byName[rejected]; ok {
			t.Fatalf("expected out-of-state %q to be rejected by geoStage", rejected)
		}
	}
	if len(kept) != 3 {
		t.Fatalf("expected 3 kept leads, got %d (%v)", len(kept), byName)
	}

	// 3. Qualification distinguishes confirmed in-state (StateQualified) vs unknown-location (StatePartiallyQualified).
	checkQual := func(l *Lead, wantState leadscore.QualificationState, wantGeo leadscore.CriterionStatus) {
		t.Helper()
		ml := leadscore.MapLead{
			"company":          l.Company,
			"website":          l.Website,
			"city":             l.City,
			"state":            l.State,
			"address":          l.Address,
			"description":      l.Description,
			"field_provenance": l.FieldProvenance,
		}
		qa := leadscore.EvaluateQualificationState(ml, mhProfile, 80)
		if qa.State != wantState || qa.CriteriaStatus["geography"] != wantGeo {
			t.Fatalf("%s: got state=%s geo=%s, want state=%s geo=%s", l.Company, qa.State, qa.CriteriaStatus["geography"], wantState, wantGeo)
		}
	}
	checkQual(byName["DY Patil International University"], leadscore.StateQualified, leadscore.CriterionVerified)
	checkQual(byName["Amity University"], leadscore.StateQualified, leadscore.CriterionVerified)
	checkQual(byName["Unknown Location University"], leadscore.StatePartiallyQualified, leadscore.CriterionUnknown)
}
