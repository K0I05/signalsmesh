// Command signalsmesh runs the SignalsMesh server.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/K0I05/signalsmesh/internal/api"
	"github.com/K0I05/signalsmesh/internal/config"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("signalsmesh stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg := config.FromEnv()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		return err
	}

	ui := web.Dist()
	if ui == nil {
		slog.Warn("web app not built; serving API only (run `make web`)")
	}
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: api.New(db, ui), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	slog.Info("signalsmesh listening", "addr", cfg.HTTPAddr, "version", api.Version)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
