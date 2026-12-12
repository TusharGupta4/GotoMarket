package collect

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// StudentStrength is stored under field_provenance["student_strength"].
// value is null when unknown — never fabricate 0 as negative proof.
type StudentStrength struct {
	Value            *int   `json:"value"`
	Status           string `json:"status"` // verified | estimated | unknown
	SourceURL        string `json:"source_url,omitempty"`
	SourceType       string `json:"source_type,omitempty"` // nirf|naac|aishe|official_website|estimated|unknown
	AcademicYear     string `json:"academic_year,omitempty"`
	CollectedAt      string `json:"collected_at,omitempty"`
	EstimationMethod string `json:"estimation_method,omitempty"`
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
	reAcademicYear     = regexp.MustCompile(`(?i)(?:AY|academic\s+year|year)\s*[:\-]?\s*((?:20\d{2})\s*[-–/]\s*(?:20\d{2}|\d{2}))`)
	reAcademicYearLoose = regexp.MustCompile(`(?i)\b(20\d{2})\s*[-–_/]\s*(\d{2}|20\d{2})\b`)

	// NIRF Data Template — "Total Actual Student Strength (including part-time students)"
	reNIRFTotalActual = regexp.MustCompile(`(?is)total\s+actual\s+student\s+strength(?:\s*\([^)]*\))?[^\d]{0,120}((?:\d[\d,]*)(?:\s+\d[\d,]*){0,8})`)
	// Explicit single total after the NIRF label.
	reNIRFTotalActualSingle = regexp.MustCompile(`(?i)total\s+actual\s+student\s+strength(?:\s*\([^)]*\))?\s*[:\-]?\s*([\d,]+)`)
	// "Sanctioned (Approved) Intake"
	reNIRFSanctionedApproved = regexp.MustCompile(`(?is)sanctioned\s*\(?\s*approved\s*\)?\s*intake[^\d]{0,120}((?:\d[\d,]*)(?:\s+\d[\d,]*){0,8})`)
	reNIRFSanctionedSingle   = regexp.MustCompile(`(?i)sanctioned\s*\(?\s*approved\s*\)?\s*intake\s*[:\-]?\s*([\d,]+)`)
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
	out.AcademicYear = extractAcademicYear(text, sourceURL)

	// Prefer NIRF/NAAC table patterns when source hint or text indicates it.
	if out.SourceType == "nirf" || out.SourceType == "naac" ||
		strings.Contains(strings.ToLower(text), "total actual student strength") ||
		strings.Contains(strings.ToLower(text), "sanctioned (approved) intake") {
		if ss := ExtractNIRFStudentStrength(text, sourceURL, out.SourceType); ss.Status != StudentStrengthUnknown {
			return ss
		}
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

// ExtractNIRFStudentStrength parses NIRF/NAAC Data Template text or PDF extract.
func ExtractNIRFStudentStrength(text, sourceURL, sourceType string) StudentStrength {
	out := StudentStrength{
		Status:      StudentStrengthUnknown,
		SourceURL:   strings.TrimSpace(sourceURL),
		SourceType:  firstNonEmptyStr(strings.TrimSpace(sourceType), "nirf"),
		CollectedAt: time.Now().UTC().Format(time.RFC3339),
	}
	lowType := strings.ToLower(out.SourceType)
	if lowType != "nirf" && lowType != "naac" {
		if strings.Contains(strings.ToLower(text+" "+sourceURL), "naac") {
			out.SourceType = "naac"
		} else {
			out.SourceType = "nirf"
		}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return out
	}
	out.AcademicYear = extractAcademicYear(text, sourceURL)

	if n, ok := parseNIRFNumberGroup(reNIRFTotalActualSingle, reNIRFTotalActual, text); ok && n >= 100 {
		out.Value = &n
		out.Status = StudentStrengthVerified
		return out
	}
	if n, ok := parseNIRFNumberGroup(reNIRFSanctionedSingle, reNIRFSanctionedApproved, text); ok && n > 0 {
		out.Value = &n
		out.Status = StudentStrengthEstimated
		out.EstimationMethod = "nirf_sanctioned_intake"
		return out
	}
	return out
}

func parseNIRFNumberGroup(single, multi *regexp.Regexp, text string) (int, bool) {
	if m := single.FindStringSubmatch(text); len(m) > 1 {
		return parseStrengthNumber(m[1], "")
	}
	if m := multi.FindStringSubmatch(text); len(m) > 1 {
		parts := regexp.MustCompile(`[\d,]+`).FindAllString(m[1], 12)
		sum := 0
		count := 0
		for _, p := range parts {
			n, ok := parseStrengthNumber(p, "")
			if !ok || n <= 0 {
				continue
			}
			// Skip year-like tokens in the capture window.
			if n >= 2000 && n <= 2100 {
				continue
			}
			sum += n
			count++
		}
		if count == 0 {
			return 0, false
		}
		// Single large total vs UG/PG/PhD column sum.
		if count == 1 {
			return sum, sum >= 100
		}
		if sum >= 100 && sum <= 5_000_000 {
			return sum, true
		}
	}
	return 0, false
}

func extractAcademicYear(text, sourceURL string) string {
	if ym := reAcademicYear.FindStringSubmatch(text); len(ym) > 1 {
		if norm := normalizeAcademicYear(ym[1]); norm != "" {
			return norm
		}
	}
	blob := text + " " + sourceURL
	for _, ym := range reAcademicYearLoose.FindAllStringSubmatch(blob, -1) {
		if len(ym) > 2 {
			if norm := normalizeAcademicYear(ym[1] + "-" + ym[2]); norm != "" {
				return norm
			}
		}
	}
	return ""
}

func normalizeAcademicYear(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.ReplaceAll(raw, "–", "-")
	raw = strings.ReplaceAll(raw, "/", "-")
	raw = strings.ReplaceAll(raw, "_", "-")
	raw = regexp.MustCompile(`\s+`).ReplaceAllString(raw, "")
	parts := strings.Split(raw, "-")
	if len(parts) != 2 {
		return ""
	}
	a, b := parts[0], parts[1]
	if len(a) != 4 {
		return ""
	}
	if len(b) == 4 {
		b = b[2:]
	}
	if len(b) != 2 {
		return ""
	}
	startYear, errA := strconv.Atoi(a)
	endTwo, errB := strconv.Atoi(b)
	if errA != nil || errB != nil {
		return ""
	}
	maxStart := time.Now().Year()
	if startYear < 2015 || startYear > maxStart {
		return ""
	}
	if endTwo != (startYear%100+1)%100 {
		return ""
	}
	return a + "-" + b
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

// strengthRank orders status quality for merge decisions.
func strengthRank(status string) int {
	switch status {
	case StudentStrengthVerified:
		return 3
	case StudentStrengthEstimated:
		return 2
	default:
		return 1
	}
}

// MergeStudentStrength upgrades existing strength with a stronger observation.
// Never overwrites a known value with unknown.
func MergeStudentStrength(existing, next StudentStrength) StudentStrength {
	if next.Status == StudentStrengthUnknown || next.Value == nil {
		if existing.Status == "" {
			return next
		}
		return existing
	}
	if existing.Status == "" || existing.Status == StudentStrengthUnknown || existing.Value == nil {
		return next
	}
	er, nr := strengthRank(existing.Status), strengthRank(next.Status)
	if nr > er {
		return next
	}
	if nr < er {
		return existing
	}
	// Same rank: prefer NIRF/NAAC over website/estimated, then higher value.
	if sourceTypePrefer(next.SourceType) > sourceTypePrefer(existing.SourceType) {
		return next
	}
	if sourceTypePrefer(next.SourceType) < sourceTypePrefer(existing.SourceType) {
		return existing
	}
	if next.Value != nil && existing.Value != nil && *next.Value > *existing.Value {
		return next
	}
	return existing
}

func sourceTypePrefer(t string) int {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "nirf":
		return 4
	case "naac":
		return 3
	case "aishe":
		return 2
	case "official_website":
		return 1
	default:
		return 0
	}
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

// StampStudentStrengthMerged merges next into any existing stamp (upgrade-only).
func StampStudentStrengthMerged(l *Lead, next StudentStrength) {
	if l == nil {
		return
	}
	existing := readStudentStrength(l)
	merged := MergeStudentStrength(existing, next)
	if merged.Status == StudentStrengthUnknown && existing.Status != "" && existing.Status != StudentStrengthUnknown {
		return
	}
	StampStudentStrength(l, merged)
}

func readStudentStrength(l *Lead) StudentStrength {
	if l == nil {
		return StudentStrength{Status: StudentStrengthUnknown}
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	raw, _ := prov["student_strength"].(map[string]any)
	if raw == nil {
		return StudentStrength{Status: StudentStrengthUnknown}
	}
	ss := StudentStrength{
		Status:           strFromAny(raw["status"]),
		SourceURL:        strFromAny(raw["source_url"]),
		SourceType:       strFromAny(raw["source_type"]),
		AcademicYear:     strFromAny(raw["academic_year"]),
		CollectedAt:      strFromAny(raw["collected_at"]),
		EstimationMethod: strFromAny(raw["estimation_method"]),
	}
	switch v := raw["value"].(type) {
	case float64:
		n := int(v)
		ss.Value = &n
	case int:
		ss.Value = &v
	case int64:
		n := int(v)
		ss.Value = &n
	case json.Number:
		if n, err := v.Int64(); err == nil {
			iv := int(n)
			ss.Value = &iv
		}
	case string:
		if n, ok := parseStrengthNumber(v, ""); ok {
			ss.Value = &n
		}
	}
	if ss.Status == "" {
		ss.Status = StudentStrengthUnknown
	}
	return ss
}

func strFromAny(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	default:
		return ""
	}
}

// ApplyStudentStrengthFromText extracts and stamps when a non-unknown result is found,
// or stamps unknown explicitly when research ran but found nothing.
func ApplyStudentStrengthFromText(l *Lead, text, sourceURL, sourceHint string, markUnknown bool) {
	if l == nil {
		return
	}
	ss := ExtractStudentStrength(text, sourceURL, sourceHint)
	if ss.Status == StudentStrengthUnknown {
		if !markUnknown {
			return
		}
		// Never clobber a better existing stamp with unknown.
		existing := readStudentStrength(l)
		if existing.Status == StudentStrengthVerified || existing.Status == StudentStrengthEstimated {
			return
		}
		StampStudentStrength(l, ss)
		return
	}
	StampStudentStrengthMerged(l, ss)
}
