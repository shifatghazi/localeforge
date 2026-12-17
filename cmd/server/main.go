// Command server runs the LocaleForge API and review UI.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/shifatghazi/localeforge/internal/api"
	"github.com/shifatghazi/localeforge/internal/config"
	"github.com/shifatghazi/localeforge/web"
)

func main() {
	if config.Env("GIN_MODE", "") == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	svc, cleanup, err := config.Build()
	if err != nil {
		log.Fatal(err)
	}
	defer cleanup()

	// Vercel (and most PaaS hosts) tell the server which port to use via PORT.
	addr := config.Env("ADDR", "")
	if addr == "" {
		addr = ":" + config.Env("PORT", "8080")
	}
	adminPassword := config.Env("ADMIN_PASSWORD", "")
	if adminPassword == "" {
		log.Print("WARNING: ADMIN_PASSWORD is not set; anyone who can reach this server can edit data")
	}
	srv := &http.Server{
		Addr: addr,
		Handler: api.New(svc, web.Static(), api.Options{
			AdminPassword: adminPassword,
			Sandbox:       config.Env("DEMO_SANDBOX", "") == "true",
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		log.Printf("listening on %s (UI at /ui/)", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
}
