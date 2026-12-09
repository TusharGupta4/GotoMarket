// Command postintel-reprocess enqueues a one-shot post_collect_intel job for an
// already-finished collection without re-running discovery.
//
// Example (investor job 8c8648f55c884b9cb2c4df00fcb25de9):
//
//	DATABASE_URL=... go run ./cmd/postintel-reprocess \
//	  -workspace <workspace_id> \
//	  -job 8c8648f55c884b9cb2c4df00fcb25de9 \
//	  -track investor
//
// This uses the investor enrichment path (AnalyzeInvestor → investor_intelligence:v1).
// Existing company_intelligence / enrichment_cache rows are not deleted; investor
// cache misses reuse cached company crawl grounding when available.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
)

func main() {
	ws := flag.String("workspace", "", "workspace_id (required)")
	job := flag.String("job", "", "collection_job_id (required)")
	track := flag.String("track", "investor", "customer|investor")
	topK := flag.Int("topk", 0, "optional top-K override (0 = env/default)")
	flag.Parse()
	if *ws == "" || *job == "" {
		flag.Usage()
		os.Exit(2)
	}
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	defer pool.Close()

	id, err := postintel.EnqueueReprocess(ctx, pool, *ws, *job, *track, *topK)
	if err != nil {
		log.Fatalf("enqueue: %v", err)
	}
	fmt.Printf("enqueued post_collect_intel id=%d workspace=%s collection_job=%s track=%s\n",
		id, *ws, *job, postintel.NormalizeTrack(*track))
}
