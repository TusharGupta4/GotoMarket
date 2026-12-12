package collect

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// StudentStrength is stored under field_provenance["student_strength"].
// value is null when unknown — never fabricate 0 as negative proof.
type StudentStrength struct {
	Value             *int   `json:"value"`
	Status            string `json:"status"` // verified | estimated | unknown
	SourceURL         string `json:"source_url,omitempty"`
	SourceType        string `json:"source_type,omitempty"` // nirf|naac|aishe|official_website|estimated|unknown
	AcademicYear      string `json:"academic_year,omitempty"`
	CollectedAt       string `json:"collected_at,omitempty"`
	EstimationMethod  string `json:"estimation_method,omitempty"`
}

const (
	StudentStrengthVerified  = "verified"
	StudentStrengthEstimated = "estimated"
	StudentStrengthUnknown   = "unknown"
)

var (
	reStudentStrength = regexp.MustCompile(`(?i)(?:student\s*strength|total\s+(?:number\s+of\s+)?students|total\s+enrol+ments?|total\s+enrollings?|total\s+enrollments?|no\.?\s*of\s+students|number\s+of\s+students|student\s+population|strength\s+of\s+(?:the\s+)?(?:institution|college|university)|enrol+ment\s+of)\s*[:\-]?\s*([\d,]+(?:\.\d+)?)\s*(k|thousand|lakh|lac)?`)
	reStudentsApprox  = regexp.MustCompile(`(?i)(?:more\s+than|over|nearly|approx(?:imately)?\.?|about)\s+([\d,]+(?:\.\d+)?)\s*(k|thousand|lakh|lac)?\+?\s*students`)
	reStudentsInline  = regexp.MustCompile(`(?i)\b([\d,]{3,7})\+?\s*(?:students|learners|scholars)\b`)
	reSanctionedIntake = regexp.MustCompile(`(?i)(?:sanctioned\s+intake|approved\s+intake|annual\s+intake)\s*[:\-]?\s*([\d,]+)`)
	reAcademicYear     = regexp.MustCompile(`(?i)(?:AY|academic\s+year)\s*[:\-]?\s*((?:20\d{2})\s*[-–/]\s*(?:20\d{2}|\d{2}))`)
)

// ExtractStudentStrength parses page/CSV text for enrolment figures.
// Explicit intake-based figures are marked estimated; unreliable → unknown with null value.
func ExtractStudentStrength(text, sourceURL, sourceHint string) StudentStrength {
	out := StudentStrength{
		Status:      StudentStrengthUnknown,
		SourceURL:   strings.TrimSpace(sourceURL),
		SourceType:  "unknown",
		CollectedAt: time.Now().UTC().Format(time.RFC3339),
	}
	hint := strings.ToLower(strings.TrimSpace(sourceHint))
	switch {
	case strings.Contains(hint, "nirf"):
		out.SourceType = "nirf"
	case strings.Contains(hint, "naac"):
		out.SourceType = "naac"
	case strings.Contains(hint, "aishe"):
		out.SourceType = "aishe"
	case strings.Contains(hint, "official") || strings.Contains(hint, "website") || sourceURL != "":
		out.SourceType = "official_website"
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return out
	}
	if ym := reAcademicYear.FindStringSubmatch(text); len(ym) > 1 {
		out.AcademicYear = strings.TrimSpace(ym[1])
	}
	if m := reStudentStrength.FindStringSubmatch(text); len(m) > 1 {
		n, ok := parseStrengthNumber(m[1], m[2])
		if ok && n >= 100 { // guard against tiny false positives (years, ranks)
			out.Value = &n
			out.Status = StudentStrengthVerified
			if out.SourceType == "unknown" {
				out.SourceType = "official_website"
			}
			return out
		}
	}
	if m := reStudentsApprox.FindStringSubmatch(text); len(m) > 1 {
		n, ok := parseStrengthNumber(m[1], m[2])
		if ok && n >= 500 && n <= 500_000 {
			out.Value = &n
			out.Status = StudentStrengthEstimated
			out.SourceType = "estimated"
			out.EstimationMethod = "approx_students_phrase"
			return out
		}
	}
	if m := reStudentsInline.FindStringSubmatch(text); len(m) > 1 {
		n, ok := parseStrengthNumber(m[1], "")
		if ok && n >= 500 && n <= 500_000 {
			out.Value = &n
			out.Status = StudentStrengthVerified
			if out.SourceType == "unknown" {
				out.SourceType = "official_website"
			}
			return out
		}
	}
	if m := reSanctionedIntake.FindStringSubmatch(text); len(m) > 1 {
		intake, ok := parseStrengthNumber(m[1], "")
		if ok && intake > 0 {
			// Conservative multi-year estimate from annual intake (not presented as verified).
			est := intake * 4
			out.Value = &est
			out.Status = StudentStrengthEstimated
			out.SourceType = "estimated"
			out.EstimationMethod = "sanctioned_intake_x4"
			return out
		}
	}
	return out
}

func parseStrengthNumber(raw, suffix string) (int, bool) {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	if raw == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || f <= 0 {
		return 0, false
	}
	switch strings.ToLower(strings.TrimSpace(suffix)) {
	case "k", "thousand":
		f *= 1000
	case "lakh", "lac":
		f *= 100000
	}
	n := int(f + 0.5)
	if n <= 0 || n > 5_000_000 {
		return 0, false
	}
	return n, true
}

// StampStudentStrength writes field_provenance["student_strength"].
func StampStudentStrength(l *Lead, ss StudentStrength) {
	if l == nil {
		return
	}
	if ss.CollectedAt == "" {
		ss.CollectedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if ss.Status == "" {
		ss.Status = StudentStrengthUnknown
	}
	setLeadFieldProvenance(l, map[string]any{"student_strength": ss})
}

// ApplyStudentStrengthFromText extracts and stamps when a non-unknown result is found,
// or stamps unknown explicitly when research ran but found nothing.
func ApplyStudentStrengthFromText(l *Lead, text, sourceURL, sourceHint string, markUnknown bool) {
	if l == nil {
		return
	}
	ss := ExtractStudentStrength(text, sourceURL, sourceHint)
	if ss.Status == StudentStrengthUnknown && !markUnknown {
		return
	}
	StampStudentStrength(l, ss)
}
