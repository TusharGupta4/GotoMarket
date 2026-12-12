package api

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadsread"
)

// Batch 1 + Step 7 + Phase A auditor columns appended after the legacy 27-column header.
var exportHeaderEnrichment = []string{
	"Institution Status",
	"Student Strength",
	"Student Strength Status",
	"ERP Vendor",
	"DES Status",
	"QPMS Status",
	"QBMS Status",
	"ERP Status",
	"Priority Tier",
	"Outreach Recommendation",
	"Fit Explanation",
	"Active Opportunities",
	// Phase A1 — audit-ready flat columns (never invent facts)
	"Entity State",
	"Research City",
	"Research State",
	"Phone Type",
	"Phone Source",
	"Contact Title",
	"Student Strength Year",
	"Student Strength Source",
	"LMS Vendor",
	"Verification Source",
	"Verification Date",
	"Evidence URL",
}

func exportProvenanceMap(raw *string) map[string]any {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	m := map[string]any{}
	if json.Unmarshal([]byte(*raw), &m) != nil {
		return nil
	}
	return m
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func strFromMap(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch t := v.(type) {
			case string:
				if strings.TrimSpace(t) != "" {
					return strings.TrimSpace(t)
				}
			case float64:
				return fmt.Sprintf("%.0f", t)
			case json.Number:
				return t.String()
			}
		}
	}
	return ""
}

func moduleStatus(m map[string]any, key string) string {
	mod := asMap(m)
	if mod == nil {
		return ""
	}
	entry := asMap(mod[key])
	if entry == nil {
		if s, ok := mod[key].(string); ok {
			return honestModuleStatus(s)
		}
		return ""
	}
	return honestModuleStatus(strFromMap(entry, "status"))
}

// honestModuleStatus maps legacy not_found_publicly → unknown for auditor honesty.
func honestModuleStatus(status string) string {
	status = strings.TrimSpace(status)
	if status == "not_found_publicly" {
		return "unknown"
	}
	return status
}

func studentStrengthCells(prov map[string]any) (value string, status string) {
	ss := asMap(prov["student_strength"])
	if ss == nil {
		return "", ""
	}
	status = strFromMap(ss, "status")
	if status == "unknown" || status == "" {
		// Never export fabricated 0 — blank value when unknown.
		return "", firstNonEmptyStr(status, "unknown")
	}
	if v, ok := ss["value"]; ok && v != nil {
		switch t := v.(type) {
		case float64:
			value = fmt.Sprintf("%.0f", t)
		case json.Number:
			value = t.String()
		case string:
			value = t
		}
	}
	return value, status
}

func activeOpportunitiesCSV(prov map[string]any) string {
	raw, ok := prov["active_opportunities"]
	if !ok || raw == nil {
		return ""
	}
	arr, ok := raw.([]any)
	if !ok {
		return ""
	}
	var parts []string
	for _, item := range arr {
		m := asMap(item)
		if m == nil {
			continue
		}
		sig := strFromMap(m, "signal_type")
		str := strFromMap(m, "strength")
		if sig == "" {
			continue
		}
		if str != "" {
			parts = append(parts, sig+"("+str+")")
		} else {
			parts = append(parts, sig)
		}
	}
	return strings.Join(parts, "; ")
}

func priorityFitMap(prov map[string]any) map[string]any {
	if m := asMap(prov["priority_fit"]); m != nil {
		return m
	}
	// Also accept nested under phase4_fit.
	if pf := asMap(prov["phase4_fit"]); pf != nil {
		if m := asMap(pf["priority_fit"]); m != nil {
			return m
		}
		// Flat fields on phase4_fit from restamp.
		if strFromMap(pf, "priority_tier") != "" {
			return pf
		}
	}
	return nil
}

func firstNonEmptyStr(xs ...string) string {
	for _, s := range xs {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func normalizePhoneTypeExport(raw string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case low == "mobile" || strings.Contains(low, "mobile"):
		return "mobile"
	case low == "landline" || strings.Contains(low, "landline"):
		return "landline"
	case low == "toll_free" || low == "toll-free" || strings.Contains(low, "toll"):
		return "toll_free"
	case low == "" || low == "phone" || low == "unknown":
		return "unknown"
	default:
		return "unknown"
	}
}

func exportPhoneTypeSource(prov map[string]any, phone string) (phoneType, phoneSource string) {
	phone = strings.TrimSpace(phone)
	pc := asMap(prov["phone_classification"])
	if pc != nil {
		phoneType = normalizePhoneTypeExport(firstNonEmptyStr(
			strFromMap(pc, "kind"),
			strFromMap(pc, "type_label"),
		))
		phoneSource = firstNonEmptyStr(
			strFromMap(pc, "source_label"),
			strFromMap(pc, "source"),
		)
	}
	if phone != "" {
		if cp := asMap(prov["contact_provenance"]); cp != nil {
			if phones := asMap(cp["phones"]); phones != nil {
				if entry := asMap(phones[phone]); entry != nil {
					if phoneSource == "" {
						phoneSource = firstNonEmptyStr(strFromMap(entry, "method"), strFromMap(entry, "source_url"))
					}
				} else {
					// Match by case-insensitive key scan.
					want := strings.ToLower(phone)
					for k, v := range phones {
						if strings.EqualFold(k, phone) || strings.ToLower(k) == want {
							if entry := asMap(v); entry != nil && phoneSource == "" {
								phoneSource = firstNonEmptyStr(strFromMap(entry, "method"), strFromMap(entry, "source_url"))
							}
							break
						}
					}
				}
			}
		}
	}
	if phoneType == "" && phone != "" {
		phoneType = "unknown"
	}
	return phoneType, phoneSource
}

func exportERPVendors(erp map[string]any) (erpVendor, lmsVendor string) {
	erpVendor = firstNonEmptyStr(strFromMap(erp, "erp_vendor"), strFromMap(erp, "vendor"))
	lmsVendor = strFromMap(erp, "lms_vendor")
	// Never export LMS names as ERP vendor.
	low := strings.ToLower(erpVendor)
	for _, lms := range []string{"moodle", "canvas", "google classroom", "blackboard", "sakai"} {
		if strings.Contains(low, lms) {
			if lmsVendor == "" {
				lmsVendor = erpVendor
			}
			erpVendor = ""
			break
		}
	}
	return erpVendor, lmsVendor
}

func exportVerification(prov map[string]any, l leadsread.Lead) (source, date, evidenceURL string) {
	ss := asMap(prov["student_strength"])
	erp := asMap(prov["erp_detection"])
	pri := priorityFitMap(prov)

	source = firstNonEmptyStr(
		strFromMap(ss, "source_type"),
		strFromMap(prov, "verification_source"),
		func() string {
			if pc := asMap(prov["phone_classification"]); pc != nil {
				return strFromMap(pc, "source_label")
			}
			return ""
		}(),
		strvString(l.Source),
	)
	date = firstNonEmptyStr(
		strFromMap(ss, "collected_at"),
		strFromMap(pri, "assessed_at"),
		strFromMap(prov, "verification_date"),
		strvString(l.UpdatedAt),
		strvString(l.CreatedAt),
	)
	evidenceURL = firstNonEmptyStr(
		strFromMap(ss, "source_url"),
		func() string {
			if erp == nil {
				return ""
			}
			if u := strFromMap(erp, "evidence_url"); u != "" {
				return u
			}
			if arr, ok := erp["evidence_urls"].([]any); ok {
				for _, raw := range arr {
					if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
						return strings.TrimSpace(s)
					}
				}
			}
			return ""
		}(),
		strvString(l.SourceURL),
		strvString(l.Website),
	)
	return source, date, evidenceURL
}

func strvString(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// exportEnrichmentCells returns Batch 1 + opportunity + Phase A auditor cells.
func exportEnrichmentCells(l leadsread.Lead) []any {
	prov := exportProvenanceMap(l.FieldProvenance)
	ssVal, ssStatus := studentStrengthCells(prov)
	erp := asMap(prov["erp_detection"])
	avail := asMap(prov["module_availability"])
	pri := priorityFitMap(prov)
	ss := asMap(prov["student_strength"])
	erpVendor, lmsVendor := exportERPVendors(erp)
	phoneType, phoneSource := exportPhoneTypeSource(prov, strvString(l.Phone))
	verSource, verDate, evidenceURL := exportVerification(prov, l)

	cells := []any{
		strFromMap(prov, "institution_status"),
		ssVal,
		ssStatus,
		erpVendor,
		moduleStatus(avail, "DES"),
		moduleStatus(avail, "QPMS"),
		moduleStatus(avail, "QBMS"),
		moduleStatus(avail, "ERP"),
		strFromMap(pri, "priority_tier"),
		strFromMap(pri, "outreach_recommendation"),
		strFromMap(pri, "fit_explanation"),
		activeOpportunitiesCSV(prov),
		// Phase A1
		firstNonEmptyStr(strvString(l.State), strFromMap(prov, "state")),
		strFromMap(prov, "research_city"),
		strFromMap(prov, "research_state"),
		phoneType,
		phoneSource,
		strvString(l.ContactTitle),
		strFromMap(ss, "academic_year"),
		firstNonEmptyStr(strFromMap(ss, "source_url"), strFromMap(ss, "source_type")),
		lmsVendor,
		verSource,
		verDate,
		evidenceURL,
	}
	for i := range cells {
		cells[i] = csvSafe(cells[i])
	}
	return cells
}
