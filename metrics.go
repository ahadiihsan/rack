package sentinel

import (
	"github.com/prometheus/client_golang/prometheus"
)

// Metrics provides Prometheus metrics for sentinel operations.
// All metrics are labeled by operation status (success/failure) and error type.
type Metrics struct {
	// reserveTotal counts total reserve attempts
	reserveTotal *prometheus.CounterVec

	// commitTotal counts total commit attempts
	commitTotal *prometheus.CounterVec

	// rollbackTotal counts total rollback attempts
	rollbackTotal *prometheus.CounterVec

	// operationDuration tracks latency of operations
	operationDuration *prometheus.HistogramVec
}

// MetricsOpts configures the metrics collector.
type MetricsOpts struct {
	// Namespace is the Prometheus namespace (first component of metric name)
	Namespace string

	// Subsystem is the Prometheus subsystem (second component of metric name)
	Subsystem string

	// ConstLabels are labels that will be applied to all metrics
	ConstLabels prometheus.Labels
}

// DefaultMetricsOpts returns default metrics options.
func DefaultMetricsOpts() MetricsOpts {
	return MetricsOpts{
		Namespace: "inventory",
		Subsystem: "sentinel",
	}
}

// NewMetrics creates a new Metrics instance with the given options.
// The metrics are NOT automatically registered with prometheus.DefaultRegisterer.
// Use Register() to register them.
func NewMetrics(opts MetricsOpts) *Metrics {
	return &Metrics{
		reserveTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Namespace:   opts.Namespace,
				Subsystem:   opts.Subsystem,
				Name:        "reserve_total",
				Help:        "Total number of reserve operations",
				ConstLabels: opts.ConstLabels,
			},
			[]string{"status", "error_type"},
		),
		commitTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Namespace:   opts.Namespace,
				Subsystem:   opts.Subsystem,
				Name:        "commit_total",
				Help:        "Total number of commit operations",
				ConstLabels: opts.ConstLabels,
			},
			[]string{"status", "error_type"},
		),
		rollbackTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Namespace:   opts.Namespace,
				Subsystem:   opts.Subsystem,
				Name:        "rollback_total",
				Help:        "Total number of rollback operations",
				ConstLabels: opts.ConstLabels,
			},
			[]string{"status", "error_type"},
		),
		operationDuration: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace:   opts.Namespace,
				Subsystem:   opts.Subsystem,
				Name:        "operation_duration_seconds",
				Help:        "Duration of sentinel operations in seconds",
				ConstLabels: opts.ConstLabels,
				Buckets:     []float64{0.0001, 0.0005, 0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1},
			},
			[]string{"operation"},
		),
	}
}

// Register registers all metrics with the given registerer.
func (m *Metrics) Register(registerer prometheus.Registerer) error {
	collectors := []prometheus.Collector{
		m.reserveTotal,
		m.commitTotal,
		m.rollbackTotal,
		m.operationDuration,
	}

	for _, c := range collectors {
		if err := registerer.Register(c); err != nil {
			return err
		}
	}

	return nil
}

// MustRegister registers all metrics and panics on error.
func (m *Metrics) MustRegister(registerer prometheus.Registerer) {
	if err := m.Register(registerer); err != nil {
		panic(err)
	}
}

// Collectors returns all prometheus collectors for custom registration.
func (m *Metrics) Collectors() []prometheus.Collector {
	return []prometheus.Collector{
		m.reserveTotal,
		m.commitTotal,
		m.rollbackTotal,
		m.operationDuration,
	}
}

// recordReserve records a reserve operation result.
func (m *Metrics) recordReserve(status, errorType string) {
	if m == nil {
		return
	}
	m.reserveTotal.WithLabelValues(status, errorType).Inc()
}

// recordCommit records a commit operation result.
func (m *Metrics) recordCommit(status, errorType string) {
	if m == nil {
		return
	}
	m.commitTotal.WithLabelValues(status, errorType).Inc()
}

// recordRollback records a rollback operation result.
func (m *Metrics) recordRollback(status, errorType string) {
	if m == nil {
		return
	}
	m.rollbackTotal.WithLabelValues(status, errorType).Inc()
}

// recordDuration records the duration of an operation.
func (m *Metrics) recordDuration(operation string, seconds float64) {
	if m == nil {
		return
	}
	m.operationDuration.WithLabelValues(operation).Observe(seconds)
}
