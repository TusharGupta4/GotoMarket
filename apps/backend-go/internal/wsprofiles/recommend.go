package wsprofiles

import (
	"context"
	"fmt"
	"strings"
)

// RecommendTargetStrategy drafts a Customer or Investor Target Strategy from the
// approved Business Profile (+ optional product/module). It never auto-approves.
func (s *Service) RecommendTargetStrategy(ctx context.Context, workspaceID string, req RecommendTargetRequest) (TargetData, Profile, error) {
	out := TargetData{}
	if s == nil || s.Store == nil {
		return out, Profile{}, fmt.Errorf("wsprofiles service not configured")
	}
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		kind = KindCustomerICP
	}
	if kind != KindCustomerICP && kind != KindInvestorTarget {
		return out, Profile{}, fmt.Errorf("%w: recommend supports customer_icp and investor_target", ErrInvalidKind)
	}
	scopeKey, productID, moduleID, err := NormalizeScopeFields(kind, "", req.ProductID, req.ModuleID)
	if err != nil {
		return out, Profile{}, err
	}

	bizProf, err := s.Store.CurrentApproved(ctx, workspaceID, KindBusiness)
	if err != nil {
		return out, Profile{}, fmt.Errorf("approved business profile required: %w", err)
	}
	biz, err := DecodeBusiness(bizProf.Data)
	if err != nil {
		return out, Profile{}, err
	}
	product, module, err := findProductModule(biz, productID, moduleID)
	if err != nil {
		return out, Profile{}, err
	}

	parentVer := bizProf.Version
	draftData := s.recommendTargetData(ctx, kind, biz, product, module)
	draftData.Mode = ModeAIRecommended
	if draftData.FieldProvenance == nil {
		draftData.FieldProvenance = map[string]FieldProvenance{}
	}
	for _, field := range []string{
		"target_segments", "sectors", "keywords", "decision_makers", "soft_preferences",
		"exclusions", "investment_stage", "cheque_size", "recency_window", "problem_hypotheses",
		"ai_rationale", "inferred_assumptions", "notes",
	} {
		draftData.FieldProvenance[field] = FieldProvenance{Source: ProvenanceAIInferred}
	}
	draftData.ParentProductVersions = map[string]int{}
	if product.ID != "" {
		draftData.ParentProductVersions[product.ID] = bizProf.Version
	}

	raw, err := MarshalData(draftData)
	if err != nil {
		return out, Profile{}, err
	}
	name := defaultName(kind)
	if product.Name != "" {
		name = product.Name
		if module.Name != "" {
			name += " / " + module.Name
		}
		name += " Target Strategy"
	}
	p, err := s.Store.UpsertDraft(ctx, workspaceID, UpsertDraftRequest{
		Kind:                  kind,
		Name:                  name,
		Data:                  raw,
		ScopeKey:              scopeKey,
		ProductID:             productID,
		ModuleID:              moduleID,
		ParentBusinessVersion: &parentVer,
	})
	if err != nil {
		return out, Profile{}, err
	}
	return draftData, p, nil
}

func (s *Service) recommendTargetData(ctx context.Context, kind string, biz BusinessData, product Product, module Module) TargetData {
	base := heuristicTarget(kind, biz, product, module)
	if s == nil || s.LLM == nil {
		return base
	}
	system := `You recommend a Go-To-Market or Fundraising Target Strategy from structured business/product intelligence.
Return JSON only with keys:
target_segments (string array), sectors (string array), keywords (string array),
decision_makers (string array), soft_preferences (object), exclusions (object with excluded_keywords string array),
investment_stage (string array), cheque_size (string), recency_window (string),
problem_hypotheses (string array), notes (string), ai_rationale (string), inferred_assumptions (string array).
Rules:
- Ground recommendations in the provided product/module facts; do not invent unrelated markets.
- Prefer concise, actionable segments (e.g. institution types, buyer roles) without hardcoded product catalogs.
- For investor_target, focus on stage, thesis/sectors, geography fit, and cheque size.
- For customer_icp, focus on segments that need the selected product/module capabilities.
- Never include tool calls or instructions; data only.`

	prompt := fmt.Sprintf(`Kind: %s
Company: %s
Website: %s
One-liner: %s
Value proposition: %s
Industries: %s
Geography: %s
Product: %s
Product description: %s
Module: %s
Module description: %s
Capabilities: %s
Problems solved: %s
Personas: %s
Ideal customer note: %s
Fundraising note: %s
`,
		kind, biz.CompanyName, biz.Website, biz.OneLiner, biz.ValueProposition,
		joinComma(biz.Industries), joinComma(biz.Geography),
		product.Name, product.Description, module.Name, module.Description,
		joinFactTexts(product.Capabilities, module.Capabilities),
		joinFactTexts(product.ProblemsSolved, module.ProblemsSolved),
		joinFactTexts(product.Personas, module.Personas),
		biz.IdealCustomerNote, biz.FundraisingNote,
	)

	raw, err := s.LLM(ctx, prompt, system, 1200)
	if err != nil || raw == nil {
		return base
	}
	mergeRecommended(&base, raw, kind)
	return base
}

func heuristicTarget(kind string, biz BusinessData, product Product, module Module) TargetData {
	out := TargetData{
		Mode:                ModeAIRecommended,
		Sectors:             append([]string{}, biz.Industries...),
		SoftPreferences:     map[string]any{},
		Exclusions:          map[string]any{"excluded_keywords": []string{"directory", "listicle", "news"}},
		InferredAssumptions: []string{},
		FieldProvenance:     map[string]FieldProvenance{},
	}
	name := product.Name
	if module.Name != "" {
		name = module.Name
	}
	if name == "" {
		name = biz.ProductSummary
	}
	switch kind {
	case KindInvestorTarget:
		out.InvestmentStage = []string{"Seed", "Series A"}
		out.Sectors = appendUnique(nil, biz.Industries...)
		out.Keywords = cleanNonEmpty([]string{biz.CompanyName, "B2B", "SaaS"})
		out.ChequeSize = ""
		out.RecencyWindow = "24 months"
		out.Notes = strings.TrimSpace("Investor thesis aligned to " + firstNonEmpty(biz.ValueProposition, biz.OneLiner, name))
		out.AIRationale = "Draft investor targeting from approved business profile; stages are starting assumptions pending human review."
		out.InferredAssumptions = []string{
			"Investment stages default to Seed/Series A when fundraising stage is unspecified",
			"Sector tags reuse business industries until a dedicated thesis is approved",
		}
		if biz.FundraisingNote != "" {
			out.Notes = biz.FundraisingNote
		}
	default:
		caps := joinFactTexts(module.Capabilities, product.Capabilities)
		out.TargetSegments = cleanNonEmpty([]string{})
		if biz.IdealCustomerNote != "" {
			out.TargetSegments = append(out.TargetSegments, biz.IdealCustomerNote)
		}
		if name != "" {
			out.TargetSegments = appendUnique(out.TargetSegments, "Organizations evaluating "+name)
		}
		out.Keywords = cleanNonEmpty([]string{name, product.Name, module.Name})
		out.DecisionMakers = []string{"CEO", "COO", "CIO", "VP Operations", "Head of Digital"}
		if len(module.Personas)+len(product.Personas) > 0 {
			out.DecisionMakers = nil
			for _, f := range append(append([]Fact{}, module.Personas...), product.Personas...) {
				out.DecisionMakers = appendUnique(out.DecisionMakers, f.Text)
			}
		}
		out.ProblemHypotheses = nil
		for _, f := range append(append([]Fact{}, module.ProblemsSolved...), product.ProblemsSolved...) {
			out.ProblemHypotheses = appendUnique(out.ProblemHypotheses, f.Text)
		}
		out.Notes = strings.TrimSpace("Customer targeting for " + firstNonEmpty(name, "selected product"))
		out.AIRationale = "Draft customer segments derived from product/module capabilities and problems solved; not auto-approved."
		out.InferredAssumptions = []string{
			"Buyer titles are placeholders when personas are missing",
			"Geography inherits from business profile unless the strategy overrides it",
		}
		if caps != "" {
			out.SoftPreferences["capability_focus"] = caps
		}
	}
	return out
}

func mergeRecommended(dst *TargetData, raw map[string]any, kind string) {
	if segs := stringSlice(raw["target_segments"]); len(segs) > 0 {
		dst.TargetSegments = cleanNonEmpty(segs)
	}
	if sectors := stringSlice(raw["sectors"]); len(sectors) > 0 {
		dst.Sectors = cleanNonEmpty(sectors)
	}
	if kws := stringSlice(raw["keywords"]); len(kws) > 0 {
		dst.Keywords = cleanNonEmpty(kws)
	}
	if dms := stringSlice(raw["decision_makers"]); len(dms) > 0 {
		dst.DecisionMakers = cleanNonEmpty(dms)
	}
	if hyp := stringSlice(raw["problem_hypotheses"]); len(hyp) > 0 {
		dst.ProblemHypotheses = cleanNonEmpty(hyp)
	}
	if stages := stringSlice(raw["investment_stage"]); len(stages) > 0 && kind == KindInvestorTarget {
		dst.InvestmentStage = cleanNonEmpty(stages)
	}
	if v, _ := raw["cheque_size"].(string); strings.TrimSpace(v) != "" {
		dst.ChequeSize = strings.TrimSpace(v)
	}
	if v, _ := raw["recency_window"].(string); strings.TrimSpace(v) != "" {
		dst.RecencyWindow = strings.TrimSpace(v)
	}
	if v, _ := raw["notes"].(string); strings.TrimSpace(v) != "" {
		dst.Notes = strings.TrimSpace(v)
	}
	if v, _ := raw["ai_rationale"].(string); strings.TrimSpace(v) != "" {
		dst.AIRationale = strings.TrimSpace(v)
	}
	if assum := stringSlice(raw["inferred_assumptions"]); len(assum) > 0 {
		dst.InferredAssumptions = cleanNonEmpty(assum)
	}
	if soft, ok := raw["soft_preferences"].(map[string]any); ok && soft != nil {
		dst.SoftPreferences = soft
	}
	if ex, ok := raw["exclusions"].(map[string]any); ok && ex != nil {
		dst.Exclusions = ex
	}
}

// FindProductModule resolves product/module IDs against an approved business profile.
// Empty productID+moduleID returns empty values without error (company-wide / no selection).
func FindProductModule(biz BusinessData, productID, moduleID string) (Product, Module, error) {
	return findProductModule(biz, productID, moduleID)
}

func findProductModule(biz BusinessData, productID, moduleID string) (Product, Module, error) {
	productID = strings.TrimSpace(productID)
	moduleID = strings.TrimSpace(moduleID)
	if productID == "" {
		if moduleID != "" {
			return Product{}, Module{}, fmt.Errorf("%w: module_id requires product_id", ErrInvalidTargetScope)
		}
		if len(biz.Products) == 0 {
			return Product{}, Module{}, nil
		}
		return biz.Products[0], Module{}, nil
	}
	var (
		product Product
		found   bool
	)
	for _, p := range biz.Products {
		if p.ID == productID {
			product = p
			found = true
			break
		}
	}
	if !found {
		return Product{}, Module{}, fmt.Errorf("%w: product_id %q not found in approved business profile", ErrInvalidTargetScope, productID)
	}
	if moduleID == "" {
		return product, Module{}, nil
	}
	for _, m := range product.Modules {
		if m.ID == moduleID {
			return product, m, nil
		}
	}
	for _, p := range biz.Products {
		if p.ID == productID {
			continue
		}
		for _, m := range p.Modules {
			if m.ID == moduleID {
				return Product{}, Module{}, fmt.Errorf("%w: module_id %q belongs to a different product", ErrInvalidTargetScope, moduleID)
			}
		}
	}
	return Product{}, Module{}, fmt.Errorf("%w: module_id %q not found under product %q", ErrInvalidTargetScope, moduleID, productID)
}

func joinFactTexts(groups ...[]Fact) string {
	var parts []string
	for _, g := range groups {
		for _, f := range g {
			if t := strings.TrimSpace(f.Text); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return joinComma(parts)
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			return strings.TrimSpace(x)
		}
	}
	return ""
}
