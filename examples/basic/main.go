package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"time"

	sentinel "github.com/ahadiihsanrasyidin/inventory-sentinel"
	"github.com/redis/go-redis/v9"
)

func main() {
	// 1. Setup Context and Redis Connection
	ctx := context.Background()

	// Create a Redis client (ensure Redis is running on localhost:6379)
	client := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
	})
	defer client.Close()

	if err := client.Ping(ctx).Err(); err != nil {
		log.Fatalf("Failed to connect to Redis: %v", err)
	}

	// 2. Initialize the Sentinel
	// We use the "example" namespace to isolate keys
	s := sentinel.New(client,
		sentinel.WithNamespace("example"),
		sentinel.WithLogger(slog.New(slog.NewTextHandler(os.Stdout, nil))),
	)

	// 3. Setup Initial Stock
	// In a real app, this would be done by an inventory management service
	sku := "iphone-15-pro"
	initialStock := 5
	fmt.Printf("Setting stock for %s to %d\n", sku, initialStock)
	if err := s.SetStock(ctx, sku, int64(initialStock)); err != nil {
		log.Fatal(err)
	}

	// 4. Simulate a Purchase Flow
	fmt.Println("\n--- Starting Purchase Flow ---")

	// Step A: Request Reservation (Reserve phase)
	// We ask to reserve 1 item for 2 minutes
	fmt.Println("Attempting to reserve 1 item...")
	reservationID, err := s.Reserve(ctx, sku, 1, 2*time.Minute)
	if err != nil {
		if err == sentinel.ErrInsufficientStock {
			fmt.Println("❌ Sold out!")
			return
		}
		log.Fatalf("Reservation failed: %v", err)
	}
	fmt.Printf("✅ Reservation successful! ID: %s\n", reservationID)

	// Step B: Process Payment (Simulation)
	fmt.Println("Processing payment...")
	time.Sleep(500 * time.Millisecond) // Simulate network delay
	paymentSuccess := true             // Simulating success

	// Step C: Commit or Rollback
	if paymentSuccess {
		fmt.Println("Payment authorized. Committing reservation...")
		if err := s.Commit(ctx, reservationID); err != nil {
			log.Fatalf("Commit failed: %v", err)
		}
		fmt.Println("✅ Purchase complete! Stock permanently deducted.")
	} else {
		fmt.Println("Payment failed. Rolling back reservation...")
		if err := s.Rollback(ctx, reservationID); err != nil {
			log.Printf("Rollback failed: %v", err)
		}
		fmt.Println("Start restored to pool.")
	}

	// 5. Verify Remaining Stock
	remaining, _ := s.GetStock(ctx, sku)
	fmt.Printf("\nRemaining stock for %s: %d\n", sku, remaining)
}
