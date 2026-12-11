package signalscan

import (
	"context"
	"encoding/json"
	"strings"
)

// detectOpportunities classifies Higher-Ed active-requirement signals from already
// available lead fields (description, field_provenance, hiring_signals) — no social
// login scraping and no new paid search APIs.
func detectOpportunities(ctx context.Context, d Deps, workspaceID string, leads []Lead, cap int) []Detected {
	if cap < 0 {
		cap = 0
	}
	if cap < len(leads) {
		leads = leads[:cap]
	}
	now := d.now()
	var out []Detected
	for _, lead := range leads {
		if ctx.Err() != nil {
			break
		}
		if lead.Company == "" {
			continue
		}
		text, sourceURL := opportunityTextFromLead(lead)
		hits := ClassifyOpportunityText(text, sourceURL, now)
		for _, h := range hits {
			naturalKey := h.SignalType + ":" + hashExcerpt(h.EvidenceExcerpt)
			out = append(out, Detected{
				ID:              ScanSignalID(workspaceID, lead.ID, h.SignalType, naturalKey, now),
				WorkspaceID:     workspaceID,
				LeadID:          lead.ID,
				CompanyEntityID: lead.CompanyEntityID,
				Company:         lead.Company,
				SignalType:      h.SignalType,
				Title:           h.Title,
				Description:     h.Summary + " Evidence: " + h.EvidenceExcerpt,
				Source:          "official_website",
				SourceURL:       firstNonEmpty(h.SourceURL, sourceURL),
				Weight:          h.Weight,
			})
		}
	}
	return out
}

func opportunityTextFromLead(lead Lead) (text, sourceURL string) {
	var blob map[string]any
	if len(lead.Input) > 0 {
		_ = json.Unmarshal(lead.Input, &blob)
	}
	parts := []string{lead.Description}
	if blob != nil {
		for _, k := range []string{"description", "notes", "hiring_signals", "company_need"} {
			if s, ok := blob[k].(string); ok && strings.TrimSpace(s) != "" {
				parts = append(parts, s)
			}
		}
		if fp, ok := blob["field_provenance"].(string); ok && strings.TrimSpace(fp) != "" {
			parts = append(parts, fp)
		}
		if w, ok := blob["website"].(string); ok {
			sourceURL = strings.TrimSpace(w)
		}
		if u, ok := blob["source_url"].(string); ok && sourceURL == "" {
			sourceURL = strings.TrimSpace(u)
		}
	}
	if lead.Website != "" && sourceURL == "" {
		sourceURL = lead.Website
	}
	return strings.Join(parts, "\n"), sourceURL
}

func hashExcerpt(s string) string {
	s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	if len(s) > 48 {
		s = s[:48]
	}
	if s == "" {
		return "empty"
	}
	return s
}

func firstNonEmpty(xs ...string) string {
	for _, s := range xs {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}
