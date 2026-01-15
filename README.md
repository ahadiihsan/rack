# Inventory Sentinel

[![Go Reference](https://pkg.go.dev/badge/github.com/ahadiihsanrasyidin/inventory-sentinel.svg)](https://pkg.go.dev/github.com/ahadiihsanrasyidin/inventory-sentinel)
[![Go Report Card](https://goreportcard.com/badge/github.com/ahadiihsanrasyidin/inventory-sentinel)](https://goreportcard.com/report/github.com/ahadiihsanrasyidin/inventory-sentinel)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)

> A high-performance, concurrency-safe Go library for **flash sale inventory deduction** using Redis and Lua scripts.

## Features

- 🚀 **Atomic Operations**: Uses Redis Lua scripts for true atomicity under high concurrency
- 🔒 **No Overselling**: Guaranteed stock protection even with thousands of concurrent requests
- ⏱️ **Auto-Expiring Reservations**: TTL-based reservations prevent stock lockup
- 📊 **Observability**: Built-in Prometheus metrics and structured logging (slog)
- 🏷️ **Namespace Isolation**: Run multiple flash sales on the same Redis instance
- ✅ **Idempotent Operations**: Safe to retry commits and rollbacks

## Installation

```bash
go get github.com/ahadiihsanrasyidin/inventory-sentinel
```

## Quick Start

For a complete runnable example, see [examples/basic/main.go](examples/basic/main.go).

```go
package main

import (
    "context"
    "log"
    "time"

    sentinel "github.com/ahadiihsanrasyidin/inventory-sentinel"
    "github.com/redis/go-redis/v9"
)

func main() {
    ctx := context.Background()

    // Connect to Redis
    client := redis.NewClient(&redis.Options{
        Addr: "localhost:6379",
    })

    // Create sentinel with namespace
    s := sentinel.New(client,
        sentinel.WithNamespace("flash_sale"),
    )

    // Initialize stock (typically done by admin service)
    s.SetStock(ctx, "iphone15", 100)

    // Reserve 2 units for 5 minutes
    reservationID, err := s.Reserve(ctx, "iphone15", 2, 5*time.Minute)
    if err != nil {
        if err == sentinel.ErrInsufficientStock {
            log.Println("Sorry, item is sold out!")
            return
        }
        log.Fatal(err)
    }
    log.Printf("Reserved! ID: %s\n", reservationID)

    // Process payment...
    paymentSuccess := processPayment()

    if paymentSuccess {
        // Commit the reservation
        if err := s.Commit(ctx, reservationID); err != nil {
            log.Fatal(err)
        }
        log.Println("Purchase complete!")
    } else {
        // Rollback - return stock to pool
        if err := s.Rollback(ctx, reservationID); err != nil {
            log.Fatal(err)
        }
        log.Println("Payment failed, stock restored")
    }
}

func processPayment() bool {
    // Your payment logic here
    return true
}
```

## Architecture

This library implements the **Two-Phase Reservation Pattern**:

```
┌──────────┐     Reserve     ┌──────────────┐     Lua Script     ┌───────┐
│  Client  │ ──────────────► │   Sentinel   │ ─────────────────► │ Redis │
└──────────┘                 └──────────────┘                    └───────┘
     │                              │                                 │
     │                              │ ◄─── reservationID ─────────────┤
     │                              │                                 │
     │                       (process payment)                        │
     │                              │                                 │
     ├── Commit ──────────────────► │ ───── Lua: delete key ─────────►│
     │   (if payment ok)            │                                 │
     │                              │                                 │
     └── Rollback ────────────────► │ ───── Lua: restore stock ──────►│
         (if payment fails)
```

### Why Lua Scripts?

Traditional `WATCH`/`MULTI` transactions in Redis require optimistic locking with client-side retries. Under the extreme concurrency of flash sales (thousands of requests per second), this causes:

- **Retry storms** as transactions fail and retry
- **Cascading failures** under load
- **Higher latency** from multiple round-trips

Lua scripts execute **atomically on the Redis server**, eliminating:
- The need for client-side retries
- Multiple round-trips per operation
- Race conditions between check and update


## Best Practices & Use Cases

### When to use Inventory Sentinel?
1.  **Flash Sales**: Critical usage. It prevents "overselling" when thousands of users compete for limited stock.
2.  **Regular Checkout**: Excellent for unified inventory management. Redis handles millions of keys efficiently, so managing thousands of SKUs is standard.
3.  **High-Traffic Drops**: Ticket sales, limited edition sneakers, etc.

### Integration Pattern

This library fits into the **Inventory Service** layer of your architecture:

1.  **Browse/Catalog**: Read stock from a Read-Replica DB or cached value (eventually consistent).
2.  **Add to Cart**: Optional check via `s.GetStock()`.
3.  **Checkout / Reservation**:
    - Call `s.Reserve()` to hold item.
    - ❌ If fail: Show "Sold Out" or "High Demand".
    - ✅ If success: Proceed to payment gateway.
4.  **Payment Success**:
    - Call `s.Commit()` to finalize deduction.
    - Asynchronously write the order to your SQL/NoSQL "source of truth" database.
5.  **Payment Failure**:
    - Call `s.Rollback()` to immediately release stock back to the pool.

## Configuration Options

```go
// Namespace for key isolation
sentinel.WithNamespace("flash_sale")

// Structured logging with slog
sentinel.WithLogger(slog.Default())

// Prometheus metrics
metrics := sentinel.NewMetrics(sentinel.DefaultMetricsOpts())
metrics.MustRegister(prometheus.DefaultRegisterer)
sentinel.WithMetrics(metrics)
```

## Prometheus Metrics

| Metric | Type | Description |
|--------|------|-------------|
| `inventory_sentinel_reserve_total` | Counter | Reserve attempts by status |
| `inventory_sentinel_commit_total` | Counter | Commit attempts by status |
| `inventory_sentinel_rollback_total` | Counter | Rollback attempts by status |
| `inventory_sentinel_operation_duration_seconds` | Histogram | Operation latency |

## Error Handling

```go
var (
    ErrInsufficientStock         // Stock < requested amount
    ErrReservationNotFound       // Reservation expired or doesn't exist
    ErrReservationAlreadyCommitted // Double-commit attempt
    ErrInvalidAmount             // Amount <= 0
    ErrInvalidTTL                // TTL <= 0
    ErrEmptyKey                  // Empty SKU key
)
```

All errors can be checked using `errors.Is()`:

```go
if errors.Is(err, sentinel.ErrInsufficientStock) {
    // Handle sold out
}
```

## Testing

The test suite uses `testcontainers-go` to run tests against a real Redis instance:

```bash
# Run all tests (requires Docker)
go test -v -race ./...

# Run specific concurrent load test
go test -v -run TestConcurrentReserve ./...
```

The concurrent load test spawns 50 goroutines competing for 1 item, verifying that exactly 1 succeeds.

## License

MIT License - see [LICENSE](LICENSE) for details.
