package signalscan

import (
	"regexp"
	"strings"
	"time"
)

// Higher-Ed active-requirement / opportunity signal types (Step 7).
const (
	OppExplicitERPRFPEOI     = "explicit_erp_rfp_eoi"
	OppDigitalEvalRequirement = "digital_eval_requirement"
	OppExamAutomationNotice  = "exam_automation_notice"
	OppNewlyAutonomousStatus = "newly_autonomous_status"
	OppERPExamHiring         = "erp_exam_hiring"
	OppTechUpgradeAnnounce   = "tech_upgrade_announcement"
)

// Strength tiers mapped to integer weights for signals.weight.
const (
	StrengthVeryHigh    = "very_high"    // 10
	StrengthHigh        = "high"         // 8
	StrengthMediumHigh  = "medium_high"  // 6
	StrengthMedium      = "medium"       // 5
	StrengthLowMedium   = "low_medium"   // 3
)

// OpportunityHit is one classified opportunity from official-page / careers text.
type OpportunityHit struct {
	SignalType      string
	Strength        string
	Title           string
	Summary         string
	SourceURL       string
	EvidenceExcerpt string
	DetectedAt      string // RFC3339
	Weight          int
}

var (
	reERPRfp = regexp.MustCompile(`(?i)\b(eoi|rfp|tender|request\s+for\s+(proposal|quotation)|expression\s+of\s+interest).{0,80}\b(university\s+)?erp\b|\berp\b.{0,80}\b(eoi|rfp|tender|procurement)\b`)
	reDigitalEval = regexp.MustCompile(`(?i)\b(digital\s+evaluation|on[\s-]?screen\s+marking|online\s+evaluation|os(?:m)?\s+software|digital\s+assessment)\b`)
	reExamAuto = regexp.MustCompile(`(?i)\b(examination\s+automation|exam\s+automation|qpms|qbms|question\s+paper\s+management|question\s+bank\s+management|controller\s+of\s+examinations?.{0,40}(software|system|automation))\b`)
	reAutonomous = regexp.MustCompile(`(?i)\b(ugc|university\s+grants\s+commission).{0,60}\b(autonomous|autonomy)\b|\b(granted|conferred|awarded)\s+autonomous\s+status\b|\bnewly\s+autonomous\b`)
	reERPHiring = regexp.MustCompile(`(?i)\b(hiring|vacancy|vacancies|job\s+opening|we\s+are\s+hiring|walk[\s-]?in).{0,80}\b(erp\s+coordinator|examination\s+automation|it[\s-]?erp|erp\s+(admin|administrator|developer|manager)|coe\s+(software|it))\b|\b(erp\s+coordinator|examination\s+automation|it[\s-]?erp)\b.{0,40}\b(hiring|vacancy|openings?)\b`)
	reTechUpgrade = regexp.MustCompile(`(?i)\b(campus\s+)?(technology|digital|it)\s+(upgrade|transformation|moderni[sz]ation|initiative|roadmap)\b|\bsmart\s+campus\b|\bdigital\s+campus\b`)
)

// StrengthWeight maps strength tier → signals.weight (bounded 1–10).
func StrengthWeight(strength string) int {
	switch strings.ToLower(strings.TrimSpace(strength)) {
	case StrengthVeryHigh:
		return 10
	case StrengthHigh:
		return 8
	case StrengthMediumHigh:
		return 6
	case StrengthMedium:
		return 5
	case StrengthLowMedium:
		return 3
	default:
		return 4
	}
}

// ClassifyOpportunityText detects Higher-Ed active-requirement signals from
// official notices/news/careers text. Does not scrape social login walls.
// newly_autonomous_status is an opportunity trigger only — not confirmed buying intent.
func ClassifyOpportunityText(text, sourceURL string, now time.Time) []OpportunityHit {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	at := now.UTC().Format(time.RFC3339)
	excerpt := func(re *regexp.Regexp) string {
		loc := re.FindStringIndex(text)
		if loc == nil {
			return trimExcerpt(text, 160)
		}
		start := loc[0] - 40
		if start < 0 {
			start = 0
		}
		end := loc[1] + 80
		if end > len(text) {
			end = len(text)
		}
		return trimExcerpt(text[start:end], 220)
	}
	var out []OpportunityHit
	add := func(sigType, strength, title, summary string, re *regexp.Regexp) {
		if !re.MatchString(text) {
			return
		}
		// Dedup by signal type within one page.
		for _, h := range out {
			if h.SignalType == sigType {
				return
			}
		}
		out = append(out, OpportunityHit{
			SignalType:      sigType,
			Strength:        strength,
			Title:           title,
			Summary:         summary,
			SourceURL:       strings.TrimSpace(sourceURL),
			EvidenceExcerpt: excerpt(re),
			DetectedAt:      at,
			Weight:          StrengthWeight(strength),
		})
	}

	add(OppExplicitERPRFPEOI, StrengthVeryHigh,
		"University ERP RFP/EOI detected",
		"Official notice appears to solicit university ERP via RFP/EOI/tender.",
		reERPRfp)
	add(OppDigitalEvalRequirement, StrengthVeryHigh,
		"Digital evaluation / on-screen marking requirement",
		"Public requirement for digital evaluation or on-screen marking software.",
		reDigitalEval)
	add(OppExamAutomationNotice, StrengthHigh,
		"Examination automation / QPMS / QBMS notice",
		"Official notice related to examination automation or QPMS/QBMS systems.",
		reExamAuto)
	add(OppNewlyAutonomousStatus, StrengthMediumHigh,
		"Newly granted UGC autonomous status",
		"Opportunity trigger only — newly autonomous status is NOT confirmed buying intent.",
		reAutonomous)
	add(OppERPExamHiring, StrengthMedium,
		"ERP / examination automation hiring signal",
		"Public hiring for ERP Coordinator, Examination Automation, or IT-ERP roles.",
		reERPHiring)
	add(OppTechUpgradeAnnounce, StrengthLowMedium,
		"Campus technology upgrade announcement",
		"General campus technology / digital upgrade announcement.",
		reTechUpgrade)
	return out
}

func trimExcerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// IsOpportunitySignalType reports whether signal_type is a Step 7 opportunity type.
func IsOpportunitySignalType(signalType string) bool {
	switch strings.TrimSpace(signalType) {
	case OppExplicitERPRFPEOI, OppDigitalEvalRequirement, OppExamAutomationNotice,
		OppNewlyAutonomousStatus, OppERPExamHiring, OppTechUpgradeAnnounce:
		return true
	default:
		return false
	}
}

// OpportunityHitsToActiveProvenance shapes hits for field_provenance["active_opportunities"].
func OpportunityHitsToActiveProvenance(hits []OpportunityHit) []map[string]any {
	if len(hits) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(hits))
	for _, h := range hits {
		out = append(out, map[string]any{
			"signal_type":      h.SignalType,
			"strength":         h.Strength,
			"title":            h.Title,
			"summary":          h.Summary,
			"source_url":       h.SourceURL,
			"evidence_excerpt": h.EvidenceExcerpt,
			"detected_at":      h.DetectedAt,
		})
	}
	return out
}
