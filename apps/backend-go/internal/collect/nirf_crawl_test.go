package collect

import (
	"context"
	"strings"
	"testing"
)

func TestDiscoverNIRFNAACLinks(t *testing.T) {
	html := `
<a href="/iqac/nirf-2024-25.pdf">NIRF Data Template</a>
<a href="/naac/ssr.pdf">NAAC SSR</a>
<a href="/about">About</a>
<a href="https://uni.ac.in/mandatory-disclosure">Mandatory Disclosure</a>
`
	links := discoverNIRFNAACLinks(html, "https://uni.ac.in")
	if len(links) == 0 {
		t.Fatal("expected links")
	}
	joined := strings.ToLower(strings.Join(links, ","))
	if !strings.Contains(joined, "nirf") || !strings.Contains(joined, "naac") {
		t.Fatalf("links=%v", links)
	}
	// PDFs should rank first.
	if !strings.Contains(strings.ToLower(links[0]), ".pdf") {
		t.Fatalf("expected PDF first, got %v", links)
	}
}

func TestEnrichStudentStrengthFromNIRFViaFetch(t *testing.T) {
	l := &Lead{Company: "Demo University", Website: "https://uni.ac.in"}
	home := `<a href="/nirf/data.pdf">NIRF Report</a>`
	fetch := PageFetcher(func(u string) (string, bool) {
		if strings.Contains(u, "nirf/data.pdf") {
			return `Total Actual Student Strength (including part-time students)
9876
Academic Year 2023-24
`, true
		}
		return "", false
	})
	enrichStudentStrengthFromNIRF(backgroundBudget(), l, home, "https://uni.ac.in", fetch)
	ss := readStudentStrength(l)
	if ss.Status != StudentStrengthVerified || ss.Value == nil || *ss.Value != 9876 {
		t.Fatalf("ss=%+v prov=%s", ss, l.FieldProvenance)
	}
	if ss.SourceType != "nirf" {
		t.Fatalf("source_type=%q", ss.SourceType)
	}
}

func backgroundBudget() context.Context {
	return context.Background()
}
