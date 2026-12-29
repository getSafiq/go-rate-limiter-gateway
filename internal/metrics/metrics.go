package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Collector exposes Prometheus instrumentation for the gateway.
type Collector struct {
	registry          *prometheus.Registry
	requestsTotal     *prometheus.CounterVec
	requestDuration   *prometheus.HistogramVec
	rateLimitedTotal  *prometheus.CounterVec
	upstreamErrors    *prometheus.CounterVec
	activeConnections prometheus.Gauge
}

// New creates a Collector with its own isolated Prometheus registry.
func New() *Collector {
	reg := prometheus.NewRegistry()

	c := &Collector{
		registry: reg,
		requestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_requests_total",
			Help: "Total HTTP requests processed by the gateway.",
		}, []string{"route", "method", "status"}),
		requestDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "gateway_request_duration_seconds",
			Help:    "End-to-end request latency through the gateway.",
			Buckets: prometheus.DefBuckets,
		}, []string{"route", "method"}),
		rateLimitedTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_rate_limited_total",
			Help: "Total requests rejected with 429 Too Many Requests.",
		}, []string{"route", "algorithm"}),
		upstreamErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_upstream_errors_total",
			Help: "Total upstream proxy errors.",
		}, []string{"route"}),
		activeConnections: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "gateway_active_connections",
			Help: "Current number of in-flight HTTP requests.",
		}),
	}

	reg.MustRegister(
		c.requestsTotal,
		c.requestDuration,
		c.rateLimitedTotal,
		c.upstreamErrors,
		c.activeConnections,
	)
	return c
}

// Handler returns the HTTP handler serving Prometheus metrics.
func (c *Collector) Handler() http.Handler {
	return promhttp.HandlerFor(c.registry, promhttp.HandlerOpts{})
}

func (c *Collector) IncActive() { c.activeConnections.Inc() }
func (c *Collector) DecActive() { c.activeConnections.Dec() }

func (c *Collector) ObserveRequest(route, method string, status int, d time.Duration) {
	c.requestsTotal.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
	c.requestDuration.WithLabelValues(route, method).Observe(d.Seconds())
}

func (c *Collector) IncRateLimited(route, algorithm string) {
	c.rateLimitedTotal.WithLabelValues(route, algorithm).Inc()
}

func (c *Collector) IncUpstreamError(route string) {
	c.upstreamErrors.WithLabelValues(route).Inc()
}
