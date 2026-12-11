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
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing column %q in %s", want, joined)
		}
	}
	if len(exportHeader) < 27+12 {
		t.Fatalf("header len=%d", len(exportHeader))
	}
}

func TestExportEnrichmentCellsFromProvenance(t *testing.T) {
	prov := `{
		"institution_status":"contactable",
		"student_strength":{"value":12500,"status":"verified","source_type":"nirf"},
		"erp_detection":{"vendor":"iCloudEMS"},
		"module_availability":{"DES":{"status":"available"},"QPMS":{"status":"not_found_publicly"},"QBMS":{"status":"unknown"},"ERP":{"status":"available"}},
		"priority_fit":{"priority_tier":"high","outreach_recommendation":"contact_first","fit_explanation":"Priority high: verified student strength"},
		"active_opportunities":[{"signal_type":"explicit_erp_rfp_eoi","strength":"very_high"}]
	}`
	l := leadsread.Lead{Company: "Uni", FieldProvenance: &prov}
	cells := exportCells(l)
	if len(cells) != len(exportHeader) {
		t.Fatalf("cells=%d header=%d", len(cells), len(exportHeader))
	}
	// Spot-check enrichment tail.
	tail := cells[len(cells)-12:]
	got := make([]string, len(tail))
	for i, c := range tail {
		got[i] = csvText(c)
	}
	if got[0] != "contactable" || got[1] != "12500" || got[2] != "verified" {
		t.Fatalf("institution/student=%v", got[:3])
	}
	if got[3] != "iCloudEMS" || got[4] != "available" || got[5] != "not_found_publicly" {
		t.Fatalf("erp/modules=%v", got[3:8])
	}
	if got[8] != "high" || got[9] != "contact_first" {
		t.Fatalf("priority=%v", got[8:11])
	}
	if !strings.Contains(got[11], "explicit_erp_rfp_eoi") {
		t.Fatalf("opportunities=%q", got[11])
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
