// read, parse and validate everything at startup
// fail fast at boot
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
)

type Config struct {
	Port            int           `env:"PORT" envDefault:"8080"`
	Env             string        `env:"APP_ENV" envDefault:"dev"`
	LogLevel        slog.Level    `env:"LOG_LEVEL" envDefault:"info"`
	ReadTimeout     time.Duration `env:"READ_TIMEOUT" envDefault:"5s"`
	WriteTimeout    time.Duration `env:"WRITE_TIMEOUT" envDefault:"10s"`
	IdleTimeout     time.Duration `env:"IDLE_TIMEOUT" envDefault:"60s"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"10s"`
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env file: %w", err)
	}

	var cfg Config
	if err := env.Parse(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("validate config: %w", err)
	}

	return cfg, nil
}

func (c *Config) Validate() error {
	c.Env = strings.ToLower(strings.TrimSpace(c.Env))

	// append all the errors here then join into one error and return
	var errs []error
	
	// check the port first
	if c.Port < 1 || c.Port > 65535 {
		errs = append(errs, fmt.Errorf("PORT %d must be between 1 and 65535", c.Port))	
	}

	// check env
	switch c.Env {
	case "dev", "prod":
	default:
		errs = append(errs, fmt.Errorf("APP_ENV (%q) must be 'dev' or 'prod'", c.Env))
	}

	// check log level
	switch c.LogLevel {
	case slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError:
	default:
		errs = append(errs, fmt.Errorf("LOG_LEVEL (%s) must be debug, info, warn, or error", c.LogLevel))
	}

	// check timeouts
	for _, t := range []struct {
		name string
		val  time.Duration
	}{
		{"READ_TIMEOUT", c.ReadTimeout},
		{"WRITE_TIMEOUT", c.WriteTimeout},
		{"IDLE_TIMEOUT", c.IdleTimeout},
		{"SHUTDOWN_TIMEOUT", c.ShutdownTimeout},
	} {
		if t.val <= 0 {
			errs = append(errs, fmt.Errorf("%s (%s) must be greater than 0", t.name, t.val))
		}
	}

	return errors.Join(errs...)
}
