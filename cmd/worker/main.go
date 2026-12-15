// Command worker pre-translates new strings in the background so reviewers
// open the table to suggestions instead of blanks.
//
//	WORKER_PROJECT   project to process (default "ui")
//	WORKER_LOCALES   comma-separated target locales (default "de-DE,fr-FR")
//	WORKER_BATCH     strings per locale per cycle (default 25)
//	WORKER_INTERVAL  pause between cycles (default 30s)
package main

import (
	"context"
	"log"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/shifatghazi/localeforge/internal/config"
)

func main() {
	svc, cleanup, err := config.Build()
	if err != nil {
		log.Fatal(err)
	}
	defer cleanup()

	project := config.Env("WORKER_PROJECT", "ui")
	locales := strings.Split(config.Env("WORKER_LOCALES", "de-DE,fr-FR"), ",")
	batch := config.EnvInt("WORKER_BATCH", 25)
	interval, err := time.ParseDuration(config.Env("WORKER_INTERVAL", "30s"))
	if err != nil {
		log.Fatalf("WORKER_INTERVAL: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Printf("worker: project=%s locales=%v batch=%d every %s", project, locales, batch, interval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for _, loc := range locales {
			loc = strings.TrimSpace(loc)
			if loc == "" {
				continue
			}
			res, err := svc.Pretranslate(ctx, project, loc, batch)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("worker: %s: %v", loc, err)
				continue
			}
			if res.Attempted > 0 {
				log.Printf("worker: %s: %d attempted, %d clean, %d need review, %d errors",
					loc, res.Attempted, res.Clean, res.NeedsWork, len(res.Errors))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
