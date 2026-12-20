// Package config reads server settings from the environment.
package config

import "os"

// Config holds runtime settings.
type Config struct {
	HTTPAddr    string // SIGNALSMESH_HTTP_ADDR, default ":8080"
	DatabaseURL string // SIGNALSMESH_DATABASE_URL
}

// FromEnv builds a Config from environment variables with defaults.
func FromEnv() Config {
	return Config{
		HTTPAddr:    env("SIGNALSMESH_HTTP_ADDR", ":8080"),
		DatabaseURL: env("SIGNALSMESH_DATABASE_URL", "postgres://signalsmesh:signalsmesh@localhost:5432/signalsmesh?sslmode=disable"),
	}
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}
