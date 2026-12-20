// Package config reads server settings from the environment.
package config

import "os"

// Config holds runtime settings.
type Config struct {
	HTTPAddr    string // SIGNALSMESH_HTTP_ADDR, default ":8080"
	MQTTAddr    string // SIGNALSMESH_MQTT_ADDR, default ":1883"; "off" disables the broker
	DatabaseURL string // SIGNALSMESH_DATABASE_URL
	AdminEmail  string // SIGNALSMESH_ADMIN_EMAIL, the first admin created on an empty install
}

// FromEnv builds a Config from environment variables with defaults.
func FromEnv() Config {
	return Config{
		HTTPAddr:    env("SIGNALSMESH_HTTP_ADDR", ":8080"),
		MQTTAddr:    env("SIGNALSMESH_MQTT_ADDR", ":1883"),
		DatabaseURL: env("SIGNALSMESH_DATABASE_URL", "postgres://signalsmesh:signalsmesh@localhost:5432/signalsmesh?sslmode=disable"),
		AdminEmail:  env("SIGNALSMESH_ADMIN_EMAIL", "admin@localhost"),
	}
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}
