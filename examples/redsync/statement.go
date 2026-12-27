// Package statement is ordinary code that locks with
// github.com/go-redsync/redsync. Its tests run it, and the real redsync, under
// leaselie.
package statement

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-redsync/redsync/v4"
)

// Store is the part of the database this package needs.
type Store interface {
	Read(key string) (string, error)
	Write(key, value string) error
}

// Print reads the balance at the top and the bottom of a statement. Then it
// extends the lock, to be sure that nobody else had it in the meantime, and
// only prints the statement if that works.
func Print(ctx context.Context, lock *redsync.Mutex, db Store) error {
	if err := lock.TryLockContext(ctx); err != nil {
		return fmt.Errorf("lock the account: %w", err)
	}
	top, err := db.Read("balance")
	if err != nil {
		return fmt.Errorf("read the balance: %w", err)
	}
	bottom, err := db.Read("balance")
	if err != nil {
		return fmt.Errorf("read the balance again: %w", err)
	}
	if held, err := lock.ExtendContext(ctx); !held {
		return errors.Join(errors.New("the lock was lost"), err)
	}
	return db.Write("statement", top+" "+bottom)
}

// Deposit changes the balance and gives the lock back. It returns an error if it
// no longer had the lock, because someone may then have read the balance while
// it changed.
func Deposit(ctx context.Context, lock *redsync.Mutex, db Store) error {
	if err := lock.TryLockContext(ctx); err != nil {
		return fmt.Errorf("lock the account: %w", err)
	}
	if err := db.Write("balance", "110"); err != nil {
		return fmt.Errorf("write the balance: %w", err)
	}
	if held, err := lock.UnlockContext(ctx); !held {
		return errors.Join(errors.New("the lock was lost"), err)
	}
	return nil
}
