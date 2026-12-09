//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/audit"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/config"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/httpx"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/identity"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/testpg"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

type wsProfilesEnv struct {
	mcpEnv
}

func newWSProfilesEnv(t *testing.T) wsProfilesEnv {
	t.Helper()
	pool := testpg.NewAppPool(t, 4)
	st := identity.NewStore(pool)
	r := httpx.NewRouter()
	r.Use(httpx.RequestID(), audit.Middleware(pool, nil))
	d := Deps{
		Pool:     pool,
		Signer:   testSigner,
		Identity: st,
		Config:   config.APIConfig{},
		DataDir:  t.TempDir(),
	}
	RegisterWorkspaceProfiles(r, d)
	RegisterBusinessDocuments(r, d)
	e := wsProfilesEnv{mcpEnv: mcpEnv{env: env{h: r.Handler(), st: st}, pool: pool}}
	e.purgeWSProfiles()
	t.Cleanup(e.purgeWSProfiles)
	return e
}

func (e wsProfilesEnv) purgeWSProfiles() {
	ctx := context.Background()
	for _, ws := range []string{"ws-alpha", "ws-beta"} {
		_ = tenancy.InWorkspace(ctx, e.pool, ws, func(tx pgx.Tx) error {
			_, _ = tx.Exec(ctx, `DELETE FROM business_documents`)
			_, _ = tx.Exec(ctx, `DELETE FROM workspace_profiles`)
			return nil
		})
	}
}

func (e wsProfilesEnv) req(t *testing.T, method, path, user, ws string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, body)
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	if user != "" {
		for k, v := range bearer(user) {
			r.Header.Set(k, v)
		}
	}
	if ws != "" {
		r.Header.Set("X-Workspace-Id", ws)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec
}

func multipartUploadBody(t *testing.T, filename, content string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

func TestWorkspaceProfilesAndDocsAuthRBACAndIsolation(t *testing.T) {
	e := newWSProfilesEnv(t)

	// Users & workspaces:
	// - alice: admin in ws-alpha
	// - vicki: viewer in ws-alpha
	// - bob: admin in ws-beta
	// - erin: member of neither workspace
	e.seed(t, "alice", pythonHash, true, "user", false)
	e.seed(t, "vicki", pythonHash, true, "user", false)
	e.seed(t, "bob", pythonHash, true, "user", false)
	e.seed(t, "erin", pythonHash, true, "user", false)

	alice := e.mustUserByName(t, "alice")
	vicki := e.mustUserByName(t, "vicki")
	bob := e.mustUserByName(t, "bob")

	e.workspace(t, "ws-alpha", alice.ID)
	e.workspace(t, "ws-beta", bob.ID)
	e.member(t, "ws-alpha", alice.ID, "admin")
	e.member(t, "ws-alpha", vicki.ID, "viewer")
	e.member(t, "ws-beta", bob.ID, "admin")

	// 1. Unauthenticated requests must be rejected with 401.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/workspace-profiles"},
		{http.MethodGet, "/api/workspace-profiles/current?kind=business"},
		{http.MethodPost, "/api/workspace-profiles"},
		{http.MethodGet, "/api/workspace-profiles/business/documents"},
		{http.MethodPost, "/api/workspace-profiles/business/documents"},
		{http.MethodPost, "/api/workspace-profiles/business/extract-website"},
	} {
		if rec := e.req(t, tc.method, tc.path, "", "", nil, ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without auth: got %d, want 401", tc.method, tc.path, rec.Code)
		}
	}

	// 2. Non-member (erin) must be rejected with 403 on ws-alpha.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/workspace-profiles"},
		{http.MethodPost, "/api/workspace-profiles"},
		{http.MethodGet, "/api/workspace-profiles/business/documents"},
		{http.MethodPost, "/api/workspace-profiles/business/documents"},
	} {
		if rec := e.req(t, tc.method, tc.path, "erin", "ws-alpha", nil, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s non-member: got %d, want 403 (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 3. Alice creates and approves a business profile in ws-alpha.
	draftBody := `{"kind":"business","name":"Business Profile","data":{"company_name":"Alpha Corp"}}`
	rec := e.req(t, http.MethodPost, "/api/workspace-profiles", "alice", "ws-alpha", bytes.NewBufferString(draftBody), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("create draft: got %d (%s)", rec.Code, rec.Body.String())
	}
	var profResp struct {
		Profile struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"profile"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &profResp); err != nil || profResp.Profile.ID == "" {
		t.Fatalf("decode created profile: %v (%s)", err, rec.Body.String())
	}
	alphaProfID := profResp.Profile.ID

	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/"+alphaProfID+"/approve", "alice", "ws-alpha", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("approve draft: got %d (%s)", rec.Code, rec.Body.String())
	}

	// 4. Alice uploads a business document in ws-alpha.
	upBuf, upCT := multipartUploadBody(t, "brochure.txt", "Alpha Corp Platform")
	rec = e.req(t, http.MethodPost, "/api/workspace-profiles/business/documents", "alice", "ws-alpha", upBuf, upCT)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload doc: got %d (%s)", rec.Code, rec.Body.String())
	}
	var docResp struct {
		Document struct {
			ID string `json:"id"`
		} `json:"document"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &docResp); err != nil || docResp.Document.ID == "" {
		t.Fatalf("decode uploaded doc: %v (%s)", err, rec.Body.String())
	}
	alphaDocID := docResp.Document.ID

	// 5. RBAC: viewer (vicki) can read ws-alpha resources (200) but cannot write (403).
	for _, path := range []string{
		"/api/workspace-profiles",
		"/api/workspace-profiles/current?kind=business",
		"/api/workspace-profiles/" + alphaProfID,
		"/api/workspace-profiles/business/documents",
		"/api/workspace-profiles/business/documents/" + alphaDocID,
	} {
		if rec := e.req(t, http.MethodGet, path, "vicki", "ws-alpha", nil, ""); rec.Code != http.StatusOK {
			t.Fatalf("viewer GET %s: got %d (%s)", path, rec.Code, rec.Body.String())
		}
	}

	vBuf, vCT := multipartUploadBody(t, "viewer.txt", "nope")
	for _, tc := range []struct {
		method, path string
		body         io.Reader
		ct           string
	}{
		{http.MethodPost, "/api/workspace-profiles", bytes.NewBufferString(draftBody), "application/json"},
		{http.MethodPost, "/api/workspace-profiles/" + alphaProfID + "/approve", nil, ""},
		{http.MethodPost, "/api/workspace-profiles/" + alphaProfID + "/acknowledge-stale", nil, ""},
		{http.MethodPost, "/api/workspace-profiles/suggest", bytes.NewBufferString(`{"website":"https://example.com"}`), "application/json"},
		{http.MethodPost, "/api/workspace-profiles/business/documents", vBuf, vCT},
		{http.MethodDelete, "/api/workspace-profiles/business/documents/" + alphaDocID, nil, ""},
		{http.MethodPost, "/api/workspace-profiles/business/documents/" + alphaDocID + "/extract", nil, ""},
		{http.MethodPost, "/api/workspace-profiles/business/extract-website", bytes.NewBufferString(`{"website":"https://example.com"}`), "application/json"},
	} {
		if rec := e.req(t, tc.method, tc.path, "vicki", "ws-alpha", tc.body, tc.ct); rec.Code != http.StatusForbidden {
			t.Fatalf("viewer %s %s: got %d, want 403 (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 6. Cross-workspace isolation: bob (admin of ws-beta) must not see or mutate ws-alpha data.
	if rec := e.req(t, http.MethodGet, "/api/workspace-profiles", "bob", "ws-beta", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("bob list profiles: got %d", rec.Code)
	} else if !bytes.Contains(rec.Body.Bytes(), []byte(`"profiles":[]`)) {
		t.Fatalf("bob list profiles leaked ws-alpha data: %s", rec.Body.String())
	}
	if rec := e.req(t, http.MethodGet, "/api/workspace-profiles/business/documents", "bob", "ws-beta", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("bob list docs: got %d", rec.Code)
	} else if !bytes.Contains(rec.Body.Bytes(), []byte(`"documents":[]`)) {
		t.Fatalf("bob list docs leaked ws-alpha data: %s", rec.Body.String())
	}

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/workspace-profiles/" + alphaProfID},
		{http.MethodPost, "/api/workspace-profiles/" + alphaProfID + "/approve"},
		{http.MethodPost, "/api/workspace-profiles/" + alphaProfID + "/acknowledge-stale"},
		{http.MethodGet, "/api/workspace-profiles/business/documents/" + alphaDocID},
		{http.MethodGet, "/api/workspace-profiles/business/documents/" + alphaDocID + "/download"},
		{http.MethodDelete, "/api/workspace-profiles/business/documents/" + alphaDocID},
		{http.MethodPost, "/api/workspace-profiles/business/documents/" + alphaDocID + "/extract"},
	} {
		if rec := e.req(t, tc.method, tc.path, "bob", "ws-beta", nil, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("cross-workspace %s %s: got %d, want 404 (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 7. Owner (alice) can download and delete her own document.
	if rec := e.req(t, http.MethodGet, "/api/workspace-profiles/business/documents/"+alphaDocID+"/download", "alice", "ws-alpha", nil, ""); rec.Code != http.StatusOK || rec.Body.String() != "Alpha Corp Platform" {
		t.Fatalf("alice download doc: got %d %q", rec.Code, rec.Body.String())
	}
	if rec := e.req(t, http.MethodDelete, "/api/workspace-profiles/business/documents/"+alphaDocID, "alice", "ws-alpha", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("alice delete doc: got %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestPhase2ScopedTargetStrategiesAndEndToEnd(t *testing.T) {
	e := newWSProfilesEnv(t)
	e.seed(t, "alice", pythonHash, true, "user", false)
	e.seed(t, "vicki", pythonHash, true, "user", false)
	e.seed(t, "bob", pythonHash, true, "user", false)

	alice := e.mustUserByName(t, "alice")
	vicki := e.mustUserByName(t, "vicki")
	bob := e.mustUserByName(t, "bob")

	e.workspace(t, "ws-alpha", alice.ID)
	e.workspace(t, "ws-beta", bob.ID)
	e.member(t, "ws-alpha", alice.ID, "admin")
	e.member(t, "ws-alpha", vicki.ID, "viewer")
	e.member(t, "ws-beta", bob.ID, "admin")

	// 1. Auth & RBAC on recommend-target.
	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/recommend-target", "", "", bytes.NewBufferString(`{"kind":"customer_icp"}`), "application/json"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated recommend-target: got %d, want 401", rec.Code)
	}
	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/recommend-target", "vicki", "ws-alpha", bytes.NewBufferString(`{"kind":"customer_icp"}`), "application/json"); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer recommend-target: got %d, want 403", rec.Code)
	}

	// 2. Recommend before approved Business Profile returns 409 Conflict.
	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/recommend-target", "alice", "ws-alpha", bytes.NewBufferString(`{"kind":"customer_icp"}`), "application/json"); rec.Code != http.StatusConflict {
		t.Fatalf("recommend without approved business: got %d, want 409 (%s)", rec.Code, rec.Body.String())
	}

	// 3. Invalid scope combinations return 400 Bad Request.
	if rec := e.req(t, http.MethodGet, "/api/workspace-profiles/current?kind=customer_icp&module_id=mod-acad", "alice", "ws-alpha", nil, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("module_id without product_id on current: got %d, want 400", rec.Code)
	}
	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/recommend-target", "alice", "ws-alpha", bytes.NewBufferString(`{"kind":"customer_icp","module_id":"mod-acad"}`), "application/json"); rec.Code != http.StatusBadRequest {
		t.Fatalf("module_id without product_id on recommend-target: got %d, want 400 (%s)", rec.Code, rec.Body.String())
	}

	// 4. Create & approve isolated Business Profile with iCloudEMS + Academics Management + Fee Management.
	bizPayload := `{
		"kind":"business",
		"name":"Business Profile",
		"data":{
			"company_name":"iCloudEMS Test",
			"website":"https://icloudems.example",
			"one_liner":"Unified university operations platform",
			"industries":["Higher Education"],
			"geography":["India"],
			"products":[{
				"id":"prod-icloudems",
				"name":"iCloudEMS",
				"description":"Institutional ERP",
				"modules":[
					{
						"id":"mod-acad",
						"name":"Academics Management",
						"description":"Curriculum, timetable, and academic delivery",
						"capabilities":[{"text":"Curriculum and syllabus management"}],
						"problems_solved":[{"text":"Manual timetable and academic scheduling"}]
					},
					{
						"id":"mod-fee",
						"name":"Fee Management",
						"description":"Student fee configuration, collection, and reconciliation",
						"capabilities":[{"text":"Automated fee collection and reconciliation"}],
						"problems_solved":[{"text":"Manual fee reconciliation errors"}]
					}
				]
			},{
				"id":"prod-other",
				"name":"Other Suite",
				"modules":[{"id":"mod-other","name":"Other Module"}]
			}]
		}
	}`
	rec := e.req(t, http.MethodPost, "/api/workspace-profiles", "alice", "ws-alpha", bytes.NewBufferString(bizPayload), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("create business draft: %d %s", rec.Code, rec.Body.String())
	}
	var bizDraft struct {
		Profile wsprofiles.Profile `json:"profile"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &bizDraft)
	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/"+bizDraft.Profile.ID+"/approve", "alice", "ws-alpha", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("approve business v1: %d %s", rec.Code, rec.Body.String())
	}

	// 4b. Unknown product_id, unknown module_id, and cross-product module_id must return 400 Bad Request.
	for _, body := range []string{
		`{"kind":"customer_icp","product_id":"prod-missing"}`,
		`{"kind":"customer_icp","product_id":"prod-icloudems","module_id":"mod-missing"}`,
		`{"kind":"customer_icp","product_id":"prod-icloudems","module_id":"mod-other"}`,
	} {
		if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/recommend-target", "alice", "ws-alpha", bytes.NewBufferString(body), "application/json"); rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid product/module %s: got %d, want 400 (%s)", body, rec.Code, rec.Body.String())
		}
	}

	// 4c. Valid product-level recommendation without module_id succeeds as draft.
	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/recommend-target", "alice", "ws-alpha", bytes.NewBufferString(`{"kind":"customer_icp","product_id":"prod-icloudems"}`), "application/json"); rec.Code != http.StatusOK {
		t.Fatalf("product-level recommend-target: got %d (%s)", rec.Code, rec.Body.String())
	}

	// 5. Generate Customer Target Strategy for Academics Management -> saved as draft, never auto-approved.
	rec = e.req(t, http.MethodPost, "/api/workspace-profiles/recommend-target", "alice", "ws-alpha", bytes.NewBufferString(`{"kind":"customer_icp","product_id":"prod-icloudems","module_id":"mod-acad"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("recommend academics: %d %s", rec.Code, rec.Body.String())
	}
	var acadResp struct {
		AutoApproved bool                  `json:"auto_approved"`
		Status       string                `json:"status"`
		Suggestion   wsprofiles.TargetData `json:"suggestion"`
		Profile      wsprofiles.Profile    `json:"profile"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &acadResp)
	if acadResp.AutoApproved || acadResp.Profile.Status != wsprofiles.StatusDraft {
		t.Fatalf("recommend must stay draft and auto_approved=false: %+v", acadResp)
	}
	if acadResp.Profile.ScopeKey != wsprofiles.BuildScopeKey(wsprofiles.KindCustomerICP, "prod-icloudems", "mod-acad") {
		t.Fatalf("unexpected academics scope_key: %q", acadResp.Profile.ScopeKey)
	}
	if acadResp.Suggestion.AIRationale == "" || len(acadResp.Suggestion.InferredAssumptions) == 0 {
		t.Fatalf("expected AI rationale and inferred assumptions: %+v", acadResp.Suggestion)
	}

	// 6. Generate Customer Target Strategy for Fee Management -> coexists independently.
	rec = e.req(t, http.MethodPost, "/api/workspace-profiles/recommend-target", "alice", "ws-alpha", bytes.NewBufferString(`{"kind":"customer_icp","product_id":"prod-icloudems","module_id":"mod-fee"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("recommend fee: %d %s", rec.Code, rec.Body.String())
	}
	var feeResp struct {
		Profile wsprofiles.Profile `json:"profile"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &feeResp)
	if feeResp.Profile.ID == acadResp.Profile.ID || feeResp.Profile.ScopeKey != wsprofiles.BuildScopeKey(wsprofiles.KindCustomerICP, "prod-icloudems", "mod-fee") {
		t.Fatalf("fee strategy did not isolate from academics: acad=%+v fee=%+v", acadResp.Profile, feeResp.Profile)
	}

	// Scoped list & current return independent drafts.
	rec = e.req(t, http.MethodGet, "/api/workspace-profiles?kind=customer_icp", "alice", "ws-alpha", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list customer_icp: %d", rec.Code)
	}
	var listResp struct {
		Profiles []wsprofiles.Profile `json:"profiles"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Profiles) != 3 {
		t.Fatalf("expected 3 coexisting customer strategies (product + 2 modules), got %d", len(listResp.Profiles))
	}
	rec = e.req(t, http.MethodGet, "/api/workspace-profiles/current?kind=customer_icp&product_id=prod-icloudems&module_id=mod-fee&prefer=draft", "alice", "ws-alpha", nil, "")
	var curFee struct {
		Profile wsprofiles.Profile `json:"profile"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &curFee)
	if curFee.Profile.ID != feeResp.Profile.ID {
		t.Fatalf("scoped current mismatch: got %q want %q", curFee.Profile.ID, feeResp.Profile.ID)
	}

	// 7. Generate Investor Target Strategy -> remains company-level (empty scope_key).
	rec = e.req(t, http.MethodPost, "/api/workspace-profiles/recommend-target", "alice", "ws-alpha", bytes.NewBufferString(`{"kind":"investor_target","product_id":"prod-icloudems","module_id":"mod-acad"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("recommend investor: %d %s", rec.Code, rec.Body.String())
	}
	var invResp struct {
		Profile wsprofiles.Profile `json:"profile"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &invResp)
	if invResp.Profile.ScopeKey != "" || invResp.Profile.Status != wsprofiles.StatusDraft {
		t.Fatalf("investor strategy must be company-level draft: %+v", invResp.Profile)
	}

	// 8. Cross-workspace isolation: bob (ws-beta) cannot see or approve ws-alpha strategies.
	if rec := e.req(t, http.MethodGet, "/api/workspace-profiles/"+acadResp.Profile.ID, "bob", "ws-beta", nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace get strategy: got %d, want 404", rec.Code)
	}
	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/"+acadResp.Profile.ID+"/approve", "bob", "ws-beta", nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace approve strategy: got %d, want 404", rec.Code)
	}

	// 9. Unapproved draft cannot drive autonomous discovery; approved can; stale cannot.
	store := &wsprofiles.Store{Pool: e.pool}
	if _, err := store.RequireUsableTargetStrategy(t.Context(), "ws-alpha", wsprofiles.KindCustomerICP, acadResp.Profile.ScopeKey); err == nil {
		t.Fatal("expected unapproved draft to fail RequireUsableTargetStrategy")
	}
	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/"+acadResp.Profile.ID+"/approve", "alice", "ws-alpha", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("approve academics strategy: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := store.RequireUsableTargetStrategy(t.Context(), "ws-alpha", wsprofiles.KindCustomerICP, acadResp.Profile.ScopeKey); err != nil {
		t.Fatalf("expected approved strategy to be usable: %v", err)
	}

	// Update & approve Business Profile v2 -> academics strategy becomes stale and unusable; ack-stale returns 409.
	rec = e.req(t, http.MethodPost, "/api/workspace-profiles", "alice", "ws-alpha", bytes.NewBufferString(bizPayload), "application/json")
	var bizDraft2 struct {
		Profile wsprofiles.Profile `json:"profile"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &bizDraft2)
	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/"+bizDraft2.Profile.ID+"/approve", "alice", "ws-alpha", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("approve business v2: %d", rec.Code)
	}
	if rec := e.req(t, http.MethodPost, "/api/workspace-profiles/"+acadResp.Profile.ID+"/acknowledge-stale", "alice", "ws-alpha", nil, ""); rec.Code != http.StatusConflict {
		t.Fatalf("acknowledge-stale on approved strategy: got %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	if _, err := store.RequireUsableTargetStrategy(t.Context(), "ws-alpha", wsprofiles.KindCustomerICP, acadResp.Profile.ScopeKey); err == nil {
		t.Fatal("expected stale approved strategy to fail RequireUsableTargetStrategy")
	}
}
