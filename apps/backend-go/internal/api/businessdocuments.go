package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/businessdocs"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/config"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/egress"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/httpx"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/identity"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/llm"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/secrets"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/settings"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/sysfiles"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

// RegisterBusinessDocuments mounts Phase 1 document upload/extract APIs.
// Routes are registered before /api/workspace-profiles/{id} so "business" is not captured as an id.
func RegisterBusinessDocuments(r *httpx.Router, d Deps) {
	if d.Pool == nil || strings.TrimSpace(d.DataDir) == "" {
		return
	}
	h := &businessDocRoutes{
		d: d,
		svc: &businessdocs.Service{
			Store:    &businessdocs.Store{Pool: d.Pool},
			Docs:     &businessdocs.LocalStore{FS: sysfiles.New(d.DataDir)},
			Profiles: &wsprofiles.Store{Pool: d.Pool},
			Log:      d.Log,
		},
	}
	authn := identity.Authenticate(d.Signer, d.Identity)
	workspace := identity.Workspace(d.Identity)
	reader := identity.RequireRole("tables.read", "viewer", "editor", "admin")
	writer := identity.RequireRole("tables.write", "editor", "admin")

	r.Handle("POST /api/workspace-profiles/business/documents", http.HandlerFunc(h.upload), authn, workspace, writer)
	r.Handle("GET /api/workspace-profiles/business/documents", http.HandlerFunc(h.list), authn, workspace, reader)
	r.Handle("GET /api/workspace-profiles/business/documents/{id}", http.HandlerFunc(h.get), authn, workspace, reader)
	r.Handle("GET /api/workspace-profiles/business/documents/{id}/download", http.HandlerFunc(h.download), authn, workspace, reader)
	r.Handle("DELETE /api/workspace-profiles/business/documents/{id}", http.HandlerFunc(h.delete), authn, workspace, writer)
	r.Handle("POST /api/workspace-profiles/business/documents/{id}/extract", http.HandlerFunc(h.extractDoc), authn, workspace, writer)
	r.Handle("POST /api/workspace-profiles/business/extract-website", http.HandlerFunc(h.extractWebsite), authn, workspace, writer)
}

type businessDocRoutes struct {
	d   Deps
	svc *businessdocs.Service
}

func (h *businessDocRoutes) wsID(r *http.Request) string {
	wc, _ := identity.WorkspaceFrom(r.Context())
	return wc.WorkspaceID
}

func (h *businessDocRoutes) withLLM(r *http.Request) *businessdocs.Service {
	svc := *h.svc
	svc.LLM = h.llmExtract(r)
	svc.Fetcher = h.siteFetcher()
	return &svc
}

func (h *businessDocRoutes) upload(w http.ResponseWriter, r *http.Request) {
	const maxMem = 1 << 20
	r.Body = http.MaxBytesReader(w, r.Body, businessdocs.MaxUploadBytes+maxMem)
	if err := r.ParseMultipartForm(maxMem); err != nil {
		httpx.Detail(w, http.StatusBadRequest, "invalid multipart upload")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		httpx.Detail(w, http.StatusBadRequest, "file is required")
		return
	}
	defer file.Close()
	meta := businessdocs.UploadMeta{
		BusinessProfileID: strings.TrimSpace(r.FormValue("business_profile_id")),
		ProductID:         strings.TrimSpace(r.FormValue("product_id")),
		ModuleID:          strings.TrimSpace(r.FormValue("module_id")),
	}
	filename := hdr.Filename
	if filename == "" {
		filename = "document"
	}
	doc, err := h.withLLM(r).Upload(r.Context(), h.wsID(r), filename, file, meta)
	if err != nil {
		writeBizDocErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"document": doc})
}

func (h *businessDocRoutes) list(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := h.svc.Store.List(r.Context(), h.wsID(r), limit)
	if err != nil {
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	if items == nil {
		items = []businessdocs.Document{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"documents": items})
}

func (h *businessDocRoutes) get(w http.ResponseWriter, r *http.Request) {
	doc, err := h.svc.Store.GetByID(r.Context(), h.wsID(r), r.PathValue("id"))
	if errors.Is(err, businessdocs.ErrNotFound) {
		httpx.Detail(w, http.StatusNotFound, "document not found")
		return
	}
	if err != nil {
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"document": doc})
}

func (h *businessDocRoutes) download(w http.ResponseWriter, r *http.Request) {
	doc, data, err := h.svc.ReadBytes(r.Context(), h.wsID(r), r.PathValue("id"))
	if errors.Is(err, businessdocs.ErrNotFound) {
		httpx.Detail(w, http.StatusNotFound, "document not found")
		return
	}
	if err != nil {
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	ct := doc.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(doc.Filename, `"`, "")+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (h *businessDocRoutes) delete(w http.ResponseWriter, r *http.Request) {
	err := h.svc.Delete(r.Context(), h.wsID(r), r.PathValue("id"))
	if errors.Is(err, businessdocs.ErrNotFound) {
		httpx.Detail(w, http.StatusNotFound, "document not found")
		return
	}
	if err != nil {
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *businessDocRoutes) extractDoc(w http.ResponseWriter, r *http.Request) {
	doc, products, err := h.withLLM(r).ExtractDocument(r.Context(), h.wsID(r), r.PathValue("id"))
	if errors.Is(err, businessdocs.ErrNotFound) {
		httpx.Detail(w, http.StatusNotFound, "document not found")
		return
	}
	if err != nil && doc.ID == "" {
		writeBizDocErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"document": doc,
		"products": products,
		"error":    errString(err),
	})
}

func (h *businessDocRoutes) extractWebsite(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		httpx.Detail(w, http.StatusBadRequest, "invalid body")
		return
	}
	var req struct {
		Website string `json:"website"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		httpx.Detail(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	products, err := h.withLLM(r).ExtractWebsite(r.Context(), h.wsID(r), req.Website)
	if err != nil {
		writeBizDocErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"products": products})
}

func writeBizDocErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, businessdocs.ErrTooLarge):
		httpx.Detail(w, http.StatusRequestEntityTooLarge, "file exceeds 10 MiB limit")
	case errors.Is(err, businessdocs.ErrUnsupported), errors.Is(err, businessdocs.ErrInvalidUpload):
		httpx.Detail(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, businessdocs.ErrNotFound):
		httpx.Detail(w, http.StatusNotFound, "document not found")
	case errors.Is(err, businessdocs.ErrForbiddenPath):
		httpx.Detail(w, http.StatusForbidden, "access denied")
	default:
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (h *businessDocRoutes) siteFetcher() *leadweb.Fetcher {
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

func (h *businessDocRoutes) llmExtract(r *http.Request) businessdocs.LLMExtract {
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
