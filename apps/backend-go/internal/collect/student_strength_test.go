package collect

import (
	"strings"
	"testing"
)

func TestExtractStudentStrengthVerified(t *testing.T) {
	ss := ExtractStudentStrength("Student Strength: 12,500\nAcademic Year 2023-24", "https://uni.ac.in/about", "official_website")
	if ss.Status != StudentStrengthVerified || ss.Value == nil || *ss.Value != 12500 {
		t.Fatalf("got %+v", ss)
	}
	if ss.SourceType != "official_website" {
		t.Fatalf("source_type=%q", ss.SourceType)
	}
}

func TestExtractStudentStrengthEstimatedFromIntake(t *testing.T) {
	ss := ExtractStudentStrength("Sanctioned intake: 600 per year", "https://uni.ac.in", "official")
	if ss.Status != StudentStrengthEstimated || ss.Value == nil || *ss.Value != 2400 {
		t.Fatalf("got %+v", ss)
	}
	if ss.EstimationMethod != "sanctioned_intake_x4" {
		t.Fatalf("method=%q", ss.EstimationMethod)
	}
}

func TestExtractStudentStrengthUnknownNoFabricatedZero(t *testing.T) {
	ss := ExtractStudentStrength("Welcome to our campus.", "https://uni.ac.in", "")
	if ss.Status != StudentStrengthUnknown || ss.Value != nil {
		t.Fatalf("expected null unknown, got %+v", ss)
	}
}

func TestStampStudentStrength(t *testing.T) {
	l := &Lead{Company: "X"}
	n := 9000
	StampStudentStrength(l, StudentStrength{Value: &n, Status: StudentStrengthVerified, SourceType: "nirf"})
	if !strings.Contains(l.FieldProvenance, "student_strength") || !strings.Contains(l.FieldProvenance, "verified") {
		t.Fatalf("prov=%s", l.FieldProvenance)
	}
}

func TestExtractNIRFTotalActualStudentStrength(t *testing.T) {
	text := `
National Institutional Ranking Framework
Academic Year 2024-25
Total Actual Student Strength (including part-time students)
15234
`
	ss := ExtractNIRFStudentStrength(text, "https://uni.ac.in/nirf/2024-25.pdf", "nirf")
	if ss.Status != StudentStrengthVerified || ss.Value == nil || *ss.Value != 15234 {
		t.Fatalf("got %+v", ss)
	}
	if ss.SourceType != "nirf" {
		t.Fatalf("source_type=%q", ss.SourceType)
	}
	if ss.AcademicYear != "2024-25" {
		t.Fatalf("academic_year=%q", ss.AcademicYear)
	}
	if ss.SourceURL != "https://uni.ac.in/nirf/2024-25.pdf" {
		t.Fatalf("source_url=%q", ss.SourceURL)
	}
}

func TestExtractNIRFTotalActualSumColumns(t *testing.T) {
	text := `Total Actual Student Strength (including part-time students)
UG PG PhD
4200 3100 450
`
	ss := ExtractNIRFStudentStrength(text, "https://uni.ac.in/nirf", "nirf")
	if ss.Status != StudentStrengthVerified || ss.Value == nil || *ss.Value != 7750 {
		t.Fatalf("got %+v", ss)
	}
}

func TestExtractNIRFSanctionedApprovedIntakeFallback(t *testing.T) {
	text := `
Sanctioned (Approved) Intake
1200
No total actual student strength published.
`
	ss := ExtractNIRFStudentStrength(text, "https://uni.ac.in/naac/ssr.pdf", "naac")
	if ss.Status != StudentStrengthEstimated || ss.Value == nil || *ss.Value != 1200 {
		t.Fatalf("got %+v", ss)
	}
	if ss.EstimationMethod != "nirf_sanctioned_intake" {
		t.Fatalf("method=%q", ss.EstimationMethod)
	}
	if ss.SourceType != "naac" {
		t.Fatalf("source_type=%q", ss.SourceType)
	}
}

func TestVerifiedNIRFOverridesUnknownAndEstimated(t *testing.T) {
	est := 2000
	existing := StudentStrength{Value: &est, Status: StudentStrengthEstimated, SourceType: "estimated", EstimationMethod: "approx_students_phrase"}
	ver := 15000
	next := StudentStrength{
		Value: &ver, Status: StudentStrengthVerified, SourceType: "nirf",
		AcademicYear: "2024-25", SourceURL: "https://uni.ac.in/nirf.pdf",
	}
	got := MergeStudentStrength(existing, next)
	if got.Status != StudentStrengthVerified || got.Value == nil || *got.Value != 15000 {
		t.Fatalf("merge=%+v", got)
	}

	unknown := StudentStrength{Status: StudentStrengthUnknown}
	got2 := MergeStudentStrength(next, unknown)
	if got2.Status != StudentStrengthVerified || got2.Value == nil || *got2.Value != 15000 {
		t.Fatalf("unknown must not overwrite verified: %+v", got2)
	}

	l := &Lead{Company: "Uni"}
	StampStudentStrength(l, existing)
	StampStudentStrengthMerged(l, next)
	if !strings.Contains(l.FieldProvenance, `"status":"verified"`) || !strings.Contains(l.FieldProvenance, "15000") {
		t.Fatalf("prov=%s", l.FieldProvenance)
	}
}
