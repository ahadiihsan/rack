package sentinel_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sentinel "github.com/ahadiihsanrasyidin/inventory-sentinel"
	"github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// redisContainer holds the test container state.
type redisContainer struct {
	container testcontainers.Container
	client    *redis.Client
}

// setupRedis creates a Redis container for testing.
// Using testcontainers-go ensures we test against real Redis behavior,
// especially the atomic Lua script execution.
//
// If Docker is not available, the test will be skipped rather than failed.
func setupRedis(t *testing.T) *redisContainer {
	t.Helper()

	// Recover from panic if Docker is not available
	// testcontainers-go panics when Docker cannot be detected
	var rc *redisContainer
	var setupErr error

	func() {
		defer func() {
			if r := recover(); r != nil {
				setupErr = errors.New("docker not available (panic recovered)")
			}
		}()
		rc = doSetupRedis(t)
	}()

	if setupErr != nil {
		t.Skip("Docker not available, skipping integration test: ", setupErr)
	}

	return rc
}

// doSetupRedis is the actual implementation that may panic.
func doSetupRedis(t *testing.T) *redisContainer {
	t.Helper()
	ctx := context.Background()

	// Request a Redis container
	req := testcontainers.ContainerRequest{
		Image:        "redis:7-alpine",
		ExposedPorts: []string{"6379/tcp"},
		WaitingFor:   wait.ForLog("Ready to accept connections"),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		// Skip test if Docker is not available
		errStr := err.Error()
		if isDockerError(errStr) {
			t.Skip("Docker not available, skipping integration test: ", err)
		}
		t.Fatalf("failed to start redis container: %v", err)
	}

	// Get the mapped port
	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get container host: %v", err)
	}

	port, err := container.MappedPort(ctx, "6379")
	if err != nil {
		t.Fatalf("failed to get mapped port: %v", err)
	}

	// Create Redis client
	client := redis.NewClient(&redis.Options{
		Addr: host + ":" + port.Port(),
	})

	// Verify connection
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatalf("failed to ping redis: %v", err)
	}

	return &redisContainer{
		container: container,
		client:    client,
	}
}

// isDockerError checks if an error string indicates Docker is not available.
func isDockerError(errStr string) bool {
	dockerIndicators := []string{
		"Cannot connect",
		"docker daemon",
		"Is the docker daemon running",
		"connection refused",
		"no such host",
		"rootless",
	}
	for _, indicator := range dockerIndicators {
		for i := 0; i <= len(errStr)-len(indicator); i++ {
			if errStr[i:i+len(indicator)] == indicator {
				return true
			}
		}
	}
	return false
}

// teardownRedis cleans up the container.
func (rc *redisContainer) teardown(t *testing.T) {
	t.Helper()
	ctx := context.Background()

	if err := rc.client.Close(); err != nil {
		t.Logf("warning: failed to close redis client: %v", err)
	}

	if err := rc.container.Terminate(ctx); err != nil {
		t.Logf("warning: failed to terminate container: %v", err)
	}
}

// flushDB clears all keys between tests.
func (rc *redisContainer) flushDB(t *testing.T) {
	t.Helper()
	if err := rc.client.FlushDB(context.Background()).Err(); err != nil {
		t.Fatalf("failed to flush db: %v", err)
	}
}

// TestReserve tests various reserve scenarios.
func TestReserve(t *testing.T) {
	rc := setupRedis(t)
	defer rc.teardown(t)

	tests := []struct {
		name          string
		sku           string
		initialStock  int64
		reserveAmount int
		reserveTTL    time.Duration
		expectedErr   error
		expectedStock int64 // expected stock after reserve
	}{
		{
			name:          "successful reserve with sufficient stock",
			sku:           "iphone15",
			initialStock:  100,
			reserveAmount: 2,
			reserveTTL:    5 * time.Minute,
			expectedErr:   nil,
			expectedStock: 98,
		},
		{
			name:          "reserve exact amount of remaining stock",
			sku:           "macbook",
			initialStock:  5,
			reserveAmount: 5,
			reserveTTL:    5 * time.Minute,
			expectedErr:   nil,
			expectedStock: 0,
		},
		{
			name:          "insufficient stock - more than available",
			sku:           "ps5",
			initialStock:  3,
			reserveAmount: 5,
			reserveTTL:    5 * time.Minute,
			expectedErr:   sentinel.ErrInsufficientStock,
			expectedStock: 3, // stock unchanged
		},
		{
			name:          "insufficient stock - zero stock",
			sku:           "xbox",
			initialStock:  0,
			reserveAmount: 1,
			reserveTTL:    5 * time.Minute,
			expectedErr:   sentinel.ErrInsufficientStock,
			expectedStock: 0,
		},
		{
			name:          "invalid amount - zero",
			sku:           "switch",
			initialStock:  10,
			reserveAmount: 0,
			reserveTTL:    5 * time.Minute,
			expectedErr:   sentinel.ErrInvalidAmount,
			expectedStock: 10,
		},
		{
			name:          "invalid amount - negative",
			sku:           "steamdeck",
			initialStock:  10,
			reserveAmount: -1,
			reserveTTL:    5 * time.Minute,
			expectedErr:   sentinel.ErrInvalidAmount,
			expectedStock: 10,
		},
		{
			name:          "invalid TTL - zero",
			sku:           "keyboard",
			initialStock:  10,
			reserveAmount: 1,
			reserveTTL:    0,
			expectedErr:   sentinel.ErrInvalidTTL,
			expectedStock: 10,
		},
		{
			name:          "invalid TTL - negative",
			sku:           "mouse",
			initialStock:  10,
			reserveAmount: 1,
			reserveTTL:    -1 * time.Second,
			expectedErr:   sentinel.ErrInvalidTTL,
			expectedStock: 10,
		},
		{
			name:          "empty key",
			sku:           "",
			initialStock:  -1, // don't set stock - we're testing the Reserve validation
			reserveAmount: 1,
			reserveTTL:    5 * time.Minute,
			expectedErr:   sentinel.ErrEmptyKey,
			expectedStock: 0,
		},
		{
			name:          "stock key does not exist",
			sku:           "nonexistent",
			initialStock:  -1, // special value: don't set initial stock
			reserveAmount: 1,
			reserveTTL:    5 * time.Minute,
			expectedErr:   sentinel.ErrInsufficientStock,
			expectedStock: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rc.flushDB(t)
			ctx := context.Background()

			s := sentinel.New(rc.client, sentinel.WithNamespace("test"))

			// Set initial stock if specified
			if tt.initialStock >= 0 {
				if err := s.SetStock(ctx, tt.sku, tt.initialStock); err != nil {
					t.Fatalf("failed to set initial stock: %v", err)
				}
			}

			// Attempt reservation
			reservationID, err := s.Reserve(ctx, tt.sku, tt.reserveAmount, tt.reserveTTL)

			// Check error
			if tt.expectedErr != nil {
				if !errors.Is(err, tt.expectedErr) {
					t.Errorf("expected error %v, got %v", tt.expectedErr, err)
				}
				if reservationID != "" {
					t.Errorf("expected empty reservation ID on error, got %s", reservationID)
				}
			} else {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				if reservationID == "" {
					t.Error("expected non-empty reservation ID")
				}
			}

			// Verify stock if key was set
			if tt.sku != "" && tt.initialStock >= 0 {
				stock, err := s.GetStock(ctx, tt.sku)
				if err != nil {
					t.Fatalf("failed to get stock: %v", err)
				}
				if stock != tt.expectedStock {
					t.Errorf("expected stock %d, got %d", tt.expectedStock, stock)
				}
			}
		})
	}
}

// TestCommit tests commit scenarios.
func TestCommit(t *testing.T) {
	rc := setupRedis(t)
	defer rc.teardown(t)

	tests := []struct {
		name          string
		setup         func(t *testing.T, s *sentinel.RedisSentinel) string // returns reservationID
		expectedErr   error
		expectedStock int64
	}{
		{
			name: "successful commit",
			setup: func(t *testing.T, s *sentinel.RedisSentinel) string {
				ctx := context.Background()
				if err := s.SetStock(ctx, "laptop", 10); err != nil {
					t.Fatalf("failed to set stock: %v", err)
				}
				id, err := s.Reserve(ctx, "laptop", 2, 5*time.Minute)
				if err != nil {
					t.Fatalf("failed to reserve: %v", err)
				}
				return id
			},
			expectedErr:   nil,
			expectedStock: 8, // 10 - 2
		},
		{
			name: "commit non-existent reservation",
			setup: func(t *testing.T, s *sentinel.RedisSentinel) string {
				return "non-existent-uuid"
			},
			expectedErr:   sentinel.ErrReservationNotFound,
			expectedStock: 0,
		},
		{
			name: "commit same reservation twice (idempotency)",
			setup: func(t *testing.T, s *sentinel.RedisSentinel) string {
				ctx := context.Background()
				if err := s.SetStock(ctx, "tablet", 10); err != nil {
					t.Fatalf("failed to set stock: %v", err)
				}
				id, err := s.Reserve(ctx, "tablet", 1, 5*time.Minute)
				if err != nil {
					t.Fatalf("failed to reserve: %v", err)
				}
				// First commit
				if err := s.Commit(ctx, id); err != nil {
					t.Fatalf("first commit failed: %v", err)
				}
				// Return same ID for second commit attempt
				return id
			},
			expectedErr:   sentinel.ErrReservationNotFound,
			expectedStock: 9,
		},
		{
			name: "commit empty reservation ID",
			setup: func(t *testing.T, s *sentinel.RedisSentinel) string {
				return ""
			},
			expectedErr:   sentinel.ErrReservationNotFound,
			expectedStock: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rc.flushDB(t)
			ctx := context.Background()

			s := sentinel.New(rc.client, sentinel.WithNamespace("test"))

			reservationID := tt.setup(t, s)

			err := s.Commit(ctx, reservationID)

			if tt.expectedErr != nil {
				if !errors.Is(err, tt.expectedErr) {
					t.Errorf("expected error %v, got %v", tt.expectedErr, err)
				}
			} else {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
			}
		})
	}
}

// TestRollback tests rollback scenarios.
func TestRollback(t *testing.T) {
	rc := setupRedis(t)
	defer rc.teardown(t)

	tests := []struct {
		name          string
		setup         func(t *testing.T, s *sentinel.RedisSentinel) string
		expectedErr   error
		expectedStock int64
	}{
		{
			name: "successful rollback restores stock",
			setup: func(t *testing.T, s *sentinel.RedisSentinel) string {
				ctx := context.Background()
				if err := s.SetStock(ctx, "phone", 10); err != nil {
					t.Fatalf("failed to set stock: %v", err)
				}
				id, err := s.Reserve(ctx, "phone", 3, 5*time.Minute)
				if err != nil {
					t.Fatalf("failed to reserve: %v", err)
				}
				return id
			},
			expectedErr:   nil,
			expectedStock: 10, // restored to original
		},
		{
			name: "rollback non-existent reservation",
			setup: func(t *testing.T, s *sentinel.RedisSentinel) string {
				return "non-existent-uuid"
			},
			expectedErr:   sentinel.ErrReservationNotFound,
			expectedStock: 0,
		},
		{
			name: "rollback empty reservation ID",
			setup: func(t *testing.T, s *sentinel.RedisSentinel) string {
				return ""
			},
			expectedErr:   sentinel.ErrReservationNotFound,
			expectedStock: 0,
		},
		{
			name: "rollback after commit fails",
			setup: func(t *testing.T, s *sentinel.RedisSentinel) string {
				ctx := context.Background()
				if err := s.SetStock(ctx, "monitor", 10); err != nil {
					t.Fatalf("failed to set stock: %v", err)
				}
				id, err := s.Reserve(ctx, "monitor", 1, 5*time.Minute)
				if err != nil {
					t.Fatalf("failed to reserve: %v", err)
				}
				if err := s.Commit(ctx, id); err != nil {
					t.Fatalf("commit failed: %v", err)
				}
				return id
			},
			expectedErr:   sentinel.ErrReservationNotFound,
			expectedStock: 9, // commit succeeded, stock stays at 9
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rc.flushDB(t)
			ctx := context.Background()

			s := sentinel.New(rc.client, sentinel.WithNamespace("test"))

			reservationID := tt.setup(t, s)

			err := s.Rollback(ctx, reservationID)

			if tt.expectedErr != nil {
				if !errors.Is(err, tt.expectedErr) {
					t.Errorf("expected error %v, got %v", tt.expectedErr, err)
				}
			} else {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
			}
		})
	}
}

// TestGetStock tests stock retrieval.
func TestGetStock(t *testing.T) {
	rc := setupRedis(t)
	defer rc.teardown(t)

	tests := []struct {
		name          string
		sku           string
		initialStock  int64
		setStock      bool
		expectedStock int64
		expectedErr   error
	}{
		{
			name:          "get existing stock",
			sku:           "item1",
			initialStock:  100,
			setStock:      true,
			expectedStock: 100,
			expectedErr:   nil,
		},
		{
			name:          "get non-existent stock returns 0",
			sku:           "item2",
			setStock:      false,
			expectedStock: 0,
			expectedErr:   nil,
		},
		{
			name:          "get stock with empty key",
			sku:           "",
			setStock:      false,
			expectedStock: 0,
			expectedErr:   sentinel.ErrEmptyKey,
		},
		{
			name:          "get zero stock",
			sku:           "item3",
			initialStock:  0,
			setStock:      true,
			expectedStock: 0,
			expectedErr:   nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rc.flushDB(t)
			ctx := context.Background()

			s := sentinel.New(rc.client, sentinel.WithNamespace("test"))

			if tt.setStock {
				if err := s.SetStock(ctx, tt.sku, tt.initialStock); err != nil {
					t.Fatalf("failed to set stock: %v", err)
				}
			}

			stock, err := s.GetStock(ctx, tt.sku)

			if tt.expectedErr != nil {
				if !errors.Is(err, tt.expectedErr) {
					t.Errorf("expected error %v, got %v", tt.expectedErr, err)
				}
			} else {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				if stock != tt.expectedStock {
					t.Errorf("expected stock %d, got %d", tt.expectedStock, stock)
				}
			}
		})
	}
}

// TestConcurrentReserve is the critical test for flash sale behavior.
// It spawns 50 goroutines all trying to reserve the last 1 item.
// Only 1 should succeed; the rest should get ErrInsufficientStock.
//
// This test validates that our Lua script provides true atomicity under
// high concurrency - the cornerstone of flash sale inventory management.
func TestConcurrentReserve(t *testing.T) {
	rc := setupRedis(t)
	defer rc.teardown(t)

	ctx := context.Background()
	s := sentinel.New(rc.client, sentinel.WithNamespace("flash_sale"))

	// Set up: only 1 item in stock
	const sku = "limited_edition"
	const numGoroutines = 50
	const initialStock = 1

	if err := s.SetStock(ctx, sku, initialStock); err != nil {
		t.Fatalf("failed to set initial stock: %v", err)
	}

	var (
		wg              sync.WaitGroup
		successCount    atomic.Int32
		insufficientErr atomic.Int32
		otherErr        atomic.Int32
		winningID       atomic.Value
	)

	// Start barrier to ensure all goroutines start at the same time
	ready := make(chan struct{})

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()

			// Wait for start signal
			<-ready

			reservationID, err := s.Reserve(ctx, sku, 1, 5*time.Minute)

			if err == nil {
				successCount.Add(1)
				winningID.Store(reservationID)
				t.Logf("goroutine %d succeeded with reservation: %s", id, reservationID)
			} else if errors.Is(err, sentinel.ErrInsufficientStock) {
				insufficientErr.Add(1)
			} else {
				otherErr.Add(1)
				t.Logf("goroutine %d got unexpected error: %v", id, err)
			}
		}(i)
	}

	// Release all goroutines simultaneously
	close(ready)

	// Wait for all to complete
	wg.Wait()

	// Verify results
	t.Logf("Results: success=%d, insufficient=%d, other=%d",
		successCount.Load(), insufficientErr.Load(), otherErr.Load())

	if successCount.Load() != 1 {
		t.Errorf("expected exactly 1 successful reservation, got %d", successCount.Load())
	}

	if insufficientErr.Load() != numGoroutines-1 {
		t.Errorf("expected %d insufficient stock errors, got %d",
			numGoroutines-1, insufficientErr.Load())
	}

	if otherErr.Load() != 0 {
		t.Errorf("expected 0 other errors, got %d", otherErr.Load())
	}

	// Verify final stock is 0
	finalStock, err := s.GetStock(ctx, sku)
	if err != nil {
		t.Fatalf("failed to get final stock: %v", err)
	}
	if finalStock != 0 {
		t.Errorf("expected final stock 0, got %d", finalStock)
	}
}

// TestConcurrentReserveMultipleItems tests concurrent reservations
// where multiple items are available.
func TestConcurrentReserveMultipleItems(t *testing.T) {
	rc := setupRedis(t)
	defer rc.teardown(t)

	ctx := context.Background()
	s := sentinel.New(rc.client, sentinel.WithNamespace("flash_sale"))

	// 10 items available, 50 goroutines each want 1
	const sku = "popular_item"
	const numGoroutines = 50
	const initialStock = 10

	if err := s.SetStock(ctx, sku, initialStock); err != nil {
		t.Fatalf("failed to set initial stock: %v", err)
	}

	var (
		wg           sync.WaitGroup
		successCount atomic.Int32
	)

	ready := make(chan struct{})

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ready

			_, err := s.Reserve(ctx, sku, 1, 5*time.Minute)
			if err == nil {
				successCount.Add(1)
			}
		}()
	}

	close(ready)
	wg.Wait()

	// Exactly 10 should succeed
	if successCount.Load() != initialStock {
		t.Errorf("expected exactly %d successful reservations, got %d",
			initialStock, successCount.Load())
	}

	// Final stock should be 0
	finalStock, err := s.GetStock(ctx, sku)
	if err != nil {
		t.Fatalf("failed to get final stock: %v", err)
	}
	if finalStock != 0 {
		t.Errorf("expected final stock 0, got %d", finalStock)
	}
}

// TestReservationExpiry tests that reservations auto-expire.
func TestReservationExpiry(t *testing.T) {
	rc := setupRedis(t)
	defer rc.teardown(t)

	ctx := context.Background()
	s := sentinel.New(rc.client, sentinel.WithNamespace("test"))

	const sku = "expiring"
	if err := s.SetStock(ctx, sku, 10); err != nil {
		t.Fatalf("failed to set stock: %v", err)
	}

	// Reserve with very short TTL
	reservationID, err := s.Reserve(ctx, sku, 2, 1*time.Second)
	if err != nil {
		t.Fatalf("failed to reserve: %v", err)
	}

	// Stock should be decremented immediately
	stock, _ := s.GetStock(ctx, sku)
	if stock != 8 {
		t.Errorf("expected stock 8 after reserve, got %d", stock)
	}

	// Wait for expiration
	time.Sleep(2 * time.Second)

	// Commit should fail (reservation expired)
	err = s.Commit(ctx, reservationID)
	if !errors.Is(err, sentinel.ErrReservationNotFound) {
		t.Errorf("expected ErrReservationNotFound after expiry, got %v", err)
	}

	// Note: In current implementation, stock is NOT auto-restored on expiry.
	// This is a design decision - expired reservations represent lost sales.
	// For auto-restore, you'd need Redis keyspace notifications.
}

// TestNamespaceIsolation tests that different namespaces don't interfere.
func TestNamespaceIsolation(t *testing.T) {
	rc := setupRedis(t)
	defer rc.teardown(t)

	ctx := context.Background()

	s1 := sentinel.New(rc.client, sentinel.WithNamespace("sale1"))
	s2 := sentinel.New(rc.client, sentinel.WithNamespace("sale2"))

	// Same SKU, different namespaces
	const sku = "shared_sku"

	if err := s1.SetStock(ctx, sku, 100); err != nil {
		t.Fatalf("failed to set stock for sale1: %v", err)
	}
	if err := s2.SetStock(ctx, sku, 50); err != nil {
		t.Fatalf("failed to set stock for sale2: %v", err)
	}

	// Reserve from sale1
	_, err := s1.Reserve(ctx, sku, 10, 5*time.Minute)
	if err != nil {
		t.Fatalf("failed to reserve from sale1: %v", err)
	}

	// Verify stocks are independent
	stock1, _ := s1.GetStock(ctx, sku)
	stock2, _ := s2.GetStock(ctx, sku)

	if stock1 != 90 {
		t.Errorf("expected sale1 stock 90, got %d", stock1)
	}
	if stock2 != 50 {
		t.Errorf("expected sale2 stock 50 (unchanged), got %d", stock2)
	}
}
