package upload

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics are the upload generator's Prometheus series, labelled by protocol.
type Metrics struct {
	reg      *prometheus.Registry
	uploads  *prometheus.CounterVec
	bytes    *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

// NewMetrics registers the series.
func NewMetrics() *Metrics {
	m := &Metrics{
		reg: prometheus.NewRegistry(),
		uploads: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "rcfgsim_uploads_total", Help: "Uploads by protocol and result (ok or error).",
		}, []string{"protocol", "result"}),
		bytes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "rcfgsim_upload_bytes_total", Help: "Bytes of successful uploads.",
		}, []string{"protocol"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "rcfgsim_upload_duration_seconds",
			Help:    "Time per upload, from connecting to closing.",
			Buckets: []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30},
		}, []string{"protocol"}),
	}
	m.reg.MustRegister(m.uploads, m.bytes, m.duration)
	return m
}

// Observe records one upload.
func (m *Metrics) Observe(protocol string, n int, took time.Duration, err error) {
	result := "ok"
	if err != nil {
		result = "error"
	} else {
		m.bytes.WithLabelValues(protocol).Add(float64(n))
	}
	m.uploads.WithLabelValues(protocol, result).Inc()
	m.duration.WithLabelValues(protocol).Observe(took.Seconds())
}

// Handler serves /metrics.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{})
}
