package sentinel_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	sentinel "github.com/ahadiihsanrasyidin/inventory-sentinel"
	"github.com/prometheus/client_golang/prometheus"
)

// TestWithLogger verifies that the logger option works and logs are written.
func TestWithLogger(t *testing.T) {
	rc := setupRedis(t)
	defer rc.teardown(t)

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))

	ctx := context.Background()
	s := sentinel.New(rc.client,
		sentinel.WithNamespace("log_test"),
		sentinel.WithLogger(logger),
	)

	// Set stock
	if err := s.SetStock(ctx, "log_item", 10); err != nil {
		t.Fatalf("failed to set stock: %v", err)
	}

	// Reserve (should log "reservation created")
	id, err := s.Reserve(ctx, "log_item", 1, time.Minute)
	if err != nil {
		t.Fatalf("failed to reserve: %v", err)
	}

	// Verify log contained success message
	if !strings.Contains(buf.String(), "reservation created") {
		t.Errorf("expected log to contain 'reservation created', got: %s", buf.String())
	}
	if !strings.Contains(buf.String(), id) {
		t.Errorf("expected log to contain reservation ID, got: %s", buf.String())
	}

	// Reset buffer
	buf.Reset()

	// Commit (should log "reservation committed")
	if err := s.Commit(ctx, id); err != nil {
		t.Fatalf("failed to commit: %v", err)
	}
	if !strings.Contains(buf.String(), "reservation committed") {
		t.Errorf("expected log to contain 'reservation committed', got: %s", buf.String())
	}
}

// TestWithMetrics verifies that metrics are recorded.
func TestWithMetrics(t *testing.T) {
	rc := setupRedis(t)
	defer rc.teardown(t)

	// Create metrics and register with a custom registry
	reg := prometheus.NewRegistry()
	metrics := sentinel.NewMetrics(sentinel.DefaultMetricsOpts())

	// Test MustRegister (for coverage)
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("MustRegister panicked: %v", r)
			}
		}()
		metrics.MustRegister(reg)
	}()

	ctx := context.Background()
	s := sentinel.New(rc.client,
		sentinel.WithNamespace("metrics_test"),
		sentinel.WithMetrics(metrics),
	)

	// Set stock
	s.SetStock(ctx, "metric_item", 10)

	// 1. Reserve
	id, err := s.Reserve(ctx, "metric_item", 1, time.Minute)
	if err != nil {
		t.Fatalf("failed to reserve: %v", err)
	}

	// 2. Commit
	if err := s.Commit(ctx, id); err != nil {
		t.Fatalf("failed to commit: %v", err)
	}

	// 3. Rollback (new reservation)
	id2, err := s.Reserve(ctx, "metric_item", 1, time.Minute)
	if err != nil {
		t.Fatalf("failed to reserve 2: %v", err)
	}
	if err := s.Rollback(ctx, id2); err != nil {
		t.Fatalf("failed to rollback: %v", err)
	}

	// Verify metrics existence
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("failed to gather metrics: %v", err)
	}

	requiredMetrics := map[string]bool{
		"inventory_sentinel_reserve_total":              false,
		"inventory_sentinel_commit_total":               false,
		"inventory_sentinel_rollback_total":             false,
		"inventory_sentinel_operation_duration_seconds": false,
	}

	for _, mf := range mfs {
		name := mf.GetName()
		if _, ok := requiredMetrics[name]; ok {
			requiredMetrics[name] = true
		}
	}

	for name, found := range requiredMetrics {
		if !found {
			t.Errorf("metric %s not found in registry", name)
		}
	}
}
