package collect

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// RefListColumnMap maps logical fields to CSV header names (case-insensitive).
// Empty values fall back to common aliases.
type RefListColumnMap struct {
	Name    string // organization / institution / company name
	Website string
	City    string
	State   string
	Email   string
	Phone   string
	Sector  string
	Notes   string
}

// RefListOptions controls generic reference-list / registry CSV ingestion.
// Designed for UGC/AICTE/NIRF/NAAC (Customer) and SEBI/AIF (Investor) tables
// without hardcoding product-specific logic.
type RefListOptions struct {
	Columns   RefListColumnMap
	Source    string // e.g. registry:ugc_list
	Track     string // customer | investor
	MaxRows   int
	HasHeader bool
}

var defaultNameHeaders = []string{"name", "institution", "university", "college", "organization", "organisation", "company", "fund"}
var defaultWebsiteHeaders = []string{"website", "url", "web", "domain", "official_website"}
var defaultCityHeaders = []string{"city", "location", "town", "district"}
var defaultStateHeaders = []string{"state", "province", "region"}
var defaultEmailHeaders = []string{"email", "e-mail", "contact_email"}
var defaultPhoneHeaders = []string{"phone", "mobile", "contact_phone", "tel"}
var defaultSectorHeaders = []string{"sector", "category", "type", "discipline"}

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
	idxState := resolveCol(headers, opts.Columns.State, defaultStateHeaders)
	idxEmail := resolveCol(headers, opts.Columns.Email, defaultEmailHeaders)
	idxPhone := resolveCol(headers, opts.Columns.Phone, defaultPhoneHeaders)
	idxSector := resolveCol(headers, opts.Columns.Sector, defaultSectorHeaders)
	if idxName < 0 && start == 0 {
		idxName = 0
	}
	if idxName < 0 {
		return nil, fmt.Errorf("ref_list: name column not found")
	}
	src := strings.TrimSpace(opts.Source)
	if src == "" {
		src = "registry:reference_list"
	}
	if !strings.HasPrefix(src, "registry:") {
		src = "registry:" + src
	}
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
		key := strings.ToLower(name + "|" + website)
		if seen[key] {
			continue
		}
		seen[key] = true
		l := NewLead(Lead{
			Company:      name,
			Website:      website,
			City:         cell(row, idxCity),
			Email:        cell(row, idxEmail),
			Phone:        cell(row, idxPhone),
			Source:       src,
			IndustryTags: cell(row, idxSector),
		})
		if st := cell(row, idxState); st != "" && l.City == "" {
			l.City = st
		} else if st != "" {
			l.Description = strings.TrimSpace(st)
		}
		if opts.Track != "" {
			l.TargetType = opts.Track
		}
		l.SourceStrategy = "reference_list"
		out = append(out, l)
	}
	return out, nil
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
		case "name", "institution", "university", "college", "website", "url", "city", "state", "email", "phone", "fund", "organization", "organisation":
			hits++
		}
	}
	return hits >= 2
}

// ReferenceListSeed is one controlled registry/reference-list row passed via
// collection_jobs.intent_details["reference_list_seeds"] (generic, multi-tenant).
type ReferenceListSeed struct {
	Name    string `json:"name"`
	Website string `json:"website,omitempty"`
	City    string `json:"city,omitempty"`
	State   string `json:"state,omitempty"`
	Email   string `json:"email,omitempty"`
	Phone   string `json:"phone,omitempty"`
	Source  string `json:"source,omitempty"`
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
		key := strings.ToLower(s.Name + "|" + website)
		if seen[key] {
			continue
		}
		seen[key] = true
		src := strings.TrimSpace(s.Source)
		if src == "" {
			src = "registry:reference_list"
		}
		if !strings.HasPrefix(src, "registry:") {
			src = "registry:" + src
		}
		l := NewLead(Lead{
			Company: s.Name,
			Website: website,
			City:    strings.TrimSpace(s.City),
			Email:   strings.TrimSpace(s.Email),
			Phone:   strings.TrimSpace(s.Phone),
			Source:  src,
		})
		if st := strings.TrimSpace(s.State); st != "" && l.City == "" {
			l.City = st
		}
		l.SourceStrategy = "reference_list"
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
