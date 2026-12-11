package api

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadsread"
)

// Batch 1 + Step 7 CSV columns appended after the legacy 27-column header.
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
			return s
		}
		return ""
	}
	return strFromMap(entry, "status")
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

// exportEnrichmentCells returns Batch 1 + opportunity cells derived from field_provenance.
func exportEnrichmentCells(l leadsread.Lead) []any {
	prov := exportProvenanceMap(l.FieldProvenance)
	ssVal, ssStatus := studentStrengthCells(prov)
	erp := asMap(prov["erp_detection"])
	avail := asMap(prov["module_availability"])
	pri := priorityFitMap(prov)
	cells := []any{
		strFromMap(prov, "institution_status"),
		ssVal,
		ssStatus,
		strFromMap(erp, "vendor"),
		moduleStatus(avail, "DES"),
		moduleStatus(avail, "QPMS"),
		moduleStatus(avail, "QBMS"),
		moduleStatus(avail, "ERP"),
		strFromMap(pri, "priority_tier"),
		strFromMap(pri, "outreach_recommendation"),
		strFromMap(pri, "fit_explanation"),
		activeOpportunitiesCSV(prov),
	}
	for i := range cells {
		cells[i] = csvSafe(cells[i])
	}
	return cells
}
