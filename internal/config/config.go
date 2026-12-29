package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config holds the complete gateway configuration.
type Config struct {
	Server ServerConfig  `yaml:"server"`
	Auth   AuthConfig    `yaml:"auth"`
	Routes []RouteConfig `yaml:"routes"`
	Log    LogConfig     `yaml:"log"`
}

// ServerConfig controls HTTP server timeouts and bind address.
type ServerConfig struct {
	ListenAddr      string        `yaml:"listen_addr"`
	ReadTimeout     time.Duration `yaml:"read_timeout"`
	WriteTimeout    time.Duration `yaml:"write_timeout"`
	IdleTimeout     time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

// AuthConfig controls JWT verification.
type AuthConfig struct {
	JWTSecret string `yaml:"jwt_secret"`
	Issuer    string `yaml:"issuer"`
}

// LogConfig controls structured logging output.
type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// RouteConfig defines a proxied route and its policies.
type RouteConfig struct {
	Name          string          `yaml:"name"`
	PathPrefix    string          `yaml:"path_prefix"`
	StripPrefix   bool            `yaml:"strip_prefix"`
	Upstreams     []string        `yaml:"upstreams"`
	AuthRequired  bool            `yaml:"auth_required"`
	RequiredRoles []string        `yaml:"required_roles"`
	RateLimit     RateLimitConfig `yaml:"rate_limit"`
}

// RateLimitConfig configures per-route rate limiting.
type RateLimitConfig struct {
	Algorithm         string        `yaml:"algorithm"` // "token_bucket" | "sliding_window" | ""
	RequestsPerSecond float64       `yaml:"requests_per_second"`
	Burst             int           `yaml:"burst"`
	Limit             int           `yaml:"limit"`
	Window            time.Duration `yaml:"window"`
	KeyBy             string        `yaml:"key_by"` // "ip" | "jwt_sub" | "header:<Name>"
}

// Default returns a Config populated with safe defaults.
func Default() Config {
	return Config{
		Server: ServerConfig{
			ListenAddr:      ":8080",
			ReadTimeout:     15 * time.Second,
			WriteTimeout:    30 * time.Second,
			IdleTimeout:     60 * time.Second,
			ShutdownTimeout: 10 * time.Second,
		},
		Log: LogConfig{
			Level:  "info",
			Format: "json",
		},
	}
}

// Load reads configuration from a YAML file (if path is non-empty) and overlays environment variables.
func Load(path string) (Config, error) {
	cfg := Default()

	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("read config file: %w", err)
		}
		if err := yaml.Unmarshal(raw, &cfg); err != nil {
			return cfg, fmt.Errorf("parse config yaml: %w", err)
		}
	}

	applyEnvOverrides(&cfg)

	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func applyEnvOverrides(cfg *Config) {
	if v := os.Getenv("GATEWAY_ADDR"); v != "" {
		cfg.Server.ListenAddr = v
	}
	if v := os.Getenv("GATEWAY_JWT_SECRET"); v != "" {
		cfg.Auth.JWTSecret = v
	}
	if v := os.Getenv("GATEWAY_JWT_ISSUER"); v != "" {
		cfg.Auth.Issuer = v
	}
	if v := os.Getenv("GATEWAY_LOG_LEVEL"); v != "" {
		cfg.Log.Level = v
	}
	if v := os.Getenv("GATEWAY_LOG_FORMAT"); v != "" {
		cfg.Log.Format = v
	}
	if v := os.Getenv("GATEWAY_DEFAULT_UPSTREAM"); v != "" && len(cfg.Routes) == 0 {
		cfg.Routes = []RouteConfig{
			{
				Name:       "default",
				PathPrefix: "/",
				Upstreams:  strings.Split(v, ","),
				RateLimit: RateLimitConfig{
					Algorithm:         "token_bucket",
					RequestsPerSecond: 20,
					Burst:             40,
					KeyBy:             "ip",
				},
			},
		}
	}
}

// Validate verifies required fields and invariants.
func (c Config) Validate() error {
	if c.Server.ListenAddr == "" {
		return errors.New("server.listen_addr is required")
	}
	for i, r := range c.Routes {
		if r.Name == "" {
			return fmt.Errorf("routes[%d].name is required", i)
		}
		if !strings.HasPrefix(r.PathPrefix, "/") {
			return fmt.Errorf("routes[%d].path_prefix must start with '/'", i)
		}
		if len(r.Upstreams) == 0 {
			return fmt.Errorf("routes[%d].upstreams must contain at least one target", i)
		}
		if r.AuthRequired && c.Auth.JWTSecret == "" {
			return fmt.Errorf("routes[%d] requires auth but auth.jwt_secret is empty", i)
		}
		switch r.RateLimit.Algorithm {
		case "":
		case "token_bucket":
			if r.RateLimit.RequestsPerSecond <= 0 || r.RateLimit.Burst <= 0 {
				return fmt.Errorf("routes[%d] token_bucket requires positive requests_per_second and burst", i)
			}
		case "sliding_window":
			if r.RateLimit.Limit <= 0 || r.RateLimit.Window <= 0 {
				return fmt.Errorf("routes[%d] sliding_window requires positive limit and window", i)
			}
		default:
			return fmt.Errorf("routes[%d] unsupported rate_limit.algorithm %q", i, r.RateLimit.Algorithm)
		}
	}
	return nil
}
