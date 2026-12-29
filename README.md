# go-rate-limiter-gateway

[![CI](https://github.com/getSafiq/go-rate-limiter-gateway/actions/workflows/ci.yml/badge.svg)](https://github.com/getSafiq/go-rate-limiter-gateway/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.24+-00ADD8?logo=go&logoColor=white)](https://go.dev/)

A high-performance, lightweight HTTP API gateway written in Go featuring per-route **Token Bucket** and **Sliding Window** rate limiting, round-robin reverse proxying, **JWT authentication & RBAC**, and first-class **Prometheus** observability.

## Why / Benefits

- **Predictable traffic protection**: Shield downstream services from bursts and abusive clients using battle-tested Token Bucket or O(1)-memory Sliding Window Counter limiters with standard `X-RateLimit-*` and `Retry-After` headers.
- **Zero external runtime dependencies**: Runs as a single static binary with automatic stale-key eviction—ideal when you need an edge proxy without standing up a full Redis cluster first.
- **Centralized auth & telemetry**: Validate HS256 JWTs, enforce role-based access per route, inject `X-Request-ID` / `X-Auth-Subject` headers, and scrape rich Prometheus latency & rejection metrics out of the box.
- **Production ergonomics**: YAML configuration with environment overrides, structured `log/slog` JSON logs, graceful shutdown, and non-root Docker builds.

## Use Cases

1. **Microservice Edge Gateway**: Terminate client traffic, authenticate JWTs once at the edge, and load-balance requests across backend replicas.
2. **Public API Tier Enforcement**: Apply strict per-IP token-bucket limits on unauthenticated endpoints while granting higher per-user (`jwt_sub`) quotas to authenticated plans.
3. **Legacy Service Shielding**: Drop the gateway in front of an older internal API to add modern rate limiting, request tracing IDs, and Prometheus metrics without touching legacy code.

## Who It's For

- Backend and platform engineers building Go microservice architectures.
- Teams needing an understandable, hackable alternative to heavy enterprise API gateways.
- Developers studying idiomatic Go concurrency, reverse proxying, and rate-limiting algorithms.

## Features

- **Dual Rate-Limiting Algorithms**:
  - **Token Bucket** (`token_bucket`): Smooths traffic while permitting controlled bursts.
  - **Sliding Window Counter** (`sliding_window`): Weighted two-window approximation with O(1) memory per key.
- **Flexible Key Extraction**: Rate-limit by client IP (`ip`, respects `X-Forwarded-For`), authenticated JWT subject (`jwt_sub`), or any custom request header (`header:X-API-Key`).
- **Reverse Proxy & Load Balancing**: Longest-prefix route matching, optional path-prefix stripping, and atomic round-robin distribution across multiple upstream targets.
- **JWT Auth & RBAC**: HS256 verification, optional issuer validation, and per-route required role matching.
- **Prometheus Metrics & Health Checks**: Built-in `/metrics`, `/healthz`, and `/readyz` endpoints.

## Architecture

```mermaid
flowchart LR
    Client([HTTP Client]) --> GW[API Gateway :8080]
    subgraph Gateway Pipeline
        GW --> Match[Longest-Prefix Router]
        Match --> Auth[JWT Verifier & RBAC]
        Auth --> RL[Token Bucket / Sliding Window Limiter]
        RL --> LB[Round-Robin Reverse Proxy]
    end
    LB --> U1[(Upstream 1)]
    LB --> U2[(Upstream 2)]
    GW -.-> Prom[(Prometheus /metrics)]
```

## Tech Stack

- **Language**: Go 1.24+
- **Auth**: `github.com/golang-jwt/jwt/v5`
- **Metrics**: `github.com/prometheus/client_golang`
- **Config**: `gopkg.in/yaml.v3` + environment overrides
- **Logging**: Go standard library `log/slog`

## Quick Start

### Local

```bash
git clone https://github.com/getSafiq/go-rate-limiter-gateway.git
cd go-rate-limiter-gateway

# Run with a default upstream via environment variable
GATEWAY_DEFAULT_UPSTREAM=http://localhost:9001 go run ./cmd/gateway

# Or run with a YAML route configuration
go run ./cmd/gateway -config configs/routes.example.yaml
```

### Docker Compose

```bash
docker compose up --build
curl -i http://localhost:8080/hello
curl -s http://localhost:8080/metrics | grep gateway_
```

## API & Endpoints

| Endpoint | Description |
| --- | --- |
| `GET /healthz` | Liveness probe returning `{"status":"ok","routes":N}` |
| `GET /readyz` | Readiness probe |
| `GET /metrics` | Prometheus exposition format metrics |
| `* <path_prefix>` | Proxied to configured upstreams with auth & rate limiting |

### Response Headers Added

- `X-Request-ID`: Propagated or auto-generated 16-char hex correlation ID.
- `X-RateLimit-Limit`: Configured bucket capacity or window limit.
- `X-RateLimit-Remaining`: Remaining requests available for the key.
- `X-RateLimit-Reset`: Unix timestamp when quota resets/refills.
- `Retry-After`: Seconds until retry (sent on `429 Too Many Requests`).

## Configuration

| Environment Variable | Default | Description |
| --- | --- | --- |
| `GATEWAY_CONFIG` | `""` | Path to YAML configuration file |
| `GATEWAY_ADDR` | `:8080` | HTTP listen address |
| `GATEWAY_JWT_SECRET` | `""` | HMAC-SHA256 secret for JWT verification |
| `GATEWAY_JWT_ISSUER` | `""` | Expected JWT `iss` claim (optional) |
| `GATEWAY_DEFAULT_UPSTREAM` | `""` | Comma-separated fallback upstreams when no YAML routes are set |
| `GATEWAY_LOG_LEVEL` | `info` | Log level (`debug`, `info`, `warn`, `error`) |
| `GATEWAY_LOG_FORMAT` | `json` | Log format (`json` or `text`) |

See [`configs/routes.example.yaml`](configs/routes.example.yaml) for full per-route YAML options.

## Testing

```bash
go test -race -v -cover ./...
```

## Project Structure

```text
.
├── cmd/gateway/main.go          # Entry point & graceful shutdown
├── configs/routes.example.yaml  # Sample route & policy config
├── internal/
│   ├── auth/jwt.go              # HS256 JWT verification & RBAC helper
│   ├── config/config.go         # YAML + env config loader & validator
│   ├── limiter/                 # Token bucket & sliding window limiters + tests
│   ├── metrics/metrics.go       # Isolated Prometheus collector
│   └── proxy/                   # Router, middleware pipeline, reverse proxy + tests
├── Dockerfile
├── docker-compose.yml
└── Makefile
```

## Roadmap

- [ ] Distributed Redis backend option for multi-replica shared rate limits
- [ ] Active upstream health checks and circuit breaker support
- [ ] Hot-reloading YAML route configuration on `SIGHUP`
- [ ] OpenTelemetry trace propagation

## Contributing

Contributions are warmly welcomed! Whether you want to fix a bug, improve documentation, add a new rate-limiting backend, or tackle one of the [`good first issue`](https://github.com/getSafiq/go-rate-limiter-gateway/labels/good%20first%20issue) items, please read [CONTRIBUTING.md](CONTRIBUTING.md) to get started.

## License

This project is licensed under the MIT License — see [LICENSE](LICENSE) for details.

## Author

**MD. Safiqul Islam Sumon**
- GitHub: [@getSafiq](https://github.com/getSafiq)
- LinkedIn: [linkedin.com/in/safiqul-islam-sumon](https://www.linkedin.com/in/safiqul-islam-sumon/)
