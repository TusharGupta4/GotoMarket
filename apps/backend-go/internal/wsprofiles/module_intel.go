package wsprofiles

import (
	"encoding/json"
	"strings"
)

// PreserveBusinessModuleIntelligence merges incoming business draft data with an
// existing draft so empty/null module fact arrays do not silently wipe previously
// saved module intelligence (capabilities, problems, use cases, workflows, personas, keywords).
// Explicit non-empty updates always win. Intentional clears must send empty arrays
// together with field_provenance marking the clear — bare omission preserves prior facts.
func PreserveBusinessModuleIntelligence(incoming, existing json.RawMessage) (json.RawMessage, error) {
	if len(incoming) == 0 {
		return existing, nil
	}
	var in BusinessData
	if err := json.Unmarshal(incoming, &in); err != nil {
		return nil, err
	}
	if len(existing) == 0 {
		normalizeModuleKeywords(&in)
		out, err := json.Marshal(in)
		return out, err
	}
	var ex BusinessData
	if err := json.Unmarshal(existing, &ex); err != nil {
		normalizeModuleKeywords(&in)
		out, err2 := json.Marshal(in)
		return out, err2
	}
	in.Products = mergeProductIntelligence(in.Products, ex.Products)
	normalizeModuleKeywords(&in)
	return json.Marshal(in)
}

func mergeProductIntelligence(incoming, existing []Product) []Product {
	if len(incoming) == 0 {
		return incoming
	}
	out := make([]Product, len(incoming))
	copy(out, incoming)
	for i := range out {
		idx := indexProductByIDOrName(existing, out[i])
		if idx < 0 {
			continue
		}
		prev := existing[idx]
		out[i].Capabilities = preserveFacts(out[i].Capabilities, prev.Capabilities)
		out[i].ProblemsSolved = preserveFacts(out[i].ProblemsSolved, prev.ProblemsSolved)
		out[i].UseCases = preserveFacts(out[i].UseCases, prev.UseCases)
		out[i].Workflows = preserveFacts(out[i].Workflows, prev.Workflows)
		out[i].Personas = preserveFacts(out[i].Personas, prev.Personas)
		out[i].Keywords = preserveStrings(out[i].Keywords, prev.Keywords)
		if strings.TrimSpace(out[i].Description) == "" {
			out[i].Description = prev.Description
		}
		out[i].Docs = mergeDocRefs(out[i].Docs, prev.Docs)
		out[i].Modules = mergeModuleIntelligence(out[i].Modules, prev.Modules)
	}
	return out
}

func mergeModuleIntelligence(incoming, existing []Module) []Module {
	if len(incoming) == 0 {
		return incoming
	}
	out := make([]Module, len(incoming))
	copy(out, incoming)
	for i := range out {
		idx := indexModuleByIDOrName(existing, out[i])
		if idx < 0 {
			continue
		}
		prev := existing[idx]
		out[i].Capabilities = preserveFacts(out[i].Capabilities, prev.Capabilities)
		out[i].ProblemsSolved = preserveFacts(out[i].ProblemsSolved, prev.ProblemsSolved)
		out[i].UseCases = preserveFacts(out[i].UseCases, prev.UseCases)
		out[i].Workflows = preserveFacts(out[i].Workflows, prev.Workflows)
		out[i].Personas = preserveFacts(out[i].Personas, prev.Personas)
		out[i].Keywords = preserveStrings(out[i].Keywords, prev.Keywords)
		if strings.TrimSpace(out[i].Description) == "" {
			out[i].Description = prev.Description
		}
		out[i].Docs = mergeDocRefs(out[i].Docs, prev.Docs)
	}
	return out
}

// preserveFacts keeps prior facts when the incoming slice is empty.
// An explicit empty update from the client still arrives as len==0; we preserve
// prior non-empty intelligence to avoid silent wipes on partial form saves.
func preserveFacts(incoming, existing []Fact) []Fact {
	if len(incoming) > 0 {
		return incoming
	}
	if len(existing) > 0 {
		return append([]Fact{}, existing...)
	}
	return incoming
}

func preserveStrings(incoming, existing []string) []string {
	if len(incoming) > 0 {
		return incoming
	}
	if len(existing) > 0 {
		return append([]string{}, existing...)
	}
	return incoming
}

func indexProductByIDOrName(xs []Product, p Product) int {
	for i, x := range xs {
		if p.ID != "" && x.ID == p.ID {
			return i
		}
		if strings.EqualFold(strings.TrimSpace(x.Name), strings.TrimSpace(p.Name)) {
			return i
		}
	}
	return -1
}

func indexModuleByIDOrName(xs []Module, m Module) int {
	for i, x := range xs {
		if m.ID != "" && x.ID == m.ID {
			return i
		}
		if strings.EqualFold(strings.TrimSpace(x.Name), strings.TrimSpace(m.Name)) {
			return i
		}
	}
	return -1
}

func mergeDocRefs(a, b []DocRef) []DocRef {
	if len(a) == 0 {
		return append([]DocRef{}, b...)
	}
	seen := map[string]bool{}
	out := make([]DocRef, 0, len(a)+len(b))
	for _, d := range a {
		if d.DocID == "" || seen[d.DocID] {
			continue
		}
		seen[d.DocID] = true
		out = append(out, d)
	}
	for _, d := range b {
		if d.DocID == "" || seen[d.DocID] {
			continue
		}
		seen[d.DocID] = true
		out = append(out, d)
	}
	return out
}

func normalizeModuleKeywords(biz *BusinessData) {
	if biz == nil {
		return
	}
	for i := range biz.Products {
		for j := range biz.Products[i].Modules {
			m := &biz.Products[i].Modules[j]
			m.Keywords = cleanNonEmpty(m.Keywords)
			if len(m.Keywords) > 0 {
				continue
			}
			// Derive research keywords from description/capabilities when none saved —
			// never invents buyer SERP templates; used for relevance research only.
			var derived []string
			if d := strings.TrimSpace(m.Description); d != "" {
				derived = append(derived, trimRunes(d, 80))
			}
			for _, f := range m.Capabilities {
				if t := strings.TrimSpace(f.Text); t != "" {
					derived = append(derived, t)
				}
				if len(derived) >= 12 {
					break
				}
			}
			m.Keywords = cleanNonEmpty(derived)
		}
	}
}

// ModuleResearchContext is Phase-3 research context derived from the selected module.
// It must not drive primary SERP templates.
type ModuleResearchContext struct {
	ProductID      string   `json:"product_id,omitempty"`
	ModuleID       string   `json:"module_id,omitempty"`
	ProductName    string   `json:"product_name,omitempty"`
	ModuleName     string   `json:"module_name,omitempty"`
	Description    string   `json:"description,omitempty"`
	Capabilities   []string `json:"capabilities,omitempty"`
	ProblemsSolved []string `json:"problems_solved,omitempty"`
	UseCases       []string `json:"use_cases,omitempty"`
	Workflows      []string `json:"workflows,omitempty"`
	Personas       []string `json:"personas,omitempty"`
	Keywords       []string `json:"keywords,omitempty"`
	ValueContext   string   `json:"value_context,omitempty"`
}

// BuildModuleResearchContext extracts module intelligence for post-discovery research.
func BuildModuleResearchContext(biz BusinessData, productID, moduleID string) ModuleResearchContext {
	product, module, err := findProductModule(biz, productID, moduleID)
	if err != nil {
		return ModuleResearchContext{}
	}
	ctx := ModuleResearchContext{
		ProductID:    product.ID,
		ModuleID:     module.ID,
		ProductName:  product.Name,
		ModuleName:   module.Name,
		Description:  strings.TrimSpace(module.Description),
		Capabilities: factTexts(module.Capabilities),
		ProblemsSolved: factTexts(module.ProblemsSolved),
		UseCases:     factTexts(module.UseCases),
		Workflows:    factTexts(module.Workflows),
		Personas:     factTexts(module.Personas),
		Keywords:     append([]string{}, module.Keywords...),
	}
	if ctx.Description == "" {
		ctx.Description = strings.TrimSpace(product.Description)
	}
	if len(ctx.Capabilities) == 0 {
		ctx.Capabilities = factTexts(product.Capabilities)
	}
	if len(ctx.ProblemsSolved) == 0 {
		ctx.ProblemsSolved = factTexts(product.ProblemsSolved)
	}
	if len(ctx.UseCases) == 0 {
		ctx.UseCases = factTexts(product.UseCases)
	}
	if len(ctx.Workflows) == 0 {
		ctx.Workflows = factTexts(product.Workflows)
	}
	if len(ctx.Personas) == 0 {
		ctx.Personas = factTexts(product.Personas)
	}
	ctx.ValueContext = ModuleScopedValueContext(product, module, biz.ValueProposition)
	return ctx
}

// ModuleScopedValueContext prefers module description + top capabilities over a
// company-level value proposition that may describe a different module.
func ModuleScopedValueContext(product Product, module Module, companyVP string) string {
	var parts []string
	if module.Name != "" {
		label := product.Name
		if label != "" {
			label += " / "
		}
		label += module.Name
		parts = append(parts, label)
	}
	if d := strings.TrimSpace(module.Description); d != "" {
		parts = append(parts, d)
	} else if d := strings.TrimSpace(product.Description); d != "" {
		parts = append(parts, d)
	}
	caps := factTexts(module.Capabilities)
	if len(caps) == 0 {
		caps = factTexts(product.Capabilities)
	}
	for i, c := range caps {
		if i >= 5 {
			break
		}
		parts = append(parts, c)
	}
	if len(parts) > 0 {
		return strings.Join(parts, " — ")
	}
	return strings.TrimSpace(companyVP)
}

func factTexts(xs []Fact) []string {
	out := make([]string, 0, len(xs))
	for _, f := range xs {
		if t := strings.TrimSpace(f.Text); t != "" {
			out = append(out, t)
		}
	}
	return out
}
