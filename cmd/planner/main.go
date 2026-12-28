package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sangtd05/planner/internal/planner"
	"github.com/sangtd05/planner/internal/store"
)

type config struct {
	Addr          string
	TrustedHeader string
	HtpasswdPath  string
}

func loadConfig() config {
	return config{
		Addr:          envOr("PLANNER_ADDR", ":5232"),
		TrustedHeader: os.Getenv("PLANNER_TRUSTED_HEADER"),
		HtpasswdPath:  os.Getenv("PLANNER_HTPASSWD"),
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	cfg := loadConfig()
	dbCfg, err := store.ResolveDB()
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, dbCfg)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	auth := &planner.Authenticator{
		TrustedHeader: cfg.TrustedHeader,
		HtpasswdPath:  cfg.HtpasswdPath,
	}

	mux := planner.NewMux(st, auth)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("planner listening on %s", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
