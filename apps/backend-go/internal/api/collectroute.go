package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collect"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collectintent"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collectledger"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/config"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/httpx"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/identity"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadprogress"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wbcrud"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

// maxCollectBody caps the request body of POST /api/collect (Python has no cap; the query is limited to
// COLLECT_QUERY_MAX_CHARS characters, so anything near this size is not a legitimate request).
const maxCollectBody = 64 << 10

// Test seams. nil means the production behaviour.
var (
	collectNewID   func() string                                                                               // uuid4().hex
	collectEnqueue func(ctx context.Context, tx pgx.Tx, ws string, payload any, fireKey string) (int64, error) // queue insert in tx
	collectBus     func(d Deps) *leadprogress.Bus                                                              // progress bus
)

// collectEnqueueDefault enqueues the collect job (priority 1, max_retries 3, fire key set), as
// queue_service.add_job does, for the executor the cohort names: 'go' only for workspaces in the
// GO_EXECUTOR_ENABLED + GO_EXECUTOR_WORKSPACES cohort with GO_EXECUTOR_COLLECT on (plan 15
// WP-COLLECT), else 'python'.
func collectEnqueueDefault(ctx context.Context, tx pgx.Tx, ws string, payload any, fireKey string) (int64, error) {
	return collect.Enqueue(ctx, tx, "collect", ws, config.CollectExecutor(config.Getenv, ws), payload, fireKey)
}

// collectPayload is the queue payload in Python's dict order, with optional search_profile config.
type collectPayload struct {
	JobID         string                       `json:"job_id"`
	Query         string                       `json:"query"`
	Intent        string                       `json:"intent"`
	WorkspaceID   string                       `json:"workspace_id"`
	Slug          string                       `json:"slug"`
	SearchProfile *searchprofile.SearchProfile `json:"search_profile,omitempty"`
}

// collectResponse is the 200 body in Python's dict order.
type collectResponse struct {
	OK            bool                         `json:"ok"`
	JobID         string                       `json:"job_id"`
	QueueJobID    int64                        `json:"queue_job_id"`
	Query         string                       `json:"query"`
	Intent        string                       `json:"intent"`
	WorkspaceID   string                       `json:"workspace_id"`
	SearchProfile *searchprofile.SearchProfile `json:"search_profile,omitempty"`
}

type collectBody struct {
	Query         string
	QueryPresent  bool // body included "query" (even if empty)
	Intent        *string
	ProfileID     string
	SearchProfile *searchprofile.SearchProfile
	DiscoveryTier int    // 1 = 100 candidates, 2 = 500
	TargetCount   int    // optional explicit budget; wins over tier when > 0
	Mode          string // autonomous | exploratory (empty = inferred)
	SearchMode    string // combined | module | custom (optional; backward-compatible default)
	ProductID     string
	ModuleID      string
	Track         string // customer | investor (optional; defaults from profile/objective)
}

type collectCtxKey struct{}

var errCollectQueue = errors.New("collect: enqueue failed")

var (
	defaultBusOnce sync.Once
	defaultBus     *leadprogress.Bus
)

// progressBus is the process-wide leadgen progress bus on d.Redis (nil Redis: in-process deque only).
func progressBus(d Deps) *leadprogress.Bus {
	if collectBus != nil {
		return collectBus(d)
	}
	defaultBusOnce.Do(func() { defaultBus = leadprogress.NewBus(d.Redis) })
	return defaultBus
}

type collectRoutes struct {
	d        Deps
	maxChars int
}

// registerCollectRoute registers POST /api/collect (routers/leads.py start_collection): require_editor
// (tables.write; owner, admin, editor), 20/minute per workspace key.
//
// slowapi's limit runs inside the route function, after FastAPI validated the body: a 422 never counts
// against the budget, a 400 does. The same order here: the outer handler validates, then the limited
// handler runs.
func registerCollectRoute(r *httpx.Router, d Deps) {
	h := &collectRoutes{d: d, maxChars: d.Flags.Leadgen.CollectQueryMaxChars}
	if h.maxChars <= 0 {
		h.maxChars = 1000
	}
	var inner http.Handler = http.HandlerFunc(h.start)
	if d.Limiter != nil {
		inner = d.Limiter.Limit("20/minute")(inner)
	}
	outer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := h.parse(w, r)
		if !ok {
			return
		}
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), collectCtxKey{}, body)))
	})
	r.Handle("POST /api/collect", outer, identity.Authenticate(d.Signer, d.Identity), identity.Workspace(d.Identity),
		identity.RequireRole("tables.write", "editor", "admin"))
}

// RegisterSearchProfiles exposes GET /api/collect/profiles as a Go-native endpoint listing
// configurable lead discovery presets (kept separate from RegisterCollect for Python parity tests).
func RegisterSearchProfiles(r *httpx.Router, d Deps) {
	if !d.leadgenRoutesEnabled("collect") {
		return
	}
	h := &collectRoutes{d: d}
	r.Handle("GET /api/collect/profiles", http.HandlerFunc(h.profiles), identity.Authenticate(d.Signer, d.Identity),
		identity.Workspace(d.Identity))
}

func (h *collectRoutes) profiles(w http.ResponseWriter, _ *http.Request) {
	writePy(w, map[string]any{"profiles": searchprofile.ListPresets()})
}

// parse validates the CollectRequest model. query is optional for autonomous discovery
// (empty/missing + usable Target Strategy); exploratory still requires a non-empty query.
// workspace_id is validated and then ignored (tenant identity comes from the authenticated context).
func (h *collectRoutes) parse(w http.ResponseWriter, r *http.Request) (collectBody, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCollectBody))
	if err != nil {
		httpx.Detail(w, http.StatusRequestEntityTooLarge, "Request body too large")
		return collectBody{}, false
	}
	obj, errs := wbcrud.DecodeBodyObject(raw)
	if errs != nil {
		httpx.ValidationError(w, errs...)
		return collectBody{}, false
	}
	var out collectBody
	strErr := func(field string, v any) httpx.FieldError {
		return httpx.FieldError{Type: "string_type", Loc: []any{"body", field}, Msg: "Input should be a valid string", Input: v}
	}
	if v, ok := obj.Get("mode"); ok && v != nil {
		if s, isStr := v.(string); !isStr {
			errs = append(errs, strErr("mode", v))
		} else {
			out.Mode = strings.ToLower(strings.TrimSpace(s))
		}
	}
	if v, ok := obj.Get("query"); !ok {
		// Autonomous discovery may omit query; exploratory still requires the field (Python parity).
		if out.Mode != "autonomous" {
			errs = append(errs, httpx.FieldError{Type: "missing", Loc: []any{"body", "query"}, Msg: "Field required", Input: obj})
		}
	} else {
		out.QueryPresent = true
		if s, ok := v.(string); !ok {
			errs = append(errs, strErr("query", v))
		} else if n := utf8.RuneCountInString(s); n > h.maxChars {
			errs = append(errs, httpx.FieldError{Type: "string_too_long", Loc: []any{"body", "query"}, Input: s,
				Msg: fmt.Sprintf("String should have at most %d character%s", h.maxChars, plural(h.maxChars)), Ctx: map[string]any{"max_length": h.maxChars}})
		} else if strings.ContainsRune(s, 0) { // Postgres cannot store NUL; Python answers 500 (audit F12)
			errs = append(errs, httpx.FieldError{Type: "value_error", Loc: []any{"body", "query"}, Input: s,
				Msg: "Value error, string contains a NUL byte"})
		} else {
			out.Query = s
		}
	}
	if v, ok := obj.Get("intent"); ok && v != nil {
		if s, ok := v.(string); !ok {
			errs = append(errs, strErr("intent", v))
		} else if strings.ContainsRune(s, 0) {
			errs = append(errs, httpx.FieldError{Type: "value_error", Loc: []any{"body", "intent"}, Input: s,
				Msg: "Value error, string contains a NUL byte"})
		} else {
			out.Intent = &s
		}
	}
	if v, ok := obj.Get("workspace_id"); ok {
		if _, isStr := v.(string); !isStr {
			errs = append(errs, strErr("workspace_id", v))
		}
	}
	if v, ok := obj.Get("profile_id"); ok && v != nil {
		if s, isStr := v.(string); !isStr {
			errs = append(errs, strErr("profile_id", v))
		} else {
			out.ProfileID = strings.TrimSpace(s)
		}
	}
	if v, ok := obj.Get("search_profile"); ok && v != nil {
		b, merr := json.Marshal(v)
		if merr != nil {
			errs = append(errs, httpx.FieldError{Type: "dict_type", Loc: []any{"body", "search_profile"}, Msg: "Input should be a valid object", Input: v})
		} else if sp, derr := searchprofile.DecodeJSON(b); derr != nil {
			errs = append(errs, httpx.FieldError{Type: "dict_type", Loc: []any{"body", "search_profile"}, Msg: "Input should be a valid search profile object", Input: v})
		} else {
			out.SearchProfile = sp
		}
	}
	if out.ProfileID != "" {
		if out.SearchProfile == nil {
			out.SearchProfile = &searchprofile.SearchProfile{ProfileID: out.ProfileID}
		} else if out.SearchProfile.ProfileID == "" {
			out.SearchProfile.ProfileID = out.ProfileID
		}
	}
	if v, ok := obj.Get("discovery_tier"); ok && v != nil {
		switch n := v.(type) {
		case float64:
			out.DiscoveryTier = int(n)
		case int:
			out.DiscoveryTier = n
		case json.Number:
			i, _ := n.Int64()
			out.DiscoveryTier = int(i)
		default:
			errs = append(errs, httpx.FieldError{Type: "int_type", Loc: []any{"body", "discovery_tier"}, Msg: "Input should be a valid integer", Input: v})
		}
	}
	if v, ok := obj.Get("target_count"); ok && v != nil {
		switch n := v.(type) {
		case float64:
			out.TargetCount = int(n)
		case int:
			out.TargetCount = n
		case json.Number:
			i, _ := n.Int64()
			out.TargetCount = int(i)
		default:
			errs = append(errs, httpx.FieldError{Type: "int_type", Loc: []any{"body", "target_count"}, Msg: "Input should be a valid integer", Input: v})
		}
	}
	if v, ok := obj.Get("product_id"); ok && v != nil {
		if s, isStr := v.(string); !isStr {
			errs = append(errs, strErr("product_id", v))
		} else {
			out.ProductID = strings.TrimSpace(s)
		}
	}
	if v, ok := obj.Get("module_id"); ok && v != nil {
		if s, isStr := v.(string); !isStr {
			errs = append(errs, strErr("module_id", v))
		} else {
			out.ModuleID = strings.TrimSpace(s)
		}
	}
	if v, ok := obj.Get("track"); ok && v != nil {
		if s, isStr := v.(string); !isStr {
			errs = append(errs, strErr("track", v))
		} else {
			out.Track = strings.ToLower(strings.TrimSpace(s))
		}
	}
	if v, ok := obj.Get("search_mode"); ok && v != nil {
		if s, isStr := v.(string); !isStr {
			errs = append(errs, strErr("search_mode", v))
		} else {
			mode := wsprofiles.NormalizeSearchMode(s)
			if mode == "" && strings.TrimSpace(s) != "" {
				errs = append(errs, httpx.FieldError{
					Type: "value_error", Loc: []any{"body", "search_mode"}, Input: s,
					Msg: "Value error, search_mode must be combined, module, or custom",
				})
			} else {
				out.SearchMode = mode
			}
		}
	}
	if errs != nil {
		httpx.ValidationError(w, errs...)
		return collectBody{}, false
	}
	return out, true
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func newCollectJobID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40 // uuid4
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b[:])
}

func (h *collectRoutes) start(w http.ResponseWriter, r *http.Request) {
	body, _ := r.Context().Value(collectCtxKey{}).(collectBody)
	query := collectintent.PyStrip(body.Query)
	// Autonomous requires an explicit mode (empty query alone keeps Python 400 parity).
	autonomous := body.Mode == "autonomous"
	if !autonomous && query == "" {
		httpx.Detail(w, http.StatusBadRequest, "query is required")
		return
	}

	wc, _ := identity.WorkspaceFrom(r.Context())
	var (
		resolvedProfile *searchprofile.SearchProfile
		discoveryCtx    *wsprofiles.DiscoveryContext
		track           = postintel.TrackCustomer
		searchMode      = wsprofiles.DefaultSearchMode(body.SearchMode, autonomous, body.ProductID, body.ModuleID, query)
	)

	if autonomous {
		synth, sp, err := h.synthesizeAutonomous(r.Context(), wc.WorkspaceID, body)
		if err != nil {
			switch {
			case errors.Is(err, wsprofiles.ErrStrategyNotUsable):
				httpx.Detail(w, http.StatusConflict, "Approved non-stale target strategy required for autonomous discovery")
			case errors.Is(err, wsprofiles.ErrInvalidTargetScope):
				httpx.Detail(w, http.StatusBadRequest, err.Error())
			default:
				h.d.logger().Error("collect: autonomous synthesize failed", "err_type", errTypeName(err))
				httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
			}
			return
		}
		if query == "" {
			query = synth.Query
		}
		resolvedProfile = sp
		discoveryCtx = &synth.Context
		track = synth.Context.DiscoveryTrack
		if synth.SearchMode != "" {
			searchMode = synth.SearchMode
		}
	} else if body.SearchProfile != nil {
		resolvedProfile = searchprofile.Resolve(r.Context(), query, body.SearchProfile, nil)
	}
	if resolvedProfile != nil {
		if body.ProductID != "" {
			resolvedProfile.ProductID = body.ProductID
		}
		if body.ModuleID != "" {
			resolvedProfile.ModuleID = body.ModuleID
		}
		if autonomous {
			resolvedProfile.DiscoveryMode = "autonomous"
		} else {
			resolvedProfile.DiscoveryMode = "exploratory"
		}
		track = postintel.TrackFromProfile(resolvedProfile)
	}

	decision := collectintent.Decide(query, body.Intent)
	if decision.ClarificationRequired && !autonomous {
		// A successful interpretation, not an error: no ledger row and no queue row exist.
		out := wbcrud.NewObj()
		out.Set("ok", false)
		dict := decision.ToDict()
		for _, k := range dict.Keys() {
			v, _ := dict.Get(k)
			out.Set(k, v)
		}
		out.Set("message", decision.Reason)
		httpx.WriteJSON(w, http.StatusOK, out)
		return
	}
	if autonomous && decision.ClarificationRequired {
		// Autonomous synthesis already produced a concrete market query; force market_search.
		market := "market_search"
		decision = collectintent.Decide(query, &market)
	}

	jobID := newCollectJobID()
	if collectNewID != nil {
		jobID = collectNewID()
	}
	enqueue := collectEnqueueDefault
	if collectEnqueue != nil {
		enqueue = collectEnqueue
	}
	payload := collectPayload{JobID: jobID, Query: query, Intent: decision.Intent, WorkspaceID: wc.WorkspaceID, Slug: wc.Slug, SearchProfile: resolvedProfile}
	intentJSON := collectIntentDetails(decision)
	if resolvedProfile != nil {
		if enhanced, ok := appendSearchProfileToDetails(intentJSON, resolvedProfile); ok {
			intentJSON = enhanced
		}
	}
	var tier, target int
	if autonomous {
		tier, target = collect.ResolveAutonomousDiscoveryTarget(body.DiscoveryTier, body.TargetCount)
	} else {
		tier, target = collect.ResolveDiscoveryTarget(body.DiscoveryTier, body.TargetCount)
	}
	resume := collect.DiscoveryResume{StrategyPages: map[string]int{}}
	intentJSON = collect.MergeDiscoveryIntoDetails(intentJSON, collect.DiscoveryPlan{
		Tier: tier, TargetCount: target, Resume: resume,
	})
	intentJSON = collect.MergeCollectionTrackIntoDetails(intentJSON, track, resolvedProfile)
	if discoveryCtx != nil {
		discoveryCtx.SynthesizedPlan.Tier = tier
		discoveryCtx.SynthesizedPlan.TargetCount = target
		intentJSON = collect.MergeDiscoveryContextPins(intentJSON, map[string]any{
			"business_profile_version": discoveryCtx.BusinessProfileVersion,
			"product_id":               discoveryCtx.ProductID,
			"module_id":                discoveryCtx.ModuleID,
			"target_strategy_id":       discoveryCtx.TargetStrategyID,
			"target_strategy_version":  discoveryCtx.TargetStrategyVersion,
			"business_objective":       discoveryCtx.BusinessObjective,
			"discovery_track":          discoveryCtx.DiscoveryTrack,
			"mode":                     discoveryCtx.Mode,
			"search_mode":              searchMode,
			"synthesized_plan":         discoveryCtx.SynthesizedPlan,
		})
	} else if autonomous {
		intentJSON = collect.MergeDiscoveryContextPins(intentJSON, map[string]any{"mode": "autonomous", "search_mode": searchMode})
	} else {
		intentJSON = collect.MergeDiscoveryContextPins(intentJSON, map[string]any{"mode": "exploratory", "search_mode": searchMode})
	}

	var queueID int64
	// The ledger row and the queue row commit together or not at all (Python cannot: two databases, so it
	// compensates with a failed row; here a rolled-back transaction leaves nothing behind).
	err := wc.Tx(r.Context(), func(tx pgx.Tx) error {
		// Seed pan-India / state-scoped city cursor from durable workspace_settings.
		// City-level overrides skip this so they never corrupt India-wide or state cursors.
		if collect.IsPanIndiaCityRotation(resolvedProfile, query) {
			strategyID := ""
			if discoveryCtx != nil {
				strategyID = discoveryCtx.TargetStrategyID
			}
			stateScope := collect.IndiaDiscoveryStateScope(resolvedProfile, query)
			poolLen := len(collect.IndiaCityRotationPool())
			if stateScope != "" {
				if cities := collect.IndiaDiscoveryCities(resolvedProfile, query); len(cities) > 0 {
					poolLen = len(cities)
				}
			}
			if st, loadErr := collect.LoadCityRotationState(r.Context(), tx, wc.WorkspaceID, strategyID, track, stateScope); loadErr == nil {
				if st.CityCursor > 0 || len(st.VisitedCities) > 0 || st.CycleNumber > 0 {
					plan := collect.ParseDiscoveryPlan(intentJSON)
					collect.ApplyCityRotationToResume(&plan.Resume, st)
					intentJSON = collect.MergeDiscoveryIntoDetails(intentJSON, plan)
					pins := map[string]any{
						"city_cursor_before":   st.CityCursor,
						"visited_cities_count": len(st.VisitedCities),
						"total_city_pool":      poolLen,
						"cycle_number":         st.CycleNumber,
					}
					if stateScope != "" {
						pins["research_state"] = stateScope
					}
					intentJSON = collect.MergeDiscoveryContextPins(intentJSON, map[string]any{
						"city_rotation": pins,
					})
				}
			}
		}
		if err := collectledger.Create(r.Context(), tx, wc.WorkspaceID, jobID, query, decision.Intent, intentJSON, time.Now().UTC()); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE collection_jobs SET tier = $1
			WHERE id = $2 AND workspace_id = current_setting('app.workspace_id', true)`, tier, jobID); err != nil {
			return err
		}
		id, err := enqueue(r.Context(), tx, wc.WorkspaceID, payload, "collect:"+wc.WorkspaceID+":"+jobID)
		if err != nil {
			h.d.logger().Error("collect: enqueue failed", "err_type", errTypeName(err))
			return errCollectQueue
		}
		queueID = id
		return nil
	})
	if errors.Is(err, errCollectQueue) {
		httpx.Detail(w, http.StatusServiceUnavailable, "Collection queue unavailable")
		return
	}
	if err != nil {
		h.d.logger().Error("collect: create failed", "err_type", errTypeName(err))
		httpx.Detail(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}

	// After the commit: a subscriber that sees the event can already read the job. A Redis failure never
	// fails the request (the bus swallows it and keeps the in-process copy).
	ectx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	progressBus(h.d).EmitOrdered(ectx, wc.WorkspaceID, "job_created", leadprogress.Obj{
		{Key: "job_id", Val: jobID},
		{Key: "query", Val: query},
		{Key: "workspace_id", Val: wc.WorkspaceID},
		{Key: "message", Val: "Collection queued: " + query},
	})
	httpx.WriteJSON(w, http.StatusOK, collectResponse{OK: true, JobID: jobID, QueueJobID: queueID, Query: query,
		Intent: decision.Intent, WorkspaceID: wc.WorkspaceID, SearchProfile: resolvedProfile})
}

type autonomousSynth struct {
	Query      string
	Context    wsprofiles.DiscoveryContext
	SearchMode string
}

func (h *collectRoutes) synthesizeAutonomous(ctx context.Context, workspaceID string, body collectBody) (autonomousSynth, *searchprofile.SearchProfile, error) {
	if h.d.Pool == nil {
		return autonomousSynth{}, nil, wsprofiles.ErrStrategyNotUsable
	}
	store := &wsprofiles.Store{Pool: h.d.Pool}
	svc := &wsprofiles.Service{Store: store}

	biz, bizProf, err := svc.LoadApprovedBusiness(ctx, workspaceID)
	if err != nil {
		return autonomousSynth{}, nil, err
	}
	if bizProf.ID == "" {
		return autonomousSynth{}, nil, wsprofiles.ErrStrategyNotUsable
	}

	kind := wsprofiles.KindCustomerICP
	objective := searchprofile.ObjectiveCustomers
	track := postintel.TrackCustomer
	switch body.Track {
	case "investor", "investors":
		kind = wsprofiles.KindInvestorTarget
		objective = searchprofile.ObjectiveInvestors
		track = postintel.TrackInvestor
	}
	if body.SearchProfile != nil {
		role := searchprofile.EffectiveTargetRole(body.SearchProfile)
		if role != "" {
			kind = wsprofiles.TargetKindForObjective(role)
		}
		if body.SearchProfile.Objective != "" {
			objective = body.SearchProfile.Objective
		}
	}
	if kind == wsprofiles.KindInvestorTarget {
		track = postintel.TrackInvestor
		objective = searchprofile.ObjectiveInvestors
	}

	productID, moduleID := body.ProductID, body.ModuleID
	searchMode := wsprofiles.DefaultSearchMode(body.SearchMode, true, productID, moduleID, "")
	scopeKey := ""
	if kind == wsprofiles.KindCustomerICP {
		if searchMode == wsprofiles.SearchModeCombined {
			// Product-scoped strategy for all-module persona merge.
			scopeKey = wsprofiles.BuildScopeKey(kind, productID, "")
		} else {
			scopeKey = wsprofiles.BuildScopeKey(kind, productID, moduleID)
		}
	}
	target, targetProf, err := svc.LoadUsableTarget(ctx, workspaceID, kind, scopeKey)
	if err != nil {
		return autonomousSynth{}, nil, err
	}

	product, module, err := findAutonomousProductModule(biz, productID, moduleID)
	if err != nil {
		return autonomousSynth{}, nil, err
	}
	if product.ID != "" {
		productID = product.ID
	}
	if searchMode != wsprofiles.SearchModeCombined && module.ID != "" {
		moduleID = module.ID
	}

	tier, targetCount := collect.ResolveAutonomousDiscoveryTarget(body.DiscoveryTier, body.TargetCount)
	plan, core := wsprofiles.SynthesizeDiscoveryPlan(biz, target, kind, product, module, tier, targetCount)

	sp := body.SearchProfile
	if sp == nil {
		sp = &searchprofile.SearchProfile{}
	} else {
		cp := *sp
		sp = &cp
	}
	sp.Objective = objective
	sp.ProductID = productID
	sp.ModuleID = moduleID
	sp.DiscoveryMode = "autonomous"
	sp.IsLegacyDefault = false
	wsprofiles.ApplyToSearchProfile(sp, biz, target, kind)
	if searchMode == wsprofiles.SearchModeCombined && productID != "" {
		modules := wsprofiles.ModulesUnderProduct(biz, productID)
		wsprofiles.ApplyCombinedProductContext(sp, biz, productID)
		wsprofiles.ApplyCombinedModuleResearch(&plan, product, modules)
		moduleID = "" // combined: no single-module pin
		sp.ModuleID = ""
	} else {
		wsprofiles.ApplyProductModuleContext(sp, biz, productID, moduleID)
	}
	wsprofiles.ApplySynthesizedPlanToProfileWithTarget(sp, plan, kind, target)
	// Autonomous profiles must not merge SaaS/edu legacy presets via Resolve.
	sp = wsprofiles.FinalizeAutonomousProfile(sp, core)

	dctx := wsprofiles.DiscoveryContext{
		BusinessProfileVersion: bizProf.Version,
		ProductID:              productID,
		ModuleID:               moduleID,
		TargetStrategyID:       targetProf.ID,
		TargetStrategyVersion:  targetProf.Version,
		BusinessObjective:      objective,
		DiscoveryTrack:         track,
		Mode:                   "autonomous",
		SynthesizedPlan:        plan,
	}
	return autonomousSynth{Query: core, Context: dctx, SearchMode: searchMode}, sp, nil
}

func findAutonomousProductModule(biz wsprofiles.BusinessData, productID, moduleID string) (wsprofiles.Product, wsprofiles.Module, error) {
	if productID == "" && moduleID == "" {
		return wsprofiles.Product{}, wsprofiles.Module{}, nil
	}
	return wsprofiles.FindProductModule(biz, productID, moduleID)
}

func appendSearchProfileToDetails(baseJSON string, sp *searchprofile.SearchProfile) (string, bool) {
	if sp == nil {
		return baseJSON, false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(baseJSON), &m); err != nil || m == nil {
		return baseJSON, false
	}
	m["search_profile"] = sp
	b, err := json.Marshal(m)
	if err != nil {
		return baseJSON, false
	}
	return string(b), true
}

// collectIntentDetails is json.dumps(decision.to_dict()): default separators (", " and ": "), keys in
// to_dict order, ensure_ascii=True. The jobs routes parse it back with json.loads.
func collectIntentDetails(d collectintent.Decision) string {
	var b bytes.Buffer
	pyDumpsDefault(&b, d.ToDict())
	return b.String()
}

func pyDumpsDefault(b *bytes.Buffer, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case string:
		pyASCIIString(b, x)
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			pyDumpsDefault(b, e)
		}
		b.WriteByte(']')
	case *wbcrud.Obj:
		b.WriteByte('{')
		for i, k := range x.Keys() {
			if i > 0 {
				b.WriteString(", ")
			}
			pyASCIIString(b, k)
			b.WriteString(": ")
			e, _ := x.Get(k)
			pyDumpsDefault(b, e)
		}
		b.WriteByte('}')
	default:
		panic(fmt.Sprintf("collect: unsupported decision value %T", v))
	}
}

// pyASCIIString is json.dumps(s) with ensure_ascii=True: non-ASCII as \uXXXX (surrogate pairs above the BMP).
func pyASCIIString(b *bytes.Buffer, s string) {
	const hexd = "0123456789abcdef"
	u := func(c rune) {
		b.WriteString(`\u`)
		b.WriteByte(hexd[c>>12&0xf])
		b.WriteByte(hexd[c>>8&0xf])
		b.WriteByte(hexd[c>>4&0xf])
		b.WriteByte(hexd[c&0xf])
	}
	b.WriteByte('"')
	for _, c := range s {
		switch {
		case c == '"':
			b.WriteString(`\"`)
		case c == '\\':
			b.WriteString(`\\`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\f':
			b.WriteString(`\f`)
		case c < 0x20:
			u(c)
		case c < 0x80:
			b.WriteRune(c)
		case c >= 0x10000:
			c -= 0x10000
			u(0xd800 + c>>10)
			u(0xdc00 + c&0x3ff)
		default:
			u(c)
		}
	}
	b.WriteByte('"')
}
