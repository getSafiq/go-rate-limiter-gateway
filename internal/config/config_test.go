package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadYAMLAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routes.yaml")
	yamlContent := `
server:
  listen_addr: ":8081"
auth:
  jwt_secret: "file-secret"
routes:
  - name: "api"
    path_prefix: "/api"
    upstreams:
      - "http://localhost:9000"
    auth_required: true
    rate_limit:
      algorithm: "token_bucket"
      requests_per_second: 5
      burst: 10
`
	if err := os.WriteFile(path, []byte(yamlContent), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_ADDR", ":9090")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.ListenAddr != ":9090" {
		t.Fatalf("expected env override :9090, got %s", cfg.Server.ListenAddr)
	}
	if len(cfg.Routes) != 1 || cfg.Routes[0].Name != "api" {
		t.Fatalf("unexpected routes: %+v", cfg.Routes)
	}
}

func TestValidateRejectsInvalidAlgorithm(t *testing.T) {
	cfg := Default()
	cfg.Routes = []RouteConfig{
		{
			Name:       "bad",
			PathPrefix: "/bad",
			Upstreams:  []string{"http://localhost:9000"},
			RateLimit:  RateLimitConfig{Algorithm: "leaky_unknown"},
		},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for unsupported algorithm")
	}
}
