package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/buysignals"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/httpx"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/signals"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
)

type timelineSignal struct {
	ID           string          `json:"id"`
	SignalType   string          `json:"signal_type"`
	Title        string          `json:"title,omitempty"`
	Description  string          `json:"description,omitempty"`
	Source       string          `json:"source,omitempty"`
	SourceURL    string          `json:"source_url,omitempty"`
	Weight       *int64          `json:"weight,omitempty"`
	CreatedAt    *float64        `json:"created_at,omitempty"`
	Confidence   float64         `json:"confidence"`
	FreshWeight  float64         `json:"fresh_weight"`
	IntentAffect bool            `json:"intent_affect"`
	Meta         *buysignals.Meta `json:"meta,omitempty"`
}

type leadTimelineResponse struct {
	LeadID               int64                                       `json:"lead_id"`
	Company              string                                      `json:"company,omitempty"`
	Website              string                                      `json:"website,omitempty"`
	CompanyIntelligence  *leadIntelligenceResponse                   `json:"company_intelligence,omitempty"`
	InvestorIntelligence *companyintel.InvestorIntelligenceResult    `json:"investor_intelligence,omitempty"`
	ProductFit           *companyintel.ProductFitAssessment          `json:"product_fit,omitempty"`
	ThesisAlignment      *companyintel.ThesisAlignmentAssessment     `json:"thesis_alignment,omitempty"`
	Signals              []timelineSignal                            `json:"signals"`
}

// GET /api/lead/{lead_id}/intelligence-timeline — grounded research + signal timeline with
// freshness decay and confidence (Phase 3).
func (h *llmRoutes) leadTimeline(w http.ResponseWriter, r *http.Request) {
	id, none, ok := pathLeadID(w, r, nil)
	if !ok {
		return
	}
	if none {
		id = 0
	}
	ws := h.wsID(r)
	lead, err := h.store.Load(r.Context(), ws, id)
	if err != nil {
		h.internal(w, "lead timeline load", err)
		return
	}
	if lead == nil {
		httpx.Detail(w, http.StatusNotFound, leadNotFound)
		return
	}

	out := leadTimelineResponse{
		LeadID:  int64(lead.ID),
		Company: lead.Company,
		Website: companyintel.NormalizeWebsiteIdentity(orStr(lead.Website)),
		Signals: []timelineSignal{},
	}
	now := time.Now().UTC()
	website := orStr(lead.Website)

	if h.intelStore != nil && website != "" {
		if res, hit, err := h.intelStore.LoadCached(r.Context(), ws, website, lead.Company, now); err == nil && hit {
			resp := intelligenceResponseFor(int64(lead.ID), res)
			out.CompanyIntelligence = &resp
		}
		if inv, hit, err := h.intelStore.LoadInvestorCached(r.Context(), ws, website, lead.Company, now); err == nil && hit {
			out.InvestorIntelligence = &inv
		}
	}
	// Phase 4 fit assessments (version-pinned enrichment_cache entries).
	if h.d.Pool != nil && website != "" {
		pins := fitPinsFromLeadProvenance(orStr(lead.FieldProvenance))
		if pf, hit, err := companyintel.LoadProductFitCached(r.Context(), h.d.Pool, ws, website, lead.Company, pins, now); err == nil && hit {
			out.ProductFit = &pf
		}
		if th, hit, err := companyintel.LoadThesisAlignmentCached(r.Context(), h.d.Pool, ws, website, lead.Company, pins, now); err == nil && hit {
			out.ThesisAlignment = &th
		}
	}

	leadID := int64(lead.ID)
	_ = tenancy.InWorkspace(r.Context(), h.d.Pool, ws, func(tx pgx.Tx) error {
		rows, err := signals.List(r.Context(), tx, "", &leadID, 100, 0)
		if err != nil {
			return err
		}
		for _, s := range rows {
			item := timelineSignal{
				ID: s.ID,
			}
			if s.SignalType != nil {
				item.SignalType = *s.SignalType
			}
			if s.Title != nil {
				item.Title = *s.Title
			}
			if s.Description != nil {
				item.Description = *s.Description
			}
			if s.Source != nil {
				item.Source = *s.Source
			}
			if s.SourceURL != nil {
				item.SourceURL = *s.SourceURL
			}
			item.Weight = s.Weight
			item.CreatedAt = s.CreatedAt

			meta, ok := buysignals.ParseMeta(item.Description)
			if !ok {
				base := 5.0
				if s.Weight != nil {
					base = float64(*s.Weight)
				}
				occ := now
				if s.CreatedAt != nil {
					occ = time.Unix(0, int64(*s.CreatedAt*1e9)).UTC()
				}
				meta = buysignals.BuildMeta(item.SignalType, item.Source, item.SourceURL, base, occ, true)
			}
			item.Meta = &meta
			item.Confidence = meta.Confidence
			item.IntentAffect = meta.IntentAffect
			occ := now
			if meta.OccurredAt != "" {
				if t, err := time.Parse(time.RFC3339, meta.OccurredAt); err == nil {
					occ = t
				}
			} else if s.CreatedAt != nil {
				occ = time.Unix(0, int64(*s.CreatedAt*1e9)).UTC()
			}
			item.FreshWeight = buysignals.EffectiveWeight(meta.BaseWeight, meta.Confidence, now, occ)
			out.Signals = append(out.Signals, item)
		}
		return nil
	})

	httpx.WriteJSON(w, http.StatusOK, out)
}

func fitPinsFromLeadProvenance(raw string) companyintel.FitPins {
	var pins companyintel.FitPins
	if strings.TrimSpace(raw) == "" {
		return pins
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return pins
	}
	if fit, ok := m["phase4_fit"].(map[string]any); ok {
		if v, ok := fit["product_id"].(string); ok {
			pins.ProductID = v
		}
		if v, ok := fit["module_id"].(string); ok {
			pins.ModuleID = v
		}
		if v, ok := fit["target_strategy_id"].(string); ok {
			pins.TargetStrategyID = v
		}
		if v, ok := fit["business_profile_version"].(float64); ok && v > 0 {
			pins.BusinessProfileVersion = int(v)
		}
		if v, ok := fit["target_strategy_version"].(float64); ok && v > 0 {
			pins.TargetStrategyVersion = int(v)
		}
	}
	// Prefer score_history newest snapshot pins when present.
	if hist, ok := m["score_history"].([]any); ok && len(hist) > 0 {
		if row, ok := hist[0].(map[string]any); ok {
			if v, ok := row["product_id"].(string); ok && pins.ProductID == "" {
				pins.ProductID = v
			}
			if v, ok := row["module_id"].(string); ok && pins.ModuleID == "" {
				pins.ModuleID = v
			}
			if v, ok := row["target_strategy_id"].(string); ok && pins.TargetStrategyID == "" {
				pins.TargetStrategyID = v
			}
			if v, ok := row["business_profile_version"].(float64); ok && pins.BusinessProfileVersion == 0 {
				pins.BusinessProfileVersion = int(v)
			}
			if v, ok := row["target_strategy_version"].(float64); ok && pins.TargetStrategyVersion == 0 {
				pins.TargetStrategyVersion = int(v)
			}
		}
	}
	return pins
}
