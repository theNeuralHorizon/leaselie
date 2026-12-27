// Package deposit is ordinary code that locks with github.com/bsm/redislock.
// Its test runs it, and the real redislock, under leaselie.
package deposit

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/bsm/redislock"
)

// Store is the part of the database that a deposit needs.
type Store interface {
	ReadVersion(key string) (value string, version uint64)
	Write(key, value string)
	WriteIf(key, value string, version uint64) error
}

const ttl = 10 * time.Second

// Locked adds 10 to the balance while it holds the lock. Just before it writes
// it extends the lock, which fails if the lock has been lost.
func Locked(ctx context.Context, locks *redislock.Client, db Store) error {
	return deposit(ctx, locks, db, func(balance string, _ uint64) error {
		db.Write("balance", balance)
		return nil
	})
}

// Checked is Locked, but the database also refuses the write if the balance
// has changed since it was read.
func Checked(ctx context.Context, locks *redislock.Client, db Store) error {
	return deposit(ctx, locks, db, func(balance string, version uint64) error {
		return db.WriteIf("balance", balance, version)
	})
}

func deposit(ctx context.Context, locks *redislock.Client, db Store, write func(balance string, version uint64) error) error {
	lock, err := locks.Obtain(ctx, "account", ttl, nil)
	if err != nil {
		return fmt.Errorf("lock the account: %w", err)
	}
	text, version := db.ReadVersion("balance")
	balance, err := strconv.Atoi(text)
	if err != nil {
		return fmt.Errorf("read the balance: %w", err)
	}
	if err := lock.Refresh(ctx, ttl, nil); err != nil {
		return fmt.Errorf("extend the lock: %w", err)
	}
	if err := write(strconv.Itoa(balance+10), version); err != nil {
		return fmt.Errorf("write the balance: %w", err)
	}
	// The deposit is done. If this fails the lock expires by itself.
	_ = lock.Release(ctx)
	return nil
}
