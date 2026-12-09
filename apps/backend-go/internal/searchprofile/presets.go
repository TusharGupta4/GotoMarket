package searchprofile

import (
	"slices"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

const (
	PresetIDLegacy         = "legacy_default"
	PresetIDEduICloudEMS   = "education_icloudems"
	PresetIDB2BSaaS        = "b2b_saas_customers"
	PresetIDInvestors      = "startup_investors"
	PresetIDChannelPartner = "channel_partners"
)

// PresetSummary is returned by GET /api/collect/profiles for UI/API inspection.
type PresetSummary struct {
	ProfileID             string   `json:"profile_id"`
	Name                  string   `json:"name"`
	Objective             string   `json:"objective"`
	TargetEntityKind      string   `json:"target_entity_kind"`
	Description           string   `json:"description"`
	DefaultIndustries     []string `json:"default_industries"`
	DefaultDecisionMakers []string `json:"default_decision_makers"`
}

// PresetEducationICloudEMS preserves the iCloudEMS higher-education institution buyer workflow
// as an explicit, isolated configurable profile instead of global pipeline behavior.
func PresetEducationICloudEMS() *SearchProfile {
	return &SearchProfile{
		ProfileID:        PresetIDEduICloudEMS,
		Name:             "iCloudEMS Higher Education Institutions",
		Objective:        ObjectiveCustomers,
		BusinessIdea:     "iCloudEMS Higher Education ERP for student lifecycle, admissions, examination management, OBE, and NAAC/NBA compliance",
		ValueProposition: "Integrated University & Campus ERP covering admissions, examination management, OBE, and NAAC/NBA compliance",
		TargetTypes:      []string{"private_university", "deemed_university", "engineering_college", "management_institute", "autonomous_college"},
		TargetEntityKind: EntityEducationalInstitution,
		TargetIndustries: []string{"Higher Education", "Engineering Colleges", "Universities", "Management Institutes"},
		ICPCriteria: ICPCriteria{
			Description:               "Individual Indian private/deemed universities, engineering colleges, and management institutes with verified official websites.",
			Keywords:                  []string{"university", "college", "institute", "vidyapeeth", "vishwavidyalaya", "polytechnic", "engineering", "management", "admissions", "naac", "nba", "autonomous"},
			EntityMode:                EntityEducationalInstitution,
			RequireOfficialSiteVerify: true,
			RequireAcademicDomain:     true,
		},
		DecisionMakerTitles: []string{"Vice Chancellor", "Registrar", "Director", "Principal", "Dean", "Controller of Examinations", "CIO"},
		Geography:           GeographyConfig{Region: "india", Countries: []string{"India"}},
		SourcePreferences: SourcePreferences{
			PreferredStrategies: []string{"maps", "web", "directories", "linkedin", "review_sites", "registry_sources"},
			ExcludedCategories:  []string{"b2b_marketplace", "saas_directory", "freelance", "ecommerce", "startup", "developer"},
			ExcludedSources: []string{
				"zaubacorp", "tofler", "brownbook", "hotfrog", "cylex", "manta", "fundoodata",
				"nasscom", "foursquare", "yelp", "bbb", "techbehemoths", "softwaresuggest",
				"clutch", "goodfirms", "dnb", "generic_expo", "generic_govt_tender",
				"generic_iso_certified", "reddit_companies", "quora_companies",
			},
			QueryTemplates: []string{
				`"engineering colleges" "{city}" site:ac.in`,
				`"private universities" "{city}" site:ac.in`,
				`"deemed university" "{city}" site:edu.in`,
				`"management institute" "{city}" site:ac.in`,
				`"college of engineering" "{city}" official website`,
				`"institute of management" "{city}" official website`,
			},
		},
		ExclusionRules: ExclusionRules{
			ExcludeDirectories:       true,
			ExcludeRegulators:        true,
			ExcludeGenericCategories: true,
			ExcludeFreeWebmail:       true,
			ExcludedDomains:          slices.Clone(leadweb.NonInstitutionEduDomains),
			ExcludedKeywords: []string{
				"university grants commission", "ugc", "aicte", "naac", "nba", "aiu",
				"study in india", "govt aided colleges", "government aided colleges",
				"pvt ltd", "manufacturing", "staffing", "consultancy", "coaching classes",
			},
		},
		Scoring: ScoringConfig{
			UnverifiedCap:      45,
			VerifiedEmailBonus: 5,
		},
	}
}

// PresetB2BSaaSCustomers configures generic B2B customer discovery (SaaS buyers, employers, agencies, enterprises).
func PresetB2BSaaSCustomers() *SearchProfile {
	return &SearchProfile{
		ProfileID:        PresetIDB2BSaaS,
		Name:             "B2B Target Customers",
		Objective:        ObjectiveCustomers,
		TargetTypes:      []string{"b2b_company"},
		TargetEntityKind: "company",
		TargetIndustries: []string{"Technology", "Software", "B2B Services"},
		ICPCriteria: ICPCriteria{
			Description:               "Real commercial organizations matching the buyer industry and operational need.",
			Keywords:                  []string{"company", "solutions", "platform", "software", "enterprise", "services", "careers", "team"},
			EntityMode:                EntityGenericCompany,
			MinCompanySize:            10,
			RequireOfficialSiteVerify: true,
		},
		DecisionMakerTitles: []string{"CEO", "Founder", "CTO", "VP Engineering", "Head of Operations", "Director"},
		SourcePreferences: SourcePreferences{
			PreferredStrategies: []string{"maps", "web", "directories", "linkedin", "job_boards", "review_sites", "registry_sources"},
			ExcludedCategories:  []string{"freelance", "ecommerce"},
			ExcludedSources:     []string{"reddit_companies", "quora_companies"},
		},
		ExclusionRules: ExclusionRules{
			ExcludeDirectories:       true,
			ExcludeGenericCategories: true,
			ExcludeFreeWebmail:       true,
		},
		Scoring: ScoringConfig{
			UnverifiedCap:      45,
			VerifiedEmailBonus: 5,
		},
	}
}

// PresetStartupInvestors configures discovery and qualification of venture funds, angel networks,
// syndicates, and strategic investors for a startup idea.
func PresetStartupInvestors() *SearchProfile {
	return &SearchProfile{
		ProfileID:        PresetIDInvestors,
		Name:             "Startup Investors & Venture Funds",
		Objective:        ObjectiveInvestors,
		TargetTypes:      []string{"venture_capital", "angel_network", "micro_vc", "accelerator"},
		TargetEntityKind: EntityInvestor,
		TargetIndustries: []string{"Venture Capital", "Angel Investing", "Startup Funding"},
		InvestmentStage:  []string{"Pre-Seed", "Seed", "Series A"},
		ICPCriteria: ICPCriteria{
			Description:               "Active institutional investors, VC funds, micro-VCs, and angel networks aligned with startup sector and stage.",
			Keywords:                  []string{"venture", "capital", "ventures", "vc", "fund", "seed", "portfolio", "invest", "investors", "partners", "angel", "equity", "accelerator", "thesis", "founders", "pitch"},
			EntityMode:                EntityInvestor,
			RequireOfficialSiteVerify: true,
		},
		DecisionMakerTitles: []string{"General Partner", "Managing Partner", "Partner", "Principal", "Investment Director", "Angel Investor", "Associate Partner"},
		SourcePreferences: SourcePreferences{
			PreferredStrategies: []string{"web", "directories", "linkedin", "registry_sources"},
			IncludedSources:     []string{"crunchbase", "tracxn", "angellist", "dealroom", "cbinsights", "yourstory", "inc42", "linkedin_companies", "google_news", "economic_times", "livemint", "techcrunch"},
			ExcludedCategories:  []string{"b2b_marketplace", "ecommerce", "freelance", "jobs", "saas_directory"},
		},
		ExclusionRules: ExclusionRules{
			ExcludeDirectories:       true,
			ExcludeGenericCategories: true,
			ExcludeFreeWebmail:       true,
			ExcludedKeywords: []string{
				"high school", "engineering college", "university admissions", "staffing agency",
				"recruitment consultancy", "real estate broker",
			},
		},
		HardRequirements: HardRequirements{
			RequireInvestorIdentity:  true,
			RequirePortfolioEvidence: true,
			RequireStageMatch:        true,
			RequireSectorMatch:       true,
		},
		Scoring: ScoringConfig{
			UnverifiedCap:      45,
			VerifiedEmailBonus: 5,
		},
	}
}

// PresetChannelPartners configures channel partners, system integrators, resellers, and strategic alliances.
func PresetChannelPartners() *SearchProfile {
	return &SearchProfile{
		ProfileID:        PresetIDChannelPartner,
		Name:             "Channel & Implementation Partners",
		Objective:        ObjectivePartners,
		TargetTypes:      []string{"system_integrator", "reseller", "consulting_partner"},
		TargetEntityKind: EntityPartner,
		TargetIndustries: []string{"IT Consulting", "System Integration", "Technology Partners"},
		ICPCriteria: ICPCriteria{
			Description:               "Consulting, implementation, and channel partner organizations serving overlapping buyers.",
			Keywords:                  []string{"partners", "consulting", "implementation", "integrator", "reseller", "alliance", "advisory", "solutions"},
			EntityMode:                EntityPartner,
			RequireOfficialSiteVerify: true,
		},
		DecisionMakerTitles: []string{"Head of Partnerships", "VP Alliances", "Managing Director", "Partner", "Founder"},
		SourcePreferences: SourcePreferences{
			PreferredStrategies: []string{"web", "directories", "linkedin", "registry_sources"},
			ExcludedCategories:  []string{"ecommerce", "freelance"},
		},
		ExclusionRules: ExclusionRules{
			ExcludeDirectories:       true,
			ExcludeGenericCategories: true,
			ExcludeFreeWebmail:       true,
		},
		HardRequirements: HardRequirements{
			RequirePartnerEvidence: true,
			RequireIndustryFit:     true,
		},
		Scoring: ScoringConfig{
			UnverifiedCap:      45,
			VerifiedEmailBonus: 5,
		},
	}
}

// PresetByID returns a fresh copy of a built-in profile preset if recognized.
func PresetByID(id string) *SearchProfile {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case PresetIDEduICloudEMS, "icloudems", "education", "higher_education":
		return PresetEducationICloudEMS()
	case PresetIDB2BSaaS, "b2b_customers", "customers", "saas":
		return PresetB2BSaaSCustomers()
	case PresetIDInvestors, "investors", "vc", "fundraising":
		return PresetStartupInvestors()
	case PresetIDChannelPartner, "partners", "channel_partner":
		return PresetChannelPartners()
	default:
		return nil
	}
}

// ListPresets lists built-in configurable search presets for UI and API inspection.
func ListPresets() []PresetSummary {
	all := []*SearchProfile{
		PresetB2BSaaSCustomers(),
		PresetStartupInvestors(),
		PresetChannelPartners(),
		PresetEducationICloudEMS(),
	}
	out := make([]PresetSummary, 0, len(all))
	for _, p := range all {
		out = append(out, PresetSummary{
			ProfileID:             p.ProfileID,
			Name:                  p.Name,
			Objective:             p.Objective,
			TargetEntityKind:      p.TargetEntityKind,
			Description:           p.ICPCriteria.Description,
			DefaultIndustries:     p.TargetIndustries,
			DefaultDecisionMakers: p.DecisionMakerTitles,
		})
	}
	return out
}
