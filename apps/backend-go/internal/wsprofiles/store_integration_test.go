package wsprofiles

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/testpg"
)

func TestWorkspaceProfilesApproveImmutableAndStaleTargets(t *testing.T) {
	pool := testpg.NewAppPool(t, 4)
	store := &Store{Pool: pool}
	ws := "ws-profiles-" + t.Name()

	bizData, _ := json.Marshal(BusinessData{
		CompanyName:      "Acme AI",
		Website:          "https://acme.ai",
		ValueProposition: "AI screening for mid-market HR",
		Industries:       []string{"HR Tech"},
	})
	draft, err := store.UpsertDraft(t.Context(), ws, UpsertDraftRequest{
		Kind: KindBusiness,
		Name: "Business Profile",
		Data: bizData,
	})
	if err != nil {
		t.Fatalf("upsert business draft: %v", err)
	}
	if draft.Status != StatusDraft || draft.Version < 1 {
		t.Fatalf("unexpected draft: %+v", draft)
	}

	approved, err := store.ApproveDraft(t.Context(), ws, draft.ID)
	if err != nil {
		t.Fatalf("approve v1: %v", err)
	}
	if approved.Status != StatusApproved || approved.Version != draft.Version {
		t.Fatalf("unexpected approved: %+v", approved)
	}
	v1ID := approved.ID

	// Target draft exists before business v2.
	targetDraft, err := store.UpsertDraft(t.Context(), ws, UpsertDraftRequest{
		Kind: KindCustomerICP,
		Name: "Customer ICP",
		Data: json.RawMessage(`{"notes":"mid-market SaaS"}`),
	})
	if err != nil {
		t.Fatalf("upsert target: %v", err)
	}
	_, err = store.ApproveDraft(t.Context(), ws, targetDraft.ID)
	if err != nil {
		t.Fatalf("approve target: %v", err)
	}

	// New business draft → approve as v2 without overwriting v1 row data.
	draft2, err := store.UpsertDraft(t.Context(), ws, UpsertDraftRequest{
		Kind: KindBusiness,
		Name: "Business Profile",
		Data: json.RawMessage(`{"company_name":"Acme AI","value_proposition":"Updated VP"}`),
	})
	if err != nil {
		t.Fatalf("upsert business draft v2: %v", err)
	}
	approved2, err := store.ApproveDraft(t.Context(), ws, draft2.ID)
	if err != nil {
		t.Fatalf("approve v2: %v", err)
	}
	if approved2.Version <= approved.Version {
		t.Fatalf("expected version bump, got v1=%d v2=%d", approved.Version, approved2.Version)
	}

	// v1 must still exist as archived with original payload.
	v1, err := store.GetByID(t.Context(), ws, v1ID)
	if err != nil {
		t.Fatalf("get v1: %v", err)
	}
	if v1.Status != StatusArchived {
		t.Fatalf("v1 status=%q, want archived", v1.Status)
	}
	var old BusinessData
	_ = json.Unmarshal(v1.Data, &old)
	if old.ValueProposition != "AI screening for mid-market HR" {
		t.Fatalf("v1 data overwritten: %+v", old)
	}

	targets, err := store.List(t.Context(), ws, KindCustomerICP, StatusApproved)
	if err != nil {
		t.Fatalf("list targets: %v", err)
	}
	if len(targets) != 1 || !targets[0].StaleContext {
		t.Fatalf("expected approved customer ICP flagged stale, got %+v", targets)
	}

	// V4.1: acknowledging alone must NOT clear stale on approved strategies.
	_, err = store.AcknowledgeStale(t.Context(), ws, targets[0].ID)
	if !errors.Is(err, ErrStaleRequiresReapprove) {
		t.Fatalf("expected ErrStaleRequiresReapprove, got %v", err)
	}
	still, err := store.GetByID(t.Context(), ws, targets[0].ID)
	if err != nil || !still.StaleContext {
		t.Fatalf("approved strategy must remain stale after ack: %+v %v", still, err)
	}
	if _, err := store.RequireUsableTargetStrategy(t.Context(), ws, KindCustomerICP, ""); !errors.Is(err, ErrStrategyNotUsable) {
		t.Fatalf("stale strategy must be unusable for discovery: %v", err)
	}
}
