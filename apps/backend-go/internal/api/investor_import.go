package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collect"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/httpx"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/identity"
)

const maxInvestorImportBody = 2 << 20

// RegisterInvestorImport mounts POST /api/investors/import (CSV or JSON VC seed rows).
func RegisterInvestorImport(r *httpx.Router, d Deps) {
	h := &investorImportRoutes{d: d}
	authn := identity.Authenticate(d.Signer, d.Identity)
	workspace := identity.Workspace(d.Identity)
	writer := identity.RequireRole("tables.write", "editor", "admin")
	r.Handle("POST /api/investors/import", http.HandlerFunc(h.importSeed), authn, workspace, writer)
	r.Handle("GET /api/investors/seed", http.HandlerFunc(h.listSeed), authn, workspace, identity.RequireRole("tables.read", "viewer", "editor", "admin"))
}

type investorImportRoutes struct{ d Deps }

func (h *investorImportRoutes) listSeed(w http.ResponseWriter, _ *http.Request) {
	entries := collect.LoadVCSeed()
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"investors": entries, "count": len(entries)})
}

func (h *investorImportRoutes) importSeed(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxInvestorImportBody))
	if err != nil {
		httpx.Detail(w, http.StatusRequestEntityTooLarge, "Request body too large")
		return
	}
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	var entries []collect.VCSeedEntry
	switch {
	case strings.Contains(ct, "csv") || strings.HasPrefix(strings.TrimSpace(string(raw)), "name,"):
		entries, err = collect.ParseInvestorImportCSV(strings.NewReader(string(raw)))
	default:
		entries, err = collect.ParseInvestorImportJSON(raw)
	}
	if err != nil {
		httpx.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(entries) == 0 {
		httpx.Detail(w, http.StatusBadRequest, "no investor rows found")
		return
	}
	for i := range entries {
		if entries[i].Source == "" {
			entries[i].Source = collect.SourceTierImport
		}
	}
	// Phase 2: validate + echo parsed rows (workspace seed persistence table is deferred;
	// collect already embeds the curated pack and accepts imports for validation/preview).
	b, _ := json.Marshal(entries)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"count":   len(entries),
		"preview": json.RawMessage(b),
	})
}
