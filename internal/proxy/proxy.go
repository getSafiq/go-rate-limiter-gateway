package proxy

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/getSafiq/go-rate-limiter-gateway/internal/auth"
	"github.com/getSafiq/go-rate-limiter-gateway/internal/config"
	"github.com/getSafiq/go-rate-limiter-gateway/internal/limiter"
	"github.com/getSafiq/go-rate-limiter-gateway/internal/metrics"
)

type routeEntry struct {
	cfg       config.RouteConfig
	targets   []*url.URL
	proxies   []*httputil.ReverseProxy
	counter   atomic.Uint64
	limiter   limiter.Limiter
	algorithm string
}

// Gateway is the main HTTP handler routing, authenticating, rate-limiting, and proxying traffic.
type Gateway struct {
	routes   []*routeEntry
	verifier *auth.Verifier
	metrics  *metrics.Collector
	logger   *slog.Logger
}

// NewGateway compiles route definitions into a ready-to-serve Gateway.
func NewGateway(cfg config.Config, logger *slog.Logger) (*Gateway, error) {
	if logger == nil {
		logger = slog.Default()
	}
	gw := &Gateway{
		metrics: metrics.New(),
		logger:  logger,
	}
	if cfg.Auth.JWTSecret != "" {
		gw.verifier = auth.NewVerifier(cfg.Auth.JWTSecret, cfg.Auth.Issuer)
	}

	// Sort routes by descending path prefix length for longest-prefix matching.
	sorted := make([]config.RouteConfig, len(cfg.Routes))
	copy(sorted, cfg.Routes)
	sort.SliceStable(sorted, func(i, j int) bool {
		return len(sorted[i].PathPrefix) > len(sorted[j].PathPrefix)
	})

	for _, rc := range sorted {
		entry := &routeEntry{
			cfg:       rc,
			algorithm: rc.RateLimit.Algorithm,
		}
		for _, rawTarget := range rc.Upstreams {
			u, err := url.Parse(strings.TrimSpace(rawTarget))
			if err != nil || u.Scheme == "" || u.Host == "" {
				gw.Close()
				return nil, fmt.Errorf("invalid upstream url %q for route %q", rawTarget, rc.Name)
			}
			entry.targets = append(entry.targets, u)

			rp := httputil.NewSingleHostReverseProxy(u)
			origDirector := rp.Director
			routeName := rc.Name
			stripPrefix := rc.StripPrefix
			prefix := rc.PathPrefix
			rp.Director = func(req *http.Request) {
				origDirector(req)
				if stripPrefix {
					trimmed := strings.TrimPrefix(req.URL.Path, prefix)
					if trimmed == "" || !strings.HasPrefix(trimmed, "/") {
						trimmed = "/" + trimmed
					}
					req.URL.Path = trimmed
				}
				req.Host = u.Host
			}
			rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
				gw.metrics.IncUpstreamError(routeName)
				gw.logger.Error("upstream proxy error", "route", routeName, "error", err)
				writeJSONError(w, http.StatusBadGateway, "upstream_unavailable", "Upstream service is unavailable")
			}
			entry.proxies = append(entry.proxies, rp)
		}

		switch rc.RateLimit.Algorithm {
		case "token_bucket":
			entry.limiter = limiter.NewTokenBucket(rc.RateLimit.RequestsPerSecond, rc.RateLimit.Burst, 5*time.Minute)
		case "sliding_window":
			entry.limiter = limiter.NewSlidingWindow(rc.RateLimit.Limit, rc.RateLimit.Window, rc.RateLimit.Window*3)
		}
		gw.routes = append(gw.routes, entry)
	}

	return gw, nil
}

// Close releases background goroutines owned by route limiters.
func (g *Gateway) Close() {
	for _, r := range g.routes {
		if r.limiter != nil {
			r.limiter.Close()
		}
	}
}

// ServeHTTP handles built-in operational endpoints and proxied API routes.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/healthz", "/readyz":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "ok",
			"routes": len(g.routes),
		})
		return
	case "/metrics":
		g.metrics.Handler().ServeHTTP(w, r)
		return
	}

	start := time.Now()
	g.metrics.IncActive()
	defer g.metrics.DecActive()

	reqID := r.Header.Get("X-Request-ID")
	if reqID == "" {
		reqID = generateRequestID()
		r.Header.Set("X-Request-ID", reqID)
	}
	w.Header().Set("X-Request-ID", reqID)

	route := g.matchRoute(r.URL.Path)
	if route == nil {
		g.metrics.ObserveRequest("unmatched", r.Method, http.StatusNotFound, time.Since(start))
		writeJSONError(w, http.StatusNotFound, "route_not_found", "No route matches the requested path")
		return
	}

	var claims *auth.Claims
	if route.cfg.AuthRequired {
		if g.verifier == nil {
			g.metrics.ObserveRequest(route.cfg.Name, r.Method, http.StatusInternalServerError, time.Since(start))
			writeJSONError(w, http.StatusInternalServerError, "auth_misconfigured", "JWT authentication is not configured")
			return
		}
		var err error
		claims, err = g.verifier.VerifyRequest(r)
		if err != nil {
			code := "unauthorized"
			if errors.Is(err, auth.ErrMissingToken) {
				code = "missing_token"
			}
			g.metrics.ObserveRequest(route.cfg.Name, r.Method, http.StatusUnauthorized, time.Since(start))
			writeJSONError(w, http.StatusUnauthorized, code, err.Error())
			return
		}
		if !auth.HasAnyRole(claims, route.cfg.RequiredRoles) {
			g.metrics.ObserveRequest(route.cfg.Name, r.Method, http.StatusForbidden, time.Since(start))
			writeJSONError(w, http.StatusForbidden, "forbidden", auth.ErrForbidden.Error())
			return
		}
		if claims.Subject != "" {
			r.Header.Set("X-Auth-Subject", claims.Subject)
		}
	}

	if route.limiter != nil {
		key := extractRateLimitKey(r, route.cfg.RateLimit.KeyBy, claims)
		decision := route.limiter.Allow(key)
		w.Header().Set("X-RateLimit-Limit", strconv.Itoa(decision.Limit))
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(decision.Remaining))
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(decision.ResetAt.Unix(), 10))

		if !decision.Allowed {
			retrySec := int(math.Ceil(decision.RetryAfter.Seconds()))
			if retrySec < 1 {
				retrySec = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(retrySec))
			g.metrics.IncRateLimited(route.cfg.Name, route.algorithm)
			g.metrics.ObserveRequest(route.cfg.Name, r.Method, http.StatusTooManyRequests, time.Since(start))
			writeJSONError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "Too many requests; please retry later")
			return
		}
	}

	idx := int((route.counter.Add(1) - 1) % uint64(len(route.proxies)))
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	route.proxies[idx].ServeHTTP(rec, r)

	duration := time.Since(start)
	g.metrics.ObserveRequest(route.cfg.Name, r.Method, rec.status, duration)
	g.logger.Info("proxied request",
		"request_id", reqID,
		"route", route.cfg.Name,
		"method", r.Method,
		"path", r.URL.Path,
		"status", rec.status,
		"duration_ms", duration.Milliseconds(),
	)
}

func (g *Gateway) matchRoute(path string) *routeEntry {
	for _, r := range g.routes {
		if r.cfg.PathPrefix == "/" || path == r.cfg.PathPrefix || strings.HasPrefix(path, r.cfg.PathPrefix+"/") {
			return r
		}
	}
	return nil
}

func extractRateLimitKey(r *http.Request, keyBy string, claims *auth.Claims) string {
	switch {
	case keyBy == "jwt_sub" && claims != nil && claims.Subject != "":
		return "sub:" + claims.Subject
	case strings.HasPrefix(keyBy, "header:"):
		hdr := strings.TrimPrefix(keyBy, "header:")
		if v := r.Header.Get(hdr); v != "" {
			return "hdr:" + v
		}
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" {
			return "ip:" + first
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "ip:" + r.RemoteAddr
	}
	return "ip:" + host
}

func generateRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":   code,
		"message": msg,
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}
