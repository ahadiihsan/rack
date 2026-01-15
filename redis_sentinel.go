package sentinel

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// Embed Lua scripts at compile time for better performance and deployment.
// These scripts are executed server-side on Redis for atomic operations.

//go:embed scripts/reserve.lua
var reserveScript string

//go:embed scripts/commit.lua
var commitScript string

//go:embed scripts/rollback.lua
var rollbackScript string

// RedisSentinel implements the Sentinel interface using Redis as the backend.
// It uses Lua scripts for atomic operations to prevent race conditions.
//
// Why Lua scripts instead of WATCH/MULTI?
// - WATCH/MULTI requires optimistic locking with client-side retries
// - Under high contention (flash sales), retry storms cause cascading failures
// - Lua scripts execute atomically on the Redis server, eliminating retries
// - Single round-trip vs multiple round-trips for WATCH/MULTI
type RedisSentinel struct {
	client    redis.Cmdable
	namespace string
	logger    *slog.Logger
	metrics   *Metrics

	// Pre-compiled Lua scripts for better performance
	reserveScriptSHA  *redis.Script
	commitScriptSHA   *redis.Script
	rollbackScriptSHA *redis.Script
}

// Option is a function that configures RedisSentinel.
type Option func(*RedisSentinel)

// WithNamespace sets the Redis key namespace for isolation.
// Example: WithNamespace("flash_sale") prefixes all keys with "flash_sale:"
//
// This allows multiple flash sales to run on the same Redis instance without
// key collisions. Keys will be formatted as:
//   - Stock: {namespace}:stock:{sku}
//   - Reservation: {namespace}:reservation:{uuid}
func WithNamespace(namespace string) Option {
	return func(s *RedisSentinel) {
		s.namespace = namespace
	}
}

// WithLogger sets a structured logger for operation logging.
// If not set, a noop logger is used.
func WithLogger(logger *slog.Logger) Option {
	return func(s *RedisSentinel) {
		s.logger = logger
	}
}

// WithMetrics sets Prometheus metrics for observability.
// If not set, no metrics are recorded.
func WithMetrics(metrics *Metrics) Option {
	return func(s *RedisSentinel) {
		s.metrics = metrics
	}
}

// New creates a new RedisSentinel with the given Redis client and options.
//
// Example:
//
//	client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
//	s := sentinel.New(client,
//	    sentinel.WithNamespace("flash_sale"),
//	    sentinel.WithLogger(slog.Default()),
//	)
func New(client redis.Cmdable, opts ...Option) *RedisSentinel {
	s := &RedisSentinel{
		client:            client,
		namespace:         "sentinel",
		logger:            slog.New(slog.NewTextHandler(io.Discard, nil)), // noop logger
		reserveScriptSHA:  redis.NewScript(reserveScript),
		commitScriptSHA:   redis.NewScript(commitScript),
		rollbackScriptSHA: redis.NewScript(rollbackScript),
	}

	for _, opt := range opts {
		opt(s)
	}

	return s
}

// stockKey returns the Redis key for stock storage.
func (s *RedisSentinel) stockKey(sku string) string {
	return fmt.Sprintf("%s:stock:%s", s.namespace, sku)
}

// reservationKey returns the Redis key for a reservation.
func (s *RedisSentinel) reservationKey(reservationID string) string {
	return fmt.Sprintf("%s:reservation:%s", s.namespace, reservationID)
}

// reservationData represents the JSON structure stored in reservation keys.
type reservationData struct {
	SKU       string `json:"sku"`
	Amount    int    `json:"amount"`
	CreatedAt string `json:"created_at"`
}

// Reserve atomically reserves stock for a SKU.
// It decrements the stock counter and creates a reservation key with TTL.
//
// Thread-safety: This operation is atomic via Lua script execution on Redis.
// Only one goroutine will successfully reserve the last item.
func (s *RedisSentinel) Reserve(ctx context.Context, sku string, amount int, ttl time.Duration) (string, error) {
	start := time.Now()
	defer func() {
		s.metrics.recordDuration("reserve", time.Since(start).Seconds())
	}()

	// Input validation
	if sku == "" {
		s.metrics.recordReserve("error", "empty_key")
		return "", ErrEmptyKey
	}
	if amount <= 0 {
		s.metrics.recordReserve("error", "invalid_amount")
		return "", ErrInvalidAmount
	}
	if ttl <= 0 {
		s.metrics.recordReserve("error", "invalid_ttl")
		return "", ErrInvalidTTL
	}

	// Generate unique reservation ID
	reservationID := uuid.New().String()

	// Prepare reservation data
	data := reservationData{
		SKU:       sku,
		Amount:    amount,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	dataJSON, err := json.Marshal(data)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to marshal reservation data",
			slog.String("sku", sku),
			slog.String("error", err.Error()),
		)
		s.metrics.recordReserve("error", "marshal_error")
		return "", fmt.Errorf("failed to marshal reservation data: %w", err)
	}

	// Execute atomic reserve script
	keys := []string{
		s.stockKey(sku),
		s.reservationKey(reservationID),
	}
	args := []interface{}{
		amount,
		int(ttl.Seconds()),
		string(dataJSON),
	}

	result, err := s.reserveScriptSHA.Run(ctx, s.client, keys, args...).Int()
	if err != nil {
		s.logger.ErrorContext(ctx, "reserve script execution failed",
			slog.String("sku", sku),
			slog.Int("amount", amount),
			slog.String("error", err.Error()),
		)
		s.metrics.recordReserve("error", "script_error")
		return "", fmt.Errorf("reserve script failed: %w", err)
	}

	switch result {
	case 1:
		// Success
		s.logger.InfoContext(ctx, "reservation created",
			slog.String("reservation_id", reservationID),
			slog.String("sku", sku),
			slog.Int("amount", amount),
			slog.Duration("ttl", ttl),
		)
		s.metrics.recordReserve("success", "")
		return reservationID, nil
	case -1:
		// Insufficient stock
		s.logger.WarnContext(ctx, "insufficient stock for reservation",
			slog.String("sku", sku),
			slog.Int("requested_amount", amount),
		)
		s.metrics.recordReserve("error", "insufficient_stock")
		return "", ErrInsufficientStock
	case -2:
		// Stock key doesn't exist
		s.logger.WarnContext(ctx, "stock key not found",
			slog.String("sku", sku),
		)
		s.metrics.recordReserve("error", "stock_not_found")
		return "", ErrInsufficientStock
	default:
		s.metrics.recordReserve("error", "unknown_error")
		return "", fmt.Errorf("unexpected reserve script result: %d", result)
	}
}

// Commit finalizes a reservation, making the stock deduction permanent.
// The stock was already decremented during Reserve, so Commit just removes
// the reservation key to prevent rollback.
//
// Idempotency: Committing a non-existent reservation returns ErrReservationNotFound.
// This handles both expired reservations and double-commit scenarios.
func (s *RedisSentinel) Commit(ctx context.Context, reservationID string) error {
	start := time.Now()
	defer func() {
		s.metrics.recordDuration("commit", time.Since(start).Seconds())
	}()

	if reservationID == "" {
		s.metrics.recordCommit("error", "empty_id")
		return ErrReservationNotFound
	}

	keys := []string{s.reservationKey(reservationID)}

	result, err := s.commitScriptSHA.Run(ctx, s.client, keys).Int()
	if err != nil {
		s.logger.ErrorContext(ctx, "commit script execution failed",
			slog.String("reservation_id", reservationID),
			slog.String("error", err.Error()),
		)
		s.metrics.recordCommit("error", "script_error")
		return fmt.Errorf("commit script failed: %w", err)
	}

	switch result {
	case 1:
		s.logger.InfoContext(ctx, "reservation committed",
			slog.String("reservation_id", reservationID),
		)
		s.metrics.recordCommit("success", "")
		return nil
	case -1:
		s.logger.WarnContext(ctx, "reservation not found for commit",
			slog.String("reservation_id", reservationID),
		)
		s.metrics.recordCommit("error", "not_found")
		return ErrReservationNotFound
	default:
		s.metrics.recordCommit("error", "unknown_error")
		return fmt.Errorf("unexpected commit script result: %d", result)
	}
}

// Rollback cancels a reservation and returns stock to the pool.
// This is called when a downstream operation (e.g., payment) fails.
//
// Idempotency: Rolling back a non-existent reservation returns ErrReservationNotFound.
// This handles both expired reservations (auto-rolled back) and double-rollback.
func (s *RedisSentinel) Rollback(ctx context.Context, reservationID string) error {
	start := time.Now()
	defer func() {
		s.metrics.recordDuration("rollback", time.Since(start).Seconds())
	}()

	if reservationID == "" {
		s.metrics.recordRollback("error", "empty_id")
		return ErrReservationNotFound
	}

	// We need the SKU to restore stock, get reservation data first
	resKey := s.reservationKey(reservationID)
	resData, err := s.client.Get(ctx, resKey).Result()
	if err == redis.Nil {
		s.logger.WarnContext(ctx, "reservation not found for rollback",
			slog.String("reservation_id", reservationID),
		)
		s.metrics.recordRollback("error", "not_found")
		return ErrReservationNotFound
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to get reservation data",
			slog.String("reservation_id", reservationID),
			slog.String("error", err.Error()),
		)
		s.metrics.recordRollback("error", "get_error")
		return fmt.Errorf("failed to get reservation: %w", err)
	}

	// Parse reservation data to get SKU
	var data reservationData
	if err := json.Unmarshal([]byte(resData), &data); err != nil {
		s.logger.ErrorContext(ctx, "failed to parse reservation data",
			slog.String("reservation_id", reservationID),
			slog.String("error", err.Error()),
		)
		s.metrics.recordRollback("error", "parse_error")
		return fmt.Errorf("failed to parse reservation data: %w", err)
	}

	keys := []string{
		s.stockKey(data.SKU),
		resKey,
	}

	result, err := s.rollbackScriptSHA.Run(ctx, s.client, keys).Int()
	if err != nil {
		s.logger.ErrorContext(ctx, "rollback script execution failed",
			slog.String("reservation_id", reservationID),
			slog.String("error", err.Error()),
		)
		s.metrics.recordRollback("error", "script_error")
		return fmt.Errorf("rollback script failed: %w", err)
	}

	switch result {
	case 1:
		s.logger.InfoContext(ctx, "reservation rolled back",
			slog.String("reservation_id", reservationID),
			slog.String("sku", data.SKU),
			slog.Int("amount", data.Amount),
		)
		s.metrics.recordRollback("success", "")
		return nil
	case -1:
		// Reservation was deleted between our GET and script execution
		// This is a race condition but safe - stock was not restored
		s.logger.WarnContext(ctx, "reservation disappeared during rollback",
			slog.String("reservation_id", reservationID),
		)
		s.metrics.recordRollback("error", "race_condition")
		return ErrReservationNotFound
	default:
		s.metrics.recordRollback("error", "unknown_error")
		return fmt.Errorf("unexpected rollback script result: %d", result)
	}
}

// GetStock returns the current available stock for a SKU.
// Returns 0 if the stock key doesn't exist.
func (s *RedisSentinel) GetStock(ctx context.Context, sku string) (int64, error) {
	if sku == "" {
		return 0, ErrEmptyKey
	}

	result, err := s.client.Get(ctx, s.stockKey(sku)).Int64()
	if err == redis.Nil {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("failed to get stock: %w", err)
	}

	return result, nil
}

// SetStock sets the initial stock for a SKU.
// This is a helper method for initialization; in production,
// stock would typically be set by a separate admin service.
func (s *RedisSentinel) SetStock(ctx context.Context, sku string, amount int64) error {
	if sku == "" {
		return ErrEmptyKey
	}
	if amount < 0 {
		return ErrInvalidAmount
	}

	return s.client.Set(ctx, s.stockKey(sku), amount, 0).Err()
}

// Ensure RedisSentinel implements Sentinel interface
var _ Sentinel = (*RedisSentinel)(nil)
