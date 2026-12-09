package leadweb

import (
	"net/url"
	"sort"
	"strings"
	"unicode"
)

// PageCategory classifies a discovered URL for priority-based discovery.
type PageCategory string

const (
	CatHomepage       PageCategory = "homepage"
	CatAbout          PageCategory = "about"
	CatOfferings      PageCategory = "offerings"
	CatCustomers      PageCategory = "customers"
	CatTechAndTrust   PageCategory = "tech_and_trust"
	CatCareersContact PageCategory = "careers_contact"
	CatOther          PageCategory = "other"
)

type categoryRule struct {
	cat      PageCategory
	priority int
	phrases  []string
	tokens   map[string]bool
}

var pageCategoryRules = []categoryRule{
	{
		cat:      CatAbout,
		priority: 90,
		phrases:  []string{"who we are", "about us", "our company", "our team", "our story", "our mission"},
		tokens: map[string]bool{
			"about": true, "company": true, "overview": true, "mission": true,
			"team": true, "leadership": true, "management": true, "founders": true,
		},
	},
	{
		cat:      CatOfferings,
		priority: 85,
		phrases:  []string{"what we do", "product tour", "managed services", "cloud platform", "use cases", "use case"},
		tokens: map[string]bool{
			"product": true, "products": true, "service": true, "services": true,
			"solution": true, "solutions": true, "platform": true, "feature": true,
			"features": true, "capability": true, "capabilities": true, "offering": true,
			"offerings": true, "docs": true, "documentation": true,
			"usecase": true, "usecases": true,
		},
	},
	{
		cat:      CatCustomers,
		priority: 80,
		phrases:  []string{"case study", "case studies", "customer story", "customer stories", "success story", "success stories"},
		tokens: map[string]bool{
			"customer": true, "customers": true, "client": true, "clients": true,
			"testimonial": true, "testimonials": true, "stories": true,
			"casestudy": true, "casestudies": true,
		},
	},
	{
		cat:      CatTechAndTrust,
		priority: 75,
		phrases:  []string{"trust center", "security compliance", "api integrations"},
		tokens: map[string]bool{
			"technology": true, "architecture": true, "integration": true, "integrations": true,
			"partner": true, "partners": true, "ecosystem": true, "security": true,
			"compliance": true, "certification": true, "certifications": true, "trust": true,
		},
	},
	{
		cat:      CatCareersContact,
		priority: 65,
		phrases:  []string{"contact us", "get in touch", "work with us"},
		tokens: map[string]bool{
			"career": true, "careers": true, "jobs": true, "contact": true,
			"pricing": true, "plans": true,
		},
	},
}

func tokenizeSignalText(s string) ([]string, string) {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "" {
		return nil, ""
	}
	toks := strings.FieldsFunc(low, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	return toks, strings.Join(toks, " ")
}

func classifyBySignals(pathStr, anchorText string) (PageCategory, int) {
	pathTokens, pathPhrase := tokenizeSignalText(pathStr)
	anchorTokens, anchorPhrase := tokenizeSignalText(anchorText)

	// Evaluate path signals first, then anchor text, choosing the highest-priority
	// category matched. Query strings are intentionally never inspected.
	bestCat := CatOther
	bestPrio := 30
	check := func(tokens []string, phrase string) {
		if len(tokens) == 0 {
			return
		}
		tokSet := make(map[string]bool, len(tokens))
		for _, t := range tokens {
			tokSet[t] = true
		}
		for _, r := range pageCategoryRules {
			if r.priority <= bestPrio {
				continue
			}
			matched := false
			for tok := range r.tokens {
				if tokSet[tok] {
					matched = true
					break
				}
			}
			if !matched {
				for _, p := range r.phrases {
					if strings.Contains(phrase, p) {
						matched = true
						break
					}
				}
			}
			if matched {
				bestCat = r.cat
				bestPrio = r.priority
			}
		}
	}
	check(pathTokens, pathPhrase)
	check(anchorTokens, anchorPhrase)
	return bestCat, bestPrio
}

// ClassifyPageURL classifies a parsed URL using ONLY parsed.Path and normalized
// anchorText (plus subdomain label for secondary useful hosts). It NEVER
// inspects parsed.RawQuery or parameter values so query noise like
// ?product=123 or ?utm_campaign=solutions cannot misclassify pages.
func ClassifyPageURL(parsed *url.URL, anchorText string, hostTier HostTier) (PageCategory, int) {
	if parsed == nil {
		return CatOther, 30
	}
	path := strings.TrimSpace(parsed.Path)
	isRoot := path == "" || path == "/"

	if isRoot && hostTier == HostPrimary {
		return CatHomepage, 100
	}

	cat, prio := classifyBySignals(path, anchorText)

	if hostTier == HostSecondaryUseful {
		// Derive subdomain-level intent when the secondary host path itself is generic/root.
		host := strings.ToLower(strings.TrimPrefix(parsed.Hostname(), "www."))
		firstLabel := host
		if dot := strings.IndexByte(host, '.'); dot > 0 {
			firstLabel = host[:dot]
		}
		if cat == CatOther {
			switch firstLabel {
			case "docs", "developer", "developers", "support", "help", "kb":
				cat, prio = CatOfferings, 85
			case "customers":
				cat, prio = CatCustomers, 80
			case "partners", "trust", "security":
				cat, prio = CatTechAndTrust, 75
			case "careers", "jobs":
				cat, prio = CatCareersContact, 65
			}
		}
		// Apply V3 §6.5 secondary-host priority adjustment (-10) unless high-signal
		// docs/product/customer/trust/partner category.
		switch cat {
		case CatOfferings, CatCustomers, CatTechAndTrust:
			if firstLabel == "blog" {
				prio -= 10
			}
		default:
			prio -= 10
		}
		if prio < 10 {
			prio = 10
		}
	}

	return cat, prio
}

// DiscoveryCandidate represents one normalized URL candidate eligible for
// priority-based discovery selection.
type DiscoveryCandidate struct {
	URL      string
	Anchor   string
	Category PageCategory
	Priority int
	HostTier HostTier
	Depth    int
	Order    int
	Source   string // e.g. "sitemap", "homepage_link"
}

// PriorityBudget bounds priority-based candidate selection across total pages,
// per-category caps, and secondary subdomain caps.
type PriorityBudget struct {
	MaxPages            int // default 10
	MaxPerCategory      int // default 3
	MaxSubdomainPages   int // default 3 (total across all secondary useful subdomains)
	MaxPerSubdomainHost int // default 2 (per individual secondary host)
}

// PrioritySelection holds the prioritized candidate URLs and truncation telemetry.
type PrioritySelection struct {
	Selected         []DiscoveryCandidate
	TotalConsidered  int
	Truncated        bool
	SkippedByCap     int
	SubdomainLimited int
}

// PrioritizeCandidates deduplicates and selects the highest-value discovery
// candidates ordered by (Priority DESC, Depth ASC, Order ASC) while respecting
// category and secondary-subdomain quotas.
func PrioritizeCandidates(candidates []DiscoveryCandidate, budget PriorityBudget) PrioritySelection {
	maxPages := budget.MaxPages
	if maxPages <= 0 {
		maxPages = 10
	}
	maxPerCat := budget.MaxPerCategory
	if maxPerCat <= 0 {
		maxPerCat = 3
	}
	maxSub := budget.MaxSubdomainPages
	if maxSub <= 0 {
		maxSub = 3
	}
	maxPerSubHost := budget.MaxPerSubdomainHost
	if maxPerSubHost <= 0 {
		maxPerSubHost = 2
	}

	// Deduplicate by canonical URL, retaining the highest-priority signal.
	byURL := make(map[string]DiscoveryCandidate, len(candidates))
	for i, c := range candidates {
		canon, parsed, ok := NormalizePageURL(c.URL)
		if !ok || IsExcludedCrawlPath(canon) || c.HostTier == HostExcluded {
			continue
		}
		c.URL = canon
		if c.Category == "" || c.Priority <= 0 {
			c.Category, c.Priority = ClassifyPageURL(parsed, c.Anchor, c.HostTier)
		}
		if c.Order == 0 {
			c.Order = i + 1
		}
		if prev, exists := byURL[canon]; exists {
			if c.Priority > prev.Priority || (c.Priority == prev.Priority && c.Depth < prev.Depth) {
				byURL[canon] = c
			}
			continue
		}
		byURL[canon] = c
	}

	ranked := make([]DiscoveryCandidate, 0, len(byURL))
	for _, c := range byURL {
		ranked = append(ranked, c)
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Priority != ranked[j].Priority {
			return ranked[i].Priority > ranked[j].Priority
		}
		if ranked[i].Depth != ranked[j].Depth {
			return ranked[i].Depth < ranked[j].Depth
		}
		if ranked[i].Order != ranked[j].Order {
			return ranked[i].Order < ranked[j].Order
		}
		return ranked[i].URL < ranked[j].URL
	})

	res := PrioritySelection{TotalConsidered: len(ranked)}
	catCounts := map[PageCategory]int{}
	subHostCounts := map[string]int{}
	subTotal := 0

	for _, c := range ranked {
		if len(res.Selected) >= maxPages {
			res.Truncated = true
			res.SkippedByCap++
			continue
		}
		if c.Category != CatHomepage && catCounts[c.Category] >= maxPerCat {
			res.Truncated = true
			res.SkippedByCap++
			continue
		}
		if c.HostTier == HostSecondaryUseful {
			h := normalizedHostname(c.URL)
			if subTotal >= maxSub || subHostCounts[h] >= maxPerSubHost {
				res.Truncated = true
				res.SubdomainLimited++
				continue
			}
			subTotal++
			subHostCounts[h]++
		}
		catCounts[c.Category]++
		res.Selected = append(res.Selected, c)
	}
	return res
}
