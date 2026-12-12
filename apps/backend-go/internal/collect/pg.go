package collect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collectintent"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collectledger"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/db/gen"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/entities"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
)

// Postgres adapters: the collection ledger (PgJobLedger), the workspace lead store
// (PgLeadStore) and the global source_stats ledger. Every call is its own transaction, as each
// PgJobLedger / PgLeadStore method was.

func nowISO() string { return collectledger.Isoformat(time.Now().UTC()) }

// PgLedger is the Ledger of one workspace.
type PgLedger struct {
	Pool *pgxpool.Pool
	WS   string
}

func (p PgLedger) tx(ctx context.Context, fn func(q *gen.Queries, tx pgx.Tx) error) error {
	return tenancy.InWorkspace(ctx, p.Pool, p.WS, func(tx pgx.Tx) error { return fn(gen.New(tx), tx) })
}

func (p PgLedger) MarkRunning(ctx context.Context, id string) error {
	return p.tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		n, err := q.CollectMarkRunning(ctx, gen.CollectMarkRunningParams{ID: id, StartedAt: nowISO()})
		if err == nil && n == 0 {
			return ErrNotPending
		}
		return err
	})
}

func (p PgLedger) MarkFailed(ctx context.Context, id, msg string) error {
	return p.tx(ctx, func(_ *gen.Queries, tx pgx.Tx) error {
		return collectledger.MarkEnqueueFailed(ctx, tx, id, msg, time.Now().UTC())
	})
}

func (p PgLedger) CreateStage(ctx context.Context, jobID, stage string) (int64, error) {
	var id int64
	err := p.tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		var err error
		id, err = q.CollectCreateStage(ctx, gen.CollectCreateStageParams{JobID: jobID, Stage: stage, StartedAt: nowISO()})
		return err
	})
	return id, err
}

func (p PgLedger) CompleteStage(ctx context.Context, id int64, r StageResult) error {
	return p.tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		_, err := q.CollectCompleteStage(ctx, gen.CollectCompleteStageParams{ID: id, Status: r.Status,
			InputCount: int32(r.InputCount), OutputCount: int32(r.OutputCount), RejectedCount: int32(r.RejectedCount),
			Details: r.Details, CompletedAt: nowISO()})
		return err
	})
}

func (p PgLedger) CompleteJob(ctx context.Context, id string, n int) error {
	return p.tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		_, err := q.CollectCompleteJob(ctx, gen.CollectCompleteJobParams{ID: id, CompletedAt: nowISO(), LeadsFound: int32(n)})
		return err
	})
}

func (p PgLedger) FailJob(ctx context.Context, id, msg string) error {
	return p.tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		_, err := q.CollectFailJob(ctx, gen.CollectFailJobParams{ID: id, Error: msg, CompletedAt: nowISO()})
		return err
	})
}

// Status is get_status ("" for a missing job).
func (p PgLedger) Status(ctx context.Context, id string) (string, error) {
	var st string
	err := p.tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		row, err := q.CJGet(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		st = row.Status
		return err
	})
	return st, err
}

// Detail is get_job_detail's (status, error, intent); found false for a missing job.
func (p PgLedger) Detail(ctx context.Context, id string) (status, errMsg, intent string, found bool, err error) {
	err = p.tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		row, e := q.CJGet(ctx, id)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		status, errMsg, intent, found = row.Status, row.Error, row.Intent, true
		return nil
	})
	return
}

// GetIntentDetails returns the raw intent_details JSON for a job.
func (p PgLedger) GetIntentDetails(ctx context.Context, id string) (string, error) {
	var details string
	err := p.tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		row, e := q.CJGet(ctx, id)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		details = row.IntentDetails
		return nil
	})
	return details, err
}

// UpdateIntentDetails persists discovery resume state (Phase 2).
func (p PgLedger) UpdateIntentDetails(ctx context.Context, id, details string) error {
	return p.tx(ctx, func(_ *gen.Queries, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE collection_jobs SET intent_details = $1
			WHERE id = $2 AND workspace_id = current_setting('app.workspace_id', true)`,
			details, id)
		return err
	})
}

// SetTier writes collection_jobs.tier for discovery Tier 1/2 reporting.
func (p PgLedger) SetTier(ctx context.Context, id string, tier int) error {
	if tier <= 0 {
		tier = DiscoveryTier1
	}
	return p.tx(ctx, func(_ *gen.Queries, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE collection_jobs SET tier = $1
			WHERE id = $2 AND workspace_id = current_setting('app.workspace_id', true)`,
			tier, id)
		return err
	})
}

// LoadCityRotation reads durable pan-India / state-scoped city cursor from workspace_settings (RLS).
func (p PgLedger) LoadCityRotation(ctx context.Context, strategyID, track, stateScope string) (CityRotationState, error) {
	var st CityRotationState
	err := p.tx(ctx, func(_ *gen.Queries, tx pgx.Tx) error {
		var e error
		st, e = LoadCityRotationState(ctx, tx, p.WS, strategyID, track, stateScope)
		return e
	})
	return st, err
}

// SaveCityRotation upserts durable pan-India / state-scoped city cursor into workspace_settings (RLS).
func (p PgLedger) SaveCityRotation(ctx context.Context, strategyID, track, stateScope string, st CityRotationState) error {
	return p.tx(ctx, func(_ *gen.Queries, tx pgx.Tx) error {
		return SaveCityRotationState(ctx, tx, p.WS, strategyID, track, st, stateScope)
	})
}

// PgStore is the Store of one workspace.
type PgStore struct {
	Pool *pgxpool.Pool
	WS   string
}

func (s PgStore) ExistingCompanies(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	err := tenancy.InWorkspace(ctx, s.Pool, s.WS, func(tx pgx.Tx) error {
		names, err := gen.New(tx).CollectWorkspaceCompanies(ctx)
		for _, n := range names {
			out[pyStrip(pyLower(n))] = true
		}
		return err
	})
	return out, err
}

// MergeExistingContacts merges newly discovered secondary emails, phones, and
// contact provenance into an existing workspace lead matched by company name,
// preserving verified primary contacts and remaining idempotent.
func (s PgStore) MergeExistingContacts(ctx context.Context, l *Lead) error {
	if l == nil || pyStrip(l.Company) == "" {
		return nil
	}
	if l.Email == "" && l.Phone == "" && l.SecondaryEmails == "" && l.SecondaryPhones == "" {
		return nil
	}
	return tenancy.InWorkspace(ctx, s.Pool, s.WS, func(tx pgx.Tx) error {
		var (
			id              int64
			email, ec, ep   string
			phone, pp       string
			secEmails       string
			secPhones       string
			fieldProvenance string
		)
		err := tx.QueryRow(ctx, `
			SELECT id, COALESCE(email,''), COALESCE(email_confidence,''), COALESCE(email_provider,''),
			       COALESCE(phone,''), COALESCE(phone_provider,''),
			       COALESCE(secondary_emails,''), COALESCE(secondary_phones,''), COALESCE(field_provenance,'')
			FROM leads
			WHERE lower(btrim(company)) = $1 AND person_entity_id IS NULL
			ORDER BY id ASC
			LIMIT 1`, pyStrip(pyLower(l.Company))).
			Scan(&id, &email, &ec, &ep, &phone, &pp, &secEmails, &secPhones, &fieldProvenance)
		if err != nil {
			return nil
		}
		dst := &Lead{
			ID:              id,
			Company:         l.Company,
			Email:           email,
			EmailConfidence: ec,
			EmailProvider:   ep,
			Phone:           phone,
			PhoneProvider:   pp,
			SecondaryEmails: secEmails,
			SecondaryPhones: secPhones,
			FieldProvenance: fieldProvenance,
		}
		mergeLeadInto(dst, l)
		if dst.Email == email && dst.EmailConfidence == ec && dst.EmailProvider == ep &&
			dst.Phone == phone && dst.PhoneProvider == pp &&
			dst.SecondaryEmails == secEmails && dst.SecondaryPhones == secPhones &&
			dst.FieldProvenance == fieldProvenance {
			return nil
		}
		_, err = tx.Exec(ctx, `
			UPDATE leads
			SET email = $1, email_confidence = $2, email_provider = $3,
			    phone = $4, phone_provider = $5,
			    secondary_emails = $6, secondary_phones = $7,
			    field_provenance = $8, updated_at = $9
			WHERE id = $10`,
			dst.Email, dst.EmailConfidence, dst.EmailProvider,
			dst.Phone, dst.PhoneProvider,
			dst.SecondaryEmails, dst.SecondaryPhones,
			dst.FieldProvenance, isoformat(time.Now().UTC()), id)
		return err
	})
}

// leadColumns are the Lead dataclass fields that are leads columns, in dataclass order (id and
// workspace_id are handled separately).
var leadColumns = []string{"company", "website", "email", "email_confidence", "email_provider", "phone", "phone_provider",
	"contact_person", "contact_title", "city", "state", "address", "specialization", "company_size",
	"employee_count_exact", "description", "revenue_range", "founded_year", "industry_tags", "technologies",
	"technographics", "funding_stage", "company_size_basis", "linkedin_url", "twitter_url", "facebook_url",
	"secondary_emails", "secondary_phones", "decision_makers", "glassdoor_rating", "hiring_signals",
	"enrichment_attempts", "enrichment_waterfall", "field_provenance", "source", "source_url", "collection_job_id",
	"score", "score_tier", "status", "yupcha_value_prop", "company_need", "notes", "created_at", "updated_at",
	"last_enriched_at"}

var upsertSQL = func() string {
	ph := []string{"current_setting('app.workspace_id', true)"}
	var sets []string
	for i, c := range leadColumns {
		ph = append(ph, fmt.Sprintf("$%d", i+1))
		switch c {
		case "company", "city", "created_at", "status", "notes", "score", "score_tier":
			// The conflict key, and what the user owns: a re-found company never resets them.
		case "updated_at":
			sets = append(sets, c+" = EXCLUDED."+c)
		case "employee_count_exact", "enrichment_attempts":
			sets = append(sets, c+" = COALESCE(NULLIF(leads."+c+", 0), EXCLUDED."+c+")")
		default:
			// Collection only fills what is still empty; known values (and the owning job) stay.
			sets = append(sets, c+" = COALESCE(NULLIF(leads."+c+", ''), EXCLUDED."+c+")")
		}
	}
	return "INSERT INTO leads (workspace_id, " + strings.Join(leadColumns, ", ") + ") VALUES (" + strings.Join(ph, ", ") +
		") ON CONFLICT (workspace_id, company, city) WHERE person_entity_id IS NULL DO UPDATE SET " + strings.Join(sets, ", ") + " RETURNING id, (xmax <> 0)"
}()

// Upsert is upsert_lead: insert, or update the (workspace, company, city) row in one statement
// (legacy read-then-write raced with a concurrent insert). Fix: legacy overwrote every column of
// a re-found company; here status, notes, score and score_tier (user-owned) are never touched and
// every other column is only filled when empty.
func (s PgStore) Upsert(ctx context.Context, l *Lead) error {
	l.UpdatedAt = isoformat(time.Now().UTC())
	m := l.Map()
	args := make([]any, len(leadColumns))
	for i, c := range leadColumns {
		switch v := m[c].(type) {
		case int:
			args[i] = int32(v)
		default:
			args[i] = v
		}
	}
	return tenancy.InWorkspace(ctx, s.Pool, s.WS, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `SELECT set_config('opengtm.record_source',$1,true)`, "provider:collect:"+l.Source); e != nil {
			return e
		}
		query := upsertSQL
		if l.ContactPerson != "" || strings.Contains(strings.ToLower(l.LinkedinURL), "linkedin.com/in/") {
			query = strings.Replace(query, "ON CONFLICT (workspace_id, company, city) WHERE person_entity_id IS NULL", "ON CONFLICT (workspace_id, company, city,person_entity_id) WHERE person_entity_id IS NOT NULL", 1)
		}
		var id int32
		var updated bool
		if err := tx.QueryRow(ctx, query, args...).Scan(&id, &updated); err != nil {
			return fmt.Errorf("collect: upsert lead: %w", err)
		}
		if updated && (l.FieldProvenance != "" || l.SecondaryEmails != "" || l.SecondaryPhones != "") {
			var curSecEmails, curSecPhones, curProv string
			if err := tx.QueryRow(ctx, `SELECT COALESCE(secondary_emails,''), COALESCE(secondary_phones,''), COALESCE(field_provenance,'') FROM leads WHERE id = $1`, id).
				Scan(&curSecEmails, &curSecPhones, &curProv); err == nil {
				mergedEmails := curSecEmails
				for _, se := range splitCSVTrim(l.SecondaryEmails) {
					mergedEmails = appendUniqueCSV(mergedEmails, se, "")
				}
				mergedPhones := curSecPhones
				for _, sp := range splitCSVTrim(l.SecondaryPhones) {
					mergedPhones = appendUniquePhoneCSV(mergedPhones, sp, "")
				}
				mergedProv := mergeProvenancePreservingExisting(curProv, l.FieldProvenance)
				if mergedEmails != curSecEmails || mergedPhones != curSecPhones || mergedProv != curProv {
					if _, err := tx.Exec(ctx, `UPDATE leads SET secondary_emails = $1, secondary_phones = $2, field_provenance = $3 WHERE id = $4`,
						mergedEmails, mergedPhones, mergedProv, id); err != nil {
						return fmt.Errorf("collect: merge upsert provenance: %w", err)
					}
				}
			}
		}
		l.ID = int64(id)
		// Master registry: statutory AISHE/UGC/AICTE/NIRF/NAAC external IDs resolve into
		// company_entities and persist on record_external_identities (idempotent).
		if err := ensureStatutoryCompanyEntity(ctx, tx, s.WS, l); err != nil {
			return err
		}
		return nil
	})
}

// ensureStatutoryCompanyEntity links leads that carry statutory external_source+external_id
// onto the canonical company_entities graph without creating parallel registries.
func ensureStatutoryCompanyEntity(ctx context.Context, tx pgx.Tx, ws string, l *Lead) error {
	if l == nil || ws == "" {
		return nil
	}
	meta := StatutoryMetaFromLead(l)
	if meta.ExternalID == "" || !entities.IsStatutoryExternalSource(meta.ExternalSource) {
		return nil
	}
	resolved, _, err := entities.ResolveCompany(ctx, tx, ws, l, l.Source)
	if err != nil {
		return fmt.Errorf("collect: resolve statutory company entity: %w", err)
	}
	if resolved.ID == "" {
		return nil
	}
	if err := entities.LinkExternalIdentity(ctx, tx, ws, meta.ExternalSource, meta.ExternalID, resolved.ID); err != nil {
		return fmt.Errorf("collect: link statutory external identity: %w", err)
	}
	// Preserve multi-source provenance pointers on the lead without wiping prior keys.
	setLeadFieldProvenance(l, map[string]any{
		"company_entity_id": resolved.ID,
		"external_id":       meta.ExternalID,
		"external_source":   meta.ExternalSource,
	})
	if meta.RawSourceName != "" {
		setLeadFieldProvenance(l, map[string]any{"raw_source_name": meta.RawSourceName})
	}
	if meta.InstitutionType != "" {
		setLeadFieldProvenance(l, map[string]any{"institution_type": meta.InstitutionType})
	}
	if meta.ParentUniversity != "" {
		setLeadFieldProvenance(l, map[string]any{"parent_university": meta.ParentUniversity})
	}
	// Persist merged provenance back onto the lead row when entity linkage succeeded.
	if l.FieldProvenance != "" {
		if _, err := tx.Exec(ctx, `UPDATE leads SET field_provenance = $1 WHERE id = $2 AND workspace_id = current_setting('app.workspace_id', true)`,
			l.FieldProvenance, l.ID); err != nil {
			return fmt.Errorf("collect: stamp company_entity_id provenance: %w", err)
		}
	}
	return nil
}

// mergeProvenancePreservingExisting merges incoming contact_provenance and any missing
// top-level provenance keys into existingJSON without overwriting existing keys.
func mergeProvenancePreservingExisting(existingJSON, incomingJSON string) string {
	if strings.TrimSpace(incomingJSON) == "" {
		return existingJSON
	}
	if strings.TrimSpace(existingJSON) == "" {
		return incomingJSON
	}
	cur := parseFieldProvenance(existingJSON)
	inc := parseFieldProvenance(incomingJSON)
	if cur == nil || inc == nil {
		return existingJSON
	}
	changed := false
	for k, v := range inc {
		if k == "contact_provenance" {
			continue
		}
		if cur[k] == nil && v != nil {
			cur[k] = v
			changed = true
		}
	}
	if cpInc, ok := inc["contact_provenance"].(map[string]any); ok {
		cpCur, _ := cur["contact_provenance"].(map[string]any)
		if cpCur == nil {
			cpCur = map[string]any{}
		}
		for _, bucket := range []string{"emails", "phones"} {
			bmInc, ok := cpInc[bucket].(map[string]any)
			if !ok {
				continue
			}
			bmCur, _ := cpCur[bucket].(map[string]any)
			if bmCur == nil {
				bmCur = map[string]any{}
			}
			for val, entry := range bmInc {
				if _, exists := bmCur[val]; !exists {
					bmCur[val] = entry
					changed = true
				}
			}
			cpCur[bucket] = bmCur
		}
		if changed {
			cur["contact_provenance"] = cpCur
		}
	}
	if !changed {
		return existingJSON
	}
	b, err := json.Marshal(cur)
	if err != nil {
		return existingJSON
	}
	return string(b)
}

// RecordSourceRun is source_stats.record_run (global table, one atomic upsert per source).
func (s PgStore) RecordSourceRun(ctx context.Context, region string, runs []SourceRun) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := gen.New(tx)
		for _, r := range runs {
			withOutput := int32(0)
			if r.Emitted > 0 {
				withOutput = 1
			}
			if err := q.SourceStatsRecord(ctx, gen.SourceStatsRecordParams{Source: r.Source, Region: region,
				RunsWithOutput: withOutput, Emitted: int32(r.Emitted), SurvivedDedup: int32(r.SurvivedDedup),
				Validated: int32(r.Validated), BatchReliability: r.batchReliability()}); err != nil {
				return err
			}
		}
		return nil
	})
}

// batchReliability is SourceRunCounters.batch_reliability.
func (c SourceCounters) batchReliability() float64 {
	if c.Emitted <= 0 {
		return 0
	}
	return 0.5*1.0 + 0.25*(float64(c.SurvivedDedup)/float64(c.Emitted)) + 0.25*(float64(c.Validated)/float64(c.Emitted))
}

// Reliability is source_stats.reliability_map.
func (s PgStore) Reliability(ctx context.Context, region string) (map[string]float64, error) {
	rows, err := gen.New(s.Pool).SourceStatsReliability(ctx, region)
	if err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		out[r.Source] = r.Reliability
	}
	return out, nil
}

// ── submit (JobRunner.submit) ───────────────────────────────────────────────

// ErrBlocked is submit's ValueError: decide_collection refused the query.
type ErrBlocked struct{ Reason string }

func (e *ErrBlocked) Error() string { return e.Reason }

// Submitter runs a collection inline (JobRunner.submit): create the ledger row, emit job_created,
// process. It is the source_workbook collector (internal/sourcewb Collector).
type Submitter struct {
	Pool   *pgxpool.Pool
	Runner *Runner
	// Emit returns the progress emitter of a workspace.
	Emit func(ws string) Emitter
	// NewID returns a uuid4 hex id (tests); nil = random.
	NewID func() string
}

// Submit is JobRunner.submit(query, workspace_id): ErrBlocked when the intent gate refuses, else
// the job id once the run ended (the job's own outcome is in its ledger row; a pipeline failure
// is also returned).
func (s Submitter) Submit(ctx context.Context, ws, query string) (string, error) {
	d := collectintent.Decide(query, nil)
	if !d.CanCollect() {
		return "", &ErrBlocked{d.Reason}
	}
	id := newJobID()
	if s.NewID != nil {
		id = s.NewID()
	}
	if err := tenancy.InWorkspace(ctx, s.Pool, ws, func(tx pgx.Tx) error {
		return collectledger.Create(ctx, tx, ws, id, query, d.Intent, "{}", time.Now().UTC())
	}); err != nil {
		return "", err
	}
	em := s.Emit(ws)
	if em != nil {
		em.Emit(ctx, "job_created", obj("job_id", id, "query", query, "workspace_id", ws))
	}
	err := s.Runner.Process(ctx, Job{ID: id, Query: query, Intent: d.Intent, WorkspaceID: ws,
		Ledger: PgLedger{s.Pool, ws}, Store: PgStore{s.Pool, ws}, Emit: em})
	if errors.Is(err, ErrCancelled) {
		err = nil
	}
	return id, err
}
