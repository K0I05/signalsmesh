// Package config reads server settings from the environment.
package config

import "os"

// Config holds runtime settings.
type Config struct {
	HTTPAddr    string // THINGSVUE_HTTP_ADDR, default ":8080"
	DatabaseURL string // THINGSVUE_DATABASE_URL
}

// FromEnv builds a Config from environment variables with defaults.
func FromEnv() Config {
	return Config{
		HTTPAddr:    env("THINGSVUE_HTTP_ADDR", ":8080"),
		DatabaseURL: env("THINGSVUE_DATABASE_URL", "postgres://thingsvue:thingsvue@localhost:5432/thingsvue?sslmode=disable"),
	}
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}
