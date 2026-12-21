// Package config reads server settings from the environment.
package config

import (
	"os"
	"time"
)

// Config holds runtime settings.
type Config struct {
	HTTPAddr    string        // SIGNALSMESH_HTTP_ADDR, default ":8080"
	MQTTAddr    string        // SIGNALSMESH_MQTT_ADDR, default ":1883"; "off" disables the broker
	DatabaseURL string        // SIGNALSMESH_DATABASE_URL
	AdminEmail  string        // SIGNALSMESH_ADMIN_EMAIL, the first admin created on an empty install
	EngineEvery time.Duration // SIGNALSMESH_ENGINE_EVERY, how often flows and alarms run, default 10s
	// SIGNALSMESH_SMTP_URL (smtp://user:pass@host:587?from=...) is read by the alarm notifier.
}

// FromEnv builds a Config from environment variables with defaults.
func FromEnv() Config {
	return Config{
		HTTPAddr:    env("SIGNALSMESH_HTTP_ADDR", ":8080"),
		MQTTAddr:    env("SIGNALSMESH_MQTT_ADDR", ":1883"),
		DatabaseURL: env("SIGNALSMESH_DATABASE_URL", "postgres://signalsmesh:signalsmesh@localhost:5432/signalsmesh?sslmode=disable"),
		AdminEmail:  env("SIGNALSMESH_ADMIN_EMAIL", "admin@localhost"),
		EngineEvery: duration("SIGNALSMESH_ENGINE_EVERY", 10*time.Second),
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
