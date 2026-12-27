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

	past *behaviour // where this run is in the client's recorded behaviour
	lose loss       // the call that gets no reply, if any
	sent int        // how many calls that can fail it has made

	waiting bool // whether it is in Acquire and someone else is renewing the lease
	changed bool // whether it did something else than in an earlier run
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
	n.observe("now", fmt.Sprint(now))
	n.world.log("%s: now is %v", n.name, now)
	return now
}

// Acquire waits until the lease is free, then takes it.
func (n *Node) Acquire(name string, ttl time.Duration) Lease {
	n.step()
	n.waitFor(name)
	lease := n.world.acquire(name, ttl)
	n.observe(fmt.Sprintf("acquire %q %v", name, ttl), fmt.Sprint(lease.Token, lease.Expires))
	n.world.log("%s: acquire %s at %v, token %d", n.name, name, n.world.now, lease.Token)
	return lease
}

// TryAcquire takes the lease if it is free, and otherwise returns ErrHeld at
// once. It can also return ErrNoReply. No time passes between two tries, so a
// client that tries until it succeeds never finishes: use Acquire for that.
func (n *Node) TryAcquire(name string, ttl time.Duration) (Lease, error) {
	n.step()
	var lease Lease
	err := n.send(fmt.Sprintf("try to acquire %q %v", name, ttl), func() (string, error) {
		var err error
		if lease, err = n.world.tryAcquire(name, ttl); err != nil {
			n.world.log("%s: not acquired, %v", n.name, err)
			return "", err
		}
		n.world.log("%s: acquire %s at %v, token %d", n.name, name, n.world.now, lease.Token)
		return fmt.Sprint(lease.Token, lease.Expires), nil
	})
	if err != nil {
		return Lease{}, err
	}
	return lease, nil
}

// Renew makes a lease you still hold run for ttl from now, with the same token.
// It returns ErrLost if the lease has already ended, or ErrNoReply.
func (n *Node) Renew(lease Lease, ttl time.Duration) (Lease, error) {
	n.step()
	var renewed Lease
	err := n.send(fmt.Sprintf("renew %q %d %v", lease.Name, lease.Token, ttl), func() (string, error) {
		var err error
		if renewed, err = n.world.renew(lease, ttl); err != nil {
			n.world.log("%s: renewal rejected, %v", n.name, err)
			return "", err
		}
		n.world.log("%s: renew %s until %v, token %d", n.name, lease.Name, renewed.Expires, lease.Token)
		return fmt.Sprint(renewed.Expires), nil
	})
	if err != nil {
		return Lease{}, err
	}
	return renewed, nil
}

// Release gives the lease up. Releasing a lease you have lost does nothing.
func (n *Node) Release(lease Lease) {
	n.step()
	n.world.release(lease)
	n.observe(fmt.Sprintf("release %q %d", lease.Name, lease.Token), "")
	n.world.log("%s: release %s, token %d", n.name, lease.Name, lease.Token)
}

// Read returns the value, or "" if there is none.
func (n *Node) Read(key string) string {
	n.step()
	value := n.world.values[key]
	n.observe(fmt.Sprintf("read %q", key), value)
	n.world.log("%s: read %s = %q", n.name, key, value)
	return value
}

// Write stores the value without checking who holds the lease.
func (n *Node) Write(key, value string) {
	n.step()
	n.world.store(key, value)
	n.observe(fmt.Sprintf("write %q %q", key, value), "")
	n.world.log("%s: write %s = %q", n.name, key, value)
}

// ReadVersion is Read, and also returns the version of the value, which changes
// with every write to the key.
func (n *Node) ReadVersion(key string) (string, uint64) {
	n.step()
	value, version := n.world.values[key], n.world.writes[key]
	n.observe(fmt.Sprintf("read version %q", key), fmt.Sprintf("%q %d", value, version))
	n.world.log("%s: read %s = %q at version %d", n.name, key, value, version)
	return value, version
}

// WriteIf stores the value only if the key is still at the given version, and
// otherwise returns ErrConflict. It needs no lease and does not look at tokens.
// It can also return ErrNoReply.
func (n *Node) WriteIf(key, value string, version uint64) error {
	n.step()
	return n.send(fmt.Sprintf("write %q %q if %d", key, value, version), func() (string, error) {
		if current := n.world.writes[key]; current != version {
			err := fmt.Errorf("%s: version %d, not %d: %w", key, current, version, ErrConflict)
			n.world.log("%s: write rejected, %v", n.name, err)
			return "", err
		}
		n.world.store(key, value)
		n.world.log("%s: write %s = %q over version %d", n.name, key, value, version)
		return "", nil
	})
}

// ReadFenced is Read, but the store remembers the token and from then on
// rejects older ones for this key. It returns ErrStale if token is too old.
func (n *Node) ReadFenced(key string, token uint64) (string, error) {
	n.step()
	action := fmt.Sprintf("read %q with %d", key, token)
	if err := n.world.fence(key, token); err != nil {
		n.observe(action, "rejected "+err.Error())
		n.world.log("%s: read rejected, %v", n.name, err)
		return "", err
	}
	value := n.world.values[key]
	n.observe(action, "read "+value)
	n.world.log("%s: read %s = %q with token %d", n.name, key, value, token)
	return value, nil
}

// WriteFenced is Write, but returns ErrStale and stores nothing if the store
// has seen a newer token for this key. It can also return ErrNoReply.
func (n *Node) WriteFenced(key, value string, token uint64) error {
	n.step()
	return n.send(fmt.Sprintf("write %q %q with %d", key, value, token), func() (string, error) {
		if err := n.world.fence(key, token); err != nil {
			n.world.log("%s: write rejected, %v", n.name, err)
			return "", err
		}
		n.world.store(key, value)
		n.world.log("%s: write %s = %q with token %d", n.name, key, value, token)
		return "", nil
	})
}

// runner drives one client a step at a time.
type runner struct {
	node *Node
	next func() (struct{}, bool)
	stop func()
	done bool
	err  error
}

// start runs the client up to, but not including, its first step. past is what
// the client has done in earlier schedules.
func start(name string, w *world, client Client, past *behaviour) *runner {
	r := &runner{node: &Node{name: name, world: w, past: past}}
	r.next, r.stop = iter.Pull(func(yield func(struct{}) bool) {
		defer func() {
			if p := recover(); p != nil && p != (aborted{}) {
				panic(p)
			}
		}()
		r.node.yield = yield
		r.err = client(r.node)
		returned := "return"
		if r.err != nil {
			returned = "return an error"
		}
		r.node.observe(returned, "")
	})
	r.step()
	return r
}

func (r *runner) step() {
	if _, more := r.next(); !more {
		r.done = true
		r.node.world.stopRenewing(r.node.name)
	}
}
