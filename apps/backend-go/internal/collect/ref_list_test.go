package collect

import (
	"strings"
	"testing"
)

func TestParseReferenceListSeedsFromIntent(t *testing.T) {
	seeds := ParseReferenceListSeeds(`{"reference_list_seeds":[{"name":"University of Mumbai","website":"https://mu.ac.in","city":"Mumbai"},{"name":"x","website":"https://x.in"}]}`)
	if len(seeds) != 1 || seeds[0].Name != "University of Mumbai" {
		t.Fatalf("seeds=%+v", seeds)
	}
	leads := LeadsFromReferenceListSeeds(seeds)
	if len(leads) != 1 || leads[0].Website != "https://mu.ac.in" || leads[0].SourceStrategy != "reference_list" {
		t.Fatalf("leads=%+v", leads[0])
	}
}

func TestIngestReferenceListCSVCustomerUGCShape(t *testing.T) {
	csv := `Institution Name,Website,City,State
University of Mumbai,https://mu.ac.in,Mumbai,Maharashtra
REVA University,https://reva.edu.in,Bangalore,Karnataka
University of Mumbai,https://mu.ac.in,Mumbai,Maharashtra
`
	leads, err := IngestReferenceListCSV(strings.NewReader(csv), RefListOptions{
		Source:    "ugc_list",
		Track:     "customer",
		HasHeader: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(leads) != 2 {
		t.Fatalf("expected 2 unique rows, got %d", len(leads))
	}
	if leads[0].Company != "University of Mumbai" || leads[0].Website != "https://mu.ac.in" {
		t.Fatalf("row0=%+v", leads[0])
	}
	if !strings.HasPrefix(leads[0].Source, "registry:") {
		t.Fatalf("source=%q", leads[0].Source)
	}
	if leads[0].SourceStrategy != "reference_list" {
		t.Fatalf("strategy=%q", leads[0].SourceStrategy)
	}
}

func TestIngestReferenceListCSVInvestorSEBIShape(t *testing.T) {
	csv := `Fund,URL,City
Summit Seed Ventures,https://summitseed.vc,Bangalore
Peak XV Partners,https://peakxv.com,Bangalore
`
	leads, err := IngestReferenceListCSV(strings.NewReader(csv), RefListOptions{
		Columns:   RefListColumnMap{Name: "Fund", Website: "URL"},
		Source:    "sebi_aif",
		Track:     "investor",
		HasHeader: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(leads) != 2 {
		t.Fatalf("got %d", len(leads))
	}
	if leads[0].TargetType != "investor" {
		t.Fatalf("track=%q", leads[0].TargetType)
	}
}
