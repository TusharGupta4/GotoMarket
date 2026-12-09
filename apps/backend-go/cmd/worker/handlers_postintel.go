package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/config"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/llm"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/queue"
)

func postintelLimit(jobType string) (time.Duration, bool) {
	if jobType == postintel.JobType {
		return postintel.JobTimeout, true
	}
	return 0, false
}

// postintelHandlers registers the Phase 3 budget-gated post-collect intel job.
func postintelHandlers(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger, sh *workerShared) map[string]runner {
	queue.AllowJobType(postintel.JobType)
	deps, err := livePostintelDeps(cfg, pool, log, sh)
	if err != nil {
		log.Warn("post_collect_intel jobs will fail", "reason", err.Error())
		return map[string]runner{
			postintel.JobType: refuseJob(postintel.JobType, err.Error()),
		}
	}
	return map[string]runner{
		postintel.JobType: func(ctx context.Context, c *queue.Claim) error {
			return postintel.Handle(ctx, deps, c)
		},
	}
}

func livePostintelDeps(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger, sh *workerShared) (postintel.Deps, error) {
	if pool == nil || sh == nil {
		return postintel.Deps{}, errNoBrowser
	}
	sw, err := workerLeadweb(cfg, os.Getenv)
	if err != nil {
		return postintel.Deps{}, err
	}
	if sw.Web == nil || sw.Web.Fetch == nil {
		return postintel.Deps{}, errNoBrowser
	}
	app, reg, llmCfg := sh.app, sh.reg, sh.llmCfg
	httpc := llm.OperatorClient(cfg.EgressAllowHosts, app)
	fetcher := sw.Web.Fetch
	store := companyintel.NewPGStore(pool)
	return postintel.Deps{
		Pool: pool,
		Log:  log,
		Getenv: os.Getenv,
		BusinessContext:    postintel.BusinessContextFromProfiles(pool),
		JobBusinessContext: postintel.JobBusinessContextFromProfiles(pool),
		NewIntel: func(ws string) *companyintel.Service {
			return &companyintel.Service{
				Fetcher: fetcher,
				Store:   store,
				LLM: llm.New(llm.Options{
					Settings: app, HTTP: httpc, Usage: &llm.PgUsage{Pool: pool}, WorkspaceID: ws,
					Config: llmCfg, Registry: reg, Log: log,
				}),
			}
		},
	}, nil
}
