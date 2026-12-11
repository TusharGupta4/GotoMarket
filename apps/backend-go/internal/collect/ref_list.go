package collect

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// RefListColumnMap maps logical fields to CSV/XLSX header names (case-insensitive).
// Empty values fall back to common aliases, including AISHE/UGC/AICTE/NIRF/NAAC headers.
type RefListColumnMap struct {
	Name             string // organization / institution / company name
	Website          string
	City             string
	State            string
	District         string
	Email            string
	Phone            string
	Sector           string
	Notes            string
	ExternalID       string // AISHE code, UGC ID, NIRF ID, …
	InstitutionType  string // Deemed University, Autonomous College, …
	ParentUniversity string // affiliating / parent university
	ExternalSource   string // optional per-row source override column
}

// RefListOptions controls generic reference-list / registry CSV/XLSX ingestion.
// Designed for UGC/AICTE/NIRF/NAAC/AISHE (Customer) and SEBI/AIF (Investor) tables
// without hardcoding product-specific logic.
type RefListOptions struct {
	Columns   RefListColumnMap
	Source    string // e.g. registry:ugc_list or aishe / ugc / aicte / nirf / naac
	Track     string // customer | investor
	MaxRows   int
	HasHeader bool
}

var defaultNameHeaders = []string{
	"name", "institution", "institution name", "university", "college",
	"organization", "organisation", "company", "fund",
}
var defaultWebsiteHeaders = []string{"website", "url", "web", "domain", "official_website", "official website"}
var defaultCityHeaders = []string{"city", "location", "town"}
var defaultDistrictHeaders = []string{"district", "dist"}
var defaultStateHeaders = []string{"state", "province", "region", "state name"}
var defaultEmailHeaders = []string{"email", "e-mail", "contact_email"}
var defaultPhoneHeaders = []string{"phone", "mobile", "contact_phone", "tel"}
var defaultSectorHeaders = []string{"sector", "category", "type", "discipline"}
var defaultExternalIDHeaders = []string{
	"aishe code", "aishe_code", "aishe id", "aishe_id", "external_id", "external id",
	"ugc id", "ugc_id", "ugc code", "aicte id", "aicte_id", "aicte permanent id",
	"nirf id", "nirf_id", "nirf code", "naac id", "naac_id", "code", "id",
}
var defaultInstitutionTypeHeaders = []string{
	"institution type", "institution_type", "institute type", "type of institution",
	"university type", "college type", "management",
}
var defaultParentUniversityHeaders = []string{
	"parent university", "parent_university", "affiliating university",
	"affiliated university", "university name", "parent institution",
}
var defaultExternalSourceHeaders = []string{"external_source", "external source", "registry", "source_system"}

// StatutoryExternalSources are normalized registry source keys persisted on
// record_external_identities.source (without the registry: lead prefix).
var StatutoryExternalSources = map[string]bool{
	"aishe": true, "ugc": true, "aicte": true, "nirf": true, "naac": true,
}

// IngestReferenceListCSV parses a structured public registry/reference CSV into leads.
func IngestReferenceListCSV(r io.Reader, opts RefListOptions) ([]*Lead, error) {
	if r == nil {
		return nil, fmt.Errorf("ref_list: nil reader")
	}
	cr := csv.NewReader(r)
	cr.TrimLeadingSpace = true
	cr.ReuseRecord = true
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("ref_list: csv: %w", err)
	}
	return ingestReferenceListRows(rows, opts)
}

// IngestReferenceListXLSX parses the first sheet of a simple AISHE/statutory .xlsx export.
// Implemented with stdlib zip+xml only (no new module dependency).
func IngestReferenceListXLSX(r io.Reader, opts RefListOptions) ([]*Lead, error) {
	rows, err := readXLSXFirstSheet(r)
	if err != nil {
		return nil, err
	}
	return ingestReferenceListRows(rows, opts)
}

func ingestReferenceListRows(rows [][]string, opts RefListOptions) ([]*Lead, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	start := 0
	headers := map[string]int{}
	if opts.HasHeader || looksLikeHeaderRow(rows[0]) {
		for i, h := range rows[0] {
			headers[strings.ToLower(strings.TrimSpace(h))] = i
		}
		start = 1
	}
	idxName := resolveCol(headers, opts.Columns.Name, defaultNameHeaders)
	idxWeb := resolveCol(headers, opts.Columns.Website, defaultWebsiteHeaders)
	idxCity := resolveCol(headers, opts.Columns.City, defaultCityHeaders)
	idxDistrict := resolveCol(headers, opts.Columns.District, defaultDistrictHeaders)
	idxState := resolveCol(headers, opts.Columns.State, defaultStateHeaders)
	idxEmail := resolveCol(headers, opts.Columns.Email, defaultEmailHeaders)
	idxPhone := resolveCol(headers, opts.Columns.Phone, defaultPhoneHeaders)
	idxSector := resolveCol(headers, opts.Columns.Sector, defaultSectorHeaders)
	idxExtID := resolveCol(headers, opts.Columns.ExternalID, defaultExternalIDHeaders)
	idxInstType := resolveCol(headers, opts.Columns.InstitutionType, defaultInstitutionTypeHeaders)
	idxParent := resolveCol(headers, opts.Columns.ParentUniversity, defaultParentUniversityHeaders)
	idxExtSrc := resolveCol(headers, opts.Columns.ExternalSource, defaultExternalSourceHeaders)
	if idxName < 0 && start == 0 {
		idxName = 0
	}
	if idxName < 0 {
		return nil, fmt.Errorf("ref_list: name column not found")
	}
	baseSrc := normalizeRegistryLeadSource(opts.Source)
	defaultExtSrc := statutorySourceFromLeadSource(baseSrc)
	maxRows := opts.MaxRows
	if maxRows <= 0 {
		maxRows = 5000
	}
	out := make([]*Lead, 0, min(len(rows)-start, maxRows))
	seen := map[string]bool{}
	for i := start; i < len(rows); i++ {
		if len(out) >= maxRows {
			break
		}
		row := rows[i]
		name := cell(row, idxName)
		if name == "" || len([]rune(name)) < 3 {
			continue
		}
		website := NormalizeURL(cell(row, idxWeb))
		extID := cell(row, idxExtID)
		key := strings.ToLower(name + "|" + website + "|" + extID)
		if seen[key] {
			continue
		}
		seen[key] = true

		city := cell(row, idxCity)
		district := cell(row, idxDistrict)
		state := cell(row, idxState)
		if city == "" {
			city = district
		}
		l := NewLead(Lead{
			Company:      name,
			Website:      website,
			City:         city,
			State:        state,
			Email:        cell(row, idxEmail),
			Phone:        cell(row, idxPhone),
			Source:       baseSrc,
			IndustryTags: cell(row, idxSector),
		})
		if opts.Track != "" {
			l.TargetType = opts.Track
		}
		l.SourceStrategy = "reference_list"

		extSrc := strings.ToLower(strings.TrimSpace(cell(row, idxExtSrc)))
		if extSrc == "" {
			extSrc = defaultExtSrc
		}
		extSrc = normalizeStatutorySource(extSrc)
		instType := cell(row, idxInstType)
		parent := cell(row, idxParent)
		stampStatutoryRegistryProvenance(l, StatutoryRegistryMeta{
			ExternalID:       extID,
			ExternalSource:   extSrc,
			InstitutionType:  instType,
			ParentUniversity: parent,
			District:         district,
			RawSourceName:    name,
		})
		out = append(out, l)
	}
	return out, nil
}

// StatutoryRegistryMeta is structured AISHE/UGC/AICTE/NIRF/NAAC identity carried on a lead.
type StatutoryRegistryMeta struct {
	ExternalID       string
	ExternalSource   string
	InstitutionType  string
	ParentUniversity string
	District         string
	RawSourceName    string
}

func stampStatutoryRegistryProvenance(l *Lead, meta StatutoryRegistryMeta) {
	if l == nil {
		return
	}
	patch := map[string]any{}
	if meta.RawSourceName != "" {
		patch["raw_source_name"] = meta.RawSourceName
	}
	if meta.ExternalID != "" {
		patch["external_id"] = meta.ExternalID
	}
	if meta.ExternalSource != "" && StatutoryExternalSources[meta.ExternalSource] {
		patch["external_source"] = meta.ExternalSource
	}
	if meta.InstitutionType != "" {
		patch["institution_type"] = meta.InstitutionType
	}
	if meta.ParentUniversity != "" {
		patch["parent_university"] = meta.ParentUniversity
	}
	if meta.District != "" {
		patch["district"] = meta.District
	}
	if len(patch) == 0 {
		return
	}
	setLeadFieldProvenance(l, patch)
}

// StatutoryMetaFromLead reads structured registry identity from field_provenance.
func StatutoryMetaFromLead(l *Lead) StatutoryRegistryMeta {
	if l == nil {
		return StatutoryRegistryMeta{}
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	str := func(k string) string {
		v, _ := prov[k].(string)
		return strings.TrimSpace(v)
	}
	meta := StatutoryRegistryMeta{
		ExternalID:       str("external_id"),
		ExternalSource:   normalizeStatutorySource(str("external_source")),
		InstitutionType:  str("institution_type"),
		ParentUniversity: str("parent_university"),
		District:         str("district"),
		RawSourceName:    str("raw_source_name"),
	}
	if meta.ExternalSource == "" {
		meta.ExternalSource = statutorySourceFromLeadSource(l.Source)
	}
	return meta
}

func normalizeRegistryLeadSource(src string) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return "registry:reference_list"
	}
	if strings.HasPrefix(src, "registry:") {
		return src
	}
	if StatutoryExternalSources[normalizeStatutorySource(src)] {
		return "registry:" + normalizeStatutorySource(src)
	}
	return "registry:" + src
}

func statutorySourceFromLeadSource(src string) string {
	s := strings.ToLower(strings.TrimSpace(src))
	s = strings.TrimPrefix(s, "registry:")
	s = strings.TrimSuffix(s, "_list")
	s = strings.TrimSuffix(s, "-list")
	return normalizeStatutorySource(s)
}

func normalizeStatutorySource(src string) string {
	s := strings.ToLower(strings.TrimSpace(src))
	s = strings.TrimPrefix(s, "registry:")
	switch {
	case strings.Contains(s, "aishe"):
		return "aishe"
	case strings.Contains(s, "ugc"):
		return "ugc"
	case strings.Contains(s, "aicte"):
		return "aicte"
	case strings.Contains(s, "nirf"):
		return "nirf"
	case strings.Contains(s, "naac"):
		return "naac"
	default:
		return s
	}
}

func resolveCol(headers map[string]int, explicit string, aliases []string) int {
	if explicit != "" {
		key := strings.ToLower(strings.TrimSpace(explicit))
		if i, ok := headers[key]; ok {
			return i
		}
	}
	for _, a := range aliases {
		if i, ok := headers[a]; ok {
			return i
		}
	}
	// Fuzzy: header contains alias (e.g. "Institution Name" → name).
	for h, i := range headers {
		for _, a := range aliases {
			if strings.Contains(h, a) {
				return i
			}
		}
	}
	return -1
}

func cell(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

func looksLikeHeaderRow(row []string) bool {
	hits := 0
	for _, c := range row {
		low := strings.ToLower(strings.TrimSpace(c))
		switch low {
		case "name", "institution", "university", "college", "website", "url", "city", "state",
			"email", "phone", "fund", "organization", "organisation", "aishe code", "district",
			"institution type", "parent university":
			hits++
		default:
			if strings.Contains(low, "institution") || strings.Contains(low, "aishe") ||
				strings.Contains(low, "website") || strings.Contains(low, "university") {
				hits++
			}
		}
	}
	return hits >= 2
}

// ReferenceListSeed is one controlled registry/reference-list row passed via
// collection_jobs.intent_details["reference_list_seeds"] (generic, multi-tenant).
type ReferenceListSeed struct {
	Name             string `json:"name"`
	Website          string `json:"website,omitempty"`
	City             string `json:"city,omitempty"`
	State            string `json:"state,omitempty"`
	District         string `json:"district,omitempty"`
	Email            string `json:"email,omitempty"`
	Phone            string `json:"phone,omitempty"`
	Source           string `json:"source,omitempty"`
	ExternalID       string `json:"external_id,omitempty"`
	ExternalSource   string `json:"external_source,omitempty"`
	InstitutionType  string `json:"institution_type,omitempty"`
	ParentUniversity string `json:"parent_university,omitempty"`
}

// ParseReferenceListSeeds extracts optional seed rows from intent_details JSON.
func ParseReferenceListSeeds(intentDetails string) []ReferenceListSeed {
	if strings.TrimSpace(intentDetails) == "" {
		return nil
	}
	var root map[string]any
	if json.Unmarshal([]byte(intentDetails), &root) != nil || root == nil {
		return nil
	}
	raw, ok := root["reference_list_seeds"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var seeds []ReferenceListSeed
	if json.Unmarshal(b, &seeds) != nil {
		return nil
	}
	out := seeds[:0]
	for _, s := range seeds {
		s.Name = strings.TrimSpace(s.Name)
		if s.Name == "" || len([]rune(s.Name)) < 3 {
			continue
		}
		out = append(out, s)
	}
	return out
}

// LeadsFromReferenceListSeeds converts intent seeds into registry reference_list leads.
func LeadsFromReferenceListSeeds(seeds []ReferenceListSeed) []*Lead {
	if len(seeds) == 0 {
		return nil
	}
	out := make([]*Lead, 0, len(seeds))
	seen := map[string]bool{}
	for _, s := range seeds {
		website := NormalizeURL(strings.TrimSpace(s.Website))
		extID := strings.TrimSpace(s.ExternalID)
		key := strings.ToLower(s.Name + "|" + website + "|" + extID)
		if seen[key] {
			continue
		}
		seen[key] = true
		src := normalizeRegistryLeadSource(s.Source)
		city := strings.TrimSpace(s.City)
		district := strings.TrimSpace(s.District)
		if city == "" {
			city = district
		}
		l := NewLead(Lead{
			Company: s.Name,
			Website: website,
			City:    city,
			State:   strings.TrimSpace(s.State),
			Email:   strings.TrimSpace(s.Email),
			Phone:   strings.TrimSpace(s.Phone),
			Source:  src,
		})
		l.SourceStrategy = "reference_list"
		extSrc := normalizeStatutorySource(s.ExternalSource)
		if extSrc == "" {
			extSrc = statutorySourceFromLeadSource(src)
		}
		stampStatutoryRegistryProvenance(l, StatutoryRegistryMeta{
			ExternalID:       extID,
			ExternalSource:   extSrc,
			InstitutionType:  strings.TrimSpace(s.InstitutionType),
			ParentUniversity: strings.TrimSpace(s.ParentUniversity),
			District:         district,
			RawSourceName:    s.Name,
		})
		out = append(out, l)
	}
	return out
}

// referenceListSeedsFromJobIntent loads controlled seeds for this collect job.
func (j *job) referenceListSeedsFromJobIntent() []*Lead {
	if j == nil {
		return nil
	}
	return LeadsFromReferenceListSeeds(ParseReferenceListSeeds(j.intentDetails))
}
