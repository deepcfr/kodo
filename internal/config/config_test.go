package config

import (
	"log/slog"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr bool
		check   func(t *testing.T, cfg Config)
	}{
		{
			name: "defaults when env is empty",
			env:  map[string]string{},
			check: func(t *testing.T, cfg Config) {
				if cfg.Port != 8080 {
					t.Errorf("Port = %d, want 8080", cfg.Port)
				}
				if cfg.Env != "dev" {
					t.Errorf("Env = %q, want dev", cfg.Env)
				}
				if cfg.LogLevel != slog.LevelInfo {
					t.Errorf("LogLevel = %v, want info", cfg.LogLevel)
				}
				if cfg.ReadTimeout != 5*time.Second {
					t.Errorf("ReadTimeout = %s, want 5s", cfg.ReadTimeout)
				}
				if cfg.WriteTimeout != 10*time.Second {
					t.Errorf("WriteTimeout = %s, want 10s", cfg.WriteTimeout)
				}
				if cfg.IdleTimeout != 60*time.Second {
					t.Errorf("IdleTimeout = %s, want 60s", cfg.IdleTimeout)
				}
				if cfg.ShutdownTimeout != 10*time.Second {
					t.Errorf("ShutdownTimeout = %s, want 10s", cfg.ShutdownTimeout)
				}
			},
		},
		{
			name: "valid custom overrides",
			env: map[string]string{
				"PORT":             "3000",
				"APP_ENV":          " PROD ",
				"LOG_LEVEL":        "debug",
				"READ_TIMEOUT":     "2s",
				"WRITE_TIMEOUT":    "15s",
				"IDLE_TIMEOUT":     "90s",
				"SHUTDOWN_TIMEOUT": "20s",
			},
			check: func(t *testing.T, cfg Config) {
				if cfg.Port != 3000 {
					t.Errorf("Port = %d, want 3000", cfg.Port)
				}
				if cfg.Env != "prod" {
					t.Errorf("Env = %q, want prod", cfg.Env)
				}
				if cfg.LogLevel != slog.LevelDebug {
					t.Errorf("LogLevel = %v, want debug", cfg.LogLevel)
				}
				if cfg.ReadTimeout != 2*time.Second {
					t.Errorf("ReadTimeout = %s, want 2s", cfg.ReadTimeout)
				}
				if cfg.WriteTimeout != 15*time.Second {
					t.Errorf("WriteTimeout = %s, want 15s", cfg.WriteTimeout)
				}
				if cfg.IdleTimeout != 90*time.Second {
					t.Errorf("IdleTimeout = %s, want 90s", cfg.IdleTimeout)
				}
				if cfg.ShutdownTimeout != 20*time.Second {
					t.Errorf("ShutdownTimeout = %s, want 20s", cfg.ShutdownTimeout)
				}
			},
		},
		{
			name:    "invalid port out of range",
			env:     map[string]string{"PORT": "70000"},
			wantErr: true,
		},
		{
			name:    "invalid app env",
			env:     map[string]string{"APP_ENV": "staging"},
			wantErr: true,
		},
		{
			name:    "invalid log level",
			env:     map[string]string{"LOG_LEVEL": "INFO+1"},
			wantErr: true,
		},
		{
			name:    "non-positive timeout",
			env:     map[string]string{"READ_TIMEOUT": "0s"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			cfg, err := Load()

			if (err != nil) != tc.wantErr {
				t.Fatalf("Load() err = %v, wantErr %v", err, tc.wantErr)
			}

			if tc.check != nil {
				tc.check(t, cfg)
			}
		})
	}
}
