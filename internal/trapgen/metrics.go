package trapgen

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics are the trap generator's Prometheus series. They have no labels.
type Metrics struct {
	reg        *prometheus.Registry
	sent       prometheus.Counter
	errors     prometheus.Counter
	targetRate prometheus.Gauge
	lag        prometheus.Gauge
	lastSent   int64
	lastErrors int64
}

// NewMetrics registers the series, with the target rate set.
func NewMetrics(targetRate float64) *Metrics {
	m := &Metrics{
		reg: prometheus.NewRegistry(),
		sent: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "rcfgsim_traps_sent_total", Help: "Traps sent.",
		}),
		errors: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "rcfgsim_trap_send_errors_total", Help: "Traps that could not be sent.",
		}),
		targetRate: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rcfgsim_trap_target_rate", Help: "Traps per second the generator aims for.",
		}),
		lag: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "rcfgsim_trap_schedule_lag_seconds", Help: "How late the last tick fired against its schedule.",
		}),
	}
	m.reg.MustRegister(m.sent, m.errors, m.targetRate, m.lag)
	m.targetRate.Set(targetRate)
	return m
}

// Tick takes the run's totals after a tick (pace.TickFunc).
func (m *Metrics) Tick(sent, failed int64, lag time.Duration) {
	m.sent.Add(float64(sent - m.lastSent))
	m.errors.Add(float64(failed - m.lastErrors))
	m.lastSent, m.lastErrors = sent, failed
	m.lag.Set(lag.Seconds())
}

// Handler serves /metrics.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{})
}
