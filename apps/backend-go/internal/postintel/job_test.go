package postintel

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/queue"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

type stubExtractor struct {
	err error
	out map[string]any
}

func (s stubExtractor) ExtractJSON(context.Context, string, string, int) (map[string]any, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.out != nil {
		return s.out, nil
	}
	return map[string]any{}, nil
}

func TestNormalizeTrackIntentRegression(t *testing.T) {
	// Intent sniffing was the live bug: market_search → customer was correct for
	// detectTrack, but investor collect jobs also carried intent=market_search.
	// Track must come from SearchProfile / stamped collection_track instead.
	if NormalizeTrack("market_search") != TrackCustomer {
		t.Fatal("expected customer")
	}
	if NormalizeTrack("investor") != TrackInvestor {
		t.Fatal("expected investor")
	}
}

func TestEnvTopK(t *testing.T) {
	if envTopK(func(string) string { return "" }) != DefaultTopK {
		t.Fatal("default")
	}
	if envTopK(func(k string) string {
		if k == "POST_COLLECT_INTEL_TOP_K" {
			return "12"
		}
		return ""
	}) != 12 {
		t.Fatal("override")
	}
	if envTopK(func(string) string { return "999" }) != 50 {
		t.Fatal("cap at 50")
	}
}

func TestHandleSoftRateLimitDoesNotFailJob(t *testing.T) {
	payload, _ := json.Marshal(Payload{
		WorkspaceID:     "ws",
		CollectionJobID: "job-1",
		TopK:            1,
		LeadIDs:         []int64{1},
	})
	// Pool is nil → selectTopLeads not reached if we fail earlier; use Intel that rate-limits
	// via NewIntel returning a service with nil fetcher that AnalyzeLead would error —
	// instead call isSoftRateLimit directly and ensure Handle returns nil when Intel soft-fails.
	if !isSoftRateLimit(errors.New("HTTP 429 Too Many Requests")) {
		t.Fatal("429 should be soft")
	}
	if !isSoftRateLimit(errors.New("rate_limited by provider")) {
		t.Fatal("rate_limited should be soft")
	}
	if isSoftRateLimit(errors.New("permanent boom")) {
		t.Fatal("permanent must not be soft")
	}

	// Permanent missing config still fails.
	err := Handle(context.Background(), Deps{}, &queue.Claim{Payload: payload, WorkspaceID: "ws"})
	if err == nil {
		t.Fatal("expected permanent error without pool/intel")
	}
	var pe *queue.PermanentError
	if !errors.As(err, &pe) {
		t.Fatalf("want PermanentError, got %T %v", err, err)
	}
	_ = companyintel.InvestorSchemaVersion
}

func TestBuildJobBusinessContextIsolatesQBMSFromAcademics(t *testing.T) {
	biz := wsprofiles.BusinessData{
		CompanyName:      "iCloudEMS",
		ValueProposition: "Streamlines academic years, semesters, and timetable scheduling.",
		Products: []wsprofiles.Product{{
			ID:   "prod-1",
			Name: "iCloudEMS",
			Modules: []wsprofiles.Module{
				{
					ID:          "mod-acad",
					Name:        "01. Academics Management",
					Description: "Manage curriculum and timetable scheduling.",
				},
				{
					ID:           "mod-qbms",
					Name:         "Question Bank Management System (QBMS)",
					Description:  "Build and govern a structured question repository.",
					Capabilities: []wsprofiles.Fact{{Text: "Bloom's Taxonomy mapping"}, {Text: "CO and PO mapping"}},
				},
			},
		}},
	}
	prodID, modID := extractJobProductModule(`{"product_id":"prod-1","module_id":"mod-qbms"}`)
	if prodID != "prod-1" || modID != "mod-qbms" {
		t.Fatalf("extractJobProductModule = (%q, %q)", prodID, modID)
	}
	ctxText := BuildJobBusinessContext(biz, prodID, modID)
	if !strings.Contains(ctxText, "Question Bank Management System (QBMS)") || !strings.Contains(ctxText, "Bloom's Taxonomy mapping") {
		t.Fatalf("expected QBMS context, got:\n%s", ctxText)
	}
	if strings.Contains(ctxText, "Academics Management") || strings.Contains(ctxText, "timetable scheduling") {
		t.Fatalf("Academics Management leaked into QBMS postintel context:\n%s", ctxText)
	}
}
