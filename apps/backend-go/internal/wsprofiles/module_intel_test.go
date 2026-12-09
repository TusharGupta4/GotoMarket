package wsprofiles

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestPreserveBusinessModuleIntelligencePartialSave(t *testing.T) {
	existing := BusinessData{
		Products: []Product{{
			ID:   "p1",
			Name: "iCloudEMS",
			Modules: []Module{{
				ID:             "m1",
				Name:           "QBMS",
				Description:    "Question bank system",
				Capabilities:   []Fact{{Text: "Bloom mapping"}},
				ProblemsSolved: []Fact{{Text: "Manual paper setting"}},
				UseCases:       []Fact{{Text: "End-semester exams"}},
				Workflows:      []Fact{{Text: "Paper moderation"}},
				Personas:       []Fact{{Text: "Controller of Examinations"}},
				Keywords:       []string{"question bank", "CO-PO"},
			}},
		}},
	}
	exRaw, _ := json.Marshal(existing)
	// Incoming save only touches product name description — empty module facts.
	incoming := BusinessData{
		CompanyName: "Acme",
		Products: []Product{{
			ID:   "p1",
			Name: "iCloudEMS",
			Modules: []Module{{
				ID:   "m1",
				Name: "QBMS",
			}},
		}},
	}
	inRaw, _ := json.Marshal(incoming)
	outRaw, err := PreserveBusinessModuleIntelligence(inRaw, exRaw)
	if err != nil {
		t.Fatal(err)
	}
	var out BusinessData
	if err := json.Unmarshal(outRaw, &out); err != nil {
		t.Fatal(err)
	}
	m := out.Products[0].Modules[0]
	if len(m.ProblemsSolved) != 1 || m.ProblemsSolved[0].Text != "Manual paper setting" {
		t.Fatalf("problems wiped: %+v", m.ProblemsSolved)
	}
	if len(m.UseCases) != 1 || len(m.Workflows) != 1 || len(m.Personas) != 1 {
		t.Fatalf("module facts wiped: %+v", m)
	}
	if len(m.Keywords) < 2 {
		t.Fatalf("keywords wiped: %v", m.Keywords)
	}
	if out.CompanyName != "Acme" {
		t.Fatalf("company=%q", out.CompanyName)
	}
}

func TestPreserveBusinessModuleIntelligenceExplicitUpdate(t *testing.T) {
	existing := BusinessData{Products: []Product{{
		ID: "p1", Name: "P",
		Modules: []Module{{ID: "m1", Name: "M", ProblemsSolved: []Fact{{Text: "Old"}}}},
	}}}
	exRaw, _ := json.Marshal(existing)
	incoming := BusinessData{Products: []Product{{
		ID: "p1", Name: "P",
		Modules: []Module{{ID: "m1", Name: "M", ProblemsSolved: []Fact{{Text: "New problem"}}}},
	}}}
	inRaw, _ := json.Marshal(incoming)
	outRaw, err := PreserveBusinessModuleIntelligence(inRaw, exRaw)
	if err != nil {
		t.Fatal(err)
	}
	var out BusinessData
	_ = json.Unmarshal(outRaw, &out)
	if out.Products[0].Modules[0].ProblemsSolved[0].Text != "New problem" {
		t.Fatalf("explicit update lost: %+v", out.Products[0].Modules[0])
	}
}

func TestModuleScopedValueContextQBMSVsAcademics(t *testing.T) {
	biz := BusinessData{
		ValueProposition: "Helps institutions with timetable scheduling and lecture planning.",
		Products: []Product{{
			ID: "p1", Name: "iCloudEMS",
			Modules: []Module{
				{
					ID: "qbms", Name: "Question Bank Management System (QBMS)",
					Description:  "Build and govern a structured question repository.",
					Capabilities: []Fact{{Text: "Bloom's Taxonomy mapping"}, {Text: "CO and PO mapping"}},
				},
				{
					ID: "acad", Name: "01. Academics Management",
					Description:  "Academic year, semester and timetable scheduling.",
					Capabilities: []Fact{{Text: "Timetable scheduling"}, {Text: "Lecture planning"}},
				},
			},
		}},
	}
	qbms := BuildModuleResearchContext(biz, "p1", "qbms")
	acad := BuildModuleResearchContext(biz, "p1", "acad")
	if !strings.Contains(qbms.ValueContext, "question repository") {
		t.Fatalf("QBMS context=%q", qbms.ValueContext)
	}
	if strings.Contains(strings.ToLower(qbms.ValueContext), "timetable") {
		t.Fatalf("QBMS must not inherit Academics VP: %q", qbms.ValueContext)
	}
	if !strings.Contains(strings.ToLower(acad.ValueContext), "timetable") {
		t.Fatalf("Academics context=%q", acad.ValueContext)
	}
	vc := ModuleScopedValueContext(mustProduct(biz, "p1"), mustModule(biz, "p1", "qbms"), biz.ValueProposition)
	if strings.Contains(strings.ToLower(vc), "timetable") {
		t.Fatalf("profile VP polluted: %s", vc)
	}
}

func mustProduct(biz BusinessData, id string) Product {
	for _, p := range biz.Products {
		if p.ID == id {
			return p
		}
	}
	return Product{}
}

func mustModule(biz BusinessData, pid, mid string) Module {
	for _, p := range biz.Products {
		if p.ID != pid {
			continue
		}
		for _, m := range p.Modules {
			if m.ID == mid {
				return m
			}
		}
	}
	return Module{}
}

func TestApplyProductModuleContextDistinctModules(t *testing.T) {
	biz := BusinessData{
		ValueProposition: "Company-level timetable scheduling VP",
		Products: []Product{{
			ID: "p1", Name: "Suite",
			Modules: []Module{
				{ID: "qbms", Name: "QBMS", Description: "Question banks", Capabilities: []Fact{{Text: "Paper generation"}}, Personas: []Fact{{Text: "CoE"}}},
				{ID: "acad", Name: "Academics", Description: "Timetable scheduling", Capabilities: []Fact{{Text: "Lecture planning"}}},
			},
		}},
	}
	apply := func(mod string) string {
		p := &searchprofile.SearchProfile{}
		ApplyProductModuleContext(p, biz, "p1", mod)
		return p.ValueProposition + " | " + strings.Join(p.HardRequirements.SoftPreferences, ";")
	}
	qb := apply("qbms")
	ac := apply("acad")
	if strings.Contains(strings.ToLower(qb), "timetable scheduling") && !strings.Contains(qb, "Question banks") {
		t.Fatalf("QBMS context wrong: %s", qb)
	}
	if !strings.Contains(qb, "persona: CoE") || !strings.Contains(qb, "capability: Paper generation") {
		t.Fatalf("QBMS research soft prefs missing: %s", qb)
	}
	if !strings.Contains(ac, "Timetable") {
		t.Fatalf("Academics context wrong: %s", ac)
	}
}
