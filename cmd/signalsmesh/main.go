// Command signalsmesh runs the SignalsMesh server.
package main

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/K0I05/signalsmesh/internal/ai"
	"github.com/K0I05/signalsmesh/internal/api"
	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/config"
	"github.com/K0I05/signalsmesh/internal/egress"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/live"
	"github.com/K0I05/signalsmesh/internal/lns"
	"github.com/K0I05/signalsmesh/internal/lorawan"
	"github.com/K0I05/signalsmesh/internal/mqtt"
	"github.com/K0I05/signalsmesh/internal/nexrad"
	"github.com/K0I05/signalsmesh/internal/outbound"
	"github.com/K0I05/signalsmesh/internal/secrets"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/terrain"
	"github.com/K0I05/signalsmesh/internal/tlscert"
	"github.com/K0I05/signalsmesh/internal/tracker"
	"github.com/K0I05/signalsmesh/internal/wxalert"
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
	sealer, err := auth.NewSealer(cfg.SecretKey)
	if err != nil {
		return err
	}
	if !sealer.Enabled() {
		slog.Warn("SIGNALSMESH_SECRET_KEY is not set: workspace secrets are off and 2FA keys are stored unencrypted")
	}
	var sso []api.SSOProvider
	if cfg.OIDCFile != "" {
		b, err := os.ReadFile(cfg.OIDCFile)
		if err != nil {
			return fmt.Errorf("SIGNALSMESH_OIDC_FILE: %w", err)
		}
		cfg.OIDC = string(b)
	}
	if strings.TrimSpace(cfg.OIDC) != "" {
		if err := json.Unmarshal([]byte(cfg.OIDC), &sso); err != nil {
			return fmt.Errorf("SIGNALSMESH_OIDC is not a JSON array of providers: %w", err)
		}
	}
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
		return bootstrapAdmin(ctx, db, cfg.AdminEmail, cfg.AdminPassword)
	}); err != nil {
		return err
	}
	if cfg.MQTTAddr == "off" {
		cfg.MQTTAddr = ""
	}
	var mqttTLS *tls.Config
	if (cfg.MQTTCert == "") != (cfg.MQTTKey == "") {
		return errors.New("SIGNALSMESH_MQTT_TLS_CERT and SIGNALSMESH_MQTT_TLS_KEY go together")
	}
	if cfg.MQTTCert != "" {
		if mqttTLS, err = tlscert.Config(cfg.MQTTCert, cfg.MQTTKey); err != nil {
			return fmt.Errorf("SIGNALSMESH_MQTT_TLS_CERT: %w", err)
		}
	}
	if cfg.MQTTCert == "" || cfg.MQTTTLSAddr == "off" {
		cfg.MQTTTLSAddr = ""
	}
	var mqttInfo *api.MQTTInfo
	if cfg.MQTTAddr != "" || cfg.MQTTTLSAddr != "" {
		mqttInfo = &api.MQTTInfo{Addr: cfg.MQTTAddr, TLSAddr: cfg.MQTTTLSAddr}
		broker, err := mqtt.StartTLS(cfg.MQTTAddr, cfg.MQTTTLSAddr, mqttTLS, db)
		if err != nil {
			return err
		}
		defer broker.Close()
		slog.Info("mqtt broker listening", "addr", cfg.MQTTAddr, "encrypted", cfg.MQTTTLSAddr, "topic", mqtt.StreamsTopic)
		if cfg.MQTTAddr != "" {
			slog.Warn("mqtt without encryption is on: device tokens can be read on the network; see \"Running it safely\" in the README")
		}
	}

	var trackers *api.TrackerInfo
	if cfg.TrackerAddr == "off" {
		cfg.TrackerAddr = ""
	}
	if cfg.TrackerTLSAddr == "off" {
		cfg.TrackerTLSAddr = ""
	}
	if cfg.TrackerTLSAddr != "" && mqttTLS == nil {
		return errors.New("SIGNALSMESH_TRACKER_TLS_ADDR needs a certificate: SIGNALSMESH_MQTT_TLS_CERT and SIGNALSMESH_MQTT_TLS_KEY")
	}
	if cfg.TrackerAddr != "" || cfg.TrackerTLSAddr != "" {
		srv, err := tracker.Listen(cfg.TrackerAddr, cfg.TrackerTLSAddr, mqttTLS, db, slog.Default())
		if err != nil {
			return fmt.Errorf("trackers: %w", err)
		}
		defer srv.Close()
		trackers = &api.TrackerInfo{Addr: cfg.TrackerAddr, TLSAddr: cfg.TrackerTLSAddr}
		slog.Info("listening for trackers of vehicles", "addr", cfg.TrackerAddr, "encrypted", cfg.TrackerTLSAddr)
		slog.Warn("trackers sign in with their IMEI alone, which is no secret; see \"Vehicles\" in the README")
	}

	var lora *api.LoRaWANInfo
	if cfg.LoRaWANAddr != "" && cfg.LoRaWANAddr != "off" {
		region, err := lorawan.RegionByName(cfg.LoRaWANRegion)
		if err != nil {
			return err
		}
		nid, err := hex.DecodeString(cfg.LoRaWANNetID)
		if err != nil || len(nid) != 3 {
			return errors.New("SIGNALSMESH_LORAWAN_NETID is 6 hex digits")
		}
		if !sealer.Enabled() {
			return errors.New("the LoRaWAN server needs SIGNALSMESH_SECRET_KEY to keep device keys encrypted")
		}
		ns := &lorawan.Server{Region: region, NetID: [3]byte(nid), Log: slog.Default(), SubBand: cfg.LoRaWANSubBand,
			Backend: &lns.Backend{DB: db, Sealer: sealer, Log: slog.Default()}}
		if err := ns.Listen(cfg.LoRaWANAddr); err != nil {
			return fmt.Errorf("lorawan: %w", err)
		}
		defer ns.Close()
		lora = &api.LoRaWANInfo{Region: region.Name, Addr: cfg.LoRaWANAddr, Station: ns.StationHandler("/lns")}
		slog.Info("lorawan network server listening", "addr", cfg.LoRaWANAddr, "region", region.Name)
	}

	eng := engine.New(db)
	eng.Secrets = &secrets.Vault{DB: db, Sealer: sealer}
	eng.AI = &ai.Client{Secrets: eng.Secrets, Key: cfg.AIKey, Model: cfg.AIModel, BaseURL: cfg.AIBaseURL}
	eng.KeepImages = cfg.KeepImages
	eng.KeepSignals = cfg.KeepSignals
	eng.MailPerHour = cfg.MailPerHour
	hooks := egress.Client(15*time.Second, cfg.PrivateHooks)
	eng.HTTP, eng.Notify = hooks, &engine.DefaultNotifier{Client: hooks}
	if cfg.WeatherURL != "off" {
		eng.Weather = &geomet.Client{HTTP: &http.Client{Timeout: 30 * time.Second}, URL: cfg.WeatherURL}
		if cfg.NexradURL != "off" {
			eng.Nexrad = &nexrad.Client{HTTP: &http.Client{Timeout: 30 * time.Second}, URL: cfg.NexradURL}
		}
	}
	if cfg.WeatherAlerts {
		eng.Alerts = &wxalert.Client{HTTP: &http.Client{Timeout: 30 * time.Second}, CanadaURL: cfg.ECCCAlertsURL, USURL: cfg.NWSAlertsURL}
	}
	if cfg.TerrainURL != "off" {
		eng.Terrain = terrain.New()
		eng.Terrain.URL = cfg.TerrainURL
	}
	if cfg.StationFeeds {
		eng.Feeds = &feeds.Client{HTTP: &http.Client{Timeout: 30 * time.Second}}
	}
	eng.Version = api.Version
	engineDone := make(chan struct{})
	go func() { eng.Run(ctx, cfg.EngineEvery); close(engineDone) }()
	// Let it hand its work to the other servers before the database closes.
	defer func() {
		stop()
		select {
		case <-engineDone:
		case <-time.After(10 * time.Second):
		}
	}()
	go (&outbound.Dispatcher{DB: db, Secrets: eng.Secrets, HTTP: hooks}).Run(ctx, 2*time.Second)
	slog.Info("flow and alarm engine started", "every", cfg.EngineEvery)

	if cfg.MapTiles == "off" {
		cfg.MapTiles, cfg.MapAttribution = "", ""
	}
	ui := web.Dist()
	if ui == nil {
		slog.Warn("web app not built; serving API only (run `make web`)")
	}
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: api.NewWithOptions(db, eng, ui, api.Options{
		Sealer: sealer, SessionTTL: cfg.SessionTTL, PublicURL: cfg.PublicURL, SSO: sso,
		AIKey: cfg.AIKey, AIModel: cfg.AIModel, AIBaseURL: cfg.AIBaseURL, LoRaWAN: lora, Trackers: trackers, MQTT: mqttInfo,
		MapTiles: cfg.MapTiles, MapAttribution: cfg.MapAttribution,
		FrameAncestors: cfg.FrameAncestors,
		Live:           live.Start(ctx, db.Pool()),
	}), ReadHeaderTimeout: 10 * time.Second}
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
// prints a one-time API token to the log. A password, if given, lets the
// admin sign in to the web app with email and password too.
func bootstrapAdmin(ctx context.Context, db *store.Store, email, password string) error {
	n, err := db.CountUsers(ctx)
	if err != nil || n > 0 {
		return err
	}
	// Before the account exists: with one, the next start would not come here again,
	// and nobody could sign in.
	var hash string
	if password != "" {
		if err := auth.CheckPasswordRules(password); err != nil {
			return fmt.Errorf("SIGNALSMESH_ADMIN_PASSWORD: %w", err)
		}
		if hash, err = auth.HashPassword(password); err != nil {
			return err
		}
	}
	u, err := db.CreateUser(ctx, store.User{Email: email, Name: "Administrator", IsAdmin: true})
	if err != nil {
		return err
	}
	if hash != "" {
		if err := db.SetPassword(ctx, u.ID, hash); err != nil {
			return err
		}
	}
	token, err := db.CreateAPIToken(ctx, u.ID, "bootstrap")
	if err != nil {
		return err
	}
	slog.Warn("created the first admin; save this API token now, it is not shown again",
		"email", u.Email, "token", token)
	return nil
}
