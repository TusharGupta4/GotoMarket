package searchprofile

import "testing"

func TestClassifyCustomerERPVendor(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization("EduERP Solutions", "https://eduerp.example",
		"We build campus ERP software for schools and colleges", "", p)
	if oc.Class != ClassCompetitorVendor {
		t.Fatalf("class=%s rationale=%s", oc.Class, oc.Rationale)
	}
	if !ClassBlocksQualification(oc.Class, "customer") {
		t.Fatal("ERP vendor must block customer qualification")
	}
}

func TestClassifyCustomerTimetableSoftware(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization("TimeTable Pro", "https://timetablepro.example",
		"Automatic school timetable software and class timetable generator", "", p)
	if oc.Class != ClassCompetitorVendor {
		t.Fatalf("class=%s", oc.Class)
	}
}

func TestClassifyCustomerRailwayTimetable(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization("Indian Rail Enquiry", "https://traintime.example",
		"Railway timetable and PNR status train schedule", "", p)
	if oc.Class != ClassIrrelevant {
		t.Fatalf("class=%s", oc.Class)
	}
}

func TestClassifyCustomerGovernmentDirectory(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization("Ministry of Education", "https://education.gov.in",
		"Government of India department of education", "", p)
	if oc.Class != ClassGovernmentBody {
		t.Fatalf("class=%s", oc.Class)
	}
}

func TestClassifyCustomerGenericSoftwareFalsePositive(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers, ICPCriteria: ICPCriteria{Keywords: []string{"software"}}}
	oc := ClassifyOrganization("Acme Manufacturing Pvt Ltd", "https://acmemfg.example",
		"Industrial manufacturing company with software tools on the shop floor", "", p)
	// Must not classify as competitor_vendor from a single generic "software" mention alone.
	// Legal-form alone is also not buyer evidence → unknown is acceptable.
	if oc.Class == ClassCompetitorVendor {
		t.Fatalf("generic software keyword must not force vendor class: %+v", oc)
	}
	if oc.Class == ClassPotentialCustomer {
		t.Fatalf("Pvt Ltd alone must not count as buyer self-identity: %+v", oc)
	}
}

func TestClassifyVendorAudienceNotBuyer(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization("UniCoreOS", "https://unicoreos.example",
		"Campus ERP software for universities and colleges. Book a demo. Pricing plans.", "", p)
	if oc.Class != ClassCompetitorVendor {
		t.Fatalf("vendor selling to universities must be competitor_vendor, got %s (%s)", oc.Class, oc.Rationale)
	}
}

func TestClassifyVendorBrandWithInstitutionToken(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization("SchoolSoft", "https://schoolsoft.example",
		"We build campus ERP software for schools and colleges", "", p)
	if oc.Class != ClassCompetitorVendor {
		t.Fatalf("vendor brand containing 'School' must not be potential_customer, got %s (%s)", oc.Class, oc.Rationale)
	}
}

func TestClassifyEDGARIssuerNotInvestor(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveInvestors, ICPCriteria: ICPCriteria{EntityMode: EntityInvestor}}
	oc := ClassifyOrganization("Acme Robotics Inc", "https://www.sec.gov/Archives/edgar/data/1/formd.htm",
		"SEC Form D issuer raising capital (not an investor fund)", "https://www.sec.gov/Archives/edgar/data/1/formd.htm", p)
	if oc.Class != ClassPortfolioCompany {
		t.Fatalf("Form D issuer must be portfolio_company (non-investable), got %s (%s)", oc.Class, oc.Rationale)
	}
}

func TestClassifyCollegeSelfIdentity(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization("Apex Institute of Technology", "https://apexinstitute.example",
		"Autonomous engineering college in India", "", p)
	if oc.Class != ClassPotentialCustomer {
		t.Fatalf("college self-identity must be potential_customer, got %s", oc.Class)
	}
}

func TestClassifyAmbiguousEducationStaysUnknown(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization("Horizon Group", "https://horizongroup.example",
		"Working across education and technology", "", p)
	if oc.Class != ClassUnknown {
		t.Fatalf("ambiguous education org must stay unknown, got %s", oc.Class)
	}
	if ClassBlocksQualification(oc.Class, "customer") {
		t.Fatal("unknown must not auto-reject")
	}
}

func TestClassifyInvestorDirectory(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveInvestors, ICPCriteria: ICPCriteria{EntityMode: EntityInvestor}}
	oc := ClassifyOrganization("Indian VCs Directory", "https://indianvcs.example",
		"List of investors and investor database of top VC firms in India", "", p)
	if oc.Class != ClassInvestorDirectory {
		t.Fatalf("class=%s", oc.Class)
	}
}

func TestClassifyFundingTracker(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveInvestors, ICPCriteria: ICPCriteria{EntityMode: EntityInvestor}}
	oc := ClassifyOrganization("Startup Funding Daily", "https://fundingnews.example",
		"Funding tracker: Acme raises $10M Series A funding round", "", p)
	if oc.Class != ClassFundingTracker {
		t.Fatalf("class=%s rationale=%s", oc.Class, oc.Rationale)
	}
}

func TestClassifyAmbitionBoxNoise(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveInvestors, ICPCriteria: ICPCriteria{EntityMode: EntityInvestor}}
	oc := ClassifyOrganization("Sequoia Culture Salary", "https://www.ambitionbox.com/overview/sequoia",
		"AmbitionBox reviews work culture salary interview questions", "https://www.ambitionbox.com/overview/sequoia", p)
	if oc.Class != ClassInvestorDirectory && oc.Class != ClassIrrelevant && oc.Class != ClassDirectory {
		t.Fatalf("ambitionbox noise class=%s", oc.Class)
	}
}

func TestClassifyGenuineEdTechVC(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveInvestors, ICPCriteria: ICPCriteria{EntityMode: EntityInvestor}}
	oc := ClassifyOrganization("LearnCapital Ventures", "https://learncapital.vc",
		"Seed stage venture capital fund investing in EdTech and SaaS", "", p)
	if oc.Class != ClassGenuineVC {
		t.Fatalf("class=%s rationale=%s", oc.Class, oc.Rationale)
	}
	if !IsInvestableClass(oc.Class) {
		t.Fatal("genuine VC must be investable")
	}
}

func TestClassifyGenericVCKeywordsInsufficient(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveInvestors, ICPCriteria: ICPCriteria{EntityMode: EntityInvestor}}
	oc := ClassifyOrganization("Bright Future Labs", "https://brightfuturelabs.example",
		"We love venture capital funds angels and seed investors in our ecosystem", "", p)
	if oc.Class != ClassUnknown {
		t.Fatalf("generic VC density alone must stay unknown, got %s (%s)", oc.Class, oc.Rationale)
	}
}

func TestClassifyPortfolioCompany(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveInvestors, ICPCriteria: ICPCriteria{EntityMode: EntityInvestor}}
	oc := ClassifyOrganization("WidgetAI", "https://widgetai.example",
		"We raised our Series A and are a portfolio company backed by top VCs", "", p)
	if oc.Class != ClassPortfolioCompany {
		t.Fatalf("class=%s", oc.Class)
	}
}

func TestClassifyUniversityViaListingWithCanonicalDomain(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers, ICPCriteria: ICPCriteria{EntityMode: EntityEducationalInstitution}}
	// Discovered on AmbitionBox, but independently verified official academic website.
	oc := ClassifyOrganization(
		"ABC University",
		"https://www.abcuniversity.ac.in",
		"A private university offering undergraduate and postgraduate programmes",
		"https://www.ambitionbox.com/overview/abc-university",
		p,
	)
	if oc.Class == ClassDirectory || oc.Class == ClassInvestorDirectory {
		t.Fatalf("verified university must not be directory because of AmbitionBox source: %+v", oc)
	}
	if oc.Class != ClassPotentialCustomer {
		t.Fatalf("university self-identity with canonical site want potential_customer, got %s (%s)", oc.Class, oc.Rationale)
	}
}

func TestClassifyPureListingWithoutOfficialWebsite(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization(
		"ABC University",
		"",
		"Culture, salary reviews on AmbitionBox",
		"https://www.ambitionbox.com/overview/abc-university",
		p,
	)
	if oc.Class != ClassDirectory {
		t.Fatalf("pure listing without official website must stay directory, got %s (%s)", oc.Class, oc.Rationale)
	}
}

func TestClassifyListingWebsiteIsDirectory(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization(
		"Top Colleges List",
		"https://www.ambitionbox.com/overview/colleges",
		"AmbitionBox reviews work culture",
		"https://www.ambitionbox.com/overview/colleges",
		p,
	)
	if oc.Class != ClassDirectory {
		t.Fatalf("listing domain as website must be directory, got %s", oc.Class)
	}
}

func TestClassifyUniversityInternalERPNotVendor(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization(
		"Northern State University",
		"https://www.nsu.ac.in",
		"Students access courses through our ERP portal. Using our campus management system for attendance.",
		"",
		p,
	)
	if oc.Class == ClassCompetitorVendor {
		t.Fatalf("university mentioning internal ERP must not be vendor: %+v", oc)
	}
	if oc.Class != ClassPotentialCustomer {
		t.Fatalf("want potential_customer, got %s (%s)", oc.Class, oc.Rationale)
	}
}

func TestClassifyCampusERPVendor(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization(
		"CampusFlow Soft",
		"https://campusflow.example",
		"Campus ERP and academic scheduling software for universities. Book a demo. Pricing plans.",
		"",
		p,
	)
	if oc.Class != ClassCompetitorVendor {
		t.Fatalf("campus ERP vendor want competitor_vendor, got %s (%s)", oc.Class, oc.Rationale)
	}
}

func TestClassifyAcademicSchedulingVendor(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization(
		"ScheduleWare",
		"https://scheduleware.example",
		"Academic scheduling software and automatic school timetable generator. Free trial available.",
		"",
		p,
	)
	if oc.Class != ClassCompetitorVendor {
		t.Fatalf("timetable/scheduling vendor want competitor_vendor, got %s", oc.Class)
	}
}

func TestCleanAndClassifyInstitutionWithoutOfficialWebsite(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}

	clean, _ := CleanEntityCandidate("Karpagam Academy of Higher Education Company Profile", "https://tofler.in/karpagam", "registry:tofler")
	if clean != "Karpagam Academy of Higher Education" {
		t.Fatalf("CleanEntityCandidate = %q, want %q", clean, "Karpagam Academy of Higher Education")
	}

	for _, tc := range []struct {
		name string
		src  string
	}{
		{"Narula Institute of Technology", "https://www.linkedin.com/company/narula-institute-of-technology"},
		{"UNIVERSITY OF DELHI", "https://indeed.com/cmp/University-of-Delhi"},
		{clean, "https://tofler.in/karpagam"},
	} {
		oc := ClassifyOrganization(tc.name, "", "", tc.src, p)
		if oc.Class != ClassPotentialCustomer {
			t.Fatalf("ClassifyOrganization(%q, src=%q) = %s (%s), want potential_customer", tc.name, tc.src, oc.Class, oc.Rationale)
		}
	}
}

func TestClassifyStateUniversityOnGovInDomain(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	oc := ClassifyOrganization(
		"Dr. B.R. Ambedkar University Delhi",
		"https://aud.delhi.gov.in",
		"State university established by the Government of NCT of Delhi.",
		"https://aud.delhi.gov.in",
		p,
	)
	if oc.Class != ClassPotentialCustomer {
		t.Fatalf("state university on .gov.in got %s (%s), want potential_customer", oc.Class, oc.Rationale)
	}
	gov := ClassifyOrganization(
		"Ministry of Education",
		"https://education.gov.in",
		"Government of India ministry.",
		"https://education.gov.in",
		p,
	)
	if gov.Class != ClassGovernmentBody {
		t.Fatalf("ministry on .gov.in got %s, want government_body", gov.Class)
	}
}
