package leaselie

import (
	"fmt"
	"iter"
	"time"
)

// Client is the code under test. It must reach the outside world only through
// its Node, and behave the same way each time it is given the same answers.
type Client func(n *Node) error

// Node is one client's view of the world. Each method is one step, and the
// client can be paused before any of them.
type Node struct {
	name  string
	world *world
	yield func(struct{}) bool
}

// aborted unwinds a client that Explore has given up on.
type aborted struct{}

func (n *Node) step() {
	if !n.yield(struct{}{}) {
		panic(aborted{})
	}
}

// Now reads this client's own clock, which can jump backwards.
func (n *Node) Now() time.Duration {
	n.step()
	now := n.world.now + n.world.skew[n.name]
	n.world.log("%s: now is %v", n.name, now)
	return now
}

// Acquire waits until the lease is free, then takes it.
func (n *Node) Acquire(name string, ttl time.Duration) Lease {
	n.step()
	lease := n.world.acquire(name, ttl)
	n.world.log("%s: acquire %s at %v, token %d", n.name, name, n.world.now, lease.Token)
	return lease
}

// Renew makes a lease you still hold run for ttl from now, with the same token.
// It returns ErrLost if the lease has already ended.
func (n *Node) Renew(lease Lease, ttl time.Duration) (Lease, error) {
	n.step()
	renewed, err := n.world.renew(lease, ttl)
	if err != nil {
		n.world.log("%s: renewal rejected, %v", n.name, err)
		return Lease{}, err
	}
	n.world.log("%s: renew %s until %v, token %d", n.name, lease.Name, renewed.Expires, lease.Token)
	return renewed, nil
}

// Release gives the lease up. Releasing a lease you have lost does nothing.
func (n *Node) Release(lease Lease) {
	n.step()
	n.world.release(lease)
	n.world.log("%s: release %s, token %d", n.name, lease.Name, lease.Token)
}

// Read returns the value, or "" if there is none.
func (n *Node) Read(key string) string {
	n.step()
	value := n.world.values[key]
	n.world.log("%s: read %s = %q", n.name, key, value)
	return value
}

// Write stores the value without checking who holds the lease.
func (n *Node) Write(key, value string) {
	n.step()
	n.world.store(key, value)
	n.world.log("%s: write %s = %q", n.name, key, value)
}

// ReadVersion is Read, and also returns the version of the value, which changes
// with every write to the key.
func (n *Node) ReadVersion(key string) (string, uint64) {
	n.step()
	value, version := n.world.values[key], n.world.writes[key]
	n.world.log("%s: read %s = %q at version %d", n.name, key, value, version)
	return value, version
}

// WriteIf stores the value only if the key is still at the given version, and
// otherwise returns ErrConflict. It needs no lease and does not look at tokens.
func (n *Node) WriteIf(key, value string, version uint64) error {
	n.step()
	if current := n.world.writes[key]; current != version {
		err := fmt.Errorf("%s: version %d, not %d: %w", key, current, version, ErrConflict)
		n.world.log("%s: write rejected, %v", n.name, err)
		return err
	}
	n.world.store(key, value)
	n.world.log("%s: write %s = %q over version %d", n.name, key, value, version)
	return nil
}

// ReadFenced is Read, but the store remembers the token and from then on
// rejects older ones for this key. It returns ErrStale if token is too old.
func (n *Node) ReadFenced(key string, token uint64) (string, error) {
	n.step()
	if err := n.world.fence(key, token); err != nil {
		n.world.log("%s: read rejected, %v", n.name, err)
		return "", err
	}
	value := n.world.values[key]
	n.world.log("%s: read %s = %q with token %d", n.name, key, value, token)
	return value, nil
}

// WriteFenced is Write, but returns ErrStale and stores nothing if the store
// has seen a newer token for this key.
func (n *Node) WriteFenced(key, value string, token uint64) error {
	n.step()
	if err := n.world.fence(key, token); err != nil {
		n.world.log("%s: write rejected, %v", n.name, err)
		return err
	}
	n.world.store(key, value)
	n.world.log("%s: write %s = %q with token %d", n.name, key, value, token)
	return nil
}

// runner drives one client a step at a time.
type runner struct {
	next func() (struct{}, bool)
	stop func()
	done bool
	err  error
}

// start runs the client up to, but not including, its first step.
func start(name string, w *world, client Client) *runner {
	r := &runner{}
	r.next, r.stop = iter.Pull(func(yield func(struct{}) bool) {
		defer func() {
			if p := recover(); p != nil && p != (aborted{}) {
				panic(p)
			}
		}()
		r.err = client(&Node{name: name, world: w, yield: yield})
	})
	r.step()
	return r
}

func (r *runner) step() {
	if _, more := r.next(); !more {
		r.done = true
	}
}
