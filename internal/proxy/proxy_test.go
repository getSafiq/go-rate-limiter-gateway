package proxy

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/getSafiq/go-rate-limiter-gateway/internal/auth"
	"github.com/getSafiq/go-rate-limiter-gateway/internal/config"
)

func TestGatewayRoundRobinAndStripPrefix(t *testing.T) {
	u1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("u1:" + r.URL.Path))
	}))
	defer u1.Close()

	u2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("u2:" + r.URL.Path))
	}))
	defer u2.Close()

	cfg := config.Default()
	cfg.Routes = []config.RouteConfig{
		{
			Name:        "items",
			PathPrefix:  "/api/items",
			StripPrefix: true,
			Upstreams:   []string{u1.URL, u2.URL},
		},
	}

	gw, err := NewGateway(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewGateway: %v", err)
	}
	defer gw.Close()

	srv := httptest.NewServer(gw)
	defer srv.Close()

	var seen []string
	for i := 0; i < 4; i++ {
		resp, err := http.Get(srv.URL + "/api/items/42")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		seen = append(seen, string(body))
	}

	want := []string{"u1:/42", "u2:/42", "u1:/42", "u2:/42"}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("request %d: got %q, want %q", i, seen[i], want[i])
		}
	}
}

func TestGatewayJWTAuthAndSlidingWindowRateLimit(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok:" + r.Header.Get("X-Auth-Subject")))
	}))
	defer upstream.Close()

	secret := "super-secret-test-key"
	cfg := config.Default()
	cfg.Auth = config.AuthConfig{JWTSecret: secret, Issuer: "test-gw"}
	cfg.Routes = []config.RouteConfig{
		{
			Name:          "orders",
			PathPrefix:    "/orders",
			Upstreams:     []string{upstream.URL},
			AuthRequired:  true,
			RequiredRoles: []string{"admin"},
			RateLimit: config.RateLimitConfig{
				Algorithm: "sliding_window",
				Limit:     2,
				Window:    30 * time.Second,
				KeyBy:     "jwt_sub",
			},
		},
	}

	gw, err := NewGateway(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewGateway: %v", err)
	}
	defer gw.Close()
	srv := httptest.NewServer(gw)
	defer srv.Close()

	// 1. Missing token -> 401
	resp, err := http.Get(srv.URL + "/orders")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// 2. Valid token with wrong role -> 403
	userTok, _ := auth.SignToken(secret, "test-gw", "alice", []string{"viewer"}, time.Hour)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/orders", nil)
	req.Header.Set("Authorization", "Bearer "+userTok)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong role, got %d", resp.StatusCode)
	}

	// 3. Valid admin token -> 2 allowed, 3rd returns 429
	adminTok, _ := auth.SignToken(secret, "test-gw", "bob", []string{"admin"}, time.Hour)
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/orders", nil)
		req.Header.Set("Authorization", "Bearer "+adminTok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if i < 2 {
			if resp.StatusCode != http.StatusOK || string(body) != "ok:bob" {
				t.Fatalf("req %d: expected 200 ok:bob, got %d %q", i, resp.StatusCode, string(body))
			}
		} else {
			if resp.StatusCode != http.StatusTooManyRequests {
				t.Fatalf("req 3: expected 429, got %d", resp.StatusCode)
			}
			if resp.Header.Get("Retry-After") == "" {
				t.Fatalf("expected Retry-After header on 429")
			}
		}
	}

	// 4. Metrics endpoint exposes gateway counters
	mResp, err := http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	mBody, _ := io.ReadAll(mResp.Body)
	mResp.Body.Close()
	if mResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /metrics, got %d", mResp.StatusCode)
	}
	if !strings.Contains(string(mBody), "gateway_rate_limited_total") {
		t.Fatalf("expected gateway_rate_limited_total in /metrics output")
	}
}
