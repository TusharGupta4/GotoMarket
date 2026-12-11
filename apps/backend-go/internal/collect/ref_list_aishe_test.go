package collect

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestIngestAISHEStyleCSVPreservesStateDistrictExternalID(t *testing.T) {
	csv := `AISHE Code,Institution Name,Institution Type,State,District,Website,Parent University
U-0123,University of Mumbai,State University,Maharashtra,Mumbai City,https://mu.ac.in,
C-44556,ABC Affiliated College,Affiliated College,Maharashtra,Thane,https://abc-college.ac.in,University of Mumbai
`
	leads, err := IngestReferenceListCSV(strings.NewReader(csv), RefListOptions{
		Source:    "aishe",
		Track:     "customer",
		HasHeader: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(leads) != 2 {
		t.Fatalf("got %d leads", len(leads))
	}
	u := leads[0]
	if u.Company != "University of Mumbai" {
		t.Fatalf("company=%q", u.Company)
	}
	if u.State != "Maharashtra" {
		t.Fatalf("state=%q want Maharashtra (must not overwrite City/Description)", u.State)
	}
	if u.City != "Mumbai City" {
		t.Fatalf("city/district=%q", u.City)
	}
	if u.Description != "" {
		t.Fatalf("description should stay empty, got %q", u.Description)
	}
	if u.Source != "registry:aishe" {
		t.Fatalf("source=%q", u.Source)
	}
	meta := StatutoryMetaFromLead(u)
	if meta.ExternalID != "U-0123" || meta.ExternalSource != "aishe" {
		t.Fatalf("meta=%+v", meta)
	}
	if meta.InstitutionType != "State University" {
		t.Fatalf("institution_type=%q", meta.InstitutionType)
	}
	if meta.RawSourceName != "University of Mumbai" {
		t.Fatalf("raw_source_name=%q", meta.RawSourceName)
	}

	college := leads[1]
	cmeta := StatutoryMetaFromLead(college)
	if cmeta.ExternalID != "C-44556" {
		t.Fatalf("college external_id=%q", cmeta.ExternalID)
	}
	if cmeta.ParentUniversity != "University of Mumbai" {
		t.Fatalf("parent=%q", cmeta.ParentUniversity)
	}
	if college.State != "Maharashtra" || college.City != "Thane" {
		t.Fatalf("college geo state=%q city=%q", college.State, college.City)
	}
}

func TestIngestReferenceListCSVKeepsStateWhenCityPresent(t *testing.T) {
	csv := `Institution Name,Website,City,State
University of Mumbai,https://mu.ac.in,Mumbai,Maharashtra
`
	leads, err := IngestReferenceListCSV(strings.NewReader(csv), RefListOptions{
		Source: "ugc_list", Track: "customer", HasHeader: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if leads[0].City != "Mumbai" || leads[0].State != "Maharashtra" {
		t.Fatalf("city=%q state=%q", leads[0].City, leads[0].State)
	}
	if leads[0].Description != "" {
		t.Fatalf("state must not land in Description, got %q", leads[0].Description)
	}
}

func TestIngestAISHEXLSXFirstSheet(t *testing.T) {
	xlsx := minimalXLSX([][]string{
		{"AISHE Code", "Institution Name", "Institution Type", "State", "District", "Website", "Parent University"},
		{"U-0999", "Test State University", "State University", "Karnataka", "Bengaluru", "https://testuni.ac.in", ""},
	})
	leads, err := IngestReferenceListXLSX(bytes.NewReader(xlsx), RefListOptions{
		Source: "aishe", Track: "customer", HasHeader: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(leads) != 1 {
		t.Fatalf("got %d", len(leads))
	}
	if leads[0].Company != "Test State University" || leads[0].State != "Karnataka" {
		t.Fatalf("%+v", leads[0])
	}
	meta := StatutoryMetaFromLead(leads[0])
	if meta.ExternalID != "U-0999" || meta.ExternalSource != "aishe" {
		t.Fatalf("meta=%+v", meta)
	}
}

func TestLeadGetExposesStatutoryProvenance(t *testing.T) {
	l := NewLead(Lead{Company: "X College", Website: "https://x.ac.in", Source: "registry:aishe"})
	stampStatutoryRegistryProvenance(l, StatutoryRegistryMeta{
		ExternalID: "C-1", ExternalSource: "aishe", ParentUniversity: "Parent U", RawSourceName: "X College",
	})
	if v, ok := l.Get("external_id"); !ok || v != "C-1" {
		t.Fatalf("external_id=%v ok=%v", v, ok)
	}
	if v, ok := l.Get("parent_university"); !ok || v != "Parent U" {
		t.Fatalf("parent=%v ok=%v", v, ok)
	}
	raw, _ := json.Marshal(parseFieldProvenance(l.FieldProvenance))
	if !strings.Contains(string(raw), `"external_source":"aishe"`) {
		t.Fatalf("provenance=%s", raw)
	}
}

func TestAffiliatedCollegeSeedKeepsDistinctIdentityFromParent(t *testing.T) {
	seeds := []ReferenceListSeed{
		{Name: "University of Mumbai", Website: "https://mu.ac.in", City: "Mumbai", State: "Maharashtra", ExternalID: "U-0123", ExternalSource: "aishe", InstitutionType: "State University"},
		{Name: "ABC Affiliated College", Website: "https://abc-college.ac.in", City: "Thane", State: "Maharashtra", ExternalID: "C-44556", ExternalSource: "aishe", InstitutionType: "Affiliated College", ParentUniversity: "University of Mumbai"},
	}
	leads := LeadsFromReferenceListSeeds(seeds)
	if len(leads) != 2 {
		t.Fatalf("got %d", len(leads))
	}
	if leads[0].Company == leads[1].Company {
		t.Fatal("parent and affiliate must remain distinct lead identities")
	}
	if StatutoryMetaFromLead(leads[1]).ParentUniversity != "University of Mumbai" {
		t.Fatal("affiliate must retain parent_university provenance")
	}
	if leads[1].Website == leads[0].Website {
		t.Fatal("affiliate must keep its own website")
	}
}

// minimalXLSX builds a tiny OOXML workbook with shared strings for tests (stdlib only).
func minimalXLSX(rows [][]string) []byte {
	var shared []string
	idx := map[string]int{}
	share := func(s string) int {
		if i, ok := idx[s]; ok {
			return i
		}
		i := len(shared)
		shared = append(shared, s)
		idx[s] = i
		return i
	}
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for r, row := range rows {
		sheet.WriteString(`<row r="` + itoa(r+1) + `">`)
		for c, val := range row {
			ref := colName(c) + itoa(r+1)
			si := share(val)
			sheet.WriteString(`<c r="` + ref + `" t="s"><v>` + itoa(si) + `</v></c>`)
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)

	var sst strings.Builder
	sst.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sst.WriteString(`<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="` + itoa(len(shared)) + `" uniqueCount="` + itoa(len(shared)) + `">`)
	for _, s := range shared {
		sst.WriteString(`<si><t>` + xmlEscape(s) + `</t></si>`)
	}
	sst.WriteString(`</sst>`)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			panic(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			panic(err)
		}
	}
	add("[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`)
	add("xl/sharedStrings.xml", sst.String())
	add("xl/worksheets/sheet1.xml", sheet.String())
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func colName(i int) string {
	// 0 -> A
	s := ""
	for i >= 0 {
		s = string(rune('A'+i%26)) + s
		i = i/26 - 1
	}
	return s
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}
