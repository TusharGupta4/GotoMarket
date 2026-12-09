package collect

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestRenderQueryTemplateAndExpandNoRawPlaceholders(t *testing.T) {
	cust := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveCustomers,
		DiscoveryMode:    "autonomous",
		ConciseQuery:     "logistics software",
		TargetTypes:      []string{"3PL operators"},
		TargetIndustries: []string{"Supply Chain"},
		Geography:        searchprofile.GeographyConfig{Cities: []string{"Mumbai"}, Countries: []string{"India"}},
		SourcePreferences: searchprofile.SourcePreferences{
			QueryTemplates: []string{"{segment} {industry} {city}", "{segment} in {city}"},
		},
	}
	qs := ExpandQueryForProfile("logistics software", cust)
	if len(qs) < 2 {
		t.Fatalf("expected expanded queries, got %v", qs)
	}
	for _, q := range qs {
		if strings.Contains(q, "{") || strings.Contains(q, "}") {
			t.Fatalf("unreplaced template placeholder in %q", q)
		}
	}
	if !strings.Contains(strings.Join(qs, " | "), "3PL operators Supply Chain Mumbai") {
		t.Fatalf("expected substituted segment/industry/city in %v", qs)
	}

	inv := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		DiscoveryMode:    "autonomous",
		TargetTypes:      []string{searchprofile.TargetRoleInvestor},
		TargetIndustries: []string{"Fintech"},
		InvestmentStage:  []string{"Series A"},
		Geography:        searchprofile.GeographyConfig{Cities: []string{"Bangalore"}},
		SourcePreferences: searchprofile.SourcePreferences{
			QueryTemplates: []string{"venture capital {sector} {stage} {city}"},
		},
	}
	invQs := ExpandQueryForProfile("fintech investors", inv)
	joined := strings.Join(invQs, " | ")
	if strings.Contains(joined, "{") || !strings.Contains(joined, "venture capital Fintech Series A Bangalore") {
		t.Fatalf("investor template substitution failed: %v", invQs)
	}
}

type dirStubWeb struct {
	hits    []leadweb.Hit
	pages   map[string]string
	fetched []string
}

func (d *dirStubWeb) Search(_ context.Context, _ string, _ int) []leadweb.Hit {
	return d.hits
}
func (d *dirStubWeb) Fetch(_ context.Context, rawURL string, _ int, _ time.Duration) (string, bool) {
	d.fetched = append(d.fetched, rawURL)
	p, ok := d.pages[rawURL]
	return p, ok
}

func TestSearchDirectoriesForTrackReachesDirectoryHostsInNonLegacyMode(t *testing.T) {
	track := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveCustomers,
		ConciseQuery:     "logistics SaaS",
		TargetTypes:      []string{"fleet operators"},
		TargetIndustries: []string{"Logistics"},
		Geography:        searchprofile.GeographyConfig{Cities: []string{"Pune"}},
		SourcePreferences: searchprofile.SourcePreferences{
			QueryTemplates: []string{"{segment} {city}"},
		},
	}
	dirURL := "https://clutch.co/logistics/pune"
	html := `<html><body><div class="provider-row"><h3 class="company_info"><a>Acme Logistics</a></h3><a class="website-link__item" href="https://acmelogistics.in">Visit</a></div></body></html>`
	w := &dirStubWeb{
		hits:  []leadweb.Hit{{Title: "Top Logistics Companies", Href: dirURL}},
		pages: map[string]string{dirURL: html},
	}
	j := &job{
		query:   "logistics SaaS",
		profile: track,
		r:       &Runner{Web: w},
	}
	leads := j.searchDirectoriesForTrack(context.Background(), track)
	if len(w.fetched) == 0 || w.fetched[0] != dirURL {
		t.Fatalf("expected directoryHosts URL %q to be fetched in non-legacy mode, fetched=%v (leads=%d)", dirURL, w.fetched, len(leads))
	}
}

func TestRegistrySourceAllowedForTrack(t *testing.T) {
	edu := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveCustomers,
		TargetEntityKind: searchprofile.EntityEducationalInstitution,
	}
	if registrySourceAllowedForTrack(Source{Name: "crunchbase", Category: "startup"}, edu) {
		t.Fatal("edu mode must exclude startup registry crunchbase")
	}
	if registrySourceAllowedForTrack(Source{Name: "yellowpages_in", Category: "directory"}, edu) {
		t.Fatal("edu mode must exclude yellowpages_in")
	}
	if !registrySourceAllowedForTrack(Source{Name: "mca", Category: "government"}, edu) {
		t.Fatal("edu mode should keep government registries")
	}

	inv := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		TargetTypes:      []string{searchprofile.TargetRoleInvestor},
		TargetEntityKind: searchprofile.EntityInvestor,
	}
	if !registrySourceAllowedForTrack(Source{Name: "crunchbase", Category: "startup"}, inv) {
		t.Fatal("investor mode should allow crunchbase")
	}
	if registrySourceAllowedForTrack(Source{Name: "justdial", Category: "directory"}, inv) {
		t.Fatal("investor mode must exclude local SME directory justdial")
	}
	if registrySourceAllowedForTrack(Source{Name: "upwork", Category: "freelance"}, inv) {
		t.Fatal("investor mode must exclude freelance category")
	}

	saas := &searchprofile.SearchProfile{
		Objective: searchprofile.ObjectiveCustomers,
	}
	if !registrySourceAllowedForTrack(Source{Name: "g2", Category: "saas_directory"}, saas) {
		t.Fatal("generic B2B SaaS mode should keep saas_directory")
	}
}

func TestSamePhoneDigitsRespectsSTDVsMobile(t *testing.T) {
	if !samePhoneDigits("080-22932004", "+91-80-22932004") {
		t.Fatal("expected 080 STD landline and +91-80 landline to match")
	}
	if samePhoneDigits("080-22932004", "8022932004") {
		t.Fatal("080 STD landline must not collide with bare 10-digit mobile")
	}
}

func TestDedupeMergesSecondaryContactsAndPreservesBetterPrimary(t *testing.T) {
	prof := &searchprofile.SearchProfile{}
	a := NewLead(Lead{
		Company:         "REVA University",
		Website:         "https://www.reva.edu.in",
		Email:           "admissions@reva.edu.in",
		EmailProvider:   "official_website",
		Phone:           "080-46966966",
		PhoneProvider:   "official_website",
		FieldProvenance: `{"email_verified_on_site":true,"phone_verified_on_site":true}`,
		SearchProfile:   prof,
	})
	b := NewLead(Lead{
		Company:         "REVA University offers 100+ programmes",
		Website:         "https://www.reva.edu.in",
		Email:           "info@reva.edu.in",
		EmailProvider:   "directory_unverified",
		Phone:           "+91-9845012345",
		SecondaryEmails: "coe@reva.edu.in",
		FieldProvenance: `{"raw_source_name":"REVA University offers 100+ programmes"}`,
		SearchProfile:   prof,
	})
	out := Dedupe([]*Lead{a, b}, DedupThreshold)
	if len(out) != 1 {
		t.Fatalf("expected 1 deduped lead, got %d", len(out))
	}
	got := out[0]
	if got.Email != "admissions@reva.edu.in" {
		t.Fatalf("verified primary email overwritten: %q", got.Email)
	}
	if !strings.Contains(got.SecondaryEmails, "info@reva.edu.in") || !strings.Contains(got.SecondaryEmails, "coe@reva.edu.in") {
		t.Fatalf("expected secondary emails merged, got %q", got.SecondaryEmails)
	}
	if got.Phone != "080-46966966" || !strings.Contains(got.SecondaryPhones, "+91-9845012345") {
		t.Fatalf("expected primary phone preserved and secondary phone merged, phone=%q secondary=%q", got.Phone, got.SecondaryPhones)
	}
	prov := parseFieldProvenance(got.FieldProvenance)
	if prov["raw_source_name"] != "REVA University offers 100+ programmes" {
		t.Fatalf("expected raw_source_name provenance preserved, got %v", prov["raw_source_name"])
	}
}

func TestScanSiteRecordsPerContactSourceAndMethod(t *testing.T) {
	site := "https://example.edu.in"
	pages := map[string]string{
		"https://example.edu.in":         `<html><body><a href="mailto:info@example.edu.in">Email</a></body></html>`,
		"https://example.edu.in/contact": `<html><body><p>Call us at 022-25580854</p><a href="mailto:coe@example.edu.in">CoE</a></body></html>`,
	}
	sc := leadweb.ScanSite(site, func(u string) (string, bool) {
		p, ok := pages[u]
		return p, ok
	})
	if len(sc.EmailProvenance) < 2 || len(sc.PhoneProvenance) < 1 {
		t.Fatalf("expected per-contact provenance, emails=%+v phones=%+v", sc.EmailProvenance, sc.PhoneProvenance)
	}
	l := NewLead(Lead{Company: "Example Univ", Website: site})
	recordContactProvenance(l, "emails", sc.EmailProvenance...)
	recordContactProvenance(l, "phones", sc.PhoneProvenance...)
	prov := parseFieldProvenance(l.FieldProvenance)
	cp, _ := prov["contact_provenance"].(map[string]any)
	emailsMap, _ := cp["emails"].(map[string]any)
	coe, _ := emailsMap["coe@example.edu.in"].(map[string]any)
	if coe["source_url"] != "https://example.edu.in/contact" || coe["method"] != "mailto_link" {
		t.Fatalf("unexpected coe provenance: %+v", coe)
	}
	phonesMap, _ := cp["phones"].(map[string]any)
	ph, _ := phonesMap["022-25580854"].(map[string]any)
	if ph["source_url"] != "https://example.edu.in/contact" || ph["method"] != "text_regex" {
		t.Fatalf("unexpected phone provenance: %+v", ph)
	}
}

func TestShouldNeedsReviewWebsiteAcrossTLDs(t *testing.T) {
	prof := searchprofile.PresetEducationICloudEMS()
	prof.IsLegacyDefault = false

	// 1. Credible institution on .com TLD with supporting head & edu page evidence -> needs_review=true.
	comLead := &Lead{Company: "Sophia College For Women", Website: "https://sophiacollegemumbai.com", City: "Mumbai"}
	comID := leadweb.PageIdentity{Title: "Sophia College Mumbai | Official Portal", Description: "Admissions and academics in Mumbai."}
	if !shouldNeedsReviewWebsite(comLead, comLead.Website, comID, "website_body_only_mention", prof) {
		t.Fatal("expected credible .com institution with supporting page evidence to enter needs_review")
	}

	// 2. .com TLD with website_unfetched (no page evidence) -> false (TLD/city alone insufficient).
	if shouldNeedsReviewWebsite(comLead, comLead.Website, leadweb.PageIdentity{}, "website_unfetched", prof) {
		t.Fatal("unfetched .com site must not enter needs_review without live page evidence")
	}

	// 3. Foreign rep office protection preserved even if title shares tokens.
	foreignOffice := &Lead{Company: "IE University - India & South Asia Office", Website: "https://ie.edu", City: "Mumbai"}
	foreignID := leadweb.PageIdentity{Title: "IE University India Office", Description: "Admissions office in Mumbai."}
	if shouldNeedsReviewWebsite(foreignOffice, foreignOffice.Website, foreignID, "website_name_mismatch", prof) {
		t.Fatal("foreign_rep_office must remain blocked from needs_review")
	}
}

type slowDMWeb struct{}

func (slowDMWeb) Search(ctx context.Context, _ string, _ int) []leadweb.Hit {
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(250 * time.Millisecond):
		return nil
	}
}
func (slowDMWeb) Fetch(_ context.Context, _ string, _ int, _ time.Duration) (string, bool) {
	return "", false
}

type slowCrossLinkedEnricher struct{ calls int }

func (s *slowCrossLinkedEnricher) Waterfall(context.Context, string, *Lead) error { return nil }
func (s *slowCrossLinkedEnricher) Deliverability(context.Context, string, *Lead) (bool, string, bool) {
	return true, "", true
}
func (s *slowCrossLinkedEnricher) Disposable(string) bool { return false }
func (s *slowCrossLinkedEnricher) HasMX(context.Context, string) bool {
	return false
}
func (s *slowCrossLinkedEnricher) PickBestEmail(context.Context, []string) (string, string, *bool) {
	return "", "", nil
}
func (s *slowCrossLinkedEnricher) VerifyEmail(context.Context, string) *bool { return nil }
func (s *slowCrossLinkedEnricher) Provider(ctx context.Context, _, _ string, _ *Lead) (ProviderResult, error) {
	s.calls++
	select {
	case <-ctx.Done():
		return ProviderResult{}, ctx.Err()
	case <-time.After(120 * time.Millisecond):
		return ProviderResult{}, nil
	}
}

func TestDecisionMakersAndCrossLinkedBudgetsAndTimeouts(t *testing.T) {
	k := DefaultKnobs()
	k.DMBudget = 2
	k.DMStageTimeout = 80 * time.Millisecond
	k.CrossLinkedBudget = 2
	k.CrossLinkedStageTimeout = 60 * time.Millisecond

	en := &slowCrossLinkedEnricher{}
	j := &job{
		profile: searchprofile.PresetEducationICloudEMS(),
		ledger:  &fakeLedger{},
		r: &Runner{
			Knobs:  k,
			Web:    slowDMWeb{},
			Enrich: en,
		},
	}
	scored := []*Lead{
		NewLead(Lead{Company: "Inst A", Score: 60, ScoreTier: "warm"}),
		NewLead(Lead{Company: "Inst B", Score: 60, ScoreTier: "warm"}),
		NewLead(Lead{Company: "Inst C", Score: 60, ScoreTier: "warm"}),
	}
	start := time.Now()
	if err := j.decisionMakersStage(context.Background(), scored); err != nil {
		t.Fatalf("decisionMakersStage err: %v", err)
	}
	if time.Since(start) > 1*time.Second {
		t.Fatalf("decisionMakersStage exceeded timeout budget: %v", time.Since(start))
	}
	if err := j.crosslinkedStage(context.Background(), scored); err != nil {
		t.Fatalf("crosslinkedStage err: %v", err)
	}
	if en.calls > 2 {
		t.Fatalf("expected crosslinkedStage capped at budget=2, got %d calls", en.calls)
	}
}

type mockCrossJobStore struct {
	existing map[string]bool
	records  map[string]*Lead
}

func (m *mockCrossJobStore) Upsert(_ context.Context, _ *Lead) error { return nil }
func (m *mockCrossJobStore) ExistingCompanies(_ context.Context) (map[string]bool, error) {
	return m.existing, nil
}
func (m *mockCrossJobStore) RecordSourceRun(_ context.Context, _ string, _ []SourceRun) error {
	return nil
}
func (m *mockCrossJobStore) Reliability(_ context.Context, _ string) (map[string]float64, error) {
	return nil, nil
}
func (m *mockCrossJobStore) MergeExistingContacts(_ context.Context, l *Lead) error {
	dst := m.records[pyStrip(pyLower(l.Company))]
	if dst == nil {
		return nil
	}
	mergeLeadInto(dst, l)
	return nil
}

func TestCrossJobDedupMergesContactsIntoExistingStore(t *testing.T) {
	existingLead := NewLead(Lead{
		Company:         "Bennett University",
		Email:           "coe@bennett.edu.in",
		EmailProvider:   "official_website",
		Phone:           "0120-7199300",
		PhoneProvider:   "official_website",
		FieldProvenance: `{"email_verified_on_site":true,"phone_verified_on_site":true}`,
	})
	st := &mockCrossJobStore{
		existing: map[string]bool{"bennett university": true},
		records:  map[string]*Lead{"bennett university": existingLead},
	}
	prof := searchprofile.PresetEducationICloudEMS()
	prof.IsLegacyDefault = false
	j := &job{
		profile:         prof,
		store:           st,
		ledger:          &fakeLedger{},
		strategyDetails: map[string]dict{},
	}
	incoming := NewLead(Lead{
		Company:       "Bennett University",
		Email:         "admissions@bennett.edu.in",
		EmailProvider: "directory_unverified",
		Phone:         "+91-9811001122",
		SourceURL:     "https://www.bennett.edu.in/contact",
		SearchProfile: prof,
	})
	recordContactProvenance(incoming, "emails", leadweb.ContactEvidence{
		Value:     "admissions@bennett.edu.in",
		SourceURL: "https://www.bennett.edu.in/contact",
		Method:    "text_regex",
	})
	out, removed := j.dedupeAgainstExisting(context.Background(), []*Lead{incoming}, st.existing)
	if len(out) != 0 || len(removed) != 1 {
		t.Fatalf("expected 1 cross-job duplicate removed, got out=%d removed=%d", len(out), len(removed))
	}
	// Run a second time to verify idempotency.
	if _, _ = j.dedupeAgainstExisting(context.Background(), []*Lead{incoming}, st.existing); existingLead.SecondaryEmails != "admissions@bennett.edu.in" {
		t.Fatalf("expected idempotent secondary email merge, got %q", existingLead.SecondaryEmails)
	}
	if existingLead.Email != "coe@bennett.edu.in" {
		t.Fatalf("verified primary email overwritten: %q", existingLead.Email)
	}
	if existingLead.SecondaryEmails != "admissions@bennett.edu.in" {
		t.Fatalf("expected idempotent secondary email merge, got %q", existingLead.SecondaryEmails)
	}
	if existingLead.SecondaryPhones != "+91-9811001122" {
		t.Fatalf("expected idempotent secondary phone merge, got %q", existingLead.SecondaryPhones)
	}
	prov := parseFieldProvenance(existingLead.FieldProvenance)
	cp, _ := prov["contact_provenance"].(map[string]any)
	em, _ := cp["emails"].(map[string]any)
	if em["admissions@bennett.edu.in"] == nil {
		t.Fatalf("expected contact_provenance merged into existing lead, got %v", cp)
	}
}

func TestMergeProvenancePreservingExistingAndMissingSourceGuard(t *testing.T) {
	existing := `{"discovery_score":55,"phase4_fit":{"status":"verified"},"contact_provenance":{"emails":{"coe@univ.ac.in":{"source_url":"https://univ.ac.in/coe","method":"edu_institutional_page"}}}}`
	incoming := `{"discovery_score":10,"contact_provenance":{"emails":{"info@univ.ac.in":{"source_url":"https://univ.ac.in/contact","method":"text_regex"}},"phones":{"022-25580854":{"source_url":"https://univ.ac.in","method":"maps_listing"}}}}`
	merged := mergeProvenancePreservingExisting(existing, incoming)
	prov := parseFieldProvenance(merged)
	if score, _ := prov["discovery_score"].(float64); score != 55 {
		t.Fatalf("existing discovery_score overwritten: %v", prov["discovery_score"])
	}
	if prov["phase4_fit"] == nil {
		t.Fatal("existing phase4_fit lost during merge")
	}
	cp, _ := prov["contact_provenance"].(map[string]any)
	em, _ := cp["emails"].(map[string]any)
	ph, _ := cp["phones"].(map[string]any)
	if em["coe@univ.ac.in"] == nil || em["info@univ.ac.in"] == nil || ph["022-25580854"] == nil {
		t.Fatalf("expected merged contact_provenance entries, got %v", cp)
	}

	// Never invent provenance when source_url and method are empty.
	noSrc := NewLead(Lead{Company: "No Source Univ", Phone: "022-12345678"})
	recordContactProvenance(noSrc, "phones", leadweb.ContactEvidence{Value: "022-12345678"})
	if noSrc.FieldProvenance != "" {
		t.Fatalf("expected empty provenance when source_url and method unavailable, got %q", noSrc.FieldProvenance)
	}
}
