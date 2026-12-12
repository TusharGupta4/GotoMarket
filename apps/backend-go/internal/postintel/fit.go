package postintel

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadscore"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/workbook"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

// jobFitContext carries pinned discovery context for Phase 4 assessments.
type jobFitContext struct {
	Pins           companyintel.FitPins
	Module         companyintel.ModuleFitInput
	Modules        []companyintel.ModuleFitInput // combined search_mode: all modules under product
	Investor       companyintel.InvestorFitInput
	Track          string
	SearchMode     string
	Profile        *searchprofile.SearchProfile
	BusinessLoaded bool
}

func loadJobFitContext(ctx context.Context, pool *pgxpool.Pool, workspaceID, collectionJobID, track string) jobFitContext {
	out := jobFitContext{Track: NormalizeTrack(track)}
	if pool == nil || workspaceID == "" {
		return out
	}
	svc := &wsprofiles.Service{Store: &wsprofiles.Store{Pool: pool}}
	biz, bizProf, err := svc.LoadApprovedBusiness(ctx, workspaceID)
	if err == nil {
		out.BusinessLoaded = true
		out.Pins.BusinessProfileVersion = bizProf.Version
	}
	var queryRaw, intentRaw string
	_ = tenancy.InWorkspace(ctx, pool, workspaceID, func(tx pgx.Tx) error {
		q, intent, err := dbCJMetaGet(ctx, tx, collectionJobID)
		if err == nil {
			queryRaw, intentRaw = q, intent
		} else if row, gerr := dbCJGet(ctx, tx, collectionJobID); gerr == nil {
			intentRaw = row
		}
		return nil
	})
	productID, moduleID := extractJobProductModule(intentRaw)
	stratID, stratVer := extractJobStrategyPins(intentRaw)
	out.SearchMode = extractJobSearchMode(intentRaw)
	out.Pins.ProductID = productID
	out.Pins.ModuleID = moduleID
	out.Pins.TargetStrategyID = stratID
	out.Pins.TargetStrategyVersion = stratVer

	var prof *searchprofile.SearchProfile
	if strings.TrimSpace(queryRaw) != "" {
		prof = searchprofile.ResolveSmart(ctx, queryRaw, nil, nil)
	}
	if out.BusinessLoaded {
		mr := wsprofiles.BuildModuleResearchContext(biz, productID, moduleID)
		out.Module = companyintel.ModuleFitInput{
			ProductID: mr.ProductID, ModuleID: mr.ModuleID,
			ProductName: mr.ProductName, ModuleName: mr.ModuleName,
			Description: mr.Description, Capabilities: mr.Capabilities,
			ProblemsSolved: mr.ProblemsSolved, UseCases: mr.UseCases,
			Workflows: mr.Workflows, Personas: mr.Personas, Keywords: mr.Keywords,
		}
		if out.SearchMode == wsprofiles.SearchModeCombined && productID != "" {
			for _, mod := range wsprofiles.ModulesUnderProduct(biz, productID) {
				out.Modules = append(out.Modules, companyintel.ModuleFitInput{
					ProductID: productID, ModuleID: mod.ID,
					ProductName: mr.ProductName, ModuleName: mod.Name,
					Description: strings.TrimSpace(mod.Description),
					Capabilities: factTextsOf(mod.Capabilities),
					ProblemsSolved: factTextsOf(mod.ProblemsSolved),
					UseCases: factTextsOf(mod.UseCases),
					Workflows: factTextsOf(mod.Workflows),
					Personas: factTextsOf(mod.Personas),
					Keywords: append([]string{}, mod.Keywords...),
				})
			}
		}
		out.Investor = companyintel.InvestorFitInput{
			BusinessSectors:  append([]string{}, biz.Industries...),
			ProductKeywords:  append([]string{}, mr.Keywords...),
			ValueProposition: firstNonEmpty(mr.ValueContext, biz.ValueProposition),
			ProductSummary:   firstNonEmpty(mr.Description, biz.ProductSummary),
		}
		if stages, geo := extractStrategyStageGeo(intentRaw); true {
			out.Investor.InvestmentStages = stages
			out.Investor.TargetGeography = geo
		}
		scopeKey := ""
		if productID != "" || moduleID != "" {
			scopeKey = productID + ":" + moduleID
		}
		target, targetProf, _ := svc.LoadApprovedTargetScoped(ctx, workspaceID, out.Track, scopeKey)
		if targetProf.Version == 0 && scopeKey != "" {
			target, targetProf, _ = svc.LoadApprovedTarget(ctx, workspaceID, out.Track)
		}
		if prof == nil {
			prof = &searchprofile.SearchProfile{IsLegacyDefault: true}
		}
		if targetProf.Version > 0 || bizProf.Version > 0 {
			prof.IsLegacyDefault = false
			wsprofiles.ApplyToSearchProfile(prof, biz, target, out.Track)
		}
	}
	if prof != nil && !prof.IsLegacyDefault {
		if out.Track == "investor" {
			prof.Objective = searchprofile.ObjectiveInvestors
			prof.TargetTypes = []string{searchprofile.TargetRoleInvestor}
		}
		out.Profile = prof
	}
	return out
}

// dbCJGet is a tiny seam so tests can avoid generating sqlc deps in unit paths.
var dbCJGet = func(ctx context.Context, tx pgx.Tx, jobID string) (string, error) {
	if jobID == "" {
		return "", pgx.ErrNoRows
	}
	var intent string
	err := tx.QueryRow(ctx, `SELECT COALESCE(intent_details,'') FROM collection_jobs WHERE id=$1`, jobID).Scan(&intent)
	return intent, err
}

var dbCJMetaGet = func(ctx context.Context, tx pgx.Tx, jobID string) (string, string, error) {
	if jobID == "" {
		return "", "", pgx.ErrNoRows
	}
	var q, intent string
	err := tx.QueryRow(ctx, `SELECT COALESCE(query,''), COALESCE(intent_details,'') FROM collection_jobs WHERE id=$1`, jobID).Scan(&q, &intent)
	return q, intent, err
}

func extractJobStrategyPins(intentDetails string) (string, int) {
	if strings.TrimSpace(intentDetails) == "" {
		return "", 0
	}
	var m map[string]any
	if json.Unmarshal([]byte(intentDetails), &m) != nil {
		return "", 0
	}
	id, _ := m["target_strategy_id"].(string)
	ver := 0
	switch v := m["target_strategy_version"].(type) {
	case float64:
		ver = int(v)
	case json.Number:
		n, _ := v.Int64()
		ver = int(n)
	case string:
		ver, _ = strconv.Atoi(v)
	}
	return strings.TrimSpace(id), ver
}

func extractStrategyStageGeo(intentDetails string) (stages, geo []string) {
	if strings.TrimSpace(intentDetails) == "" {
		return nil, nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(intentDetails), &m) != nil {
		return nil, nil
	}
	stages = asStringSlice(m["investment_stage"])
	if len(stages) == 0 {
		stages = asStringSlice(m["investment_stages"])
	}
	geo = asStringSlice(m["geography"])
	if plan, ok := m["synthesized_plan"].(map[string]any); ok {
		if len(geo) == 0 {
			geo = asStringSlice(plan["geography"])
		}
	}
	return stages, geo
}

func asStringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		return append([]string{}, t...)
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}

func firstNonEmpty(xs ...string) string {
	for _, s := range xs {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// applyCustomerFitAfterIntel assesses Product Fit and restamps lead scores.
func applyCustomerFitAfterIntel(ctx context.Context, pool *pgxpool.Pool, workspaceID string, lead leadRow, intel companyintel.CompanyIntelligenceResult, fitCtx jobFitContext, now time.Time) error {
	if pool == nil || lead.ID <= 0 {
		return nil
	}
	pins := fitCtx.Pins
	assessment, hit, _ := companyintel.LoadProductFitCached(ctx, pool, workspaceID, lead.Website, lead.Company, pins, now)
	if !hit {
		assessment = companyintel.AssessProductFit(intel, fitCtx.Module, pins, now)
		_, _ = companyintel.SaveProductFitCached(ctx, pool, workspaceID, assessment, companyintel.DefaultCacheTTL, now)
	}
	// Combined mode: assess each module independently with isolated FitCacheKey module_id pins.
	var moduleFits []map[string]any
	if fitCtx.SearchMode == wsprofiles.SearchModeCombined && len(fitCtx.Modules) > 0 {
		for _, mod := range fitCtx.Modules {
			mp := pins
			mp.ProductID = fitCtx.Pins.ProductID
			mp.ModuleID = mod.ModuleID
			ma, mhit, _ := companyintel.LoadProductFitCached(ctx, pool, workspaceID, lead.Website, lead.Company, mp, now)
			if !mhit {
				ma = companyintel.AssessProductFit(intel, mod, mp, now)
				_, _ = companyintel.SaveProductFitCached(ctx, pool, workspaceID, ma, companyintel.DefaultCacheTTL, now)
			}
			entry := map[string]any{"module_id": mod.ModuleID, "module_name": mod.ModuleName, "status": ma.Status}
			if ma.Score != nil {
				entry["score"] = *ma.Score
			}
			moduleFits = append(moduleFits, entry)
		}
	}
	return restampLeadScores(ctx, pool, workspaceID, lead, fitCtx, now, func(bd *leadscore.ScoreBreakdown) {
		leadscore.ApplyFitScores(bd, assessment.Score, nil, nil, nil)
		if assessment.Score == nil {
			bd.Unknowns = appendUniqueStr(bd.Unknowns, "product_fit")
		}
	}, "product_fit:"+string(assessment.EvidenceStatus), assessment.Score, moduleFits)
}

// applyInvestorFitAfterIntel assesses Thesis Alignment and restamps lead scores.
func applyInvestorFitAfterIntel(ctx context.Context, pool *pgxpool.Pool, workspaceID string, lead leadRow, inv companyintel.InvestorIntelligenceResult, fitCtx jobFitContext, now time.Time) error {
	if pool == nil || lead.ID <= 0 {
		return nil
	}
	pins := fitCtx.Pins
	assessment, hit, _ := companyintel.LoadThesisAlignmentCached(ctx, pool, workspaceID, lead.Website, lead.Company, pins, now)
	if !hit {
		assessment = companyintel.AssessThesisAlignment(inv, fitCtx.Investor, pins, now)
		_, _ = companyintel.SaveThesisAlignmentCached(ctx, pool, workspaceID, assessment, companyintel.DefaultCacheTTL, now)
	}
	return restampLeadScores(ctx, pool, workspaceID, lead, fitCtx, now, func(bd *leadscore.ScoreBreakdown) {
		leadscore.ApplyFitScores(bd, nil, assessment.ThesisAlignment, assessment.StageAlignment, assessment.GeographyAlignment)
		if assessment.ThesisAlignment == nil {
			bd.Unknowns = appendUniqueStr(bd.Unknowns, "thesis_alignment")
		}
	}, "thesis_alignment:"+string(assessment.EvidenceStatus), nil, nil)
}

func restampLeadScores(
	ctx context.Context,
	pool *pgxpool.Pool,
	workspaceID string,
	lead leadRow,
	fitCtx jobFitContext,
	now time.Time,
	apply func(*leadscore.ScoreBreakdown),
	reason string,
	customerFitScore *int,
	moduleFits []map[string]any,
) error {
	return tenancy.InWorkspace(ctx, pool, workspaceID, func(tx pgx.Tx) error {
		var prov, companyEntityID, email, phone, contactPerson string
		var score int
		err := tx.QueryRow(ctx, `
			SELECT COALESCE(field_provenance,''), COALESCE(score,0), COALESCE(company_entity_id::text,''),
			       COALESCE(email,''), COALESCE(phone,''), COALESCE(contact_person,'')
			FROM leads WHERE workspace_id=$1 AND id=$2 FOR UPDATE`,
			workspaceID, lead.ID).Scan(&prov, &score, &companyEntityID, &email, &phone, &contactPerson)
		if err != nil {
			return err
		}
		ml := leadscore.MapLead{
			"company": lead.Company, "website": lead.Website,
			"field_provenance": prov, "score": score,
		}
		prof := fitCtx.Profile
		var bd leadscore.ScoreBreakdown
		if prof != nil && !prof.IsLegacyDefault {
			qa := leadscore.EvaluateQualificationState(ml, prof, score)
			bd = leadscore.ComputeScoreBreakdown(ml, prof, qa, score)
		} else if existingBD, ok := leadscore.LoadScoreBreakdownFromProvenance(prov); ok {
			// Preserve existing valid score breakdown (e.g. icp_fit / investor_fit) when
			// SearchProfile cannot be reconstructed rather than overwriting with "blended".
			bd = existingBD
		} else {
			qa := leadscore.QualificationAssessment{Module: fitCtx.Track}
			bd = leadscore.ComputeScoreBreakdown(ml, nil, qa, score)
		}
		if apply != nil {
			apply(&bd)
		}
		prov = leadscore.StampScoreBreakdown(prov, bd)
		prov = leadscore.StampEnrichedScoreWithStrategy(prov, bd, strconv.FormatInt(lead.ID, 10),
			fitCtx.Pins.ProductID, fitCtx.Pins.ModuleID, fitCtx.Pins.TargetStrategyID,
			fitCtx.Pins.BusinessProfileVersion, fitCtx.Pins.TargetStrategyVersion,
			now, reason)
		// Compact fit summary for Lead Detail without duplicating quotes.
		fitSummary := map[string]any{
			"status": reason,
			"at":     now.UTC().Format(time.RFC3339),
		}
		if fitCtx.Pins.ProductID != "" {
			fitSummary["product_id"] = fitCtx.Pins.ProductID
		}
		if fitCtx.Pins.ModuleID != "" {
			fitSummary["module_id"] = fitCtx.Pins.ModuleID
		}
		if fitCtx.Pins.TargetStrategyID != "" {
			fitSummary["target_strategy_id"] = fitCtx.Pins.TargetStrategyID
		}
		if fitCtx.Pins.TargetStrategyVersion > 0 {
			fitSummary["target_strategy_version"] = fitCtx.Pins.TargetStrategyVersion
		}
		if fitCtx.Pins.BusinessProfileVersion > 0 {
			fitSummary["business_profile_version"] = fitCtx.Pins.BusinessProfileVersion
		}
		if bd.ProductFit != nil {
			fitSummary["product_fit"] = *bd.ProductFit
		}
		if bd.ThesisAlignment != nil {
			fitSummary["thesis_alignment"] = *bd.ThesisAlignment
		}
		if bd.StageAlignment != nil {
			fitSummary["stage_alignment"] = *bd.StageAlignment
		}
		if bd.GeographyAlignment != nil {
			fitSummary["geography_alignment"] = *bd.GeographyAlignment
		}
		extraProv := map[string]any{"phase4_fit": fitSummary}
		if fitCtx.Track != TrackInvestor {
			pri := priorityInputFromProvenance(prov, email, phone, contactPerson, customerFitScore)
			priority := companyintel.ComputePriorityFit(pri, fitCtx.Pins, now)
			fitSummary["priority_tier"] = priority.PriorityTier
			fitSummary["outreach_recommendation"] = priority.OutreachRecommendation
			fitSummary["fit_explanation"] = priority.FitExplanation
			extraProv["priority_fit"] = map[string]any{
				"priority_tier":           priority.PriorityTier,
				"outreach_recommendation": priority.OutreachRecommendation,
				"fit_explanation":         priority.FitExplanation,
				"module_id":               priority.ModuleID,
				"product_id":              priority.ProductID,
				"assessed_at":             priority.AssessedAt,
			}
		}
		if len(moduleFits) > 0 {
			fitSummary["module_fits"] = moduleFits
			extraProv["module_fits"] = moduleFits
		}
		var cleanExtra map[string]any
		if raw, merr := json.Marshal(extraProv); merr == nil && json.Unmarshal(raw, &cleanExtra) == nil {
			prov = workbook.MergeFieldProvenance(prov, cleanExtra)
		} else {
			prov = workbook.MergeFieldProvenance(prov, extraProv)
		}

		_, err = tx.Exec(ctx, `
			UPDATE leads SET score=$1, field_provenance=$2, updated_at=now()
			WHERE workspace_id=$3 AND id=$4`,
			bd.Primary, prov, workspaceID, lead.ID)
		if err != nil {
			return err
		}
		if companyEntityID != "" {
			for _, snap := range leadscore.ScoreHistoryFromProvenance(prov) {
				_ = leadscore.WriteScoreObservation(ctx, tx, workspaceID, companyEntityID, snap, "opengtm:postintel")
			}
		}
		return nil
	})
}

func appendUniqueStr(xs []string, v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return xs
	}
	for _, x := range xs {
		if x == v {
			return xs
		}
	}
	return append(xs, v)
}

func extractJobSearchMode(intentDetails string) string {
	if strings.TrimSpace(intentDetails) == "" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(intentDetails), &m) != nil {
		return ""
	}
	s, _ := m["search_mode"].(string)
	return wsprofiles.NormalizeSearchMode(s)
}

func factTextsOf(facts []wsprofiles.Fact) []string {
	if len(facts) == 0 {
		return nil
	}
	out := make([]string, 0, len(facts))
	for _, f := range facts {
		if t := strings.TrimSpace(f.Text); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func priorityInputFromProvenance(prov, email, phone, contactPerson string, fitScore *int) companyintel.PriorityFitInput {
	in := companyintel.PriorityFitInput{
		HasDecisionMaker: strings.TrimSpace(contactPerson) != "",
		HasPhoneOrEmail:  strings.TrimSpace(email) != "" || strings.TrimSpace(phone) != "",
		FitScore:         fitScore,
	}
	if strings.TrimSpace(prov) == "" {
		return in
	}
	var pm map[string]any
	if json.Unmarshal([]byte(prov), &pm) != nil {
		return in
	}
	if ss, ok := pm["student_strength"].(map[string]any); ok {
		if st, ok := ss["status"].(string); ok {
			in.StudentStrengthStatus = st
		}
		if v, ok := ss["value"].(float64); ok && v > 0 {
			iv := int(v)
			in.StudentStrengthValue = &iv
		}
	}
	if erp, ok := pm["erp_detection"].(map[string]any); ok {
		if v, _ := erp["erp_vendor"].(string); strings.TrimSpace(v) != "" {
			in.HasERPPublic = true
		} else if v, _ := erp["vendor"].(string); strings.TrimSpace(v) != "" {
			low := strings.ToLower(v)
			if !strings.Contains(low, "moodle") && !strings.Contains(low, "canvas") &&
				!strings.Contains(low, "blackboard") && !strings.Contains(low, "sakai") &&
				!strings.Contains(low, "google classroom") {
				in.HasERPPublic = true
			}
		} else if facs, ok := erp["facilities_detected"].([]any); ok {
			for _, f := range facs {
				fs, _ := f.(string)
				low := strings.ToLower(fs)
				if strings.Contains(low, "erp") || strings.Contains(low, "student") {
					in.HasERPPublic = true
					break
				}
			}
		}
	}
	// unknown / checked_no_public_evidence is not a confirmed module gap.
	return in
}
