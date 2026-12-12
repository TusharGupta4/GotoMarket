package api

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadsread"
)

func TestExportHeaderIncludesBatch1AndOpportunityColumns(t *testing.T) {
	joined := strings.Join(exportHeader, ",")
	for _, want := range []string{
		"Secondary Phones", "Institution Status", "Student Strength", "Student Strength Status",
		"ERP Vendor", "DES Status", "QPMS Status", "QBMS Status", "ERP Status",
		"Priority Tier", "Outreach Recommendation", "Fit Explanation", "Active Opportunities",
		"Entity State", "Research City", "Research State", "Phone Type", "Phone Source",
		"Contact Title", "Student Strength Year", "Student Strength Source", "LMS Vendor",
		"Verification Source", "Verification Date", "Evidence URL",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing column %q in %s", want, joined)
		}
	}
	if len(exportHeader) != 27+len(exportHeaderEnrichment) {
		t.Fatalf("header len=%d enrichment=%d", len(exportHeader), len(exportHeaderEnrichment))
	}
}

func TestExportEnrichmentCellsFromProvenance(t *testing.T) {
	prov := `{
		"institution_status":"contactable",
		"research_city":"Jaipur",
		"research_state":"Rajasthan",
		"student_strength":{"value":12500,"status":"verified","source_type":"nirf","source_url":"https://nirf.example/u","academic_year":"2024-25","collected_at":"2026-12-01T00:00:00Z"},
		"erp_detection":{"vendor":"iCloudEMS","erp_vendor":"iCloudEMS","lms_vendor":"Moodle","evidence_urls":["https://erp.example.ac.in"]},
		"module_availability":{"DES":{"status":"available"},"QPMS":{"status":"not_found_publicly"},"QBMS":{"status":"unknown","public_check":"checked_no_public_evidence"},"ERP":{"status":"available"}},
		"phone_classification":{"kind":"mobile","type_label":"Mobile","source_label":"official_contact_page"},
		"priority_fit":{"priority_tier":"high","outreach_recommendation":"contact_first","fit_explanation":"Priority high: verified student strength","assessed_at":"2026-12-10T12:00:00Z"},
		"active_opportunities":[{"signal_type":"explicit_erp_rfp_eoi","strength":"very_high"}]
	}`
	state := "Rajasthan"
	title := "Registrar"
	l := leadsread.Lead{
		Company:         "Uni",
		State:           &state,
		ContactTitle:    &title,
		FieldProvenance: &prov,
	}
	cells := exportCells(l)
	if len(cells) != len(exportHeader) {
		t.Fatalf("cells=%d header=%d", len(cells), len(exportHeader))
	}
	// Spot-check enrichment tail (Batch1 12 + Phase A 12).
	tail := cells[27:]
	got := make([]string, len(tail))
	for i, c := range tail {
		got[i] = csvText(c)
	}
	if got[0] != "contactable" || got[1] != "12500" || got[2] != "verified" {
		t.Fatalf("institution/student=%v", got[:3])
	}
	if got[3] != "iCloudEMS" || got[4] != "available" || got[5] != "unknown" {
		t.Fatalf("erp/modules=%v (QPMS must export unknown not not_found_publicly)", got[3:8])
	}
	if got[8] != "high" || got[9] != "contact_first" {
		t.Fatalf("priority=%v", got[8:11])
	}
	if !strings.Contains(got[11], "explicit_erp_rfp_eoi") {
		t.Fatalf("opportunities=%q", got[11])
	}
	// Phase A columns start at index 12 of enrichment.
	if got[12] != "Rajasthan" || got[13] != "Jaipur" || got[14] != "Rajasthan" {
		t.Fatalf("geo cells=%v", got[12:15])
	}
	if got[15] != "mobile" || got[16] != "official_contact_page" {
		t.Fatalf("phone=%v", got[15:17])
	}
	if got[17] != "Registrar" {
		t.Fatalf("contact_title=%q", got[17])
	}
	if got[18] != "2024-25" || !strings.Contains(got[19], "nirf.example") {
		t.Fatalf("strength year/source=%v", got[18:20])
	}
	if got[20] != "Moodle" {
		t.Fatalf("lms_vendor=%q", got[20])
	}
	if got[21] == "" || got[22] == "" || got[23] == "" {
		t.Fatalf("verification fields empty: source=%q date=%q url=%q", got[21], got[22], got[23])
	}
}

func TestExportStudentStrengthUnknownNotZero(t *testing.T) {
	prov := `{"student_strength":{"value":null,"status":"unknown"}}`
	l := leadsread.Lead{FieldProvenance: &prov}
	cells := exportEnrichmentCells(l)
	if csvText(cells[1]) == "0" {
		t.Fatal("unknown student strength must not export 0")
	}
}

func TestExportMoodleNotInERPVendorColumn(t *testing.T) {
	prov := `{"erp_detection":{"vendor":"Moodle","lms_vendor":"Moodle"}}`
	l := leadsread.Lead{FieldProvenance: &prov}
	cells := exportEnrichmentCells(l)
	if csvText(cells[3]) != "" {
		t.Fatalf("ERP Vendor must be blank for Moodle, got %q", csvText(cells[3]))
	}
	lmsIdx := -1
	for i, h := range exportHeaderEnrichment {
		if h == "LMS Vendor" {
			lmsIdx = i
			break
		}
	}
	if lmsIdx < 0 {
		t.Fatal("LMS Vendor column missing")
	}
	if csvText(cells[lmsIdx]) != "Moodle" {
		t.Fatalf("LMS Vendor=%q", csvText(cells[lmsIdx]))
	}
}
