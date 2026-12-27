// Package leaselie finds code that trusts a lease after it has expired.
//
// It runs two clients against a simulated lease service and store, pauses one
// of them at every step for longer than its lease, and checks the result. It
// then does it all again with the other client's clock set back.
package leaselie

import (
	"errors"
	"fmt"
	"maps"
	"time"
)

// ErrStale means the store has already seen a newer token for the key.
var ErrStale = errors.New("stale token")

// ErrLost means the lease expired, was released or belongs to someone else.
var ErrLost = errors.New("lease lost")

// ErrHeld means someone else has the lease.
var ErrHeld = errors.New("lease held")

// ErrConflict means the value changed after the version was read.
var ErrConflict = errors.New("version conflict")

// Lease is exclusive until Expires, unless its holder is paused and keeps
// acting on it. A later lease always has a higher Token.
type Lease struct {
	Name    string
	Token   uint64
	Expires time.Duration // on the lease service's clock, which Node.Now may not match
}

// world is the lease service, the store and the clock. Only one client runs at
// a time, so it needs no lock.
type world struct {
	now    time.Duration            // the lease service's clock
	skew   map[string]time.Duration // how far each client's clock is from now
	tokens uint64
	leases map[string]Lease
	kept   map[string]kept // the leases that are renewed in the background
	values map[string]string
	seen   map[string]uint64 // highest token used on each key
	writes map[string]uint64 // how many times each key was written: its version
	trace  []string
}

func newWorld(start map[string]string) *world {
	values := maps.Clone(start)
	if values == nil {
		values = map[string]string{}
	}
	return &world{skew: map[string]time.Duration{}, leases: map[string]Lease{}, kept: map[string]kept{}, values: values, seen: map[string]uint64{}, writes: map[string]uint64{}}
}

func (w *world) log(format string, args ...any) {
	w.trace = append(w.trace, fmt.Sprintf(format, args...))
}

// acquire waits for the current lease to expire if it was not released.
func (w *world) acquire(name string, ttl time.Duration) Lease {
	if held, ok := w.leases[name]; ok {
		w.moveTo(held.Expires)
	}
	return w.grant(name, ttl)
}

// tryAcquire returns ErrHeld if the current lease has not ended.
func (w *world) tryAcquire(name string, ttl time.Duration) (Lease, error) {
	if held, ok := w.leases[name]; ok && w.now < held.Expires {
		return Lease{}, fmt.Errorf("%s, token %d: %w", name, held.Token, ErrHeld)
	}
	return w.grant(name, ttl), nil
}

func (w *world) grant(name string, ttl time.Duration) Lease {
	w.tokens++
	lease := Lease{Name: name, Token: w.tokens, Expires: w.now + ttl}
	w.leases[name] = lease
	return lease
}

// renew extends a lease that is still held. The token stays the same.
func (w *world) renew(lease Lease, ttl time.Duration) (Lease, error) {
	if !w.holds(lease) {
		return Lease{}, fmt.Errorf("%s, token %d: %w", lease.Name, lease.Token, ErrLost)
	}
	held := w.leases[lease.Name]
	held.Expires = w.now + ttl
	w.leases[lease.Name] = held
	return held, nil
}

// release ignores a lease that someone else has replaced.
func (w *world) release(lease Lease) {
	if w.leases[lease.Name].Token == lease.Token {
		delete(w.leases, lease.Name)
		delete(w.kept, lease.Name)
	}
}

// expireAll moves the clock to the moment the last lease runs out, or would if
// it were not renewed.
func (w *world) expireAll() {
	end := w.now
	for _, lease := range w.leases {
		end = max(end, lease.Expires)
	}
	w.moveTo(end)
}

// store sets the value and gives the key a new version.
func (w *world) store(key, value string) {
	w.values[key] = value
	w.writes[key]++
}

// fence records the token, or rejects it when a newer one was used on the key.
func (w *world) fence(key string, token uint64) error {
	if token < w.seen[key] {
		return fmt.Errorf("%s: token %d after %d: %w", key, token, w.seen[key], ErrStale)
	}
	w.seen[key] = token
	return nil
}
