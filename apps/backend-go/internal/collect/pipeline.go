package collect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collectintent"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadscore"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// StageResult is complete_stage's arguments.
type StageResult struct {
	Status        string // "done" (default), "failed", "skipped"
	InputCount    int
	OutputCount   int
	RejectedCount int
	Details       string // JSON text ("{}" when empty)
}

// Ledger is the job/stage ledger of one workspace (production: collection_jobs and
// collection_job_stages through PgLedger).
type Ledger interface {
	MarkRunning(ctx context.Context, jobID string) error
	MarkFailed(ctx context.Context, jobID, msg string) error
	CreateStage(ctx context.Context, jobID, stage string) (int64, error)
	CompleteStage(ctx context.Context, stageID int64, r StageResult) error
	// CompleteJob and FailJob move only a running job (fix: legacy overwrote a cancelled one).
	CompleteJob(ctx context.Context, jobID string, leadsFound int) error
	FailJob(ctx context.Context, jobID, msg string) error
	Status(ctx context.Context, jobID string) (string, error)
}

// SourceCounters is source_stats.SourceRunCounters.
type SourceCounters struct{ Emitted, SurvivedDedup, Validated int }

// Store is the workspace's lead table and the global source-reliability ledger.
type Store interface {
	// ExistingCompanies is the set of lower-cased, stripped company names already stored in the
	// workspace (fix: legacy compared against the top 10000 leads by score only).
	ExistingCompanies(ctx context.Context) (map[string]bool, error)
	// Upsert is PgLeadStore.upsert_lead (insert, or overwrite the (workspace, company, city) row).
	Upsert(ctx context.Context, l *Lead) error
	RecordSourceRun(ctx context.Context, region string, counters []SourceRun) error
	Reliability(ctx context.Context, region string) (map[string]float64, error)
}

// CrossJobContactMerger is an optional Store extension that merges newly discovered
// secondary contacts and provenance into an existing workspace lead on cross-job dedup.
type CrossJobContactMerger interface {
	MergeExistingContacts(ctx context.Context, l *Lead) error
}

// SourceRun is one source's tally of a job (keys in first-seen order, as the Python dict).
type SourceRun struct {
	Source string
	SourceCounters
}

// Runner runs collection jobs. All fields but Sleep and Now are required.
type Runner struct {
	Web       Web
	Discovery Discovery
	Sources   Sources
	Enrich    Enrichers
	Knobs     Knobs
	// NewLLM returns an LLM client for the job's workspace; it is called once for discovery and
	// once for scoring (the score stage reports only its own usage).
	NewLLM func() LLM
	Sleep  func(ctx context.Context, d time.Duration) error
	// SeedProfile optionally merges approved workspace Business/Target profiles into the
	// job SearchProfile before ResolveSmart. Nil preserves query-only behavior.
	SeedProfile func(ctx context.Context, workspaceID, query string, existing *searchprofile.SearchProfile) *searchprofile.SearchProfile
}

// Job is one collection run.
type Job struct {
	ID, Query, Intent, WorkspaceID string
	IntentDetails                  string // raw collection_jobs.intent_details (Phase 2 discovery plan)
	Profile                        *searchprofile.SearchProfile
	Ledger                         Ledger
	Store                          Store
	Emit                           Emitter
}

// IntentDetailsStore optionally persists discovery resume state into intent_details.
type IntentDetailsStore interface {
	GetIntentDetails(ctx context.Context, jobID string) (string, error)
	UpdateIntentDetails(ctx context.Context, jobID, details string) error
	SetTier(ctx context.Context, jobID string, tier int) error
}

// StrategyFunnelMetrics tracks per-strategy funnel attribution without double-counting.
type StrategyFunnelMetrics struct {
	RawResults          int `json:"raw_results"`
	Submitted           int `json:"submitted"`
	ValidCandidates     int `json:"valid_candidates"`
	InvalidCandidates   int `json:"invalid_candidates"`
	InBatchDuplicates   int `json:"in_batch_duplicates"`
	CrossJobDuplicates  int `json:"cross_job_duplicates"`
	UniqueCandidates    int `json:"unique_candidates"`
	QualityGateRejected int `json:"quality_gate_rejected"`
	StoredCandidates    int `json:"stored_candidates"`
	NewUniqueYield      int `json:"new_unique_yield"`
}

func strategyMetricsDict(m map[string]*StrategyFunnelMetrics) dict {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(dict, 0, len(keys))
	for _, k := range keys {
		v := m[k]
		if v == nil {
			continue
		}
		out = append(out, kv{k, dict{
			{"raw_results", v.RawResults},
			{"submitted", v.Submitted},
			{"valid_candidates", v.ValidCandidates},
			{"invalid_candidates", v.InvalidCandidates},
			{"in_batch_duplicates", v.InBatchDuplicates},
			{"cross_job_duplicates", v.CrossJobDuplicates},
			{"unique_candidates", v.UniqueCandidates},
			{"quality_gate_rejected", v.QualityGateRejected},
			{"stored_candidates", v.StoredCandidates},
			{"new_unique_yield", v.NewUniqueYield},
		}})
	}
	return out
}

type job struct {
	r                 *Runner
	id                string
	ws                string
	query             string
	profile           *searchprofile.SearchProfile
	llm               LLM
	ledger            Ledger
	store             Store
	em                Emitter
	plan              DiscoveryPlan
	intentDetails     string // raw intent_details (seeds, discovery pins)
	seenKeys          map[string]struct{}
	strategyDetailsMu sync.Mutex
	strategyDetails   map[string]dict
	portfolioIntel    []PortfolioRelationship
	strategyMetrics   map[string]*StrategyFunnelMetrics
}

func (j *job) strategyMetric(name string) *StrategyFunnelMetrics {
	if name == "" {
		name = "unknown"
	}
	if j.strategyMetrics == nil {
		j.strategyMetrics = map[string]*StrategyFunnelMetrics{}
	}
	m, ok := j.strategyMetrics[name]
	if !ok {
		m = &StrategyFunnelMetrics{}
		j.strategyMetrics[name] = m
	}
	return m
}

func (j *job) setStrategyDetail(strategyName, key string, val any) {
	j.strategyDetailsMu.Lock()
	defer j.strategyDetailsMu.Unlock()
	if j.strategyDetails == nil {
		j.strategyDetails = map[string]dict{}
	}
	d := j.strategyDetails[strategyName]
	for i := range d {
		if d[i].K == key {
			d[i].V = val
			return
		}
	}
	j.strategyDetails[strategyName] = append(d, kv{key, val})
}

func (j *job) getStrategyDetails(strategyName string) dict {
	j.strategyDetailsMu.Lock()
	defer j.strategyDetailsMu.Unlock()
	if j.strategyDetails == nil {
		return nil
	}
	return append(dict(nil), j.strategyDetails[strategyName]...)
}

func (j *job) addPortfolioRelationships(rels []PortfolioRelationship) {
	if len(rels) == 0 {
		return
	}
	j.strategyDetailsMu.Lock()
	defer j.strategyDetailsMu.Unlock()
	j.portfolioIntel = append(j.portfolioIntel, rels...)
}

func (j *job) emit(typ string, fields ...any) {
	if j.em != nil {
		j.em.Emit(context.Background(), typ, obj(fields...))
	}
}

// ErrCancelled is returned when the job was cancelled (ledger status or context).
var ErrCancelled = errors.New("collect: job cancelled")

// dedupReadError is the dedup stage's note when the workspace's companies could not be read.
const dedupReadError = "existing companies could not be read; cross-job dedup skipped"

// ErrNotPending is Ledger.MarkRunning's answer for a row that is not pending (running elsewhere,
// done, failed, cancelled or missing): the run must not start.
var ErrNotPending = errors.New("collect: job is not pending")

// Process is JobRunner._process_job. It returns nil when the run ended in a terminal ledger state
// it set itself (done, intent-blocked failure), ErrCancelled when the ledger says the job was
// cancelled (also before the run started), ErrNotPending when the row was not pending (nothing
// ran), ctx's error when ctx ended, and otherwise the pipeline error after fail_job. Ledger
// write errors abort the run without fail_job.
func (r *Runner) Process(ctx context.Context, jb Job) error {
	j := &job{r: r, id: jb.ID, ws: jb.WorkspaceID, query: jb.Query, profile: jb.Profile, ledger: jb.Ledger, store: jb.Store, em: jb.Emit,
		seenKeys: map[string]struct{}{}, strategyDetails: map[string]dict{}}
	details := jb.IntentDetails
	if details == "" {
		if ids, ok := jb.Ledger.(IntentDetailsStore); ok {
			if d, err := ids.GetIntentDetails(ctx, jb.ID); err == nil {
				details = d
			}
		}
	}
	j.intentDetails = details
	j.plan = ParseDiscoveryPlan(details)
	for _, k := range j.plan.Resume.EmittedKeys {
		j.seenKeys[k] = struct{}{}
	}
	var intent *string
	if jb.Intent != "" {
		intent = &jb.Intent
	}
	if d := collectintent.Decide(jb.Query, intent); !d.CanCollect() {
		msg := "collection_intent_blocked: " + d.Reason
		if err := j.ledger.MarkFailed(ctx, j.id, msg); err != nil {
			return err
		}
		j.emit("job_failed", "job_id", j.id, "error", msg,
			"message", "Collection blocked before source execution; choose a specialized GTM workflow.")
		return nil
	}
	err := j.run(ctx)
	if ctx.Err() != nil { // worker cancel, lease loss, deadline or shutdown: the queue decides
		return ctx.Err()
	}
	if errors.Is(err, ErrCancelled) {
		return ErrCancelled
	}
	if errors.Is(err, ErrNotPending) { // redelivered terminal job, or a cancel that won the race
		if st, serr := j.ledger.Status(ctx, j.id); serr == nil && (st == "cancelled" || st == "paused") {
			return ErrCancelled
		}
		return ErrNotPending
	}
	var lerr *ledgerError
	if errors.As(err, &lerr) {
		return lerr.err
	}
	if err != nil {
		if ferr := j.ledger.FailJob(context.WithoutCancel(ctx), j.id, err.Error()); ferr != nil {
			return ferr
		}
		j.emit("job_failed", "job_id", j.id, "error", err.Error(), "message", "❌ Failed: "+err.Error())
		return err
	}
	return nil
}

// ledgerError marks a ledger write failure (it aborts the run without fail_job).
type ledgerError struct{ err error }

func (e *ledgerError) Error() string { return e.err.Error() }

func (j *job) createStage(ctx context.Context, name string) (int64, error) {
	id, err := j.ledger.CreateStage(ctx, j.id, name)
	if err != nil {
		return 0, &ledgerError{err}
	}
	return id, nil
}

func (j *job) completeStage(ctx context.Context, id int64, r StageResult) error {
	if r.Details == "" {
		r.Details = "{}"
	}
	if r.Status == "" {
		r.Status = "done"
	}
	if err := j.ledger.CompleteStage(context.WithoutCancel(ctx), id, r); err != nil {
		return &ledgerError{err}
	}
	return nil
}

func (j *job) cancelled(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	st, err := j.ledger.Status(ctx, j.id)
	if err != nil {
		return false, &ledgerError{err}
	}
	return st == "cancelled" || st == "paused", nil
}

type strategy struct {
	name string
	run  func(context.Context) []*Lead
}

func (j *job) run(ctx context.Context) error {
	if err := j.ledger.MarkRunning(ctx, j.id); errors.Is(err, ErrNotPending) {
		return err
	} else if err != nil {
		return &ledgerError{err}
	}
	j.emit("job_started", "job_id", j.id, "query", j.query, "message", "🚀 Starting collection: '"+j.query+"'")
	j.llm = j.r.NewLLM()
	if j.r != nil && j.r.SeedProfile != nil {
		j.profile = j.r.SeedProfile(ctx, j.ws, j.query, j.profile)
	}
	var llmFn searchprofile.LLMExtractFunc
	if j.profile == nil && len([]rune(j.query)) > 100 && j.llm != nil {
		llmFn = func(c context.Context, pr, sys string, mx int) (map[string]any, error) {
			return j.llm.ExtractJSON(c, pr, sys, mx)
		}
	}
	if j.r != nil && j.r.Knobs.ModernProfiles {
		j.profile = searchprofile.ResolveSmart(ctx, j.query, j.profile, llmFn)
	} else {
		j.profile = searchprofile.Resolve(ctx, j.query, j.profile, llmFn)
	}
	if !j.profile.IsLegacyDefault {
		j.progress("parallel", fmt.Sprintf("🎯 Search profile [%s]: objective=%s | industries=%s",
			or(j.profile.ProfileID, "dynamic"), or(j.profile.Objective, "customers"), or(j.profile.IndustryTagsString(), "auto")))
	}
	j.stampCollectionTrack(ctx)
	src := j.r.Sources
	on := func(id string) bool { return src.Enabled(ctx, id) }
	noop := func(context.Context) []*Lead { return nil }
	pick := func(ok bool, f func(context.Context) []*Lead) func(context.Context) []*Lead {
		if ok {
			return f
		}
		return noop
	}
	hasGeo := IsLocationQuery(j.query) || (j.profile != nil && (len(j.profile.Geography.Cities) > 0 || len(j.profile.Geography.Countries) > 0))
	policy := SourcePolicy{}
	useVendorDirectories := on("directories") && policy.AllowStrategy("directories", j.profile)
	useReviewSites := on("ambitionbox") && policy.AllowStrategy("review_sites", j.profile)
	tasks := []strategy{
		{"maps", pick(hasGeo && on("google_maps"), j.searchMaps)},
		{"web", pick(on("duckduckgo"), j.searchAndScrape)},
		{"directories", pick(useVendorDirectories, j.searchDirectories)},
		{"linkedin", pick(on("linkedin"), j.searchLinkedin)},
		{"job_boards", pick(on("job_boards"), j.searchJobBoards)},
		{"review_sites", pick(useReviewSites, j.searchReviewSites)},
	}
	// Registry sources remain available for non-vendor institutional lookups even when
	// software marketplaces are disabled for autonomous buyer discovery.
	if on("directories") || (j.profile != nil && strings.EqualFold(j.profile.DiscoveryMode, "autonomous")) {
		tasks = append(tasks, strategy{"registry_sources", j.searchRegistrySources})
	}
	if isInvestorTrack(j.profile) || strings.Contains(strings.ToLower(j.query), "investor") ||
		strings.Contains(strings.ToLower(j.query), " venture ") || strings.Contains(strings.ToLower(j.query), "vc ") {
		tasks = append(tasks,
			strategy{"investor_seed", j.searchInvestorSeed},
			strategy{"sec_edgar", j.searchEDGARDiscovery},
			strategy{"portfolio_crawl", j.searchPortfolioCrawl},
		)
	}
	j.progress("parallel", fmt.Sprintf("⚡ Running %d strategies in parallel (target %d, tier %d)...",
		len(tasks), j.plan.TargetCount, j.plan.Tier))
	stageIDs := make([]int64, len(tasks))
	for i, t := range tasks {
		id, err := j.createStage(ctx, t.name)
		if err != nil {
			return err
		}
		stageIDs[i] = id
	}
	results := make([][]*Lead, len(tasks))
	errs := make([]error, len(tasks))
	var wg sync.WaitGroup
	for i, t := range tasks {
		goSafe(&wg, "strategy "+t.name, func() { results[i], errs[i] = j.runStrategy(ctx, t, stageIDs[i]) },
			func(error) { results[i], errs[i] = nil, nil })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	var all []*Lead
	for i, r := range results {
		stratName := tasks[i].name
		j.strategyMetric(stratName).RawResults = len(r)
		for _, l := range r {
			if l != nil && l.SourceStrategy == "" {
				l.SourceStrategy = stratName
			}
		}
		all = append(all, r...)
	}
	// Controlled reference_list seeds must not be starved by maps/web volume under small budgets.
	if len(all) > 1 {
		var seeds, rest []*Lead
		for _, l := range all {
			if l != nil && l.SourceStrategy == "reference_list" {
				seeds = append(seeds, l)
			} else {
				rest = append(rest, l)
			}
		}
		if len(seeds) > 0 {
			all = append(seeds, rest...)
		}
	}
	all = j.applyDiscoveryBudget(all)
	for _, l := range all {
		if l != nil {
			j.strategyMetric(l.SourceStrategy).Submitted++
		}
	}
	j.attachPortfolioEvidenceToInvestors(all)
	for _, l := range all {
		if l.SourceURL == "" {
			if l.Source == "linkedin" && l.LinkedinURL != "" {
				l.SourceURL = l.LinkedinURL
			} else if l.Website != "" {
				l.SourceURL = l.Website
			}
		}
		j.ensureSourceTier(l)
	}
	tally := newTally()
	for _, l := range all {
		tally.get(l.Source).Emitted++
	}
	region := DetectRegion(j.query, "")
	if c, err := j.cancelled(ctx); err != nil || c {
		return j.stopCancelled(err)
	}

	// light validation
	vid, err := j.createStage(ctx, "validate")
	if err != nil {
		return err
	}
	j.progress("validate", fmt.Sprintf("🔍 Light-validating %d leads (names only)...", len(all)))
	valid, rejected := ValidateAll(all, true)
	for _, l := range valid {
		if l != nil {
			j.strategyMetric(l.SourceStrategy).ValidCandidates++
		}
	}
	for _, r := range rejected {
		if r.Lead != nil {
			j.strategyMetric(r.Lead.SourceStrategy).InvalidCandidates++
		}
	}
	var reasons counter
	if len(rejected) > 0 {
		for _, r := range rejected {
			reasons.add(r.Reason)
			if r.Lead != nil {
				j.strategyMetric(r.Lead.SourceStrategy).InvalidCandidates++
			}
		}
		j.progress("validate", fmt.Sprintf("🗑️ Rejected %d garbage: %s", len(rejected), reprCounts(reasons.dict())))
	}
	var rejNames []any
	for _, r := range slice2(rejected, 20) {
		rejNames = append(rejNames, r.Lead.Company)
	}
	if err := j.completeStage(ctx, vid, StageResult{InputCount: len(all), OutputCount: len(valid), RejectedCount: len(rejected),
		Details: pyDumps(dict{{"reasons", reasons.dict()}, {"rejected_names", orEmpty(rejNames)}})}); err != nil {
		return err
	}

	// dedup (in batch, then against the workspace)
	did, err := j.createStage(ctx, "dedup")
	if err != nil {
		return err
	}
	unique := Dedupe(valid, DedupThreshold)
	inBatchKept := map[*Lead]bool{}
	for _, l := range unique {
		inBatchKept[l] = true
	}
	for _, l := range valid {
		if l != nil && !inBatchKept[l] {
			j.strategyMetric(l.SourceStrategy).InBatchDuplicates++
		}
	}
	existing, existErr := j.store.ExistingCompanies(ctx)
	if existErr != nil {
		// Fix: legacy swallowed the read error. Surface it on the stage and in progress; the run
		// continues (a re-found company no longer overwrites the stored lead, see PgStore.Upsert).
		slog.Warn("collect: existing companies read failed", "job_id", j.id, "err", existErr)
		existing = nil
	}
	crossRemoved := 0
	var dedupRemoved []string
	if len(existing) > 0 {
		unique, dedupRemoved = j.dedupeAgainstExisting(ctx, unique, existing)
		crossRemoved = len(dedupRemoved)
	}
	for _, l := range unique {
		if l != nil {
			m := j.strategyMetric(l.SourceStrategy)
			m.UniqueCandidates++
			m.NewUniqueYield++
		}
	}
	uniqueSet := map[string]bool{}
	for _, l := range unique {
		uniqueSet[pyStrip(pyLower(l.Company))] = true
	}
	var dedupRejected []any
	for _, l := range valid {
		if !uniqueSet[pyStrip(pyLower(l.Company))] && !contains(dedupRemoved, l.Company) {
			dedupRejected = append(dedupRejected, l.Company)
		}
	}
	for _, n := range dedupRemoved {
		dedupRejected = append(dedupRejected, n)
	}
	dedupDetails := dict{{"cross_job_removed", crossRemoved}, {"rejected_names", orEmpty(slice2(dedupRejected, 20))}}
	if existErr != nil {
		dedupDetails = append(dedupDetails, kv{"existing_error", dedupReadError})
		j.progress("dedup", "⚠️ "+strings.ToUpper(dedupReadError[:1])+dedupReadError[1:])
	}
	if err := j.completeStage(ctx, did, StageResult{InputCount: len(valid), OutputCount: len(unique),
		RejectedCount: len(valid) - len(unique), Details: pyDumps(dedupDetails)}); err != nil {
		return err
	}
	j.progress("dedup", fmt.Sprintf("🔄 %d → %d after dedup (%d already in DB)", len(valid), len(unique), crossRemoved))
	for _, l := range unique {
		if c := tally.find(l.Source); c != nil {
			c.SurvivedDedup++
		}
	}
	if c, err := j.cancelled(ctx); err != nil || c {
		return j.stopCancelled(err)
	}

	if unique, err = j.geoStage(ctx, unique); err != nil {
		return err
	}
	tagHarvestedEmails(unique)

	scored, err := j.scoreStage(ctx, unique)
	if err != nil {
		return err
	}
	enrichCtx, enrichCancel := context.WithTimeout(ctx, 10*time.Minute)
	scored, err = j.enrichStage(enrichCtx, scored)
	enrichCancel()
	if err != nil {
		return err
	}
	if scored, err = j.postEnrichGeoStage(ctx, scored); err != nil {
		return err
	}
	if scored, err = j.postValidateStage(ctx, scored); err != nil {
		return err
	}
	if err := j.decisionMakersStage(ctx, scored); err != nil {
		return err
	}
	if err := j.waterfallStage(ctx, scored); err != nil {
		return err
	}
	if err := j.personalEmailsStage(ctx, scored); err != nil {
		return err
	}
	if err := j.crosslinkedStage(ctx, scored); err != nil {
		return err
	}
	if !leadscore.SkipsHiringQualification(j.profile) {
		if err := j.hiringStage(ctx, scored); err != nil {
			return err
		}
	} else {
		j.progress("hiring_signals", "⏭ Skipping hiring stage for investor/educational discovery")
	}
	if err := j.smtpStage(ctx, scored); err != nil {
		return err
	}
	if err := j.deliverabilityStage(ctx, scored); err != nil {
		return err
	}
	profileActive := j.profile != nil && !j.profile.IsLegacyDefault
	if profileActive {
		dedupRepeatedContacts(scored)
	}
	for _, l := range scored {
		if profileActive {
			l.Score = leadscore.Score(l, nil)
		} else {
			l.Score = max(l.Score, leadscore.Score(l, nil))
		}
		l.ScoreTier = leadscore.Tier(l.Score)
	}
	if j.r.Knobs.SourceReliability && !profileActive {
		if rmap, err := j.store.Reliability(ctx, region); err == nil {
			nudged := 0
			for _, l := range scored {
				r, ok := rmap[NormalizeSource(l.Source)]
				if !ok {
					continue
				}
				if ns := leadscore.ApplyReliability(l.Score, &r); ns != l.Score {
					l.Score, l.ScoreTier = ns, leadscore.Tier(ns)
					nudged++
				}
			}
			if nudged > 0 {
				j.progress("score", fmt.Sprintf("⚖️ Source-reliability nudged %d lead scores", nudged))
			}
		}
	}

	// final quality gate
	qid, err := j.createStage(ctx, "quality_gate")
	if err != nil {
		return err
	}
	var qualified, unq []*Lead
	var rejectedDetails []any
	targetSummary := map[string]int{}
	for _, l := range scored {
		if profileActive {
			tr := effectiveLeadProfile(l)
			sanitizeLeadAgainstPrompt(l, j.query, tr)
			sanitizeInstitutionNamePunctuation(l)
			cleanEmailForProfile(l, tr)
			sanitizeSecondaryPhones(l)
			l.Score = leadscore.Score(l, nil)
			l.ScoreTier = leadscore.Tier(l.Score)
			// Hard-drop US .edu leakage early (before soft HEI retention paths).
			if isForeignUSEduLeak(l) {
				l.Score = 0
				l.ScoreTier = "unqualified"
				unq = append(unq, l)
				rejectedDetails = append(rejectedDetails, dict{{"company", l.Company}, {"reason", "foreign_us_edu"}, {"target_type", or(l.TargetType, "customer")}, {"website", l.Website}})
				continue
			}
			if ok, reason := searchprofile.ValidateEntity(l.Company, l.Website, l.Description, tr); !ok {
				// Soft entity hygiene failures: keep genuine HEIs as cold/needs_review.
				if !hardEntityRejectReason(reason) && retainHEIAtSoftReject(l) {
					l.ScoreTier = "cold"
					setLeadFieldProvenance(l, map[string]any{
						"needs_review":          true,
						"qualification_state":   string(leadscore.StateNeedsReview),
						"entity_reject_reason":  reason,
						"retained_at_gate":      true,
					})
					StampInstitutionStatus(l)
					targetSummary["qual:retained_entity_soft"]++
					qualified = append(qualified, l)
					continue
				}
				l.Score = 0
				l.ScoreTier = "unqualified"
				unq = append(unq, l)
				rejectedDetails = append(rejectedDetails, dict{{"company", l.Company}, {"reason", reason}, {"target_type", or(l.TargetType, "customer")}, {"website", l.Website}})
				continue
			}
			prov := parseFieldProvenance(l.FieldProvenance)
			if needsReview, _ := prov["needs_review"].(bool); needsReview {
				// Borderline official-domain cases stay reviewable — never hard-reject.
				if l.ScoreTier == "unqualified" || l.ScoreTier == "" {
					l.ScoreTier = "cold"
				}
				setLeadFieldProvenance(l, map[string]any{
					"qualification_state": string(leadscore.StateNeedsReview),
				})
				targetSummary["qual:needs_review"]++
				qualified = append(qualified, l)
				continue
			}
			if mm, _ := prov["website_mismatch"].(bool); mm && l.Website == "" {
				reason, _ := prov["website_verify_reason"].(string)
				if reason == "" {
					reason = "website_name_mismatch"
				}
				// Directory/platform site wipe or soft identity mismatch: retain genuine
				// Indian institutions for enrichment instead of dropping them.
				if retainHEIAtSoftReject(l) {
					l.ScoreTier = "cold"
					setLeadFieldProvenance(l, map[string]any{
						"needs_review":         true,
						"qualification_state":  string(leadscore.StateNeedsReview),
						"website_verify_reason": reason,
						"retained_at_gate":     true,
					})
					StampInstitutionStatus(l)
					targetSummary["qual:retained_website_mismatch"]++
					qualified = append(qualified, l)
					continue
				}
				l.Score = 0
				l.ScoreTier = "unqualified"
				unq = append(unq, l)
				rejectedDetails = append(rejectedDetails, dict{{"company", l.Company}, {"reason", reason}, {"target_type", or(l.TargetType, "customer")}, {"website", l.Website}})
				continue
			}
			if ok, reason := ValidateLead(l); !ok {
				if retainHEIAtSoftReject(l) {
					l.ScoreTier = "cold"
					setLeadFieldProvenance(l, map[string]any{
						"needs_review":        true,
						"qualification_state": string(leadscore.StateNeedsReview),
						"validate_reason":     reason,
						"retained_at_gate":    true,
					})
					StampInstitutionStatus(l)
					targetSummary["qual:retained_validate"]++
					qualified = append(qualified, l)
					continue
				}
				l.Score = 0
				l.ScoreTier = "unqualified"
				unq = append(unq, l)
				rejectedDetails = append(rejectedDetails, dict{{"company", l.Company}, {"reason", reason}, {"target_type", or(l.TargetType, "customer")}, {"website", l.Website}})
				continue
			}
			l.Score = leadscore.Score(l, nil)
			l.ScoreTier = leadscore.Tier(l.Score)
		} else {
			l.ScoreTier = leadscore.Tier(l.Score)
		}
		if profileActive {
			prof := effectiveLeadProfile(l)
			srcURL := l.SourceURL
			if srcURL == "" {
				srcURL = l.Website
			}
			oc := classifyLeadOrganization(l, srcURL, prof)
			l.FieldProvenance = leadscore.StampOrgClassification(l.FieldProvenance, oc)
			qa := leadscore.EvaluateQualificationState(l, prof, l.Score)
			l.FieldProvenance = leadscore.StampQualificationProvenance(l.FieldProvenance, qa)
			bd := leadscore.ComputeScoreBreakdown(l, prof, qa, l.Score)
			l.FieldProvenance = leadscore.StampScoreBreakdown(l.FieldProvenance, bd)
			// Prefer module-aware primary fit score for display/sort while keeping
			// blended contact score only when no profile module applies.
			if bd.PrimaryKind != "blended" && bd.Primary > 0 {
				l.Score = bd.Primary
				l.ScoreTier = leadscore.Tier(l.Score)
			}
			// Phase 4: immutable discovery_score + bounded score_history seed.
			prodID, modID := "", ""
			if j != nil && j.profile != nil {
				prodID, modID = j.profile.ProductID, j.profile.ModuleID
			}
			l.FieldProvenance = leadscore.StampDiscoveryScore(l.FieldProvenance, bd, l.Company, prodID, modID, 0, 0, time.Now().UTC())
			track := "customer"
			if searchprofile.EffectiveTargetRole(prof) == searchprofile.TargetRoleInvestor {
				track = "investor"
			}
			if searchprofile.ClassBlocksQualification(oc.Class, track) {
				// Educational HEIs misclassified as irrelevant/directory/gov stay
				// reviewable instead of hard-dropping (class_blocked false rejects).
				if track != "investor" && leadwebEduNamed(l) && !isForeignUSEduLeak(l) {
					l.ScoreTier = "cold"
					setLeadFieldProvenance(l, map[string]any{
						"needs_review":        true,
						"qualification_state": string(leadscore.StateNeedsReview),
						"class_blocked_soft":  oc.Class,
						"retained_at_gate":    true,
					})
					targetSummary["qual:class_blocked_retained"]++
				} else {
					l.ScoreTier = "unqualified"
					targetSummary["qual:class_blocked"]++
				}
			} else if qa.State == leadscore.StateRejected {
				l.ScoreTier = "unqualified"
			} else if l.ScoreTier == "unqualified" {
				// Incomplete / low-score leads stay reviewable (cold), never
				// dropped from storage solely for missing data.
				l.ScoreTier = "cold"
			}
			// Track qualification state breakdown in targetSummary with "qual:" prefix to avoid extra locals.
			targetSummary["qual:"+string(qa.State)]++
		}
		if l.ScoreTier == "unqualified" {
			// Retain genuine Indian institutions regardless of product_fit unknown/low,
			// small size, or existing ERP — still reject foreign/K-12/coaching/listicles.
			if profileActive && retainGenuineInstitutionAtGate(l) {
				l.ScoreTier = "cold"
				StampInstitutionStatus(l)
				qualified = append(qualified, l)
				targetSummary["qual:retained_low_fit"]++
				tt := or(l.TargetType, "customer")
				targetSummary[tt]++
			} else {
				unq = append(unq, l)
				if profileActive {
					reason := "unqualified_score"
					if strings.Contains(l.FieldProvenance, `"qualification_state":"rejected"`) {
						reason = "qualification_rejected"
					}
					rejectedDetails = append(rejectedDetails, dict{{"company", l.Company}, {"reason", reason}, {"target_type", or(l.TargetType, "customer")}, {"website", l.Website}})
				}
			}
		} else {
			if profileActive {
				StampInstitutionStatus(l)
			}
			qualified = append(qualified, l)
			if profileActive {
				tt := or(l.TargetType, "customer")
				targetSummary[tt]++
			}
		}
	}
	var tiers counter
	for _, l := range qualified {
		tiers.add(l.ScoreTier)
		if c := tally.find(l.Source); c != nil {
			c.Validated++
		}
	}
	for _, l := range unq {
		if l != nil {
			j.strategyMetric(l.SourceStrategy).QualityGateRejected++
		}
	}
	var unqNames []any
	for _, l := range slice2(unq, 20) {
		unqNames = append(unqNames, l.Company)
	}
	qDetails := dict{{"tiers", tiers.dict()}, {"reason", "unqualified_score"}, {"rejected_names", orEmpty(unqNames)}}
	if profileActive {
		if len(rejectedDetails) > 0 {
			qDetails = append(qDetails, kv{"rejected_details", slice2(rejectedDetails, 40)})
		}
		if len(targetSummary) > 0 {
			tsAny := map[string]any{}
			qsAny := map[string]any{}
			for k, v := range targetSummary {
				if strings.HasPrefix(k, "qual:") {
					qsAny[strings.TrimPrefix(k, "qual:")] = v
				} else {
					tsAny[k] = v
				}
			}
			if len(tsAny) > 0 {
				qDetails = append(qDetails, kv{"target_summary", tsAny})
			}
			if len(qsAny) > 0 {
				qDetails = append(qDetails, kv{"qualification_summary", qsAny})
			}
		}
	}
	if err := j.completeStage(ctx, qid, StageResult{InputCount: len(scored), OutputCount: len(qualified),
		RejectedCount: len(unq), Details: pyDumps(qDetails)}); err != nil {
		return err
	}
	if profileActive {
		j.progress("quality_gate", fmt.Sprintf("🛡️ Quality gate: %d fully qualified, %d partially qualified, %d rejected",
			targetSummary["qual:"+string(leadscore.StateQualified)],
			targetSummary["qual:"+string(leadscore.StatePartiallyQualified)],
			len(unq)))
	} else {
		j.progress("quality_gate", fmt.Sprintf("🛡️ Quality gate: %d qualified, %d unqualified rejected", len(qualified), len(unq)))
	}
	scored = qualified

	// Fix: legacy never looked at the cancel flag again after dedup, so a cancel during
	// enrichment still stored the leads and flipped the job to done.
	if c, err := j.cancelled(ctx); err != nil || c {
		return j.stopCancelled(err)
	}

	sid, err := j.createStage(ctx, "store")
	if err != nil {
		return err
	}
	attempted := 0
	failedPersist := 0
	// Dedup by upsert conflict key (workspace, company, city) and by returned id when set.
	storedKeys := map[string]struct{}{}
	storedIDs := map[int64]struct{}{}
	var firstPersistErr error
	var persistErrors []string
	for _, l := range scored {
		l.CollectionJobID = j.id
		if l.SourceURL == "" {
			if l.Source == "linkedin" && l.LinkedinURL != "" {
				l.SourceURL = l.LinkedinURL
			} else {
				l.SourceURL = l.Website
			}
		}
		l.WorkspaceID = j.ws
		attempted++
		if err := j.store.Upsert(ctx, l); err != nil {
			// Fail hard before any successful persist (preserves retry semantics).
			// After partial success, soft-fail remaining rows and surface counts.
			if len(storedKeys) == 0 && len(storedIDs) == 0 {
				return err
			}
			failedPersist++
			if firstPersistErr == nil {
				firstPersistErr = err
			}
			if len(persistErrors) < 8 {
				persistErrors = append(persistErrors, fmt.Sprintf("%s: %v", l.Company, err))
			}
			j.emit("lead_store_failed", "job_id", j.id, "company", l.Company, "error", err.Error())
			continue
		}
		if key := LeadIdentityKey(l); key != "" {
			j.seenKeys[key] = struct{}{}
		}
		storeKey := strings.ToLower(strings.TrimSpace(l.Company)) + "\x00" + strings.ToLower(strings.TrimSpace(l.City))
		storedKeys[storeKey] = struct{}{}
		if l.ID > 0 {
			storedIDs[l.ID] = struct{}{}
		}
		j.strategyMetric(l.SourceStrategy).StoredCandidates++
		j.emit("lead_stored", "job_id", j.id, "lead", obj("company", l.Company, "email", l.Email, "phone", l.Phone,
			"city", l.City, "score", l.Score, "score_tier", l.ScoreTier, "source_tier", provenanceSourceTier(l)))
	}
	// Prefer unique DB ids when the store returns them; otherwise unique company+city keys.
	count := len(storedKeys)
	if len(storedIDs) > 0 {
		count = len(storedIDs)
	}
	// Total persistence failure remains a hard job failure (retryable).
	if attempted > 0 && count == 0 && failedPersist == attempted && firstPersistErr != nil {
		return firstPersistErr
	}
	j.plan.Resume.StoredCount += count
	j.persistDiscoveryResume(ctx)
	detailsJSON := "{}"
	var storeDetails dict
	if failedPersist > 0 || (attempted > 0 && count != attempted) {
		storeDetails = dict{
			{"qualified", len(scored)},
			{"attempted_to_store", attempted},
			{"successfully_stored", count},
			{"failed_persistence", failedPersist},
			{"discovered_raw", len(all)},
			{"rejected", len(rejected)},
		}
		if len(persistErrors) > 0 {
			storeDetails = append(storeDetails, kv{"persist_errors", persistErrors})
		}
	}
	if j.profile != nil && !j.profile.IsLegacyDefault && len(j.strategyMetrics) > 0 {
		storeDetails = append(storeDetails, kv{"strategy_metrics", strategyMetricsDict(j.strategyMetrics)})
	}
	if len(storeDetails) > 0 {
		detailsJSON = pyDumps(storeDetails)
	}
	if err := j.completeStage(ctx, sid, StageResult{InputCount: len(scored), OutputCount: count,
		RejectedCount: failedPersist, Details: detailsJSON}); err != nil {
		return err
	}
	_ = j.store.RecordSourceRun(ctx, region, tally.runs()) // never fatal (legacy logged at debug)
	if err := j.ledger.CompleteJob(ctx, j.id, count); err != nil {
		return &ledgerError{err}
	}
	msg := "✅ Collection finished: no qualified leads were stored"
	if count > 0 {
		msg = fmt.Sprintf("✅ Done! %d qualified leads stored", count)
	}
	if failedPersist > 0 {
		j.emit("job_completed", "job_id", j.id, "query", j.query, "leads_found", count,
			"attempted_to_store", attempted, "successfully_stored", count, "failed_persistence", failedPersist,
			"raw_total", len(all), "rejected", len(rejected),
			"message", fmt.Sprintf("%s (%d persistence failures)", msg, failedPersist))
		return nil
	}
	j.emit("job_completed", "job_id", j.id, "query", j.query, "leads_found", count, "raw_total", len(all),
		"rejected", len(rejected), "message", msg)
	return nil
}

func (j *job) stopCancelled(err error) error {
	if err != nil {
		return err
	}
	j.progress("cancelled", "🛑 Job cancelled by user")
	return ErrCancelled
}

func (j *job) applyDiscoveryBudget(leads []*Lead) []*Lead {
	if j.plan.TargetCount <= 0 {
		j.plan.Tier, j.plan.TargetCount = ResolveDiscoveryTarget(j.plan.Tier, 0)
	}
	remaining := j.plan.TargetCount - j.plan.Resume.StoredCount
	if remaining < 0 {
		remaining = 0
	}
	ordered := append([]*Lead(nil), leads...)
	investorMode := isInvestorTrack(j.profile) ||
		strings.Contains(strings.ToLower(j.query), "investor") ||
		strings.Contains(strings.ToLower(j.query), " venture ") ||
		strings.Contains(strings.ToLower(j.query), "vc ")
	if investorMode {
		// Deterministic priority order preserving intra-source relevance order.
		sort.SliceStable(ordered, func(i, k int) bool {
			return investorSourcePriority(ordered[i]) < investorSourcePriority(ordered[k])
		})
	}
	out := make([]*Lead, 0, len(ordered))
	edgarCount := 0
	for _, l := range ordered {
		if l == nil {
			continue
		}
		if investorMode && l.Source == "sec_edgar" {
			if edgarCount >= 10 {
				continue
			}
			edgarCount++
		}
		key := LeadIdentityKey(l)
		if key != "" {
			if _, ok := j.seenKeys[key]; ok {
				continue // resume: 0 duplicate regressions
			}
			j.seenKeys[key] = struct{}{}
		}
		out = append(out, l)
		if remaining > 0 && len(out) >= remaining {
			break
		}
	}
	return out
}

func investorSourcePriority(l *Lead) int {
	if l == nil {
		return 99
	}
	switch {
	case l.Source == "investor_seed":
		return 0
	case l.Source == "web_search" || l.Source == "web":
		return 1
	case l.Source == "directory" || l.Source == "directories" || strings.HasPrefix(l.Source, "registry:"):
		return 2
	case l.Source == "sec_edgar":
		return 4
	default:
		return 3
	}
}

func (j *job) attachPortfolioEvidenceToInvestors(leads []*Lead) {
	j.strategyDetailsMu.Lock()
	rels := append([]PortfolioRelationship(nil), j.portfolioIntel...)
	j.strategyDetailsMu.Unlock()
	if len(rels) == 0 {
		return
	}
	byInvestor := map[string][]string{}
	for _, rel := range rels {
		k := strings.ToLower(strings.TrimSpace(rel.InvestorName))
		if k != "" && rel.PortfolioCompany != "" {
			byInvestor[k] = append(byInvestor[k], rel.PortfolioCompany)
		}
	}
	for _, l := range leads {
		if l == nil || l.Source == "portfolio_crawl" {
			continue
		}
		companies := byInvestor[strings.ToLower(strings.TrimSpace(l.Company))]
		if len(companies) == 0 {
			continue
		}
		if len(companies) > 8 {
			companies = companies[:8]
		}
		m := map[string]any{}
		if l.FieldProvenance != "" {
			_ = json.Unmarshal([]byte(l.FieldProvenance), &m)
		}
		m["portfolio_companies"] = companies
		if b, err := json.Marshal(m); err == nil {
			l.FieldProvenance = string(b)
		}
	}
}

func (j *job) ensureSourceTier(l *Lead) {
	if l == nil {
		return
	}
	if provenanceSourceTier(l) != "" {
		return
	}
	tier := SourceTierWeb
	switch {
	case strings.HasPrefix(l.Source, "registry:"):
		tier = SourceTierRegistry
	case l.Source == "directory":
		tier = SourceTierDirectory
	case l.Source == "linkedin":
		tier = SourceTierLinkedIn
	case l.Source == "job_board":
		tier = SourceTierJobs
	case l.Source == "review_site":
		tier = SourceTierReviews
	case l.Source == "maps" || l.Source == "google_maps":
		tier = SourceTierMaps
	case l.Source == "investor_seed":
		tier = SourceTierSeed
	case l.Source == "sec_edgar":
		tier = SourceTierEDGAR
	case l.Source == "portfolio_crawl":
		tier = SourceTierPortfolio
	}
	StampSourceTier(l, tier)
}

func provenanceSourceTier(l *Lead) string {
	if l == nil || l.FieldProvenance == "" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(l.FieldProvenance), &m) != nil {
		return ""
	}
	if s, ok := m["source_tier"].(string); ok {
		return s
	}
	return ""
}

// classifyLeadOrganization applies track classification, preserving source-emit
// non-investable labels for portfolio crawl and EDGAR issuer rows.
func classifyLeadOrganization(l *Lead, srcURL string, prof *searchprofile.SearchProfile) searchprofile.OrgClassification {
	if l != nil {
		switch strings.ToLower(strings.TrimSpace(l.Source)) {
		case "portfolio_crawl":
			return searchprofile.OrgClassification{
				Class:     searchprofile.ClassPortfolioCompany,
				Rationale: "portfolio_crawl_emit",
				Evidence:  []string{"source:portfolio_crawl"},
				SourceURL: firstNonEmptyStr(srcURL, l.SourceURL, l.Website),
			}
		case "sec_edgar":
			return searchprofile.OrgClassification{
				Class:     searchprofile.ClassPortfolioCompany,
				Rationale: "edgar_issuer_not_investor",
				Evidence:  []string{"source:sec_edgar"},
				SourceURL: firstNonEmptyStr(srcURL, l.SourceURL, l.Website),
			}
		}
	}
	company, website, desc := "", "", ""
	if l != nil {
		company, website, desc = l.Company, l.Website, l.Description
	}
	return searchprofile.ClassifyOrganization(company, website, desc, srcURL, prof)
}

func (j *job) stampCollectionTrack(ctx context.Context) {
	ids, ok := j.ledger.(IntentDetailsStore)
	if !ok {
		return
	}
	track := postintel.TrackFromProfile(j.profile)
	details, err := ids.GetIntentDetails(ctx, j.id)
	if err != nil {
		return
	}
	merged := MergeCollectionTrackIntoDetails(details, track, j.profile)
	_ = ids.UpdateIntentDetails(ctx, j.id, merged)
}

func (j *job) persistDiscoveryResume(ctx context.Context) {
	ids, ok := j.ledger.(IntentDetailsStore)
	if !ok {
		return
	}
	keys := make([]string, 0, len(j.seenKeys))
	for k := range j.seenKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// Cap persisted keys to keep intent_details bounded.
	if len(keys) > j.plan.TargetCount*2 && j.plan.TargetCount > 0 {
		keys = keys[:j.plan.TargetCount*2]
	}
	j.plan.Resume.EmittedKeys = keys
	details, err := ids.GetIntentDetails(ctx, j.id)
	if err != nil {
		return
	}
	merged := MergeDiscoveryIntoDetails(details, j.plan)
	merged = MergeCollectionTrackIntoDetails(merged, postintel.TrackFromProfile(j.profile), j.profile)
	_ = ids.UpdateIntentDetails(ctx, j.id, merged)
	_ = ids.SetTier(ctx, j.id, j.plan.Tier)
}

func orEmpty(xs []any) []any {
	if xs == nil {
		return []any{}
	}
	return xs
}

func (j *job) runStrategy(ctx context.Context, t strategy, sid int64) ([]*Lead, error) {
	stageTel := leadweb.NewSearchTelemetry()
	sctx, cancel := context.WithTimeout(leadweb.WithTelemetry(ctx, stageTel), j.r.Knobs.StrategyTimeout)
	defer cancel()
	var leads []*Lead
	done := make(chan struct{})
	var panicked any
	go func() {
		defer close(done)
		defer func() { panicked = recover() }()
		leads = t.run(sctx)
	}()
	<-done
	provSnap := stageTel.Snapshot()
	switch {
	case panicked != nil:
		msg := fmt.Sprint(panicked)
		d := dict{{"error", msg}}
		if len(provSnap) > 0 {
			d = append(d, kv{"provider_telemetry", provSnap})
		}
		if err := j.completeStage(ctx, sid, StageResult{Status: "failed", Details: pyDumps(d)}); err != nil {
			return nil, err
		}
		j.progress(t.name, fmt.Sprintf("⚠️ %s failed: %s", t.name, msg))
		return nil, nil
	case sctx.Err() == context.DeadlineExceeded && ctx.Err() == nil:
		secs := int(j.r.Knobs.StrategyTimeout / time.Second)
		// Keep any leads already extracted — discarding them made web stage report
		// output_count=0 despite dozens of SERP hits (soft-deadline / partial fix).
		if len(leads) > 0 {
			var samples []any
			for _, l := range slice2(leads, 10) {
				samples = append(samples, l.Company)
			}
			d := dict{
				{"error", fmt.Sprintf("Timed out after %ds", secs)},
				{"partial", true},
				{"timed_out_with_results", true},
				{"samples", orEmpty(samples)},
			}
			if len(provSnap) > 0 {
				d = append(d, kv{"provider_telemetry", provSnap})
			}
			if extra := j.getStrategyDetails(t.name); len(extra) > 0 {
				d = append(d, extra...)
			}
			if err := j.completeStage(ctx, sid, StageResult{
				Status: "done", OutputCount: len(leads), Details: pyDumps(d),
			}); err != nil {
				return nil, err
			}
			j.progress(t.name, fmt.Sprintf("⚠️ %s timed out with %d partial leads", t.name, len(leads)),
				"leads_found", len(leads))
			return leads, nil
		}
		d := dict{{"error", fmt.Sprintf("Timed out after %ds", secs)}}
		if len(provSnap) > 0 {
			d = append(d, kv{"provider_telemetry", provSnap})
		}
		if err := j.completeStage(ctx, sid, StageResult{Status: "failed",
			Details: pyDumps(d)}); err != nil {
			return nil, err
		}
		j.progress(t.name, fmt.Sprintf("⚠️ %s timed out", t.name))
		return nil, nil
	}
	var samples []any
	for _, l := range slice2(leads, 10) {
		samples = append(samples, l.Company)
	}
	d := dict{{"samples", orEmpty(samples)}}
	if len(provSnap) > 0 {
		d = append(d, kv{"provider_telemetry", provSnap})
		slog.Info("collect: stage provider telemetry", "job_id", j.id, "stage", t.name, "providers", provSnap)
	}
	stageStatus := "done"
	if extra := j.getStrategyDetails(t.name); len(extra) > 0 {
		for _, item := range extra {
			if item.K == "all_failed" {
				if b, ok := item.V.(bool); ok && b {
					stageStatus = "failed"
				}
			}
		}
		d = append(d, extra...)
	}
	if err := j.completeStage(ctx, sid, StageResult{Status: stageStatus, OutputCount: len(leads), Details: pyDumps(d)}); err != nil {
		return nil, err
	}
	if stageStatus == "failed" {
		j.progress(t.name, fmt.Sprintf("⚠️ %s: all city searches failed (0 leads)", t.name), "leads_found", 0)
	} else {
		j.progress(t.name, fmt.Sprintf("✅ %s: %d leads", t.name, len(leads)), "leads_found", len(leads))
	}
	return leads, nil
}

// ── score ───────────────────────────────────────────────────────────────────

func (j *job) scoreStage(ctx context.Context, unique []*Lead) ([]*Lead, error) {
	id, err := j.createStage(ctx, "score")
	if err != nil {
		return nil, err
	}
	j.progress("score", fmt.Sprintf("🤖 AI scoring %d leads...", len(unique)))
	sc := j.r.NewLLM()
	applied := AIScoreLeads(ctx, sc, unique)
	aiUsed := applied > 0
	if !aiUsed && len(unique) > 0 {
		j.progress("score", "⚠️ AI scoring unavailable; using transparent heuristic scoring")
	}
	var zero []*Lead
	for _, l := range unique {
		if l.Score == 0 {
			zero = append(zero, l)
		}
	}
	if len(zero) > 0 {
		j.progress("score", fmt.Sprintf("📊 Heuristic fallback for %d zero-scored leads...", len(zero)))
		for _, l := range zero {
			l.Score = leadscore.Score(l, nil)
			l.ScoreTier = leadscore.Tier(l.Score)
		}
	}
	var tiers counter
	for _, l := range unique {
		tiers.add(or(l.ScoreTier, "unknown"))
	}
	usage := sc.Usage()
	errs := usage.Errors
	if errs == nil {
		errs = []string{}
	}
	var tokens any = dict{}
	if aiUsed {
		tokens = dict{{"prompt_tokens", usage.PromptTokens}, {"completion_tokens", usage.CompletionTokens},
			{"total_tokens", usage.TotalTokens}, {"cache_write_tokens", usage.CacheWriteTokens},
			{"cache_read_tokens", usage.CacheReadTokens}, {"calls", usage.Calls}, {"provider", usage.Provider},
			{"errors", errs}}
	}
	if err := j.completeStage(ctx, id, StageResult{InputCount: len(unique), OutputCount: len(unique),
		Details: pyDumps(dict{{"tiers", tiers.dict()}, {"ai", aiUsed}, {"ai_applied", applied},
			{"fallback_count", len(zero)}, {"errors", errs}, {"tokens", tokens}})}); err != nil {
		return nil, err
	}
	return unique, nil
}

// ── enrich (website discovery + website scraping) ───────────────────────────

func (j *job) enrichStage(ctx context.Context, scored []*Lead) ([]*Lead, error) {
	id, err := j.createStage(ctx, "enrich")
	if err != nil {
		return nil, err
	}
	j.progress("enrich", fmt.Sprintf("🌐 Enriching %d leads...", len(scored)))
	if j.profile != nil && !j.profile.IsLegacyDefault {
		scored = j.verifyAndEnrichProfileWebsites(ctx, scored)
		if err := j.completeStage(ctx, id, StageResult{InputCount: len(scored), OutputCount: len(scored)}); err != nil {
			return nil, err
		}
		return scored, nil
	}
	var needs []*Lead
	for _, l := range scored {
		if l.Website == "" || strings.Contains(l.Website, "linkedin.com") {
			needs = append(needs, l)
		}
	}
	if len(needs) > 0 {
		j.progress("enrich", fmt.Sprintf("🔍 Finding websites for %d leads...", len(needs)))
		for _, l := range slice2(needs, 15) {
			if ctx.Err() != nil {
				break
			}
			q := `"` + l.Company + `" official website`
			if l.City != "" {
				q += " " + l.City
			}
			for _, r := range j.search(ctx, q, 3) {
				if r.Href == "" {
					continue
				}
				if IsSkipDomain(hostOf(r.Href)) {
					continue
				}
				l.Website = r.Href
				if page, ok := j.fetch(ctx, r.Href, 8*time.Second); ok {
					emails, phones := leadweb.EmailsFromHTML(page), leadweb.PhonesFromHTML(page)
					if len(emails) > 0 && l.Email == "" {
						l.Email = emails[0]
					}
					if len(phones) > 0 && l.Phone == "" {
						l.Phone = phones[0]
					}
				}
				break
			}
			_ = j.sleep(ctx, 500*time.Millisecond)
		}
	}
	EnrichFromWebsites(ctx, j.r.Web, scored, 5, func(p WebsiteEnrichProgress) {
		j.progress("enrich",
			fmt.Sprintf("🌐 Enriching websites: %d/%d leads (batch %d/%d)", p.Completed, p.Total, p.Batch, p.TotalBatches),
			"completed", p.Completed, "total", p.Total, "batch", p.Batch, "total_batches", p.TotalBatches)
	})
	if err := j.completeStage(ctx, id, StageResult{InputCount: len(scored), OutputCount: len(scored)}); err != nil {
		return nil, err
	}
	return scored, nil
}

// verifyAndEnrichProfileWebsites generically discovers missing websites for active
// profile leads, validates site HTML against entity identity & profile rules, confirms
// or upgrades official contacts vs unverified directory contacts, and collapses same-domain aliases.
func (j *job) verifyAndEnrichProfileWebsites(ctx context.Context, scored []*Lead) []*Lead {
	var needs []*Lead
	for _, l := range scored {
		if strings.Contains(l.Website, "linkedin.com") {
			if l.LinkedinURL == "" {
				l.LinkedinURL = l.Website
			}
			l.Website = ""
		}
		if l.Website == "" {
			needs = append(needs, l)
		}
	}
	if len(needs) > 0 {
		j.progress("enrich", fmt.Sprintf("🔍 Finding official websites for %d target organizations...", len(needs)))
		for _, l := range slice2(needs, 35) {
			if ctx.Err() != nil {
				break
			}
			tr := effectiveLeadProfile(l)
			if tr == nil {
				tr = j.profile
			}
			q := `"` + l.Company + `" official website`
			if l.City != "" {
				q += " " + l.City
			}
			if tr != nil && tr.ICPCriteria.RequireAcademicDomain {
				q += " site:ac.in OR site:edu.in OR official"
			} else if tr != nil && tr.TargetRoleLabel() == searchprofile.TargetRoleInvestor {
				q += " venture capital OR fund OR portfolio"
			}
			results := j.search(ctx, q, 5)
			if tr != nil && tr.ICPCriteria.RequireAcademicDomain && len(results) > 1 {
				var academicHits, otherHits []leadweb.Hit
				for _, hit := range results {
					if leadweb.IsAcademicDomain(hit.Href) {
						academicHits = append(academicHits, hit)
					} else {
						otherHits = append(otherHits, hit)
					}
				}
				results = append(academicHits, otherHits...)
			}
			for _, r := range results {
				if r.Href == "" || leadweb.IsJunkURL(r.Href) {
					continue
				}
				dom := hostOf(r.Href)
				if IsSkipDomain(dom) || leadweb.IsPlatformOrDirectoryDomain(dom) ||
					(tr != nil && leadweb.MatchesDomainList(dom, tr.ExclusionRules.ExcludedDomains)) {
					continue
				}
				page, ok := j.fetch(ctx, r.Href, 8*time.Second)
				if !ok {
					continue
				}
				id := leadweb.ExtractPageIdentity(page)
				if okVerify, canonical, _, _ := searchprofile.VerifyWebsite(l.Company, r.Href, id, tr); okVerify {
					l.Website = NormalizeURL(r.Href)
					applyCanonicalCompanyName(l, canonical, "website_discovery")
					break
				}
			}
			_ = j.sleep(ctx, 500*time.Millisecond)
		}
	}

	var withSite []*Lead
	for _, l := range scored {
		if l.HasWebsite() {
			withSite = append(withSite, l)
		}
	}
	const batchSize = 5
	totalBatches := (len(withSite) + batchSize - 1) / batchSize
	for i := 0; i < len(withSite); i += batchSize {
		if ctx.Err() != nil {
			break
		}
		batch := withSite[i:min(i+batchSize, len(withSite))]
		var wg sync.WaitGroup
		for _, l := range batch {
			lead := l
			goSafe(&wg, "profile website verify "+lead.Website, func() {
				leadCtx, lcancel := context.WithTimeout(ctx, 60*time.Second)
				defer lcancel()
				j.verifySingleProfileWebsite(leadCtx, lead)
			}, func(error) {})
		}
		batchDone := make(chan struct{})
		go func() {
			wg.Wait()
			close(batchDone)
		}()
		select {
		case <-batchDone:
		case <-time.After(65 * time.Second):
		case <-ctx.Done():
		}
		if ctx.Err() == nil {
			completed := min(i+len(batch), len(withSite))
			batchNum := i/batchSize + 1
			j.progress("enrich",
				fmt.Sprintf("🌐 Verifying websites: %d/%d leads (batch %d/%d)", completed, len(withSite), batchNum, totalBatches),
				"completed", completed, "total", len(withSite), "batch", batchNum, "total_batches", totalBatches)
		}
	}

	for _, l := range scored {
		tr := effectiveLeadProfile(l)
		prov := parseFieldProvenance(l.FieldProvenance)
		verified, _ := prov["website_verified"].(bool)
		if !verified {
			cleanEmailForProfile(l, tr)
			if l.Email != "" && l.EmailConfidence != "website_verified" && l.EmailConfidence != "smtp_verified" {
				l.EmailConfidence = "unverified"
				if l.EmailProvider == "" || l.EmailProvider == "website" {
					l.EmailProvider = "directory_unverified"
				}
			}
			if l.Phone != "" && l.PhoneProvider != "official_website" {
				l.PhoneProvider = "directory_unverified"
			}
			patch := map[string]any{
				"website_verified":       false,
				"directory_only":         true,
				"email_verified_on_site": false,
				"phone_verified_on_site": false,
			}
			if tr != nil {
				patch["profile_id"] = tr.ProfileID
				patch["target_type"] = tr.TargetRoleLabel()
			}
			setLeadFieldProvenance(l, patch)
		}
	}
	return dedupeLeadsByDomainAndRole(scored)
}

func (j *job) verifySingleProfileWebsite(ctx context.Context, l *Lead) {
	tr := effectiveLeadProfile(l)
	if tr == nil {
		tr = j.profile
	}
	rawSite := strings.TrimSpace(l.Website)
	site := NormalizeURL(rawSite)
	// Lookalike institutional domains (unipuneac.in ≈ unipune.ac.in): flag for review,
	// never auto-rewrite to the guessed official host, never mark verified.
	if lookalike, suggested, reason := leadweb.LookalikeInstitutionDomain(firstNonEmptyStr(rawSite, site)); lookalike {
		if l.SourceURL == "" {
			l.SourceURL = firstNonEmptyStr(rawSite, site)
		}
		if l.ScoreTier == "unqualified" || l.ScoreTier == "" {
			l.ScoreTier = "cold"
		}
		setLeadFieldProvenance(l, map[string]any{
			"needs_review":                 true,
			"qualification_state":          string(leadscore.StateNeedsReview),
			"lookalike_institution_domain": true,
			"lookalike_domain":             leadweb.RegistrableDomain(firstNonEmptyStr(rawSite, site)),
			"lookalike_suggested_official": suggested,
			"website_verified":             false,
			"website_mismatch":             true,
			"website_verify_reason":        reason,
			"directory_only":               true,
			"identity_preserved":           true,
		})
		l.Website = ""
		return
	}
	// Issue C: resolve official educational/gov deep links to institutional root
	// before VerifyWebsite / ListingCanonicalConflict. Keep the sub-page pointer.
	if root, sub, changed := leadweb.CanonicalInstitutionalRootURL(firstNonEmptyStr(rawSite, site)); changed {
		setLeadFieldProvenance(l, map[string]any{
			"institutional_subpage_url": sub,
			"institutional_root_url":    root,
		})
		site = NormalizeURL(root)
		l.Website = site
	}
	dom := hostOf(site)
	if site == "" || dom == "" || isPublisherDomain(dom) || leadweb.IsPlatformOrDirectoryDomain(dom) ||
		(tr != nil && leadweb.MatchesDomainList(dom, tr.ExclusionRules.ExcludedDomains)) {
		if site != "" && l.SourceURL == "" {
			l.SourceURL = site
		}
		listingDom := leadweb.RegistrableDomain(dom)
		l.Website = ""
		ident := leadweb.IdentityAssessment{
			OK:              false,
			Reason:          "excluded_or_platform_domain",
			Confidence:      leadweb.IdentityConfidenceLow,
			Evidence:        []string{"listing_or_platform_domain"},
			SourceURL:       l.SourceURL,
			SourceDomain:    listingDom,
			ListingDomain:   listingDom,
			WebsiteVerified: false,
			DirectoryOnly:   true,
		}
		l.FieldProvenance = leadscore.StampIdentityAssessment(l.FieldProvenance, ident)
		setLeadFieldProvenance(l, map[string]any{
			"website_verified":      false,
			"website_mismatch":      true,
			"website_verify_reason": "excluded_or_platform_domain",
			"directory_only":        true,
			"listing_domain":        listingDom,
		})
		return
	}
	homeHTML, homeOk := j.fetch(ctx, site, 10*time.Second)
	// Thin HTTP-only official sites: try https:// then http:// fallback before giving up.
	if !homeOk || strings.TrimSpace(homeHTML) == "" {
		if alt := flipHTTPScheme(site); alt != "" && alt != site {
			if html2, ok2 := j.fetch(ctx, alt, 10*time.Second); ok2 && strings.TrimSpace(html2) != "" {
				homeHTML, homeOk, site = html2, true, alt
				dom = hostOf(site)
				setLeadFieldProvenance(l, map[string]any{"website_scheme_fallback": alt})
			}
		}
	}
	id := leadweb.ExtractPageIdentity(homeHTML)
	var exDomains []string
	if tr != nil {
		exDomains = tr.ExclusionRules.ExcludedDomains
	}
	ident := leadweb.AssessWebsiteIdentity(l.Company, site, id, exDomains, nil)
	okVerify, canonical, reason, ev := searchprofile.VerifyWebsite(l.Company, site, id, tr)
	if !okVerify {
		// Borderline official-domain mismatches → needs_review (not silent discard).
		if shouldNeedsReviewWebsite(l, site, id, reason, tr) {
			stampNeedsReview(l, site, canonical, reason, id)
			return
		}
		if reason != "website_unfetched" {
			if l.SourceURL == "" {
				l.SourceURL = site
			}
			l.Website = ""
			ident.SourceURL = l.SourceURL
			ident.DirectoryOnly = true
			ident.WebsiteVerified = false
			if ident.ListingDomain == "" && leadweb.IsListingIdentityFailure(reason) {
				ident.ListingDomain = leadweb.RegistrableDomain(dom)
			}
			if ident.Confidence == "" || ident.Confidence == leadweb.IdentityConfidenceNone {
				ident.Confidence = leadweb.IdentityConfidenceLow
			}
			l.FieldProvenance = leadscore.StampIdentityAssessment(l.FieldProvenance, ident)
			setLeadFieldProvenance(l, map[string]any{
				"website_verified":      false,
				"website_mismatch":      true,
				"website_verify_reason": reason,
				"directory_only":        true,
			})
			return
		}
		if tr == nil || tr.ICPCriteria.RequireAcademicDomain && !leadweb.IsOfficialInstitutionDomain(site) {
			l.Website = ""
		}
		setLeadFieldProvenance(l, map[string]any{
			"website_verified":      false,
			"website_mismatch":      false,
			"website_verify_reason": "website_unfetched",
			"directory_only":        true,
		})
		return
	}

	applyCanonicalCompanyName(l, canonical, "website_verify")
	identityPreserved := false
	if prov := parseFieldProvenance(l.FieldProvenance); prov != nil {
		identityPreserved, _ = prov["identity_preserved"].(bool)
	}
	// Listing/source contamination: coaching or marketplace titles must not absorb
	// an unrelated institution website/email/DMs (UrbanPro → IIIT Pune class of bugs).
	listingConflict := ListingCanonicalConflict(l.Company, canonical, site)
	if !identityPreserved && listingConflict {
		identityPreserved = true
		setLeadFieldProvenance(l, map[string]any{
			"identity_preserved":         true,
			"identity_decision_reason":   "listing_canonical_conflict",
			"identity_adopted_canonical": false,
			"canonical_name_candidate":   canonical,
			"original_entity_name":       l.Company,
			"listing_source_url":         firstNonEmptyStr(l.SourceURL, ""),
		})
	}
	if identityPreserved {
		// On official academic/gov domains with soft geographic/title agreement,
		// prefer needs_review over silent discard (Issue C false rejections).
		if shouldNeedsReviewWebsite(l, site, id, "identity_preserved_foreign_org_page", tr) {
			stampNeedsReview(l, site, canonical, "identity_preserved_foreign_org_page", id)
			return
		}
		// Official page belongs to a different entity — keep discovery identity,
		// drop the mismatched domain association, preserve source provenance.
		// Clear contacts harvested from the foreign institution.
		l.Email, l.EmailConfidence, l.EmailProvider = "", "", ""
		l.Phone, l.PhoneProvider = "", ""
		l.SecondaryEmails, l.SecondaryPhones = "", ""
		l.DecisionMakers = ""
		setLeadFieldProvenance(l, map[string]any{
			"website_verified":             false,
			"website_mismatch":             true,
			"website_verify_reason":        "identity_preserved_foreign_org_page",
			"website_identity_evidence":    canonical,
			"identity_preserved":           true,
			"rejected_official_domain":     leadweb.RegistrableDomain(dom),
			"directory_only":               true,
			"email_verified_on_site":       false,
			"phone_verified_on_site":       false,
			"original_entity_name":         l.Company,
			"canonical_name_candidate":     canonical,
			"identity_source":              "website_verify",
			"identity_adopted_canonical":   false,
		})
		l.Website = ""
		return
	}
	l.Website = site
	sc := leadweb.ScanSite(site, func(page string) (string, bool) {
		norm := strings.TrimRight(page, "/")
		if homeOk && (norm == strings.TrimRight(site, "/") || norm == site) {
			return homeHTML, true
		}
		return j.r.Web.Fetch(ctx, page, 2, 10*time.Second)
	})

	emailVerified := false
	curEmail := strings.ToLower(pyStrip(l.Email))
	if curEmail != "" && searchprofile.CleanEmailForProfile(curEmail, site, true, tr) {
		for _, se := range sc.Emails {
			if strings.EqualFold(se, curEmail) {
				emailVerified = true
				l.EmailProvider = "official_website"
				l.EmailConfidence = "website_verified"
				break
			}
		}
	}
	if !emailVerified {
		if best := searchprofile.SelectBestEmailForProfile(sc.Emails, dom, tr); best != "" {
			l.Email = best
			l.EmailProvider = "official_website"
			l.EmailConfidence = "website_verified"
			emailVerified = true
		} else {
			cleanEmailForProfile(l, tr)
			if l.Email != "" {
				l.EmailConfidence = "unverified"
				l.EmailProvider = "directory_unverified"
			}
		}
	}
	if len(sc.Emails) > 0 && l.SecondaryEmails == "" {
		var sec []string
		for _, e := range sc.Emails {
			if !strings.EqualFold(e, l.Email) && searchprofile.CleanEmailForProfile(e, site, true, tr) {
				sec = append(sec, e)
				if len(sec) >= 3 {
					break
				}
			}
		}
		if len(sec) > 0 {
			l.SecondaryEmails = strings.Join(sec, ", ")
		}
	}

	phoneVerified := false
	if l.Phone != "" {
		for _, sp := range sc.Phones {
			if samePhoneDigits(l.Phone, sp) {
				l.PhoneProvider = "official_website"
				phoneVerified = true
				break
			}
		}
	}
	if !phoneVerified && len(sc.Phones) > 0 {
		l.Phone = sc.Phones[0]
		l.PhoneProvider = "official_website"
		phoneVerified = true
	} else if !phoneVerified && l.Phone != "" {
		l.PhoneProvider = "directory_unverified"
	}
	if len(sc.Phones) > 1 && l.SecondaryPhones == "" {
		var secs []string
		for _, ph := range slice(sc.Phones, 1, 4) {
			if isTruncatedPhoneFragment(ph) {
				continue
			}
			secs = append(secs, ph)
			if len(secs) >= 3 {
				break
			}
		}
		if len(secs) > 0 {
			l.SecondaryPhones = strings.Join(secs, ", ")
		}
	}
	sanitizeSecondaryPhones(l)
	if sc.Social.LinkedIn != "" && !l.HasLinkedin() {
		l.LinkedinURL = sc.Social.LinkedIn
	}
	if sc.Social.Twitter != "" && l.TwitterURL == "" {
		l.TwitterURL = sc.Social.Twitter
	}
	if sc.Description != "" && (l.Description == "" || strings.Contains(strings.ToLower(l.Description), strings.ToLower(truncRunes(j.query, 40)))) {
		l.Description = sc.Description
	} else if id.Description != "" && l.Description == "" {
		l.Description = id.Description
	}

	// Profile-active path never calls EnrichFromWebsites — reuse already-fetched
	// homepage HTML (+ ScanSite /about ExtraText) and optionally crawl portal login
	// pages for vendor "Powered by …" strings.
	if tr != nil && !tr.IsLegacyDefault {
		blob := homeHTML
		if sc.ExtraText != "" {
			if blob != "" {
				blob += "\n"
			}
			blob += sc.ExtraText
		}
		if strings.TrimSpace(blob) != "" || homeOk {
			fetch := PageFetcher(func(u string) (string, bool) {
				return j.r.Web.Fetch(ctx, u, 1, 8*time.Second)
			})
			ApplyHigherEdFingerprint(l, firstNonEmptyStr(blob, homeHTML), site, fetch)
		} else if sc.Description != "" {
			ApplyStudentStrengthFromText(l, sc.Description, site, "official_website", false)
		}
	}

	ident.OK = true
	ident.WebsiteVerified = true
	ident.CanonicalDomain = leadweb.RegistrableDomain(dom)
	ident.DirectoryOnly = false
	if ident.Confidence == "" || ident.Confidence == leadweb.IdentityConfidenceNone {
		ident.Confidence = leadweb.IdentityConfidenceMedium
	}
	l.FieldProvenance = leadscore.StampIdentityAssessment(l.FieldProvenance, ident)
	patch := map[string]any{
		"website_verified":       true,
		"website_mismatch":       false,
		"official_domain":        leadweb.RegistrableDomain(dom),
		"canonical_domain":       leadweb.RegistrableDomain(dom),
		"email_verified_on_site": emailVerified,
		"phone_verified_on_site": phoneVerified,
		"directory_only":         false,
		"matched_criteria":       ev,
		"identity_preserved":     false,
	}
	if tr != nil {
		patch["profile_id"] = tr.ProfileID
		patch["target_type"] = tr.TargetRoleLabel()
	}
	if strings.TrimSpace(l.Phone) != "" {
		stampPhoneClassification(l)
	}
	setLeadFieldProvenance(l, patch)
	recordContactProvenance(l, "emails", sc.EmailProvenance...)
	recordContactProvenance(l, "phones", sc.PhoneProvenance...)
}

func stampPhoneClassification(l *Lead) {
	if l == nil {
		return
	}
	patch := map[string]any{}
	if strings.TrimSpace(l.Phone) != "" {
		pi := leadweb.ClassifyPhone(l.Phone, "IN")
		src := "official_contact_page"
		if strings.EqualFold(l.PhoneProvider, "directory_unverified") || strings.Contains(strings.ToLower(l.Source), "maps") {
			src = "google_maps"
		} else if l.PhoneProvider == "official_website" {
			src = "official_contact_page"
		}
		patch["phone_classification"] = map[string]any{
			"raw":             pi.Raw,
			"normalized":      pi.Normalized,
			"national_number": pi.NationalNumber,
			"country_code":    pi.CountryCode,
			"kind":            string(pi.Kind),
			"type_label":      phoneKindLabel(pi.Kind),
			"source_label":    src,
			"display":         fmt.Sprintf("%s (%s · %s)", l.Phone, phoneKindLabel(pi.Kind), humanPhoneSource(src)),
		}
	}
	if secs := splitCSVTrim(l.SecondaryPhones); len(secs) > 0 {
		var rows []any
		for _, ph := range secs {
			if isTruncatedPhoneFragment(ph) {
				continue
			}
			pi := leadweb.ClassifyPhone(ph, "IN")
			rows = append(rows, map[string]any{
				"raw":          ph,
				"kind":         string(pi.Kind),
				"type_label":   phoneKindLabel(pi.Kind),
				"source_label": "official_contact_page",
				"display":      fmt.Sprintf("%s (%s · Official Site)", ph, phoneKindLabel(pi.Kind)),
			})
		}
		if len(rows) > 0 {
			patch["secondary_phone_classifications"] = rows
		}
	}
	if len(patch) > 0 {
		setLeadFieldProvenance(l, patch)
	}
}

func phoneKindLabel(k leadweb.PhoneKind) string {
	switch k {
	case leadweb.PhoneKindTollFree:
		return "Toll-Free"
	case leadweb.PhoneKindLandline:
		return "Landline"
	case leadweb.PhoneKindMobile:
		return "Mobile"
	default:
		return "Phone"
	}
}

func humanPhoneSource(src string) string {
	switch src {
	case "google_maps":
		return "Google Maps"
	case "official_contact_page":
		return "Official Site"
	default:
		return src
	}
}

func recordContactProvenance(l *Lead, bucket string, evs ...leadweb.ContactEvidence) {
	if l == nil || len(evs) == 0 {
		return
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if prov == nil {
		prov = map[string]any{}
	}
	cp, _ := prov["contact_provenance"].(map[string]any)
	if cp == nil {
		cp = map[string]any{}
	}
	bm, _ := cp[bucket].(map[string]any)
	if bm == nil {
		bm = map[string]any{}
	}
	changed := false
	for _, ev := range evs {
		k := strings.TrimSpace(ev.Value)
		if bucket == "emails" {
			k = strings.ToLower(k)
		}
		if k == "" || (ev.SourceURL == "" && ev.Method == "") {
			continue
		}
		if _, exists := bm[k]; !exists {
			bm[k] = map[string]any{
				"source_url": ev.SourceURL,
				"method":     ev.Method,
			}
			changed = true
		}
	}
	if !changed {
		return
	}
	cp[bucket] = bm
	setLeadFieldProvenance(l, map[string]any{"contact_provenance": cp})
}

func samePhoneDigits(a, b string) bool {
	ka, kb := leadweb.PhoneComparisonKey(a, "IN"), leadweb.PhoneComparisonKey(b, "IN")
	if ka == "" || kb == "" {
		return false
	}
	return ka == kb
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func dedupeLeadsByDomainAndRole(leads []*Lead) []*Lead {
	byKey := map[string]*Lead{}
	var out []*Lead
	for _, l := range leads {
		dom := leadweb.RegistrableDomain(hostOf(l.Website))
		if dom == "" || leadweb.IsPlatformOrDirectoryDomain(dom) {
			out = append(out, l)
			continue
		}
		k := l.TargetType + ":" + dom
		if prev, ok := byKey[k]; ok {
			mergeLeadInto(prev, l)
			continue
		}
		byKey[k] = l
		out = append(out, l)
	}
	return out
}

func (j *job) dedupeAgainstExisting(ctx context.Context, unique []*Lead, existing map[string]bool) ([]*Lead, []string) {
	merger, hasMerger := j.store.(CrossJobContactMerger)
	profileActiveCross := j.profile != nil && !j.profile.IsLegacyDefault
	var kept []*Lead
	var dedupRemoved []string
	for _, l := range unique {
		if existing[pyStrip(pyLower(l.Company))] {
			dedupRemoved = append(dedupRemoved, l.Company)
			j.strategyMetric(l.SourceStrategy).CrossJobDuplicates++
			if profileActiveCross && hasMerger && (l.Email != "" || l.Phone != "" || l.SecondaryEmails != "" || l.SecondaryPhones != "") {
				_ = merger.MergeExistingContacts(ctx, l)
			}
		} else {
			kept = append(kept, l)
		}
	}
	return kept, dedupRemoved
}

func mergeLeadInto(dst, src *Lead) {
	if dst == nil || src == nil || dst == src {
		return
	}
	pDst := parseFieldProvenance(dst.FieldProvenance)
	pSrc := parseFieldProvenance(src.FieldProvenance)
	patch := map[string]any{}

	srcEmailVer, _ := pSrc["email_verified_on_site"].(bool)
	dstEmailVer, _ := pDst["email_verified_on_site"].(bool)
	if src.Email != "" {
		if dst.Email == "" || (srcEmailVer && !dstEmailVer) {
			if dst.Email != "" && !strings.EqualFold(dst.Email, src.Email) {
				dst.SecondaryEmails = appendUniqueCSV(dst.SecondaryEmails, dst.Email, src.Email)
			}
			dst.Email = src.Email
			dst.EmailConfidence = src.EmailConfidence
			dst.EmailProvider = src.EmailProvider
			if srcEmailVer {
				patch["email_verified_on_site"] = true
			}
		} else if !strings.EqualFold(src.Email, dst.Email) {
			dst.SecondaryEmails = appendUniqueCSV(dst.SecondaryEmails, src.Email, dst.Email)
		}
	}
	for _, se := range splitCSVTrim(src.SecondaryEmails) {
		if !strings.EqualFold(se, dst.Email) {
			dst.SecondaryEmails = appendUniqueCSV(dst.SecondaryEmails, se, dst.Email)
		}
	}

	srcPhoneVer, _ := pSrc["phone_verified_on_site"].(bool)
	dstPhoneVer, _ := pDst["phone_verified_on_site"].(bool)
	if src.Phone != "" {
		if dst.Phone == "" || (srcPhoneVer && !dstPhoneVer) {
			if dst.Phone != "" && !samePhoneDigits(dst.Phone, src.Phone) {
				dst.SecondaryPhones = appendUniquePhoneCSV(dst.SecondaryPhones, dst.Phone, src.Phone)
			}
			dst.Phone = src.Phone
			dst.PhoneProvider = src.PhoneProvider
			if srcPhoneVer {
				patch["phone_verified_on_site"] = true
			}
		} else if !samePhoneDigits(src.Phone, dst.Phone) {
			dst.SecondaryPhones = appendUniquePhoneCSV(dst.SecondaryPhones, src.Phone, dst.Phone)
		}
	}
	for _, sp := range splitCSVTrim(src.SecondaryPhones) {
		if !samePhoneDigits(sp, dst.Phone) {
			dst.SecondaryPhones = appendUniquePhoneCSV(dst.SecondaryPhones, sp, dst.Phone)
		}
	}

	if dst.Website == "" && src.Website != "" {
		dst.Website = src.Website
	}
	if dst.City == "" && src.City != "" {
		dst.City = src.City
	}
	if dst.State == "" && src.State != "" {
		dst.State = src.State
	}
	if dst.Address == "" && src.Address != "" {
		dst.Address = src.Address
	}
	if dst.LinkedinURL == "" && src.LinkedinURL != "" {
		dst.LinkedinURL = src.LinkedinURL
	}
	if dst.DecisionMakers == "" && src.DecisionMakers != "" {
		dst.DecisionMakers = src.DecisionMakers
	}
	if dst.ContactPerson == "" && src.ContactPerson != "" {
		dst.ContactPerson, dst.ContactTitle = src.ContactPerson, src.ContactTitle
	}
	if dst.Description == "" && src.Description != "" {
		dst.Description = src.Description
	}
	for _, k := range []string{"raw_source_name", "institutional_contact_source", "institutional_contact_quote", "institutional_persona"} {
		if pDst[k] == nil && pSrc[k] != nil {
			patch[k] = pSrc[k]
		}
	}
	if len(patch) > 0 {
		setLeadFieldProvenance(dst, patch)
	}
	if cpSrc, ok := pSrc["contact_provenance"].(map[string]any); ok {
		for _, bucket := range []string{"emails", "phones"} {
			if bm, ok := cpSrc[bucket].(map[string]any); ok {
				var evs []leadweb.ContactEvidence
				for val, rawEntry := range bm {
					if m, ok := rawEntry.(map[string]any); ok {
						su, _ := m["source_url"].(string)
						mt, _ := m["method"].(string)
						evs = append(evs, leadweb.ContactEvidence{Value: val, SourceURL: su, Method: mt})
					}
				}
				recordContactProvenance(dst, bucket, evs...)
			}
		}
	}
}

func splitCSVTrim(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func appendUniqueCSV(existing, add, primary string) string {
	add = strings.TrimSpace(add)
	if add == "" || strings.EqualFold(add, primary) {
		return existing
	}
	items := splitCSVTrim(existing)
	for _, it := range items {
		if strings.EqualFold(it, add) {
			return existing
		}
	}
	items = append(items, add)
	return strings.Join(items, ", ")
}

func appendUniquePhoneCSV(existing, add, primary string) string {
	add = strings.TrimSpace(add)
	if add == "" || samePhoneDigits(add, primary) {
		return existing
	}
	items := splitCSVTrim(existing)
	for _, it := range items {
		if samePhoneDigits(it, add) {
			return existing
		}
	}
	items = append(items, add)
	return strings.Join(items, ", ")
}

func dedupRepeatedContacts(leads []*Lead) {
	emailOwners := map[string]map[string]bool{}
	phoneOwners := map[string]map[string]bool{}
	ownerKey := func(l *Lead) string {
		if dom := leadweb.RegistrableDomain(hostOf(l.Website)); dom != "" {
			return l.TargetType + ":" + dom
		}
		return l.TargetType + ":" + pyLower(pyStrip(l.Company))
	}
	for _, l := range leads {
		cleanEmailForProfile(l, effectiveLeadProfile(l))
		ok := ownerKey(l)
		if l.Email != "" {
			e := strings.ToLower(pyStrip(l.Email))
			if emailOwners[e] == nil {
				emailOwners[e] = map[string]bool{}
			}
			emailOwners[e][ok] = true
		}
		if l.Phone != "" {
			p := leadweb.PhoneComparisonKey(l.Phone, "IN")
			if p != "" {
				if phoneOwners[p] == nil {
					phoneOwners[p] = map[string]bool{}
				}
				phoneOwners[p][ok] = true
			}
		}
	}
	for _, l := range leads {
		if l.Email != "" {
			e := strings.ToLower(pyStrip(l.Email))
			eDom := emailDomain(e)
			srcDom := hostOf(l.SourceURL)
			if leadweb.IsPlatformOrDirectoryDomain(eDom) || leadweb.IsGenericSystemEmail(e) ||
				(l.Website == "" && srcDom != "" && leadweb.SameOrganizationDomain(eDom, srcDom)) {
				l.Email, l.EmailConfidence, l.EmailProvider = "", "", ""
				setLeadFieldProvenance(l, map[string]any{"email_verified_on_site": false})
				continue
			}
			if len(emailOwners[e]) >= 2 {
				siteDom := hostOf(l.Website)
				if siteDom == "" || !leadweb.SameOrganizationDomain(eDom, siteDom) {
					l.Email, l.EmailConfidence, l.EmailProvider = "", "", ""
					setLeadFieldProvenance(l, map[string]any{"email_verified_on_site": false})
				}
			}
		}
		if l.Phone != "" {
			p := leadweb.PhoneComparisonKey(l.Phone, "IN")
			if p != "" && len(phoneOwners[p]) >= 2 && l.PhoneProvider != "official_website" {
				l.Phone, l.PhoneProvider = "", ""
				setLeadFieldProvenance(l, map[string]any{"phone_verified_on_site": false})
			}
		}
	}
}

func sanitizeLeadAgainstPrompt(l *Lead, rawPrompt string, p *searchprofile.SearchProfile) {
	if l == nil || p == nil || p.IsLegacyDefault {
		return
	}
	rp := strings.ToLower(strings.TrimSpace(rawPrompt))
	if rp == "" {
		return
	}
	prefix := rp
	if len(prefix) > 60 {
		prefix = prefix[:60]
	}
	if strings.Contains(strings.ToLower(l.Specialization), prefix) || strings.TrimSpace(l.Specialization) == strings.TrimSpace(rawPrompt) {
		l.Specialization = p.PrimarySpecialization()
	}
	if strings.Contains(strings.ToLower(l.Description), prefix) || strings.TrimSpace(l.Description) == strings.TrimSpace(rawPrompt) {
		l.Description = ""
	}
	if strings.Contains(strings.ToLower(l.IndustryTags), prefix) {
		l.IndustryTags = p.IndustryTagsString()
	}
	if l.IndustryTags == "" {
		l.IndustryTags = p.IndustryTagsString()
	}
	if l.TargetType == "" {
		l.TargetType = p.TargetRoleLabel()
	}
}

func (j *job) postValidateStage(ctx context.Context, scored []*Lead) ([]*Lead, error) {
	id, err := j.createStage(ctx, "post_validate")
	if err != nil {
		return nil, err
	}
	pre := len(scored)
	valid, rejected := ValidateAll(scored, false)
	var reasons counter
	if len(rejected) > 0 {
		for _, r := range rejected {
			reasons.add(r.Reason)
			if r.Lead != nil {
				j.strategyMetric(r.Lead.SourceStrategy).InvalidCandidates++
			}
		}
		j.progress("post_validate", fmt.Sprintf("🔍 Post-enrichment: removed %d leads still without contact data", len(rejected)))
	}
	if j.profile != nil && !j.profile.IsLegacyDefault && len(valid) > 0 {
		var geoKept []*Lead
		geoDropped := 0
		for _, l := range valid {
			if v := judgeLeadGeography(l, j.query, j.profile); v.keep {
				// Refresh heuristic score with newly enriched website/contact evidence before downstream DM/CrossLinked selection.
				l.Score = leadscore.Score(l, nil)
				l.ScoreTier = leadscore.Tier(l.Score)
				geoKept = append(geoKept, l)
			} else {
				geoDropped++
				reasons.add(v.reason)
				j.strategyMetric(l.SourceStrategy).InvalidCandidates++
			}
		}
		valid = geoKept
		if geoDropped > 0 {
			j.progress("post_validate", fmt.Sprintf("🌍 Post-enrichment geo check: removed %d foreign-market leads", geoDropped))
		}
	}
	if err := j.completeStage(ctx, id, StageResult{InputCount: pre, OutputCount: len(valid), RejectedCount: pre - len(valid),
		Details: pyDumps(dict{{"reasons", reasons.dict()}})}); err != nil {
		return nil, err
	}
	if valid == nil {
		valid = []*Lead{}
	}
	return valid, nil
}

// ── decision makers ─────────────────────────────────────────────────────────

func (j *job) decisionMakersStage(ctx context.Context, scored []*Lead) error {
	id, err := j.createStage(ctx, "decision_makers")
	if err != nil {
		return err
	}
	j.progress("decision_makers", fmt.Sprintf("👤 Finding decision makers for %d leads...", len(scored)))
	var cands []*Lead
	eduMode := j.profile != nil && !j.profile.IsLegacyDefault &&
		j.profile.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution
	var eduTargets []*Lead
	for _, l := range scored {
		prov := parseFieldProvenance(l.FieldProvenance)
		needsReview, _ := prov["needs_review"].(bool)
		tierOK := l.ScoreTier == "hot" || l.ScoreTier == "warm"
		if eduMode {
			// Role-first: institutional leads (incl. cold / needs_review) with official
			// websites are contactable even before personal LinkedIn enrichment.
			tierOK = tierOK || l.ScoreTier == "cold" || needsReview
			if tierOK && l.Website != "" {
				eduTargets = append(eduTargets, l)
			}
		}
	}
	if len(eduTargets) > 0 {
		eduCtx, eduCancel := context.WithTimeout(ctx, 5*time.Minute)
		const eduBatch = 5
		for i := 0; i < len(eduTargets); i += eduBatch {
			if eduCtx.Err() != nil {
				break
			}
			batch := eduTargets[i:min(i+eduBatch, len(eduTargets))]
			var wg sync.WaitGroup
			for _, l := range batch {
				lead := l
				goSafe(&wg, "edu contacts "+lead.Website, func() {
					lctx, lcancel := context.WithTimeout(eduCtx, 35*time.Second)
					defer lcancel()
					enrichEducationalInstitutionContacts(lctx, j, lead)
				}, func(error) {})
			}
			done := make(chan struct{})
			go func() {
				wg.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(40 * time.Second):
			case <-eduCtx.Done():
			}
		}
		eduCancel()
	}
	for _, l := range scored {
		prov := parseFieldProvenance(l.FieldProvenance)
		needsReview, _ := prov["needs_review"].(bool)
		tierOK := l.ScoreTier == "hot" || l.ScoreTier == "warm"
		if eduMode {
			tierOK = tierOK || l.ScoreTier == "cold" || needsReview
		}
		if tierOK && l.DecisionMakers == "" {
			cands = append(cands, l)
		}
	}
	profileActive := j.profile != nil && !j.profile.IsLegacyDefault
	dmBudget := max(j.r.Knobs.DMBudget, 0)
	if profileActive && dmBudget > 8 {
		dmBudget = 8
	}
	dmStart := time.Now()
	cands = slice2(cands, dmBudget)
	found := 0
	if len(cands) > 0 {
		dmCtx := ctx
		var cancel context.CancelFunc
		if j.r.Knobs.DMStageTimeout > 0 {
			dmCtx, cancel = context.WithTimeout(ctx, j.r.Knobs.DMStageTimeout)
			defer cancel()
		}
		EnrichDecisionMakers(dmCtx, j.r.Web, j.sleep, cands, 2, 2)
		if !profileActive {
			var fallback []*Lead
			for _, l := range cands {
				if l.DecisionMakers == "" {
					fallback = append(fallback, l)
				}
			}
			for _, l := range slice2(fallback, 5) {
				if dmCtx.Err() != nil {
					break
				}
				people, err := j.r.Discovery.DecisionMakers(dmCtx, l.Company, 3)
				if err != nil || len(people) == 0 {
					continue
				}
				list := make([]any, len(people))
				for i, p := range people {
					list[i] = dict{{"name", p.Name}, {"title", p.Title}, {"linkedin_url", p.LinkedinURL}}
				}
				l.DecisionMakers = pyDumps(list)
				if l.ContactPerson == "" {
					l.ContactPerson, l.ContactTitle = people[0].Name, people[0].Title
				}
				if l.LinkedinURL == "" && people[0].LinkedinURL != "" {
					l.LinkedinURL = people[0].LinkedinURL
				}
			}
		}
		for _, l := range cands {
			if l.DecisionMakers != "" {
				found++
			}
		}
		j.progress("decision_makers", fmt.Sprintf("👤 Found decision makers for %d/%d leads", found, len(cands)))
	}
	for _, l := range scored {
		if l.DecisionMakers != "" || l.HasContactPerson() {
			l.Score = leadscore.Score(l, nil)
			l.ScoreTier = leadscore.Tier(l.Score)
		}
	}
	dmRes := StageResult{InputCount: len(scored), OutputCount: len(scored)}
	if profileActive {
		dmRes.Details = pyDumps(dict{
			{"attempted", len(cands)},
			{"found", found},
			{"budget", dmBudget},
			{"timeout_s", int(j.r.Knobs.DMStageTimeout.Seconds())},
			{"elapsed_ms", time.Since(dmStart).Milliseconds()},
		})
	}
	return j.completeStage(ctx, id, dmRes)
}

// ── email waterfall ─────────────────────────────────────────────────────────

func (j *job) waterfallStage(ctx context.Context, scored []*Lead) error {
	id, err := j.createStage(ctx, "email_waterfall")
	if err != nil {
		return err
	}
	j.progress("email_waterfall", "📨 Email-finder waterfall...")
	eduMode := j.profile != nil && !j.profile.IsLegacyDefault &&
		j.profile.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution
	var cands []*Lead
	for _, l := range scored {
		if l.Company == "" || l.HasEmail() {
			continue
		}
		// Educational track: role mailboxes from official site are first-class;
		// only fall through to commercial B2B waterfall when still missing email.
		if eduMode && l.Website != "" {
			enrichEducationalInstitutionContacts(ctx, j, l)
			if l.HasEmail() {
				continue
			}
		}
		cands = append(cands, l)
	}
	sort.SliceStable(cands, func(a, b int) bool { return cands[a].Score > cands[b].Score })
	budget := max(j.r.Knobs.EmailWaterfallBudget, 0)
	// enrich_emails_waterfall re-filters (company, no email) and takes the first budget.
	profileActive := j.profile != nil && !j.profile.IsLegacyDefault
	for _, l := range slice2(cands, budget) {
		if ctx.Err() != nil {
			break
		}
		if l.Company == "" || l.HasEmail() {
			continue
		}
		_ = j.r.Enrich.Waterfall(ctx, j.ws, l)
		if profileActive && l.HasEmail() {
			tr := effectiveLeadProfile(l)
			cleanEmailForProfile(l, tr)
			if l.Email != "" && l.EmailProvider == "website" && leadweb.SameOrganizationDomain(emailDomain(l.Email), hostOf(l.Website)) {
				if v, _ := parseFieldProvenance(l.FieldProvenance)["website_verified"].(bool); v {
					l.EmailProvider = "official_website"
					l.EmailConfidence = "website_verified"
					setLeadFieldProvenance(l, map[string]any{"email_verified_on_site": true})
				}
			}
		}
	}
	found := 0
	for _, l := range slice2(cands, budget) {
		if l.EmailProvider != "" {
			found++
		}
	}
	j.progress("email_waterfall", fmt.Sprintf("📨 Waterfall found %d emails", found))
	return j.completeStage(ctx, id, StageResult{InputCount: len(scored), OutputCount: found})
}

// ── personal emails ─────────────────────────────────────────────────────────

func (j *job) personalEmailsStage(ctx context.Context, scored []*Lead) error {
	id, err := j.createStage(ctx, "personal_emails")
	if err != nil {
		return err
	}
	j.progress("personal_emails", "📧 Finding personal emails...")
	EnrichPersonalEmails(ctx, j.r.Web, j.r.Enrich, j.sleep, scored, time.Second)
	count := func(confs ...string) int {
		n := 0
		for _, l := range scored {
			if contains(confs, l.EmailConfidence) {
				n++
			}
		}
		return n
	}
	profileActive := j.profile != nil && !j.profile.IsLegacyDefault
	j.progress("personal_emails", fmt.Sprintf("📧 Found %d personal emails", count("found", "verified", "pattern")))
	details := dict{{"found", count("found")}, {"verified", count("verified")}, {"pattern", count("pattern")},
		{"smtp_verified", count("smtp_verified")}}
	if profileActive {
		details = append(details, kv{"website_verified", count("website_verified")})
		return j.completeStage(ctx, id, StageResult{InputCount: len(scored), OutputCount: count("found", "verified", "pattern", "smtp_verified", "website_verified"),
			Details: pyDumps(details)})
	}
	return j.completeStage(ctx, id, StageResult{InputCount: len(scored), OutputCount: count("found", "verified", "pattern", "smtp_verified"),
		Details: pyDumps(details)})
}

// ── provider stages (CrossLinked, JobSpy, MailScout) ────────────────────────

func (j *job) crosslinkedStage(ctx context.Context, scored []*Lead) error {
	id, err := j.createStage(ctx, "crosslinked")
	if err != nil {
		return err
	}
	j.progress("crosslinked", "🔗 Finding LinkedIn people...")
	var cands []*Lead
	for _, l := range scored {
		if l.Score >= 40 && l.DecisionMakers == "" {
			cands = append(cands, l)
		}
	}
	clStart := time.Now()
	limit := 10
	profileActive := j.profile != nil && !j.profile.IsLegacyDefault
	if j.r.Knobs.CrossLinkedBudget > 0 {
		limit = j.r.Knobs.CrossLinkedBudget
	} else if profileActive {
		limit = 5
	}
	cands = slice2(cands, limit)
	clCtx := ctx
	var clCancel context.CancelFunc
	if j.r.Knobs.CrossLinkedStageTimeout > 0 {
		clCtx, clCancel = context.WithTimeout(ctx, j.r.Knobs.CrossLinkedStageTimeout)
		defer clCancel()
	}
	found := 0
	attempted := 0
	for _, l := range cands {
		if clCtx.Err() != nil {
			break
		}
		attempted++
		res, err := j.r.Enrich.Provider(clCtx, j.ws, "crosslinked", l)
		if err != nil {
			continue
		}
		if res.Success {
			if profileActive {
				if applyProfileCrossLinked(l, res.Fields) {
					found++
				}
			} else {
				if v := fieldStr(res.Fields, "decision_makers"); v != "" {
					l.DecisionMakers = v
				}
				if v := fieldStr(res.Fields, "contact_person"); v != "" && l.ContactPerson == "" {
					l.ContactPerson = v
				}
				if v := fieldStr(res.Fields, "contact_title"); v != "" && l.ContactTitle == "" {
					l.ContactTitle = v
				}
				found++
			}
		}
		_ = j.sleep(clCtx, 500*time.Millisecond)
	}
	j.progress("crosslinked", fmt.Sprintf("🔗 Found LinkedIn people for %d/%d leads", found, len(cands)))
	clRes := StageResult{InputCount: len(scored), OutputCount: len(scored)}
	if profileActive {
		clRes.Details = pyDumps(dict{
			{"attempted", attempted},
			{"found", found},
			{"budget", limit},
			{"timeout_s", int(j.r.Knobs.CrossLinkedStageTimeout.Seconds())},
			{"elapsed_ms", time.Since(clStart).Milliseconds()},
		})
	}
	return j.completeStage(ctx, id, clRes)
}

func applyProfileCrossLinked(l *Lead, fields map[string]any) bool {
	rawDMs := fieldStr(fields, "decision_makers")
	if rawDMs == "" {
		return false
	}
	var parsed []map[string]any
	if err := json.Unmarshal([]byte(rawDMs), &parsed); err != nil {
		return false
	}
	tokens := leadweb.EntityTokens(l.Company, nil)
	var kept []map[string]any
	for _, dm := range parsed {
		name, _ := dm["name"].(string)
		title, _ := dm["title"].(string)
		evTitle, _ := dm["evidence_title"].(string)
		evSnippet, _ := dm["evidence_snippet"].(string)
		if !isValidPersonName(name) {
			continue
		}
		tLow := strings.ToLower(title + " " + evTitle)
		if strings.Contains(tLow, "student") || strings.Contains(tLow, "alumni") || strings.Contains(tLow, "intern") {
			continue
		}
		hay := strings.ToLower(evTitle + " " + evSnippet)
		if len(tokens) > 0 && hay != " " {
			matched := false
			for _, tok := range tokens {
				if len(tok) >= 3 && strings.Contains(hay, tok) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		kept = append(kept, dm)
	}
	if len(kept) == 0 {
		return false
	}
	if b, err := json.Marshal(kept); err == nil {
		l.DecisionMakers = string(b)
	}
	if l.ContactPerson == "" {
		if n, _ := kept[0]["name"].(string); n != "" {
			l.ContactPerson = n
		}
		if t, _ := kept[0]["title"].(string); t != "" {
			l.ContactTitle = t
		}
	}
	return true
}

func (j *job) hiringStage(ctx context.Context, scored []*Lead) error {
	id, err := j.createStage(ctx, "hiring_signals")
	if err != nil {
		return err
	}
	j.progress("hiring_signals", "📊 Detecting hiring signals...")
	var cands []*Lead
	for _, l := range scored {
		if l.Score >= 50 {
			cands = append(cands, l)
		}
	}
	hLimit := 8
	if j.profile != nil && !j.profile.IsLegacyDefault && j.profile.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution {
		hLimit = 4
	}
	cands = slice2(cands, hLimit)
	found := 0
	for _, l := range cands {
		if ctx.Err() != nil {
			break
		}
		res, err := j.r.Enrich.Provider(ctx, j.ws, "jobspy", l)
		if err != nil {
			continue
		}
		if v := fieldStr(res.Fields, "hiring_signals"); res.Success && v != "" {
			l.HiringSignals = v
			var sig map[string]any
			if json.Unmarshal([]byte(v), &sig) == nil {
				if b, ok := sig["score_boost"].(float64); ok && !math.IsNaN(b) {
					b = max(-100, min(100, b))
					l.Score = max(0, min(100, l.Score+int(b)))
				}
			}
			found++
		}
		_ = j.sleep(ctx, 500*time.Millisecond)
	}
	profileActive := j.profile != nil && !j.profile.IsLegacyDefault
	if profileActive {
		verifiedHiring := 0
		for _, l := range scored {
			if strings.TrimSpace(l.HiringSignals) != "" && strings.TrimSpace(l.HiringSignals) != "{}" {
				verifiedHiring++
			}
		}
		j.progress("hiring_signals", fmt.Sprintf("📊 Hiring stage processed %d leads (%d with verified hiring signals)", len(scored), verifiedHiring))
		return j.completeStage(ctx, id, StageResult{
			InputCount:  len(scored),
			OutputCount: len(scored),
			Details:     pyDumps(dict{{"processed", len(scored)}, {"verified_hiring", verifiedHiring}, {"checked_candidates", len(cands)}, {"newly_found", found}}),
		})
	}
	j.progress("hiring_signals", fmt.Sprintf("📊 Found hiring signals for %d/%d leads", found, len(cands)))
	return j.completeStage(ctx, id, StageResult{InputCount: len(scored), OutputCount: len(scored)})
}

func (j *job) smtpStage(ctx context.Context, scored []*Lead) error {
	id, err := j.createStage(ctx, "smtp_verify")
	if err != nil {
		return err
	}
	j.progress("smtp_verify", "✉️ Verifying emails via SMTP...")
	var cands []*Lead
	for _, l := range scored {
		if l.Email != "" && strings.Contains(l.Email, "@") && l.EmailConfidence != "smtp_verified" && l.Score >= 40 {
			cands = append(cands, l)
		}
	}
	limit := 10
	if j.profile != nil && !j.profile.IsLegacyDefault {
		limit = 5
	}
	cands = slice2(cands, limit)
	verified := 0
	for _, l := range cands {
		if ctx.Err() != nil {
			break
		}
		res, err := j.r.Enrich.Provider(ctx, j.ws, "mailscout", l)
		if err != nil {
			continue
		}
		if res.Success {
			if v := fieldStr(res.Fields, "email"); v != "" {
				l.Email = v
			}
			if v := fieldStr(res.Fields, "email_confidence"); v != "" {
				l.EmailConfidence = v
				l.EmailProvider = "mailscout"
			}
			if l.EmailConfidence == "smtp_verified" {
				verified++
			}
		}
	}
	j.progress("smtp_verify", fmt.Sprintf("✉️ SMTP verified %d/%d emails", verified, len(cands)))
	total := 0
	for _, l := range scored {
		if l.EmailConfidence == "smtp_verified" {
			total++
		}
	}
	return j.completeStage(ctx, id, StageResult{InputCount: len(scored), OutputCount: total,
		Details: pyDumps(dict{{"smtp_verified", total}})})
}

func (j *job) deliverabilityStage(ctx context.Context, scored []*Lead) error {
	id, err := j.createStage(ctx, "deliverability")
	if err != nil {
		return err
	}
	j.progress("deliverability", "🏷️ Tagging email deliverability...")
	counts := dict{{"verified", 0}, {"risky", 0}, {"unknown", 0}, {"dropped", 0}}
	bump := func(k string) {
		for i := range counts {
			if counts[i].K == k {
				counts[i].V = counts[i].V.(int) + 1
			}
		}
	}
	var cands []*Lead
	for _, l := range scored {
		if l.HasEmail() && l.EmailConfidence != "smtp_verified" {
			cands = append(cands, l)
		}
	}
	delivBudget := max(j.r.Knobs.DeliverabilityBudget, 0)
	if j.profile != nil && !j.profile.IsLegacyDefault && delivBudget > 5 {
		delivBudget = 5
	}
	for _, l := range slice2(cands, delivBudget) {
		if ctx.Err() != nil {
			break
		}
		keep, conf, ok := j.r.Enrich.Deliverability(ctx, j.ws, l)
		if !ok {
			continue
		}
		if !keep {
			bump("dropped")
		} else if conf == "verified" || conf == "risky" || conf == "unknown" {
			bump(conf)
		}
	}
	n := func(k string) int { v, _ := counts.get(k); return v.(int) }
	j.progress("deliverability", fmt.Sprintf("🏷️ verified=%d risky=%d unknown=%d dropped=%d", n("verified"), n("risky"),
		n("unknown"), n("dropped")))
	return j.completeStage(ctx, id, StageResult{InputCount: len(scored), OutputCount: n("verified") + n("risky"),
		Details: pyDumps(counts)})
}

func fieldStr(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || !pyTruthy(v) {
		return ""
	}
	return pyStr(v)
}

// ── source-reliability tally (source_stats.py) ──────────────────────────────

// NormalizeSource is source_stats.normalize_source.
func NormalizeSource(raw string) string {
	s := pyLower(pyStrip(raw))
	if s == "" {
		return "unknown"
	}
	if strings.HasPrefix(s, "registry:") {
		s = pyStrip(s[len("registry:"):])
	}
	if s == "" {
		return "unknown"
	}
	return s
}

type tally struct {
	order []string
	m     map[string]*SourceCounters
}

func newTally() *tally { return &tally{m: map[string]*SourceCounters{}} }

func (t *tally) get(source string) *SourceCounters {
	k := NormalizeSource(source)
	c, ok := t.m[k]
	if !ok {
		c = &SourceCounters{}
		t.m[k] = c
		t.order = append(t.order, k)
	}
	return c
}

func (t *tally) find(source string) *SourceCounters { return t.m[NormalizeSource(source)] }

func (t *tally) runs() []SourceRun {
	out := make([]SourceRun, 0, len(t.order))
	for _, k := range t.order {
		out = append(out, SourceRun{k, *t.m[k]})
	}
	return out
}
