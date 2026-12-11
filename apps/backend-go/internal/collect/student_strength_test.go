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
