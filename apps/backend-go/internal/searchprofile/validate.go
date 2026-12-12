package searchprofile

import (
	"regexp"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

var (
	reGenericArticleOrListicle = regexp.MustCompile(`(?i)\b(top\s+\d+|best\s+\d+|\d+\s+best|\d+\s+key\b|key\s+(?:consumer|market|customer|industry)\s+segments?|list\s+of|guide\s+to|compare\s+|rankings?\s+20\d{2}|near\s+me|culture,\s*salary|reviews\s+in\s+|mission,\s+benefits|work\s+culture|what\s+is|how\s+to|salary\s+for|segments?\s+in\s+|consumer\s+segments?|market\s+segments?|car\s+segments?)\b`)
	reGenericJobHeadline       = regexp.MustCompile(`(?i)\b(senior|junior|lead|staff|associate|assistant)?\s*(software\s+engineer|developer|lecturer|professor|recruiter|intern|faculty\s+position|opening|vacancy|job\s+description|hiring\s+for|career\s+opportunities)\b`)
	reInvestorStrong           = regexp.MustCompile(`(?i)\b(ventures?|venture\s+capital|\bvc\b|capital|fund|funds|partners|angels?|angel\s+network|syndicate|investments?|investment|equity|seed|accelerator|catalysts?|holdings|family\s+office|equity\s+partners)\b`)
	reInvestorNonTarget        = regexp.MustCompile(`(?i)\b(coaching\s+classes|public\s+school|high\s+school|engineering\s+college|pvt\.?\s*ltd\s+manufacturing|job\s+portal|top\s+\d+\s+vc|list\s+of\s+investors|vc\s+firms\s+in|angel\s+investors\s+in|investor\s+database|investor\s+directory)\b`)
	reAngelIndividual          = regexp.MustCompile(`(?i)\b(angel\s+investor|angel\s+investors|individual\s+angel|solo\s+angel|angel\s+LP)\b`)
	reStartupRaisedFunding     = regexp.MustCompile(`(?i)\b(we\s+raised|our\s+startup|raising\s+(?:seed|series)|closed\s+(?:our\s+)?(?:seed|series)|looking\s+for\s+investors|seeking\s+(?:funding|investors)|backed\s+by\b.+\braised)\b`)
	rePartnerStrong            = regexp.MustCompile(`(?i)\b(solutions|consulting|consultancy|technologies|systems|integrator|services|partners|digital|cloud|advisory|enterprise|reseller|channel)\b`)
	reGenericCatPlural         = regexp.MustCompile(`(?i)^(top|best|private|public|seed|indian|us|global|\d+\s+key)?\s*(companies|startups|firms|agencies|investors|funds|vcs|colleges|universities|institutes|institutions|partners|segments|consumer\s+segments|car\s+segments|market\s+segments)\s*(in|near|for|across|of)?\b`)
	reMediaOrFundingNews       = regexp.MustCompile(`(?i)\b(raises?\s+\$|raises?\s+\d|secures?\s+\$|closes?\s+\$\d|funding\s+round|series\s+[a-e]\s+funding|seed\s+funding\s+round|press\s+release|news\s+article|blog\s+post|breaking\s*:)\b`)
	reMediaPublication         = regexp.MustCompile(`(?i)\b(techcrunch|yourstory|inc42|entrackr|vccircle|forbes|bloomberg|reuters|economic\s+times|times\s+of\s+india|\bmint\b|media\s+group|publications?|newsroom|magazine)\b`)
	reInvestorDirectoryCue     = regexp.MustCompile(`(?i)\b(investor\s+database|investor\s+directory|vc\s+database|vc\s+directory|startup\s+directory|funding\s+database|dealroom|crunchbase\s+list|listicle|curated\s+list|compare\s+(?:cheque|check)\s+size|compare\s+(?:investors|funds|vc\s+firms)|investor\s+matching|find\s+investors|\d+\s+(?:top\s+|best\s+)?(?:vc|venture\s+capital|seed|angel)\s+(?:firms|funds|investors))\b`)
	reQuestionArticleHeadline  = regexp.MustCompile(`(?i)^(which|what|who|how|why)\s+.*\?`)
	reSelfFundIdentityCopy     = regexp.MustCompile(`(?i)\b(we\s+invest|our\s+portfolio|our\s+fund|our\s+thesis|raise\s+with\s+us|pitch\s+us)\b`)
)

func isStartupRaisedFundingNotInvestor(company, description, combined string) bool {
	if reAngelIndividual.MatchString(company) || reAngelIndividual.MatchString(combined) {
		return false
	}
	if reInvestorStrong.MatchString(company) {
		return false
	}
	return reStartupRaisedFunding.MatchString(combined) || reStartupRaisedFunding.MatchString(description)
}

func isInvestorDirectoryLabel(company, description, dom string) bool {
	hay := strings.ToLower(company + " " + description + " " + dom)
	return strings.Contains(hay, "investor database") || strings.Contains(hay, "investor directory") ||
		strings.Contains(hay, "list of investors") || strings.Contains(hay, "top vc firms") ||
		reInvestorDirectoryCue.MatchString(hay) ||
		leadweb.IsPlatformOrDirectoryDomain(dom)
}

func isAmbiguousArticleTitleWithoutFundIdentity(company, description, dom string) bool {
	c := strings.TrimSpace(company)
	if !reQuestionArticleHeadline.MatchString(c) {
		return false
	}
	// If the domain itself has clear investor/VC cues or the copy is self-owned fund copy,
	// treat it as evidence about that VC rather than an external article.
	if domainHasInvestorCue(dom) || reSelfFundIdentityCopy.MatchString(description) {
		return false
	}
	return true
}

func isMediaOrFundingNewsEntity(company, description, dom string) bool {
	hay := strings.ToLower(company + " " + description + " " + dom)
	if reMediaPublication.MatchString(company) || reMediaPublication.MatchString(dom) {
		return true
	}
	if reMediaOrFundingNews.MatchString(company) {
		return true
	}
	// Funding-news headlines are not investor entities even when the body mentions VCs.
	if reMediaOrFundingNews.MatchString(hay) && !reInvestorStrong.MatchString(company) &&
		!domainHasInvestorCue(dom) {
		return true
	}
	return false
}

func domainHasInvestorCue(dom string) bool {
	d := strings.ToLower(strings.TrimSpace(dom))
	if d == "" {
		return false
	}
	return strings.Contains(d, "vc") || strings.Contains(d, "ventures") ||
		strings.Contains(d, "capital") || strings.Contains(d, "fund") ||
		strings.Contains(d, "angel") || strings.Contains(d, "invest")
}

// nameOrDomainInvestorEvidence requires investor identity cues on the entity
// itself — a website that merely mentions VC/funding is not enough.
func nameOrDomainInvestorEvidence(company, dom string) bool {
	c := strings.ToLower(strings.TrimSpace(company))
	if reInvestorStrong.MatchString(c) || reAngelIndividual.MatchString(c) {
		return true
	}
	return domainHasInvestorCue(dom)
}

func personNamedInvestorLead(company string) bool {
	s := strings.TrimSpace(company)
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	for _, h := range []string{"ventures", "capital", "fund", "partners", "holdings", "blog", "news", "media", "magazine"} {
		if strings.Contains(low, h) {
			return false
		}
	}
	words := strings.Fields(s)
	if len(words) < 2 || len(words) > 4 {
		return false
	}
	for _, w := range words {
		for _, r := range w {
			if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '-' || r == '\'') {
				return false
			}
		}
	}
	return true
}

// ValidateEntity evaluates whether a candidate organization qualifies under the configured SearchProfile.
func ValidateEntity(company, website, description string, p *SearchProfile) (bool, string) {
	c := leadweb.CleanTitleSegment(company)
	if len([]rune(c)) < 2 {
		return false, "empty_or_short_name"
	}
	if strings.Contains(c, "...") || strings.Contains(c, "…") {
		return false, "truncated_title"
	}

	if p == nil || p.IsLegacyDefault {
		return true, ""
	}

	dom := leadweb.ExtractHostDomain(website)
	if dom != "" {
		if leadweb.MatchesDomainList(dom, p.ExclusionRules.ExcludedDomains) {
			return false, "excluded_domain"
		}
		if p.ExclusionRules.ExcludeDirectories && leadweb.IsPlatformOrDirectoryDomain(dom) {
			return false, "directory_or_platform_domain"
		}
	}

	mode := p.EffectiveEntityMode()
	if mode == EntityEducationalInstitution {
		if ok, reason := leadweb.EduEntityVerdict(c, website, description); !ok {
			return false, reason
		}
		return matchesCustomExclusions(c, description, p)
	}

	if reGenericArticleOrListicle.MatchString(c) {
		return false, "directory_or_article_title"
	}
	if reGenericCatPlural.MatchString(c) {
		return false, "generic_category_or_plural"
	}
	if reGenericJobHeadline.MatchString(c) {
		return false, "job_posting_not_organization"
	}

	switch mode {
	case EntityInvestor:
		if reInvestorNonTarget.MatchString(c) {
			return false, "not_investor_entity"
		}
		combined := strings.ToLower(c + " " + dom + " " + description)
		// Startups that raised funding are not investors; individual angels remain supported.
		if isStartupRaisedFundingNotInvestor(c, description, combined) {
			return false, "startup_not_investor"
		}
		if isMediaOrFundingNewsEntity(c, description, dom) {
			return false, "media_or_funding_news"
		}
		if isInvestorDirectoryLabel(c, description, dom) {
			return false, "investor_directory_not_investor"
		}
		// Mentions of VC/funding in a description alone do NOT establish investor identity.
		// Require name/domain cues, or explicit angel labelling on a person-named lead.
		angelIndividual := reAngelIndividual.MatchString(c) ||
			(personNamedInvestorLead(c) && reAngelIndividual.MatchString(description) &&
				!reMediaOrFundingNews.MatchString(combined))
		curatedSeed := strings.HasPrefix(strings.TrimSpace(description), "Curated venture investor") && dom != ""
		if !angelIndividual && !curatedSeed && !nameOrDomainInvestorEvidence(c, dom) {
			return false, "not_investor_entity"
		}
	case EntityPartner:
		if !rePartnerStrong.MatchString(c) && !rePartnerStrong.MatchString(description) {
			return false, "not_partner_entity"
		}
	}

	return matchesCustomExclusions(c, description, p)
}

func matchesCustomExclusions(company, description string, p *SearchProfile) (bool, string) {
	if p == nil || len(p.ExclusionRules.ExcludedKeywords) == 0 {
		return true, ""
	}
	lowName := strings.ToLower(company)
	for _, kw := range p.ExclusionRules.ExcludedKeywords {
		k := strings.ToLower(strings.TrimSpace(kw))
		if k == "" {
			continue
		}
		if strings.Contains(lowName, k) {
			return false, "excluded_keyword:" + k
		}
	}
	return true, ""
}

// VerifyWebsite validates a candidate website HTML identity against the lead and SearchProfile,
// returning ok, canonicalName, rejectionReason, and positive qualification evidence tokens.
func VerifyWebsite(company, website string, id leadweb.PageIdentity, p *SearchProfile) (ok bool, canonicalName string, reason string, evidence []string) {
	if p != nil && p.EffectiveEntityMode() == EntityEducationalInstitution {
		okEdu, canEdu, rEdu := leadweb.VerifyInstitutionWebsite(company, website, id)
		if !okEdu {
			return false, "", rEdu, nil
		}
		ev := CollectPageEvidence(id, website, p)
		return true, canEdu, "", ev
	}

	var exDomains []string
	if p != nil {
		exDomains = p.ExclusionRules.ExcludedDomains
	}
	okID, rID := leadweb.VerifyWebsiteIdentity(company, website, id, exDomains, nil)
	if !okID {
		return false, "", rID, nil
	}
	headLower := strings.ToLower(id.Title + " " + id.OgTitle + " " + id.SiteName + " " + id.H1 + " " + id.OrgName)
	bodyLower := strings.ToLower(headLower + " " + id.Description + " " + id.PlainText)
	titleOnly := strings.ToLower(strings.TrimSpace(id.Title))

	// Structural page-type rejection: careers, editorial/news, listicles, directories, pitch artifacts.
	if id.OrgName == "" {
		if reGenericJobHeadline.MatchString(titleOnly) || strings.Contains(titleOnly, "careers") || strings.Contains(titleOnly, "we're hiring") {
			return false, "", "careers_or_job_page", nil
		}
		if reGenericArticleOrListicle.MatchString(titleOnly) {
			return false, "", "editorial_or_listicle_page", nil
		}
	}
	if strings.Contains(strings.ToLower(website), "/pitch") && (strings.Contains(titleOnly, "pitch") || titleOnly == "") {
		// /pitch pages may still verify when OrgName/SiteName carry the fund identity.
		if id.OrgName == "" && id.SiteName == "" && !reInvestorStrong.MatchString(headLower) {
			return false, "", "pitch_path_artifact", nil
		}
	}

	if p != nil {
		mode := p.EffectiveEntityMode()
		if mode == EntityInvestor {
			if isMediaOrFundingNewsEntity(company, id.Title+" "+id.Description, website) ||
				reMediaPublication.MatchString(headLower) {
				return false, "", "website_media_or_news", nil
			}
			if isInvestorDirectoryLabel(company, id.Description, website) || reInvestorDirectoryCue.MatchString(headLower) {
				return false, "", "website_investor_directory", nil
			}
			angelOK := reAngelIndividual.MatchString(company) || reAngelIndividual.MatchString(headLower)
			nameOrDom := nameOrDomainInvestorEvidence(company, website) || reInvestorStrong.MatchString(headLower)
			// Body/snippet VC keywords alone are insufficient — require identity on name, domain, or page head.
			if !angelOK && !nameOrDom {
				return false, "", "website_not_investor_identity", nil
			}
			if !angelOK && !reInvestorStrong.MatchString(bodyLower) && !reAngelIndividual.MatchString(bodyLower) {
				return false, "", "website_not_investor", nil
			}
			if reInvestorNonTarget.MatchString(headLower) {
				return false, "", "website_not_investor", nil
			}
			if isStartupRaisedFundingNotInvestor(company, id.Description, bodyLower) {
				return false, "", "startup_profile_not_investor", nil
			}
		} else if mode == EntityGenericCompany && len(p.ExclusionRules.ExcludedKeywords) > 0 {
			for _, kw := range p.ExclusionRules.ExcludedKeywords {
				k := strings.ToLower(strings.TrimSpace(kw))
				if k != "" && strings.Contains(headLower, k) {
					return false, "", "website_excluded_keyword", nil
				}
			}
		}
	}

	// Prefer structured organization name over page headings; preserve legal suffixes.
	canonicalName = leadweb.CleanTitleSegment(company)
	if id.OrgName != "" {
		canonicalName = leadweb.CleanTitleSegment(id.OrgName)
	} else if strings.Contains(company, "...") || strings.Contains(company, "…") {
		if id.SiteName != "" {
			canonicalName = leadweb.CleanTitleSegment(id.SiteName)
		}
	}
	ev := CollectPageEvidence(id, website, p)
	return true, canonicalName, "", ev
}

// CollectPageEvidence extracts verifiable matching criteria strings from homepage content and URL.
func CollectPageEvidence(id leadweb.PageIdentity, website string, p *SearchProfile) []string {
	if p == nil {
		return nil
	}
	bodyLower := strings.ToLower(id.Title + " " + id.OgTitle + " " + id.SiteName + " " + id.H1 + " " + id.Description + " " + id.PlainText)
	var evidence []string
	seen := map[string]bool{}
	add := func(tag string) {
		if !seen[tag] {
			seen[tag] = true
			evidence = append(evidence, tag)
		}
	}
	add("website_verified")
	if leadweb.IsAcademicDomain(website) {
		add("academic_domain")
	}
	if p.EffectiveEntityMode() == EntityInvestor {
		if nameOrDomainInvestorEvidence(id.OrgName, website) || nameOrDomainInvestorEvidence(id.SiteName, website) ||
			reInvestorStrong.MatchString(strings.ToLower(id.Title+" "+id.H1+" "+id.OrgName)) {
			add("investor_identity:page")
			add("website_verified_investor")
		}
	}
	for _, kw := range FilterWeakICPKeywords(p.ICPCriteria.Keywords) {
		k := strings.ToLower(strings.TrimSpace(kw))
		if len(k) >= 2 && strings.Contains(bodyLower, k) {
			add("keyword:" + k)
		}
	}
	for _, st := range p.InvestmentStage {
		s := strings.ToLower(strings.TrimSpace(st))
		if s != "" && strings.Contains(bodyLower, s) {
			add("stage:" + st)
		}
	}
	for _, c := range p.Geography.Cities {
		if c != "" && strings.Contains(bodyLower, strings.ToLower(c)) {
			add("city:" + c)
		}
	}
	return limitSlice(evidence, 12)
}

// SelectBestEmailForProfile picks the highest-priority valid contact email according to
// the SearchProfile's preferred roles, domain rules, and webmail exclusion settings.
// Reception/pitch inboxes remain selectable as organization contacts but callers must
// label them generic — never as verified decision-maker emails.
func SelectBestEmailForProfile(emails []string, siteDom string, p *SearchProfile) string {
	if p != nil && p.EffectiveEntityMode() == EntityEducationalInstitution {
		return leadweb.SelectBestOfficialEmail(emails, siteDom)
	}
	prefs := []string{"contact", "info", "hello", "sales", "support", "partnerships"}
	if p != nil && p.TargetRoleLabel() == TargetRoleInvestor {
		// Prefer investment-role locals; pitch/info stay last-resort org contacts.
		prefs = []string{"investments", "partners", "founders", "deals", "pitch", "hello", "info", "team", "contact"}
	} else if p != nil && p.TargetRoleLabel() == TargetRolePartner {
		prefs = []string{"partners", "alliances", "bd", "info", "hello", "contact"}
	}
	allowFree := p != nil && !p.ExclusionRules.ExcludeFreeWebmail
	return leadweb.SelectBestDomainEmail(emails, siteDom, prefs, allowFree)
}

// IsReceptionOrPitchInbox reports organization-level generic inboxes (not person DMs).
func IsReceptionOrPitchInbox(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	at := strings.IndexByte(e, '@')
	if at <= 0 {
		return false
	}
	local := e[:at]
	for _, pfx := range []string{"info", "contact", "hello", "support", "admin", "office",
		"reception", "enquiry", "inquiry", "pitch", "deals", "team", "mail"} {
		if local == pfx {
			return true
		}
	}
	return false
}

// CleanEmailForProfile checks an existing email address against generic system junk,
// free consumer webmail rules, excluded domains, and optional website domain alignment.
func CleanEmailForProfile(email, website string, officialVerified bool, p *SearchProfile) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	// Always reject npm/CSS/JS version strings (jquery-validation@1.22) and other
	// non-plausible addresses — even when marked officialVerified.
	if e == "" || !leadweb.IsPlausibleEmail(e) || leadweb.IsGenericSystemEmail(e) {
		return false
	}
	at := strings.IndexByte(e, '@')
	if at <= 0 || at == len(e)-1 {
		return false
	}
	dom := e[at+1:]
	if p != nil {
		if leadweb.MatchesDomainList(dom, p.ExclusionRules.ExcludedDomains) {
			return false
		}
		if p.ExclusionRules.ExcludeFreeWebmail && leadweb.IsFreeWebmailDomain(dom) {
			return false
		}
		if p.EffectiveEntityMode() == EntityEducationalInstitution && leadweb.IsIrrelevantOrGenericEduEmail(e) {
			return false
		}
	}
	if website != "" && !officialVerified {
		wd := leadweb.ExtractHostDomain(website)
		if wd != "" && !leadweb.SameOrganizationDomain(dom, wd) {
			// Disallow unrelated external domains unless confirmed on the entity's own site or legacy mode allows free email.
			if p == nil || p.ExclusionRules.ExcludeFreeWebmail || !leadweb.IsFreeWebmailDomain(dom) {
				return false
			}
		}
	}
	// Regional local-part prefixes (india@, asia@, europe@, uk@) on the organization's own
	// domain are valid contact attribution — do not reject them as foreign.
	_ = localPartRegionalPrefix(e)
	return true
}

func localPartRegionalPrefix(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	at := strings.IndexByte(e, '@')
	if at <= 0 {
		return false
	}
	local := e[:at]
	for _, pfx := range []string{"india", "asia", "europe", "emea", "apac", "uk", "us", "uae", "mena", "global"} {
		if local == pfx || strings.HasPrefix(local, pfx+".") || strings.HasPrefix(local, pfx+"-") || strings.HasPrefix(local, pfx+"_") {
			return true
		}
	}
	return false
}

// ExtractEntityName cleans a SERP title according to profile mode, falling back cleanly
// without retaining aggregator suffixes, review headlines, or SEO junk.
// Legal company suffixes (Inc, Ltd, LLC, Pvt Ltd, …) are preserved.
func ExtractEntityName(title, rawURL, fallbackDomainName string, p *SearchProfile) string {
	if p != nil && p.EffectiveEntityMode() == EntityEducationalInstitution {
		return leadweb.ExtractInstitutionName(title, rawURL, fallbackDomainName)
	}
	// Do not let URL path leaves (/pitch, /careers) become the organization name.
	if leaf := pathLeafLabel(rawURL); leaf != "" {
		leafLow := strings.ToLower(leaf)
		if leafLow == "pitch" || leafLow == "careers" || leafLow == "jobs" || leafLow == "blog" || leafLow == "news" {
			if fb := leadweb.CleanTitleSegment(fallbackDomainName); fb != "" && !strings.EqualFold(fb, leaf) {
				return fb
			}
		}
	}
	t := leadweb.CleanTitleSegment(title)
	if t != "" {
		cleaned, _ := CleanEntityCandidate(t, rawURL, "")
		if cleaned == "" {
			cleaned = leadweb.CleanEduEntityTitle(t)
		}
		for _, sep := range []string{" | ", " :: ", " — ", " – ", " - "} {
			if idx := strings.Index(cleaned, sep); idx > 0 {
				left := leadweb.CleanTitleSegment(cleaned[:idx])
				right := leadweb.CleanTitleSegment(cleaned[idx+len(sep):])
				if left != "" && !reGenericArticleOrListicle.MatchString(left) && !reInvestorProfileNoise.MatchString(left) {
					cleaned = left
					break
				}
				if right != "" && !reGenericArticleOrListicle.MatchString(right) && !reInvestorProfileNoise.MatchString(right) {
					cleaned = right
					break
				}
			}
		}
		cleaned = leadweb.CleanTitleSegment(cleaned)
		if cleaned != "" && !strings.Contains(cleaned, "...") && !reGenericArticleOrListicle.MatchString(cleaned) && !reInvestorProfileNoise.MatchString(cleaned) {
			return cleaned
		}
	}
	return leadweb.CleanTitleSegment(fallbackDomainName)
}
