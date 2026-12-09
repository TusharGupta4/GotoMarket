package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/httpx"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadsread"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

type intelFlight struct {
	done chan struct{}
	res  companyintel.CompanyIntelligenceResult
	err  error
}

type investorIntelligencePayload struct {
	SchemaVersion      int                      `json:"schema_version"`
	Status             string                   `json:"status"`
	WorkspaceID        string                   `json:"workspace_id,omitempty"`
	Website            string                   `json:"website"`
	FundName           string                   `json:"fund_name"`
	ExtractedAt        string                   `json:"extracted_at"`
	Cached             bool                     `json:"cached,omitempty"`
	InvestmentThesis   []companyintel.SourcedFact `json:"investment_thesis"`
	PreferredSectors   []companyintel.SourcedFact `json:"preferred_sectors"`
	FundingStages      []companyintel.SourcedFact `json:"funding_stages"`
	Geography          []companyintel.SourcedFact `json:"geography"`
	PortfolioCompanies []companyintel.SourcedFact `json:"portfolio_companies"`
	CheckSize          []companyintel.SourcedFact `json:"check_size"`
	TeamRoles          []companyintel.SourcedFact `json:"team_roles"`
	SourceURLs         []string                   `json:"source_urls"`
	Confidence         float64                    `json:"confidence"`
	Unverified         []companyintel.SourcedFact `json:"unverified"`
	MissingFields      []string                   `json:"missing_fields"`
	Discovery          companyintel.DiscoveryMeta `json:"discovery"`
}

type leadIntelligenceResponse struct {
	LeadID               int64                            `json:"lead_id"`
	Track                string                           `json:"track,omitempty"`
	CompanyEntityID      string                           `json:"company_entity_id,omitempty"`
	Website              string                           `json:"website,omitempty"`
	CompanyName          string                           `json:"company_name,omitempty"`
	SchemaVersion        int                              `json:"schema_version"`
	Status               string                           `json:"status"`
	Cached               bool                             `json:"cached"`
	ExtractedAt          string                           `json:"extracted_at,omitempty"`
	Discovery            companyintel.DiscoveryMeta       `json:"discovery"`
	Verified             companyintel.IntelligenceFields  `json:"verified"`
	Unverified           companyintel.IntelligenceFields  `json:"unverified"`
	Supplementary        companyintel.SupplementaryFields `json:"supplementary"`
	InvestorIntelligence *investorIntelligencePayload     `json:"investor_intelligence,omitempty"`
	Errors               []string                         `json:"errors,omitempty"`
}

func intelligenceResponseFor(leadID int64, res companyintel.CompanyIntelligenceResult) leadIntelligenceResponse {
	return leadIntelligenceResponse{
		LeadID:          leadID,
		CompanyEntityID: res.CompanyEntityID,
		Website:         res.Website,
		CompanyName:     res.CompanyName,
		SchemaVersion:   res.SchemaVersion,
		Status:          res.Status,
		Cached:          res.Cached,
		ExtractedAt:     res.ExtractedAt,
		Discovery:       res.Discovery,
		Verified:        res.Verified,
		Unverified:      res.Unverified,
		Supplementary:   res.Supplementary,
		Errors:          res.Errors,
	}
}

// jsonEvent writes one structured JSON SSE frame (`data: {...}\n\n`).
func (s sseOut) jsonEvent(payload map[string]any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = io.WriteString(s.w, "data: ")
	_, _ = s.w.Write(b)
	_, _ = io.WriteString(s.w, "\n\n")
	if s.f != nil {
		s.f.Flush()
	}
}

// GET /api/lead/{lead_id}/intelligence: returns the latest workspace-scoped
// cached/persisted company intelligence result for the lead, or
// {"status": "not_analyzed", ...} if the lead has not been analyzed yet.
func (h *llmRoutes) leadIntelligence(w http.ResponseWriter, r *http.Request) {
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
		h.internal(w, "lead intelligence load", err)
		return
	}
	if lead == nil {
		httpx.Detail(w, http.StatusNotFound, leadNotFound)
		return
	}

	website := strings.TrimSpace(orStr(lead.Website))
	track := "customer"
	if isInvestorLeadRecord(lead) {
		track = "investor"
	}
	emptyResp := leadIntelligenceResponse{
		LeadID:        int64(lead.ID),
		Track:         track,
		Website:       companyintel.NormalizeWebsiteIdentity(website),
		CompanyName:   lead.Company,
		SchemaVersion: companyintel.SchemaVersion,
		Status:        "not_analyzed",
		Cached:        false,
	}
	if h.intelStore == nil || website == "" {
		httpx.WriteJSON(w, http.StatusOK, emptyResp)
		return
	}

	now := time.Now().UTC()
	if track == "investor" {
		inv, invHit, invErr := h.intelStore.LoadInvestorCached(r.Context(), ws, website, lead.Company, now)
		if invErr != nil {
			h.internal(w, "investor intelligence cache read", invErr)
			return
		}
		if invHit {
			resp := leadIntelligenceResponse{
				LeadID:               int64(lead.ID),
				Track:                "investor",
				Website:              inv.Website,
				CompanyName:          inv.FundName,
				SchemaVersion:        inv.SchemaVersion,
				Status:               inv.Status,
				Cached:               inv.Cached,
				ExtractedAt:          inv.ExtractedAt,
				Discovery:            inv.Discovery,
				InvestorIntelligence: buildInvestorIntelligencePayload(inv),
			}
			if eid, eerr := h.intelStore.ResolveCompanyEntityID(r.Context(), ws, int32(lead.ID)); eerr == nil {
				resp.CompanyEntityID = eid
			}
			httpx.WriteJSON(w, http.StatusOK, resp)
			return
		}
	}

	res, hit, err := h.intelStore.LoadCached(r.Context(), ws, website, lead.Company, now)
	if err != nil {
		h.internal(w, "lead intelligence cache read", err)
		return
	}
	if !hit {
		httpx.WriteJSON(w, http.StatusOK, emptyResp)
		return
	}
	if res.CompanyEntityID == "" {
		if eid, eerr := h.intelStore.ResolveCompanyEntityID(r.Context(), ws, int32(lead.ID)); eerr == nil {
			res.CompanyEntityID = eid
		}
	}
	resp := intelligenceResponseFor(int64(lead.ID), res)
	resp.Track = track
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func isInvestorLeadRecord(lead *leadsread.Lead) bool {
	if lead == nil {
		return false
	}
	spec := strings.ToLower(strings.TrimSpace(orStr(lead.Specialization)))
	if strings.HasPrefix(spec, "investor") {
		return true
	}
	raw := strings.TrimSpace(orStr(lead.FieldProvenance))
	if raw == "" || !strings.HasPrefix(raw, "{") {
		return false
	}
	var prov map[string]any
	if json.Unmarshal([]byte(raw), &prov) != nil {
		return false
	}
	if tt, _ := prov["target_type"].(string); strings.EqualFold(tt, "investor") {
		return true
	}
	if qm, _ := prov["qualification_module"].(string); strings.EqualFold(qm, "investor") {
		return true
	}
	if pid, _ := prov["profile_id"].(string); strings.EqualFold(pid, "startup_investors") {
		return true
	}
	return false
}

func buildInvestorIntelligencePayload(inv companyintel.InvestorIntelligenceResult) *investorIntelligencePayload {
	var sectors, checkSize []companyintel.SourcedFact
	for _, f := range inv.Thesis {
		low := strings.ToLower(f.Category + " " + f.Value + " " + f.Details + " " + f.Quote)
		if strings.Contains(f.Category, "sector") || strings.Contains(f.Category, "industry") {
			sectors = append(sectors, f)
		}
		if strings.Contains(low, "check") || strings.Contains(low, "cheque") || strings.Contains(low, "ticket") ||
			strings.Contains(low, "₹") || strings.Contains(low, "$") {
			checkSize = append(checkSize, f)
		}
	}
	urlSeen := map[string]bool{}
	var sourceURLs []string
	addURL := func(u string) {
		u = strings.TrimSpace(u)
		if u != "" && !urlSeen[u] {
			urlSeen[u] = true
			sourceURLs = append(sourceURLs, u)
		}
	}
	var confSum float64
	var confN int
	for _, group := range [][]companyintel.SourcedFact{inv.Thesis, inv.Stages, inv.Geography, inv.Portfolio, inv.TeamRoles} {
		for _, f := range group {
			addURL(f.SourceURL)
			if f.Confidence > 0 {
				confSum += f.Confidence
				confN++
			}
		}
	}
	for _, u := range inv.Discovery.PagesAnalyzed {
		addURL(u)
	}
	conf := 0.0
	if confN > 0 {
		conf = float64(int((confSum/float64(confN))*100+0.5)) / 100
	}
	var missing []string
	if len(inv.Thesis) == 0 {
		missing = append(missing, "investment_thesis")
	}
	if len(sectors) == 0 {
		missing = append(missing, "preferred_sectors")
	}
	if len(inv.Stages) == 0 {
		missing = append(missing, "funding_stages")
	}
	if len(inv.Geography) == 0 {
		missing = append(missing, "geography")
	}
	if len(inv.Portfolio) == 0 {
		missing = append(missing, "portfolio_companies")
	}
	if len(checkSize) == 0 {
		missing = append(missing, "check_size")
	}
	if len(inv.TeamRoles) == 0 {
		missing = append(missing, "team_roles")
	}
	return &investorIntelligencePayload{
		SchemaVersion:      inv.SchemaVersion,
		Status:             inv.Status,
		WorkspaceID:        inv.WorkspaceID,
		Website:            inv.Website,
		FundName:           inv.FundName,
		ExtractedAt:        inv.ExtractedAt,
		Cached:             inv.Cached,
		InvestmentThesis:   nonNilFacts(inv.Thesis),
		PreferredSectors:   nonNilFacts(sectors),
		FundingStages:      nonNilFacts(inv.Stages),
		Geography:          nonNilFacts(inv.Geography),
		PortfolioCompanies: nonNilFacts(inv.Portfolio),
		CheckSize:          nonNilFacts(checkSize),
		TeamRoles:          nonNilFacts(inv.TeamRoles),
		SourceURLs:         nonNilStrings(sourceURLs),
		Confidence:         conf,
		Unverified:         nonNilFacts(inv.Unverified),
		MissingFields:      nonNilStrings(missing),
		Discovery:          inv.Discovery,
	}
}

func nonNilFacts(xs []companyintel.SourcedFact) []companyintel.SourcedFact {
	if xs == nil {
		return []companyintel.SourcedFact{}
	}
	return xs
}

func nonNilStrings(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

// companyIntelligence handles POST /api/lead/{lead_id}/enrich?action=company_intelligence.
// Concurrent requests for the same (workspace, lead_id) coalesce on one in-flight
// analysis run so duplicate clicks do not launch parallel crawls or LLM calls.
func (e *enrichRun) companyIntelligence() {
	website := strings.TrimSpace(orStr(e.lead.Website))
	if website == "" {
		e.out.event("step", "error", "message", "Lead has no website URL to analyze")
		return
	}
	e.out.event("step", "start", "action", "company_intelligence",
		"message", fmt.Sprintf("Analyzing %s...", website))

	res, err := e.h.runCompanyIntelligence(e.ctx, e.ws, int32(e.lead.ID), e.lead.Company, website, e.forceRefresh)
	if err != nil {
		e.fail("company_intelligence", err)
		return
	}

	resp := intelligenceResponseFor(int64(e.lead.ID), res)
	if res.Status == "robots_blocked" {
		msg := crawlStopMessage(res.Discovery.RobotsOutcome)
		e.out.jsonEvent(map[string]any{
			"step":    "result",
			"action":  "company_intelligence",
			"cached":  res.Cached,
			"message": msg,
			"payload": resp,
		})
		e.out.event("step", "error", "message", msg)
		return
	}

	msg := fmt.Sprintf("Analyzed %d pages (%d verified, %d unverified)",
		len(res.Discovery.PagesAnalyzed), res.Verified.TotalCount(), res.Unverified.TotalCount())
	if res.Cached {
		msg = "Loaded cached company intelligence (" + msg + ")"
	}
	e.out.jsonEvent(map[string]any{
		"step":    "result",
		"action":  "company_intelligence",
		"cached":  res.Cached,
		"message": msg,
		"payload": resp,
	})
	e.out.jsonEvent(map[string]any{
		"step":             "saved",
		"action":           "company_intelligence",
		"message":          fmt.Sprintf("Saved %d verified claims", res.Verified.TotalCount()),
		"verified_count":   res.Verified.TotalCount(),
		"unverified_count": res.Unverified.TotalCount(),
	})
	e.out.jsonEvent(map[string]any{
		"step":   "done",
		"action": "company_intelligence",
		"status": res.Status,
		"cached": res.Cached,
	})
}

// crawlStopMessage explains why a crawl produced no pages. "robots_blocked" is the service's status for every
// seed-level stop, so the robots outcome decides the wording: a refused address or an unreachable site is not a
// robots policy.
func crawlStopMessage(outcome leadweb.RobotsOutcome) string {
	switch outcome {
	case leadweb.RobotsBlockedURL:
		return "This website address was refused by the network safety policy (private, invalid or unsupported address)"
	case leadweb.RobotsUnreachableTimeout:
		return "The website could not be reached, so nothing was analyzed"
	case leadweb.RobotsServerError5xx:
		return "The website's robots.txt returned a server error, so the crawl was not attempted"
	default:
		return fmt.Sprintf("Crawl stopped by site robots policy (%s)", outcome)
	}
}

func (h *llmRoutes) runCompanyIntelligence(
	ctx context.Context,
	ws string,
	leadID int32,
	companyName string,
	website string,
	forceRefresh bool,
) (companyintel.CompanyIntelligenceResult, error) {
	flightKey := ws + "|" + strconv.FormatInt(int64(leadID), 10)

	h.intelMu.Lock()
	if h.intelInflight == nil {
		h.intelInflight = map[string]*intelFlight{}
	}
	if existing, ok := h.intelInflight[flightKey]; ok {
		h.intelMu.Unlock()
		select {
		case <-existing.done:
			return existing.res, existing.err
		case <-ctx.Done():
			return companyintel.CompanyIntelligenceResult{}, ctx.Err()
		}
	}
	flight := &intelFlight{done: make(chan struct{})}
	h.intelInflight[flightKey] = flight
	h.intelMu.Unlock()

	defer func() {
		h.intelMu.Lock()
		delete(h.intelInflight, flightKey)
		h.intelMu.Unlock()
		close(flight.done)
	}()

	var extractor companyintel.JSONExtractor
	if h.newLLM != nil {
		extractor = h.newLLM(ctx, ws).Intel
	}
	svc := &companyintel.Service{
		Fetcher: h.intelFetcher,
		LLM:     extractor,
		Store:   h.intelStore,
	}
	bizCtx := ""
	if h.d.Pool != nil {
		store := &wsprofiles.Store{Pool: h.d.Pool}
		svcProf := &wsprofiles.Service{Store: store}
		if biz, _, err := svcProf.LoadApprovedBusiness(ctx, ws); err == nil {
			bizCtx = biz.ICPBlock()
		}
	}
	res, err := svc.AnalyzeLead(ctx, companyintel.AnalyzeRequest{
		WorkspaceID:     ws,
		LeadID:          leadID,
		CompanyName:     companyName,
		Website:         website,
		BusinessContext: bizCtx,
	}, companyintel.AnalyzeOptions{
		ForceRefresh: forceRefresh,
	})
	flight.res = res
	flight.err = err
	return res, err
}
