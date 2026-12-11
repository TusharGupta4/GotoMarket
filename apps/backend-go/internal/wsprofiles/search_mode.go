package wsprofiles

import (
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// Search mode values persisted on collection_jobs.intent_details["search_mode"].
const (
	SearchModeCombined = "combined" // product + all modules; merge personas
	SearchModeModule   = "module"   // single product_id + module_id
	SearchModeCustom   = "custom"   // custom / exploratory query flow
)

// NormalizeSearchMode maps free-form input onto combined|module|custom.
// Empty input returns "" so callers can apply backward-compatible defaults.
func NormalizeSearchMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case SearchModeCombined:
		return SearchModeCombined
	case SearchModeModule:
		return SearchModeModule
	case SearchModeCustom:
		return SearchModeCustom
	default:
		return ""
	}
}

// DefaultSearchMode picks a backward-compatible mode when the client omits search_mode.
func DefaultSearchMode(explicit string, autonomous bool, productID, moduleID, query string) string {
	if m := NormalizeSearchMode(explicit); m != "" {
		return m
	}
	if autonomous {
		if strings.TrimSpace(productID) != "" && strings.TrimSpace(moduleID) == "" {
			return SearchModeCombined
		}
		if strings.TrimSpace(moduleID) != "" {
			return SearchModeModule
		}
		return SearchModeModule
	}
	if strings.TrimSpace(query) != "" && strings.TrimSpace(productID) == "" {
		return SearchModeCustom
	}
	if strings.TrimSpace(moduleID) != "" {
		return SearchModeModule
	}
	if strings.TrimSpace(productID) != "" {
		return SearchModeCombined
	}
	return SearchModeCustom
}

// ModulesUnderProduct returns all modules for a product ID (order preserved).
func ModulesUnderProduct(biz BusinessData, productID string) []Module {
	productID = strings.TrimSpace(productID)
	if productID == "" {
		return nil
	}
	for _, p := range biz.Products {
		if p.ID != productID {
			continue
		}
		out := make([]Module, 0, len(p.Modules))
		out = append(out, p.Modules...)
		return out
	}
	return nil
}

// MergeModulePersonas unions persona texts across modules without capability keyword bleed.
func MergeModulePersonas(modules []Module) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range modules {
		for _, f := range m.Personas {
			t := strings.TrimSpace(f.Text)
			if t == "" {
				continue
			}
			key := strings.ToLower(t)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, t)
		}
	}
	return out
}

// ApplyCombinedProductContext merges ALL module personas under a product into SoftPreferences
// and DecisionMakerTitles for contact/DM discovery — never into ICPCriteria.Keywords.
func ApplyCombinedProductContext(p *searchprofile.SearchProfile, business BusinessData, productID string) {
	if p == nil || strings.TrimSpace(productID) == "" {
		return
	}
	product, _, err := findProductModule(business, productID, "")
	if err != nil || product.ID == "" {
		return
	}
	modules := ModulesUnderProduct(business, product.ID)
	personas := MergeModulePersonas(modules)
	if product.Name != "" {
		p.ProductID = product.ID
		// Combined mode is product-scoped — clear single-module pin so fit can fan out later.
		p.ModuleID = ""
		label := product.Name + " (all modules)"
		p.HardRequirements.SoftPreferences = appendUnique(p.HardRequirements.SoftPreferences, "offering:"+label)
		if p.ICPCriteria.Description == "" || strings.HasPrefix(p.ICPCriteria.Description, "Selected offering") {
			p.ICPCriteria.Description = "Selected offering (fit context only): " + label
		}
	}
	for _, persona := range personas {
		p.HardRequirements.SoftPreferences = appendUnique(p.HardRequirements.SoftPreferences, "persona: "+persona)
		p.DecisionMakerTitles = appendUnique(p.DecisionMakerTitles, persona)
	}
	// Aggregate research hints per module without keyword ICP pollution.
	for _, m := range modules {
		research := ModuleResearchContext{
			ProductID: product.ID, ModuleID: m.ID,
			ProductName: product.Name, ModuleName: m.Name,
			Personas: factTexts(m.Personas),
		}
		_ = research
		for _, c := range m.Capabilities {
			if t := strings.TrimSpace(c.Text); t != "" {
				p.HardRequirements.SoftPreferences = appendUnique(p.HardRequirements.SoftPreferences, "capability: "+t)
			}
		}
	}
}

// ApplyCombinedModuleResearch overlays merged personas onto a synthesized plan's ModuleResearch.
func ApplyCombinedModuleResearch(plan *SynthesizedPlan, product Product, modules []Module) {
	if plan == nil {
		return
	}
	personas := MergeModulePersonas(modules)
	var caps, problems, uses, flows, kws []string
	for _, m := range modules {
		caps = appendUnique(caps, factTexts(m.Capabilities)...)
		problems = appendUnique(problems, factTexts(m.ProblemsSolved)...)
		uses = appendUnique(uses, factTexts(m.UseCases)...)
		flows = appendUnique(flows, factTexts(m.Workflows)...)
		kws = appendUnique(kws, m.Keywords...)
	}
	ctx := ModuleResearchContext{
		ProductID:      product.ID,
		ModuleID:       "", // combined — no single module pin
		ProductName:    product.Name,
		ModuleName:     "all_modules",
		Capabilities:   caps,
		ProblemsSolved: problems,
		UseCases:       uses,
		Workflows:      flows,
		Personas:       personas,
		Keywords:       kws,
	}
	plan.ModuleResearch = &ctx
	plan.ModuleName = "all_modules"
	for _, p := range personas {
		plan.ResearchHints = appendUnique(plan.ResearchHints, p)
	}
}

