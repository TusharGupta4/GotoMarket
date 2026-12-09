package wsprofiles

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// SeedOptions controls how approved profiles are merged into a SearchProfile.
type SeedOptions struct {
	ProductID string
	ModuleID  string
	// Autonomous requires an approved, non-stale Target Strategy (blocks silent bypass).
	// Exploratory (Autonomous=false) preserves query-only fallback and skips stale targets.
	Autonomous bool
}

// SeedSearchProfile loads approved Business + matching Target profiles and merges
// them into existing (or a new empty profile). Query-only searches remain valid when
// no profiles exist — this function is a no-op then.
func SeedSearchProfile(ctx context.Context, pool *pgxpool.Pool, workspaceID, query string, existing *searchprofile.SearchProfile) *searchprofile.SearchProfile {
	return SeedSearchProfileOpts(ctx, pool, workspaceID, query, existing, SeedOptions{
		Autonomous: strings.TrimSpace(query) == "",
	})
}

// SeedSearchProfileOpts is the module-aware seed entrypoint for Phase 2+.
func SeedSearchProfileOpts(ctx context.Context, pool *pgxpool.Pool, workspaceID, query string, existing *searchprofile.SearchProfile, opt SeedOptions) *searchprofile.SearchProfile {
	if pool == nil || workspaceID == "" {
		return existing
	}
	store := &Store{Pool: pool}
	svc := &Service{Store: store}

	business, _, err := svc.LoadApprovedBusiness(ctx, workspaceID)
	if err != nil {
		return existing
	}
	hasBusiness := business.CompanyName != "" || business.ValueProposition != "" || business.ProductSummary != "" || business.OneLiner != "" ||
		len(business.Industries) > 0 || len(business.Geography) > 0 || len(business.Products) > 0

	targetKind := KindCustomerICP
	if existing != nil && !existing.IsLegacyDefault {
		targetKind = TargetKindForObjective(searchprofile.EffectiveTargetRole(existing))
	} else {
		probe := searchprofile.AnalyzePromptSmart(ctx, query, nil)
		if probe != nil {
			targetKind = TargetKindForObjective(searchprofile.EffectiveTargetRole(probe))
		}
	}

	scopeKey := ""
	if targetKind == KindCustomerICP {
		scopeKey = BuildScopeKey(targetKind, opt.ProductID, opt.ModuleID)
	}

	var target TargetData
	var targetProf Profile
	if opt.Autonomous {
		target, targetProf, err = svc.LoadUsableTarget(ctx, workspaceID, targetKind, scopeKey)
		if err != nil {
			// Autonomous discovery must not proceed on soft business-only merge.
			return existing
		}
	} else {
		target, targetProf, err = svc.LoadApprovedTargetScoped(ctx, workspaceID, targetKind, scopeKey)
		if err != nil || targetProf.StaleContext {
			target = TargetData{}
			targetProf = Profile{}
		}
	}
	_ = targetProf

	hasTarget := len(target.Keywords) > 0 || len(target.Sectors) > 0 || len(target.InvestmentStage) > 0 ||
		len(target.DecisionMakers) > 0 || len(target.TargetSegments) > 0 || target.HardRequirements != nil ||
		target.Exclusions != nil || target.Notes != "" || target.ChequeSize != "" || len(target.ProblemHypotheses) > 0

	if !hasBusiness && !hasTarget {
		return existing
	}
	if opt.Autonomous && !hasTarget {
		return existing
	}

	out := existing
	if out == nil {
		out = &searchprofile.SearchProfile{}
	}
	cp := *out
	out = &cp
	ApplyToSearchProfile(out, business, target, targetKind)
	ApplyProductModuleContext(out, business, opt.ProductID, opt.ModuleID)
	return out
}

// ApplyProductModuleContext records selected product/module as fit / research context only.
// Product/module names and capabilities are NEVER appended to ICPCriteria.Keywords
// (those drive SERP / keyword ICP matching and must stay buyer/investor-entity oriented).
func ApplyProductModuleContext(p *searchprofile.SearchProfile, business BusinessData, productID, moduleID string) {
	if p == nil {
		return
	}
	product, module, err := findProductModule(business, productID, moduleID)
	if err != nil || (product.Name == "" && module.Name == "") {
		return
	}
	label := product.Name
	if module.Name != "" {
		if label != "" {
			label += " / "
		}
		label += module.Name
	}
	research := BuildModuleResearchContext(business, productID, moduleID)
	if label != "" {
		p.ProductID = product.ID
		p.ModuleID = module.ID
		// Module-scoped value context — do not inherit unrelated module VP language.
		if vc := strings.TrimSpace(research.ValueContext); vc != "" {
			p.ValueProposition = vc
		}
		if p.ICPCriteria.Description == "" || strings.HasPrefix(p.ICPCriteria.Description, "Selected offering") {
			desc := "Selected offering (fit context only): " + label
			if research.Description != "" {
				desc += " — " + research.Description
			}
			p.ICPCriteria.Description = desc
		}
		p.HardRequirements.SoftPreferences = appendUnique(p.HardRequirements.SoftPreferences, "offering:"+label)
	}
	appendResearchSoft := func(prefix string, xs []string) {
		for _, t := range xs {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			p.HardRequirements.SoftPreferences = appendUnique(p.HardRequirements.SoftPreferences, prefix+t)
		}
	}
	appendResearchSoft("capability: ", research.Capabilities)
	appendResearchSoft("problem: ", research.ProblemsSolved)
	appendResearchSoft("use_case: ", research.UseCases)
	appendResearchSoft("workflow: ", research.Workflows)
	appendResearchSoft("persona: ", research.Personas)
	appendResearchSoft("module_keyword: ", research.Keywords)
}
