// Package sentinel provides a high-performance, concurrency-safe library
// for flash sale inventory management using Redis.
//
// It implements the Two-Phase Reservation Pattern:
//   - Reserve: Atomically decrement "available" stock and create a temporary
//     reservation key with TTL
//   - Commit: Finalize the transaction and remove the reservation key
//   - Rollback: Return the reserved stock if the transaction fails
//
// All state-changing operations use Lua scripts executed server-side on Redis
// to guarantee atomicity without requiring client-side WATCH/MULTI blocks.
//
// Example usage:
//
//	client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
//	s := sentinel.New(client, sentinel.WithNamespace("flash_sale"))
//
//	// Set initial stock
//	client.Set(ctx, "flash_sale:stock:iphone15", 100, 0)
//
//	// Reserve 2 units for 5 minutes
//	resID, err := s.Reserve(ctx, "iphone15", 2, 5*time.Minute)
//	if err != nil {
//	    // Handle ErrInsufficientStock or other errors
//	}
//
//	// After payment succeeds
//	if err := s.Commit(ctx, resID); err != nil {
//	    // Handle commit error
//	}
//
//	// Or if payment fails
//	if err := s.Rollback(ctx, resID); err != nil {
//	    // Handle rollback error
//	}
package sentinel

import (
	"context"
	"errors"
	"time"
)

// Sentinel defines the interface for atomic inventory reservation operations.
// All implementations must guarantee thread-safety and atomicity.
type Sentinel interface {
	// Reserve atomically decrements stock and creates a temporary reservation.
	// The reservation will auto-expire after the specified TTL, automatically
	// rolling back the reserved stock.
	//
	// Parameters:
	//   - key: The SKU or product identifier
	//   - amount: Number of units to reserve (must be positive)
	//   - ttl: Duration before the reservation auto-expires
	//
	// Returns:
	//   - reservationID: Unique identifier for this reservation
	//   - error: ErrInsufficientStock if stock < amount, ErrInvalidAmount if amount <= 0
	Reserve(ctx context.Context, key string, amount int, ttl time.Duration) (reservationID string, err error)

	// Commit finalizes a reservation, making the stock deduction permanent.
	// This is idempotent - committing an already-committed or expired reservation
	// returns ErrReservationNotFound.
	//
	// Parameters:
	//   - reservationID: The ID returned from Reserve
	//
	// Returns:
	//   - error: ErrReservationNotFound if reservation doesn't exist or expired
	Commit(ctx context.Context, reservationID string) error

	// Rollback cancels a reservation and returns the stock to the pool.
	// This is idempotent - rolling back an already-committed or expired reservation
	// returns ErrReservationNotFound.
	//
	// Parameters:
	//   - reservationID: The ID returned from Reserve
	//
	// Returns:
	//   - error: ErrReservationNotFound if reservation doesn't exist or expired
	Rollback(ctx context.Context, reservationID string) error

	// GetStock returns the current available stock for a given key.
	// Returns 0 if the key doesn't exist.
	//
	// Parameters:
	//   - key: The SKU or product identifier
	//
	// Returns:
	//   - stock: Current available stock (0 if key doesn't exist)
	GetStock(ctx context.Context, key string) (int64, error)
}

// Predefined errors for sentinel operations.
// These are sentinel errors that can be checked using errors.Is().
var (
	// ErrInsufficientStock is returned when the requested amount exceeds available stock.
	ErrInsufficientStock = errors.New("insufficient stock")

	// ErrReservationNotFound is returned when attempting to commit or rollback
	// a reservation that doesn't exist (either expired or never created).
	ErrReservationNotFound = errors.New("reservation not found")

	// ErrReservationAlreadyCommitted is returned when attempting to commit
	// a reservation that was already committed. This provides idempotency.
	ErrReservationAlreadyCommitted = errors.New("reservation already committed")

	// ErrInvalidAmount is returned when the requested amount is zero or negative.
	ErrInvalidAmount = errors.New("amount must be positive")

	// ErrInvalidTTL is returned when the TTL is zero or negative.
	ErrInvalidTTL = errors.New("TTL must be positive")

	// ErrEmptyKey is returned when the key is empty.
	ErrEmptyKey = errors.New("key cannot be empty")
)

// Reservation represents a stock reservation with its metadata.
type Reservation struct {
	ID        string        `json:"id"`
	SKU       string        `json:"sku"`
	Amount    int           `json:"amount"`
	TTL       time.Duration `json:"ttl"`
	CreatedAt time.Time     `json:"created_at"`
}
