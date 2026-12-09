package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collectintent"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/httpx"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestCollectProfilesEndpointAndParse(t *testing.T) {
	r := httpx.NewRouter()
	RegisterSearchProfiles(r, leadgenDeps(true, true))
	if got := r.Patterns(); len(got) != 1 || got[0] != "GET /api/collect/profiles" {
		t.Fatalf("RegisterSearchProfiles patterns = %v", got)
	}
	h := &collectRoutes{d: Deps{}, maxChars: 1000}

	t.Run("list_presets", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/collect/profiles", nil)
		h.profiles(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET profiles status = %d", rec.Code)
		}
		var body struct {
			Profiles []searchprofile.PresetSummary `json:"profiles"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, p := range body.Profiles {
			seen[p.ProfileID] = true
		}
		for _, want := range []string{
			searchprofile.PresetIDB2BSaaS,
			searchprofile.PresetIDInvestors,
			searchprofile.PresetIDChannelPartner,
			searchprofile.PresetIDEduICloudEMS,
		} {
			if !seen[want] {
				t.Fatalf("missing preset %q in %v", want, body.Profiles)
			}
		}
	})

	t.Run("parse_profile_id_and_custom_search_profile", func(t *testing.T) {
		payload := `{
			"query": "AI EdTech platform raising Seed round",
			"profile_id": "startup_investors",
			"search_profile": {
				"objective": "both",
				"target_industries": ["Artificial Intelligence", "EdTech"],
				"investment_stage": ["Pre-Seed", "Seed"],
				"decision_maker_titles": ["Managing Partner", "Principal"],
				"geography": {"cities": ["Bangalore", "San Francisco"]},
				"exclusion_rules": {"excluded_keywords": ["coaching"]}
			}
		}`
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/collect", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		cb, ok := h.parse(rec, req)
		if !ok {
			t.Fatalf("parse failed: %d %s", rec.Code, rec.Body.String())
		}
		if cb.ProfileID != "startup_investors" {
			t.Fatalf("ProfileID = %q", cb.ProfileID)
		}
		if cb.SearchProfile == nil || cb.SearchProfile.Objective != "both" || cb.SearchProfile.ProfileID != "startup_investors" {
			t.Fatalf("SearchProfile = %+v", cb.SearchProfile)
		}
		if len(cb.SearchProfile.InvestmentStage) != 2 || cb.SearchProfile.InvestmentStage[1] != "Seed" {
			t.Fatalf("InvestmentStage = %v", cb.SearchProfile.InvestmentStage)
		}
	})

	t.Run("appendSearchProfileToDetails_preserves_legacy_intent_fields", func(t *testing.T) {
		dec := collectintent.Decide("AI recruitment platform", nil)
		base := collectIntentDetails(dec)
		prof := searchprofile.PresetB2BSaaSCustomers()
		merged, ok := appendSearchProfileToDetails(base, prof)
		if !ok {
			t.Fatal("expected appendSearchProfileToDetails ok=true")
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(merged), &m); err != nil {
			t.Fatal(err)
		}
		if m["intent"] == nil || m["search_profile"] == nil {
			t.Fatalf("expected both legacy intent and search_profile in %v", m)
		}
	})
}
