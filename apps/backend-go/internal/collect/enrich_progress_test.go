package collect

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestEnrichFromWebsitesEmitsBatchProgress(t *testing.T) {
	leads := []*Lead{
		{Company: "AlreadyComplete", Website: "https://done.example", Email: "hi@done.example", Phone: "+91 98765 43210"},
	}
	pages := map[string]*string{}
	html := `<html><body>Contact hello@site.example</body></html>`
	for i := 1; i <= 7; i++ {
		site := "https://co" + string(rune('0'+i)) + ".example"
		leads = append(leads, &Lead{Company: "Co" + string(rune('0'+i)), Website: site})
		h := html
		pages[site] = &h
	}
	w := &fakeWeb{w: world{Pages: pages}}

	var mu sync.Mutex
	var got []WebsiteEnrichProgress
	EnrichFromWebsites(context.Background(), w, leads, 3, func(p WebsiteEnrichProgress) {
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
	})

	want := []WebsiteEnrichProgress{
		{Completed: 3, Total: 7, Batch: 1, TotalBatches: 3},
		{Completed: 6, Total: 7, Batch: 2, TotalBatches: 3},
		{Completed: 7, Total: 7, Batch: 3, TotalBatches: 3},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d progress updates %+v, want %+v", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("progress[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestEnrichFromWebsitesRespectsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	leads := []*Lead{
		{Company: "A", Website: "https://a.example"},
		{Company: "B", Website: "https://b.example"},
		{Company: "C", Website: "https://c.example"},
	}
	w := &fakeWeb{w: world{Pages: map[string]*string{}}}
	var callbacks int
	EnrichFromWebsites(ctx, w, leads, 1, func(p WebsiteEnrichProgress) {
		callbacks++
		if p.Batch == 1 {
			cancel()
		}
	})
	if callbacks != 1 {
		t.Fatalf("expected enrichment loop to stop after batch 1 cancel, got %d callbacks", callbacks)
	}
}

func TestEnrichStageEmitsPerBatchProgressEvents(t *testing.T) {
	pages := map[string]*string{}
	var scored []*Lead
	for i := 1; i <= 7; i++ {
		site := "https://batch" + string(rune('0'+i)) + ".example"
		scored = append(scored, &Lead{Company: "BatchCo" + string(rune('0'+i)), Website: site})
		h := `<html><body>info@batch.example</body></html>`
		pages[site] = &h
	}
	em := &fakeEmitter{}
	j := &job{
		r: &Runner{
			Web:   &fakeWeb{w: world{Pages: pages}},
			Sleep: func(context.Context, time.Duration) error { return nil },
		},
		id:     "job-enrich-progress",
		ws:     "ws1",
		ledger: newFakeLedger(0),
		em:     em,
	}

	if _, err := j.enrichStage(context.Background(), scored); err != nil {
		t.Fatalf("enrichStage failed: %v", err)
	}

	var batchEvents []map[string]any
	for _, ev := range em.events {
		if ev["stage"] == "enrich" && ev["batch"] != nil {
			batchEvents = append(batchEvents, ev)
		}
	}
	if len(batchEvents) != 2 {
		t.Fatalf("expected 2 batch progress events for 7 leads (batchSize=5), got %d: %+v", len(batchEvents), em.events)
	}
	if batchEvents[0]["completed"] != float64(5) || batchEvents[0]["total"] != float64(7) || batchEvents[0]["batch"] != float64(1) {
		t.Fatalf("unexpected batch 1 payload: %+v", batchEvents[0])
	}
	if batchEvents[1]["completed"] != float64(7) || batchEvents[1]["total"] != float64(7) || batchEvents[1]["batch"] != float64(2) {
		t.Fatalf("unexpected batch 2 payload: %+v", batchEvents[1])
	}
}
