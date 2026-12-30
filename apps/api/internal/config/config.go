// Package config loads API configuration from an optional .env file, an optional
// config.yaml and APP_-prefixed environment variables.
package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/storage"
	"github.com/spf13/viper"
)

// Load reads .env (if present) into the process environment and configures viper.
func Load() error {
	// .env is optional; only report errors other than "file not found"
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "Warning: error loading .env file: %v\n", err)
	}

	// Set default values
	viper.SetDefault("server.port", 8080)
	viper.SetDefault("database.host", "localhost")
	viper.SetDefault("database.port", 5432)
	viper.SetDefault("database.sslmode", "disable")
	viper.SetDefault("database.migrations_path", "migrations")
	viper.SetDefault("public_url", "http://localhost:5173")

	// Bind environment variables
	viper.SetEnvPrefix("APP")
	// Map nested keys to env vars: database.host -> APP_DATABASE_HOST (as docker-compose sets them)
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	// Optional: load from config file if it exists
	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(".")
	viper.AddConfigPath("./config")

	if err := viper.ReadInConfig(); err != nil {
		// Config file is optional, only return error if it's not "file not found"
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return fmt.Errorf("error reading config file: %w", err)
		}
	}

	return nil
}

// Database returns the PostgreSQL connection settings.
func Database() storage.PostgresConfig {
	return storage.PostgresConfig{
		URL:      os.Getenv("DATABASE_URL"), // For Neon, Railway, Fly.io, etc.
		Host:     viper.GetString("database.host"),
		Port:     viper.GetInt("database.port"),
		User:     viper.GetString("database.user"),
		Password: viper.GetString("database.password"),
		Database: viper.GetString("database.name"),
		SSLMode:  viper.GetString("database.sslmode"),
	}
}

// MigrationsPath returns the directory containing the SQL migrations.
func MigrationsPath() string {
	return viper.GetString("database.migrations_path")
}

// Environment returns APP_ENV ("development" or "production"). It defaults to
// production so that development-only fallbacks are never enabled by accident.
func Environment() string {
	env := strings.ToLower(strings.TrimSpace(viper.GetString("env")))
	if env == "" {
		return "production"
	}
	return env
}

// IsDevelopment reports whether APP_ENV is set to development.
func IsDevelopment() bool {
	return Environment() == "development"
}

// PublicURL returns APP_PUBLIC_URL, the web app's base URL used in emailed links.
func PublicURL() string {
	return viper.GetString("public_url")
}

// ServerPort is the port to listen on. APP_SERVER_PORT comes first, then PORT, which platforms
// such as Render, Koyeb and Railway set to tell the process where to listen, then the config
// file, then 8080.
func ServerPort() int {
	for _, name := range []string{"APP_SERVER_PORT", "PORT"} {
		if raw := strings.TrimSpace(os.Getenv(name)); raw != "" {
			if port, err := strconv.Atoi(raw); err == nil && port > 0 && port < 65536 {
				return port
			}
		}
	}
	if port := viper.GetInt("server.port"); port > 0 {
		return port
	}
	return 8080
}

// ServerAddr is the address to listen on. APP_SERVER_HOST limits it to one interface, such as
// 127.0.0.1 behind a proxy on the same machine; without it the server listens on all of them.
func ServerAddr() string {
	return net.JoinHostPort(viper.GetString("server.host"), strconv.Itoa(ServerPort()))
}

// Version reports the build identifier for /health. buildVersion comes from
// -ldflags "-X main.version=...", which a platform that builds the Dockerfile itself cannot
// set, so fall back to VERSION and then to the commit a host tells us it deployed. Knowing
// which build is running matters most in exactly that case.
func Version(buildVersion string) string {
	if buildVersion != "" && buildVersion != "dev" {
		return buildVersion
	}
	for _, name := range []string{"VERSION", "RENDER_GIT_COMMIT", "FLY_MACHINE_VERSION", "KOYEB_GIT_SHA"} {
		if raw := strings.TrimSpace(os.Getenv(name)); raw != "" {
			if len(raw) > 12 {
				raw = raw[:12]
			}
			return raw
		}
	}
	return "dev"
}
