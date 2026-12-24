// Package telemetry exposes only bounded controller operation labels.
// No tenant, route, identity, token or raw error is exported.
package telemetry

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	duration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "olares_traffic_reconcile_seconds", Help: "Elapsed time per reconciliation attempt, including retries.",
		Buckets: prometheus.ExponentialBuckets(0.005, 3, 10),
	}, []string{"controller", "result"})
	writes = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "olares_traffic_policy_writes_total", Help: "Successful writes to managed policies and authorization reports.",
	}, []string{"resource", "action"})
)

func Handler() http.Handler {
	registry := prometheus.NewRegistry()
	registry.MustRegister(duration, writes)
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{MaxRequestsInFlight: 2})
}

func Observe(controller string, start time.Time, retry bool) {
	result := "complete"
	if retry {
		result = "retry"
	}
	duration.WithLabelValues(controller, result).Observe(time.Since(start).Seconds())
}

func Write(resource, action string, err error) error {
	if err == nil {
		writes.WithLabelValues(resource, action).Inc()
	}
	return err
}
