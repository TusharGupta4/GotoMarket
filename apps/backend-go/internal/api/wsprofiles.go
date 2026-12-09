package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/config"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/egress"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/httpx"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/identity"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/llm"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/secrets"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/settings"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

// RegisterWorkspaceProfiles mounts Business & Target Profile APIs (Phases 1–2).
func RegisterWorkspaceProfiles(r *httpx.Router, d Deps) {
	if d.Pool == nil {
		return
	}
	h := &wsProfileRoutes{
		d:     d,
		store: &wsprofiles.Store{Pool: d.Pool},
	}
	authn := identity.Authenticate(d.Signer, d.Identity)
	workspace := identity.Workspace(d.Identity)
	reader := identity.RequireRole("tables.read", "viewer", "editor", "admin")
	writer := identity.RequireRole("tables.write", "editor", "admin")

	r.Handle("GET /api/workspace-profiles", http.HandlerFunc(h.list), authn, workspace, reader)
	r.Handle("GET /api/workspace-profiles/current", http.HandlerFunc(h.current), authn, workspace, reader)
	r.Handle("POST /api/workspace-profiles/recommend-target", http.HandlerFunc(h.recommendTarget), authn, workspace, writer)
	r.Handle("GET /api/workspace-profiles/{id}", http.HandlerFunc(h.get), authn, workspace, reader)
	r.Handle("POST /api/workspace-profiles", http.HandlerFunc(h.upsertDraft), authn, workspace, writer)
	r.Handle("POST /api/workspace-profiles/{id}/approve", http.HandlerFunc(h.approve), authn, workspace, writer)
	r.Handle("POST /api/workspace-profiles/{id}/acknowledge-stale", http.HandlerFunc(h.ackStale), authn, workspace, writer)
	r.Handle("POST /api/workspace-profiles/suggest", http.HandlerFunc(h.suggest), authn, workspace, writer)
}

type wsProfileRoutes struct {
	d     Deps
	store *wsprofiles.Store
}

func (h *wsProfileRoutes) wsID(r *http.Request) string {
	wc, _ := identity.WorkspaceFrom(r.Context())
	return wc.WorkspaceID
}

func (h *wsProfileRoutes) list(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if kind != "" && !wsprofiles.ValidKind(kind) {
		httpx.Detail(w, http.StatusBadRequest, "invalid kind")
		return
	}
	opt := wsprofiles.ListOptions{Kind: kind, Status: status}
	if _, ok := r.URL.Query()["scope_key"]; ok {
		opt.FilterScope = true
		opt.ExactScopeKey = r.URL.Query().Get("scope_key")
	}
	items, err := h.store.ListOpts(r.Context(), h.wsID(r), opt)
	if err != nil {
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	if items == nil {
		items = []wsprofiles.Profile{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"profiles": items})
}

func (h *wsProfileRoutes) current(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if !wsprofiles.ValidKind(kind) {
		httpx.Detail(w, http.StatusBadRequest, "kind is required")
		return
	}
	ws := h.wsID(r)
	productID := strings.TrimSpace(r.URL.Query().Get("product_id"))
	moduleID := strings.TrimSpace(r.URL.Query().Get("module_id"))
	scopeKey := strings.TrimSpace(r.URL.Query().Get("scope_key"))
	if scopeKey == "" {
		built, _, _, err := wsprofiles.NormalizeScopeFields(kind, "", productID, moduleID)
		if err != nil {
			httpx.Detail(w, http.StatusBadRequest, err.Error())
			return
		}
		scopeKey = built
	}
	prefer := strings.TrimSpace(r.URL.Query().Get("prefer"))
	var (
		p   wsprofiles.Profile
		err error
	)
	switch prefer {
	case "draft":
		p, err = h.store.CurrentDraftScoped(r.Context(), ws, kind, scopeKey)
		if errors.Is(err, wsprofiles.ErrNotFound) {
			p, err = h.store.CurrentApprovedScoped(r.Context(), ws, kind, scopeKey)
		}
	default:
		p, err = h.store.CurrentApprovedScoped(r.Context(), ws, kind, scopeKey)
		if errors.Is(err, wsprofiles.ErrNotFound) {
			p, err = h.store.CurrentDraftScoped(r.Context(), ws, kind, scopeKey)
		}
	}
	if errors.Is(err, wsprofiles.ErrNotFound) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"profile": nil})
		return
	}
	if err != nil {
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"profile": p})
}

func (h *wsProfileRoutes) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := h.store.GetByID(r.Context(), h.wsID(r), id)
	if errors.Is(err, wsprofiles.ErrNotFound) {
		httpx.Detail(w, http.StatusNotFound, "profile not found")
		return
	}
	if err != nil {
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"profile": p})
}

func (h *wsProfileRoutes) upsertDraft(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		httpx.Detail(w, http.StatusBadRequest, "invalid body")
		return
	}
	var req wsprofiles.UpsertDraftRequest
	if err := json.Unmarshal(body, &req); err != nil {
		httpx.Detail(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !wsprofiles.ValidKind(req.Kind) {
		httpx.Detail(w, http.StatusBadRequest, "invalid kind")
		return
	}
	if len(req.Data) == 0 {
		req.Data = json.RawMessage(`{}`)
	}
	p, err := h.store.UpsertDraft(r.Context(), h.wsID(r), req)
	if err != nil {
		if errors.Is(err, wsprofiles.ErrInvalidKind) || errors.Is(err, wsprofiles.ErrInvalidTargetScope) {
			httpx.Detail(w, http.StatusBadRequest, err.Error())
			return
		}
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"profile": p})
}

func (h *wsProfileRoutes) approve(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := h.store.ApproveDraft(r.Context(), h.wsID(r), id)
	if errors.Is(err, wsprofiles.ErrNotFound) {
		httpx.Detail(w, http.StatusNotFound, "draft not found")
		return
	}
	if errors.Is(err, wsprofiles.ErrInvalidStatus) {
		httpx.Detail(w, http.StatusConflict, "only drafts can be approved")
		return
	}
	if err != nil {
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"profile": p})
}

func (h *wsProfileRoutes) ackStale(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := h.store.AcknowledgeStale(r.Context(), h.wsID(r), id)
	if errors.Is(err, wsprofiles.ErrNotFound) {
		httpx.Detail(w, http.StatusNotFound, "profile not found")
		return
	}
	if errors.Is(err, wsprofiles.ErrStaleRequiresReapprove) {
		httpx.Detail(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"profile": p})
}

func (h *wsProfileRoutes) suggest(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		httpx.Detail(w, http.StatusBadRequest, "invalid body")
		return
	}
	var req wsprofiles.SuggestRequest
	if err := json.Unmarshal(body, &req); err != nil {
		httpx.Detail(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(req.Website) == "" && strings.TrimSpace(req.ProductSummary) == "" {
		httpx.Detail(w, http.StatusBadRequest, "website or product_summary is required")
		return
	}
	svc := &wsprofiles.Service{Store: h.store, LLM: h.llmExtract(r), Fetcher: h.siteFetcher(), Log: h.d.Log}
	data, err := svc.SuggestBusiness(r.Context(), req)
	if err != nil {
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"suggestion": data})
}

func (h *wsProfileRoutes) recommendTarget(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		httpx.Detail(w, http.StatusBadRequest, "invalid body")
		return
	}
	var req wsprofiles.RecommendTargetRequest
	if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			httpx.Detail(w, http.StatusBadRequest, "invalid JSON")
			return
		}
	}
	if req.Kind == "" {
		req.Kind = wsprofiles.KindCustomerICP
	}
	svc := &wsprofiles.Service{Store: h.store, LLM: h.llmExtract(r), Fetcher: h.siteFetcher(), Log: h.d.Log}
	data, profile, err := svc.RecommendTargetStrategy(r.Context(), h.wsID(r), req)
	if err != nil {
		if errors.Is(err, wsprofiles.ErrNotFound) || strings.Contains(err.Error(), "approved business profile required") {
			httpx.Detail(w, http.StatusConflict, "approved business profile required before recommending a target strategy")
			return
		}
		if errors.Is(err, wsprofiles.ErrInvalidKind) || errors.Is(err, wsprofiles.ErrInvalidTargetScope) {
			httpx.Detail(w, http.StatusBadRequest, err.Error())
			return
		}
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"suggestion": data,
		"profile":    profile,
		"status":     "draft",
		"auto_approved": false,
	})
}

func (h *wsProfileRoutes) siteFetcher() *leadweb.Fetcher {
	if w := h.d.leadweb(); w != nil && w.Fetch != nil {
		return w.Fetch
	}
	appEnv := h.d.Config.AppEnv
	if appEnv == "" {
		appEnv = h.d.getenv()("APP_ENV")
	}
	f := leadweb.NewFetcher(nil, nil, nil, appEnv, h.d.EgressAllowHosts)
	f.SetRawHTTP(egress.NewClientForEnv(appEnv, h.d.EgressAllowHosts))
	return f
}

func (h *wsProfileRoutes) llmExtract(r *http.Request) wsprofiles.LLMExtract {
	if h.d.Pool == nil || h.d.Registry == nil || h.d.Envelope == nil {
		return nil
	}
	cfg, err := config.LLMFrom(h.d.getenv())
	if err != nil {
		return nil
	}
	app := &settings.App{Store: secrets.NewPgStore(h.d.Pool), Env: h.d.Envelope, Secret: h.d.Registry.SecretSet(), Getenv: h.d.getenv()}
	usage := &llm.PgUsage{Pool: h.d.Pool}
	c := llm.New(llm.Options{
		Settings: app, HTTP: llm.OperatorClient(h.d.EgressAllowHosts, app), Usage: usage,
		WorkspaceID: h.wsID(r), Config: cfg, Registry: h.d.Registry, Log: h.d.Log,
	})
	return func(ctx context.Context, prompt, system string, maxTokens int) (map[string]any, error) {
		return c.ExtractJSON(ctx, prompt, system, maxTokens)
	}
}
