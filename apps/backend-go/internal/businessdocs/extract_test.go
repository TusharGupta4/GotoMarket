package businessdocs

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

func TestMergeProductsByNameAndProvenance(t *testing.T) {
	dst := wsprofiles.BusinessData{
		Products: []wsprofiles.Product{{
			ID:   "p1",
			Name: "Academics Management",
			Capabilities: []wsprofiles.Fact{{
				Text: "Attendance",
				Provenance: wsprofiles.FactProvenance{Source: wsprofiles.ProvenanceUserEntered},
			}},
		}},
	}
	incoming := []wsprofiles.Product{{
		Name: "Academics Management",
		Capabilities: []wsprofiles.Fact{{
			Text: "Timetable",
			Provenance: wsprofiles.FactProvenance{
				Source:   wsprofiles.ProvenanceDocExtracted,
				DocID:    "d1",
				Filename: "brochure.txt",
			},
		}},
		Modules: []wsprofiles.Module{{
			ID:   "m1",
			Name: "Exams",
			Docs: []wsprofiles.DocRef{{DocID: "d1", Filename: "brochure.txt"}},
		}},
		Docs: []wsprofiles.DocRef{{DocID: "d1", Filename: "brochure.txt"}},
	}}
	MergeProducts(&dst, incoming)
	if len(dst.Products) != 1 {
		t.Fatalf("products=%d", len(dst.Products))
	}
	p := dst.Products[0]
	if len(p.Capabilities) != 2 {
		t.Fatalf("capabilities=%d", len(p.Capabilities))
	}
	if len(p.Modules) != 1 || p.Modules[0].Name != "Exams" {
		t.Fatalf("modules=%+v", p.Modules)
	}
	if dst.FieldProvenance["products"].Source != wsprofiles.ProvenanceMerged {
		t.Fatalf("provenance=%+v", dst.FieldProvenance)
	}
}

func TestHeuristicProducts(t *testing.T) {
	ps := heuristicProducts("We sell an academics management module for universities.", UploadMeta{}, "academics.txt", "doc-1", "")
	if len(ps) != 1 || ps[0].Docs[0].DocID != "doc-1" {
		t.Fatalf("%+v", ps)
	}
	if ps[0].Capabilities[0].Provenance.Source != wsprofiles.ProvenanceDocExtracted {
		t.Fatalf("prov=%+v", ps[0].Capabilities[0].Provenance)
	}
}

func TestExtractProductsChunkedAndDeduplicated(t *testing.T) {
	oldChunk := MaxExtractChunkChars
	oldOverlap := ExtractChunkOverlap
	MaxExtractChunkChars = 120
	ExtractChunkOverlap = 20
	defer func() {
		MaxExtractChunkChars = oldChunk
		ExtractChunkOverlap = oldOverlap
	}()

	longText := strings.Join([]string{
		"iCloudEMS Product Catalogue for Universities.",
		"Module 01: Academics Management - Curriculum and timetable planning [Basic, Advanced].",
		"Module 02: Examination Management - Grading, transcripts, and result processing [Advanced].",
		"Module 03: Fee Management - Billing, receipts, and scholarship tracking [Basic, Advanced].",
	}, "\n")

	calls := 0
	var seenPrompts []string
	mockLLM := func(_ context.Context, prompt, _ string, maxTokens int) (map[string]any, error) {
		calls++
		seenPrompts = append(seenPrompts, prompt)
		if maxTokens < 2000 {
			t.Fatalf("expected larger per-chunk token budget, got %d", maxTokens)
		}
		if calls == 1 {
			return map[string]any{
				"products": []any{
					map[string]any{
						"name":            "iCloudEMS",
						"description":     "Institutional management suite.",
						"capabilities":    []any{"Centralized academic workflows"},
						"problems_solved": []any{"Manual timetable scheduling"},
						"use_cases":       []any{"University academic operations"},
						"workflows":       []any{"Course allocation"},
						"personas":        []any{"Registrar"},
						"modules": []any{
							map[string]any{
								"name":         "Academics Management",
								"description":  "Basic & Advanced package coverage.",
								"capabilities": []any{"Curriculum management"},
							},
						},
					},
				},
			}, nil
		}
		// Subsequent chunk repeats Academics Management and adds Examination Management.
		return map[string]any{
			"products": []any{
				map[string]any{
					"name": "iCloudEMS",
					"modules": []any{
						map[string]any{
							"name":         "Academics Management",
							"description":  "Basic & Advanced package coverage.",
							"capabilities": []any{"Curriculum management", "Timetable scheduling"},
						},
						map[string]any{
							"name":         "Examination Management",
							"description":  "Advanced package module.",
							"capabilities": []any{"Grading and transcripts"},
						},
					},
				},
			},
		}, nil
	}

	products, err := ExtractProductsFromText(t.Context(), mockLLM, longText, "business_document:cat.pdf", UploadMeta{}, "cat.pdf", "doc-42", "")
	if err != nil {
		t.Fatalf("ExtractProductsFromText: %v", err)
	}
	if calls < 2 {
		t.Fatalf("expected multiple chunks, got %d call(s)", calls)
	}
	if !strings.Contains(seenPrompts[1], "Known product(s) from earlier sections: iCloudEMS") {
		t.Fatalf("chunk 2 missing product continuity hint: %s", seenPrompts[1])
	}
	if len(products) != 1 || products[0].Name != "iCloudEMS" {
		t.Fatalf("unexpected products: %+v", products)
	}
	p := products[0]
	if len(p.Modules) != 2 {
		t.Fatalf("expected 2 deduplicated modules, got %d: %+v", len(p.Modules), p.Modules)
	}
	if len(p.Modules[0].Capabilities) != 2 {
		t.Fatalf("expected merged capabilities on Academics Management, got %+v", p.Modules[0].Capabilities)
	}
	if len(p.Docs) != 1 || p.Docs[0].DocID != "doc-42" || p.Modules[1].Docs[0].DocID != "doc-42" {
		t.Fatalf("doc provenance lost: product=%+v mod=%+v", p.Docs, p.Modules[1].Docs)
	}
	if len(p.ProblemsSolved) != 1 || len(p.UseCases) != 1 || len(p.Workflows) != 1 || len(p.Personas) != 1 {
		t.Fatalf("expected product metadata fields preserved: %+v", p)
	}
}

func TestExtractProductsMalformedOrTruncatedLLMError(t *testing.T) {
	errLLM := func(_ context.Context, _, _ string, _ int) (map[string]any, error) {
		return nil, errors.New("invalid JSON: truncated output")
	}
	if _, err := ExtractProductsFromText(t.Context(), errLLM, "Academics Management", "doc", UploadMeta{}, "a.pdf", "d1", ""); !errors.Is(err, ErrInvalidExtraction) {
		t.Fatalf("expected ErrInvalidExtraction on LLM error, got %v", err)
	}

	badShapeLLM := func(_ context.Context, _, _ string, _ int) (map[string]any, error) {
		return map[string]any{"unexpected": "shape"}, nil
	}
	if _, err := ExtractProductsFromText(t.Context(), badShapeLLM, "Academics Management", "doc", UploadMeta{}, "a.pdf", "d1", ""); !errors.Is(err, ErrInvalidExtraction) {
		t.Fatalf("expected ErrInvalidExtraction on malformed payload, got %v", err)
	}
}
