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
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/mqtt"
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
	// Several replicas may start together; one migrates while the others wait.
	if err := db.Exclusive(ctx, func() error {
		if err := db.Migrate(ctx); err != nil {
			return err
		}
		return bootstrapAdmin(ctx, db, cfg.AdminEmail)
	}); err != nil {
		return err
	}
	if cfg.MQTTAddr != "off" {
		broker, err := mqtt.Start(cfg.MQTTAddr, db)
		if err != nil {
			return err
		}
		defer broker.Close()
		slog.Info("mqtt broker listening", "addr", cfg.MQTTAddr, "topic", mqtt.StreamsTopic)
	}

	eng := engine.New(db)
	go eng.Run(ctx, cfg.EngineEvery)
	slog.Info("flow and alarm engine started", "every", cfg.EngineEvery)

	ui := web.Dist()
	if ui == nil {
		slog.Warn("web app not built; serving API only (run `make web`)")
	}
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: api.New(db, eng, ui), ReadHeaderTimeout: 10 * time.Second}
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

// bootstrapAdmin creates the first install admin on an empty database and
// prints a one-time API token to the log.
func bootstrapAdmin(ctx context.Context, db *store.Store, email string) error {
	n, err := db.CountUsers(ctx)
	if err != nil || n > 0 {
		return err
	}
	u, err := db.CreateUser(ctx, store.User{Email: email, Name: "Administrator", IsAdmin: true})
	if err != nil {
		return err
	}
	token, err := db.CreateAPIToken(ctx, u.ID, "bootstrap")
	if err != nil {
		return err
	}
	slog.Warn("created the first admin; save this API token now, it is not shown again",
		"email", u.Email, "token", token)
	return nil
}
