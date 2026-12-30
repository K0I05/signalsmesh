// Package config reads server settings from the environment.
package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds runtime settings.
type Config struct {
	HTTPAddr    string        // SIGNALSMESH_HTTP_ADDR, default ":8080"
	MQTTAddr    string        // SIGNALSMESH_MQTT_ADDR, default ":1883"; "off" for none without encryption
	MQTTTLSAddr string        // SIGNALSMESH_MQTT_TLS_ADDR, default ":8883"; used when a certificate is set
	MQTTCert    string        // SIGNALSMESH_MQTT_TLS_CERT, PEM file with the certificate and its chain
	MQTTKey     string        // SIGNALSMESH_MQTT_TLS_KEY, PEM file with its key
	DatabaseURL string        // SIGNALSMESH_DATABASE_URL
	AdminEmail  string        // SIGNALSMESH_ADMIN_EMAIL, the first admin created on an empty install
	EngineEvery time.Duration // SIGNALSMESH_ENGINE_EVERY, how often flows and alarms run, default 10s
	// SIGNALSMESH_SMTP_URL (smtp://user:pass@host:587?from=...) is read by the alarm and report mailer.

	AdminPassword  string        // SIGNALSMESH_ADMIN_PASSWORD, optional password for the first admin
	SecretKey      string        // SIGNALSMESH_SECRET_KEY, base64 32 bytes; encrypts secrets and 2FA keys
	PublicURL      string        // SIGNALSMESH_PUBLIC_URL, like https://iot.example.com, for SSO and integration URLs
	SessionTTL     time.Duration // SIGNALSMESH_SESSION_TTL, how long a sign-in lasts, default 12h
	OIDC           string        // SIGNALSMESH_OIDC, a JSON array of single sign-on providers
	OIDCFile       string        // SIGNALSMESH_OIDC_FILE, a file holding that JSON (wins over SIGNALSMESH_OIDC)
	AIKey          string        // SIGNALSMESH_ANTHROPIC_API_KEY, the assistant's key for workspaces without their own
	AIModel        string        // SIGNALSMESH_AI_MODEL, the Claude model of the assistant (default claude-opus-5-5) and of AI steps (default claude-opus-5-6)
	AIBaseURL      string        // SIGNALSMESH_ANTHROPIC_BASE_URL, to reach the Anthropic API through a gateway
	LoRaWANAddr    string        // SIGNALSMESH_LORAWAN_ADDR, UDP address for gateways (like :1700); empty is off
	LoRaWANRegion  string        // SIGNALSMESH_LORAWAN_REGION, US915 (default) or EU868
	LoRaWANNetID   string        // SIGNALSMESH_LORAWAN_NETID, 6 hex digits (default 000000, for private networks)
	TrackerAddr    string        // SIGNALSMESH_TRACKER_ADDR, TCP address for GPS trackers of vehicles (like :5027); empty is off
	TrackerTLSAddr string        // SIGNALSMESH_TRACKER_TLS_ADDR, the same encrypted, with the certificate of MQTT; empty is off
	MapTiles       string        // SIGNALSMESH_MAP_TILES, tile address for map tiles; default OpenStreetMap, "off" for none
	MapAttribution string        // SIGNALSMESH_MAP_ATTRIBUTION, credit shown on maps, as HTML
	KeepSignals    int           // SIGNALSMESH_SIGNAL_LOG_DAYS, days the logs of traffic signals are kept, default 90; 0 keeps them
	KeepImages     int           // SIGNALSMESH_IMAGE_KEEP_DAYS, days camera pictures are kept unless a camera says otherwise, default 30; 0 keeps them
	MailPerHour    int           // SIGNALSMESH_MAIL_PER_HOUR, most emails of automations and reports a workspace sends in an hour, default 1000; 0 is any number
	WeatherURL     string        // SIGNALSMESH_WEATHER_URL, public weather forecast and radar; default Environment Canada, "off" for none
	WeatherAlerts  bool          // SIGNALSMESH_WEATHER_ALERTS, whether workspaces can have official weather alerts, default true
	ECCCAlertsURL  string        // SIGNALSMESH_ECCC_ALERTS_URL, where Canadian alerts are read; default the service itself
	NWSAlertsURL   string        // SIGNALSMESH_NWS_ALERTS_URL, the same for the United States
	NexradURL      string        // SIGNALSMESH_NEXRAD_URL, radar pictures of the United States; default Iowa State University, "off" for none
	TerrainURL     string        // SIGNALSMESH_TERRAIN_URL, heights of the land for road forecasts; default Terrain Tiles on AWS, "off" for none
	StationFeeds   bool          // SIGNALSMESH_STATION_FEEDS, whether public weather, road and tide stations can be added as devices, default true
	LoRaWANSubBand int           // SIGNALSMESH_LORAWAN_SUBBAND, US915 sub-band 1-8 for Basic Station gateways (default 2)
	FrameAncestors string        // SIGNALSMESH_FRAME_ANCESTORS, sites that may show the app inside a page of theirs, default none
	PrivateHooks   bool          // SIGNALSMESH_WEBHOOKS_PRIVATE, whether webhooks may go to private addresses, default true
}

// FromEnv builds a Config from environment variables with defaults.
func FromEnv() Config {
	return Config{
		HTTPAddr:    env("SIGNALSMESH_HTTP_ADDR", ":8080"),
		MQTTAddr:    env("SIGNALSMESH_MQTT_ADDR", ":1883"),
		MQTTTLSAddr: env("SIGNALSMESH_MQTT_TLS_ADDR", ":8883"),
		MQTTCert:    os.Getenv("SIGNALSMESH_MQTT_TLS_CERT"),
		MQTTKey:     os.Getenv("SIGNALSMESH_MQTT_TLS_KEY"),
		DatabaseURL: env("SIGNALSMESH_DATABASE_URL", "postgres://signalsmesh:signalsmesh@localhost:5432/signalsmesh?sslmode=disable"),
		AdminEmail:  env("SIGNALSMESH_ADMIN_EMAIL", "admin@localhost"),
		EngineEvery: duration("SIGNALSMESH_ENGINE_EVERY", 10*time.Second),

		AdminPassword:  os.Getenv("SIGNALSMESH_ADMIN_PASSWORD"),
		SecretKey:      os.Getenv("SIGNALSMESH_SECRET_KEY"),
		PublicURL:      os.Getenv("SIGNALSMESH_PUBLIC_URL"),
		SessionTTL:     duration("SIGNALSMESH_SESSION_TTL", 12*time.Hour),
		OIDC:           os.Getenv("SIGNALSMESH_OIDC"),
		OIDCFile:       os.Getenv("SIGNALSMESH_OIDC_FILE"),
		AIKey:          os.Getenv("SIGNALSMESH_ANTHROPIC_API_KEY"),
		AIModel:        os.Getenv("SIGNALSMESH_AI_MODEL"),
		AIBaseURL:      os.Getenv("SIGNALSMESH_ANTHROPIC_BASE_URL"),
		LoRaWANAddr:    os.Getenv("SIGNALSMESH_LORAWAN_ADDR"),
		LoRaWANRegion:  env("SIGNALSMESH_LORAWAN_REGION", "US915"),
		LoRaWANNetID:   env("SIGNALSMESH_LORAWAN_NETID", "000000"),
		TrackerAddr:    os.Getenv("SIGNALSMESH_TRACKER_ADDR"),
		TrackerTLSAddr: os.Getenv("SIGNALSMESH_TRACKER_TLS_ADDR"),
		MapTiles:       env("SIGNALSMESH_MAP_TILES", "https://tile.openstreetmap.org/{z}/{x}/{y}.png"),
		MapAttribution: env("SIGNALSMESH_MAP_ATTRIBUTION", `© <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors`),
		KeepSignals:    max(0, envInt("SIGNALSMESH_SIGNAL_LOG_DAYS", 90)),
		KeepImages:     max(0, envInt("SIGNALSMESH_IMAGE_KEEP_DAYS", 30)),
		MailPerHour:    max(0, envInt("SIGNALSMESH_MAIL_PER_HOUR", 1000)),
		WeatherURL:     env("SIGNALSMESH_WEATHER_URL", "https://geo.weather.gc.ca/geomet"),
		WeatherAlerts:  env("SIGNALSMESH_WEATHER_ALERTS", "true") != "false",
		ECCCAlertsURL:  env("SIGNALSMESH_ECCC_ALERTS_URL", "https://api.weather.gc.ca"),
		NWSAlertsURL:   env("SIGNALSMESH_NWS_ALERTS_URL", "https://api.weather.gov"),
		NexradURL:      env("SIGNALSMESH_NEXRAD_URL", "https://mesonet.agron.iastate.edu"),
		TerrainURL:     env("SIGNALSMESH_TERRAIN_URL", "https://elevation-tiles-prod.s3.amazonaws.com/terrarium"),
		StationFeeds:   env("SIGNALSMESH_STATION_FEEDS", "true") != "false",
		LoRaWANSubBand: envInt("SIGNALSMESH_LORAWAN_SUBBAND", 2),
		FrameAncestors: os.Getenv("SIGNALSMESH_FRAME_ANCESTORS"),
		PrivateHooks:   env("SIGNALSMESH_WEBHOOKS_PRIVATE", "true") != "false",
	}
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func duration(key string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(key)); err == nil && d >= time.Second {
		return d
	}
	return def
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return def
}
