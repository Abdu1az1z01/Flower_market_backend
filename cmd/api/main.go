// Command api runs the Florist marketplace REST API (one shared Go backend, SAD §3).
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Abdu1az1z01/flower_market_backend/internal/app"
	"github.com/Abdu1az1z01/flower_market_backend/internal/config"
	"github.com/Abdu1az1z01/flower_market_backend/internal/seed"
)

func main() {
	cfg := config.Load()
	log := app.NewLogger(cfg.Env)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := app.OpenStore(ctx, cfg, log)
	if err != nil {
		log.Error("storage", "err", err)
		os.Exit(1)
	}
	a, err := app.Build(cfg, log, st)
	if err != nil {
		log.Error("startup", "err", err)
		os.Exit(1)
	}
	if cfg.SeedDemo {
		if err := seed.Demo(ctx, a.Svc); err != nil {
			log.Error("demo seed failed", "err", err)
		}
	}
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: a.Server.Handler(), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 60 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		log.Info("listening", "addr", cfg.HTTPAddr, "docs", cfg.PublicURL+"/docs", "store", cfg.Store, "dev_routes", cfg.EnableDevRoutes)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server", "err", err)
			stop()
		}
	}()
	<-ctx.Done()
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	_ = st.Close(sctx)
	log.Info("stopped")
}
