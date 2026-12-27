package leaselie

import (
	"errors"
	"fmt"
	"time"
)

// ErrDeadlock means each client is waiting for a lease that never ends.
var ErrDeadlock = errors.New("deadlock")

// Renewal keeps a lease alive in the background.
type Renewal struct {
	node  *Node
	lease Lease
}

// kept is a lease that a running client renews.
type kept struct {
	owner string
	token uint64
	ttl   time.Duration
}

// KeepAlive renews the lease in the background, as many lock libraries do. It
// lasts until the lease is released, Stop is called or the client returns. As
// long as the client runs, the lease does not end, and Acquire makes others
// wait. A pause stops the renewals too, so it still ends the lease.
//
// Renewals never fail while the client runs. A failed one looks to the client
// like a pause: its lease has ended and it carries on.
func (n *Node) KeepAlive(lease Lease, ttl time.Duration) *Renewal {
	n.step()
	_, err := n.world.renew(lease, ttl)
	if err == nil {
		n.world.kept[lease.Name] = kept{owner: n.name, token: lease.Token, ttl: ttl}
		n.world.log("%s: keeps %s alive, token %d", n.name, lease.Name, lease.Token)
	} else {
		n.world.log("%s: cannot keep the lease alive, %v", n.name, err)
	}
	n.observe(fmt.Sprintf("keep alive %q %d %v", lease.Name, lease.Token, ttl), "")
	return &Renewal{node: n, lease: lease}
}

// Lost says whether the lease has ended. A real renewal finds out later than
// this, so code that passes may still act on old news. The client can also be
// paused between asking and acting.
func (r *Renewal) Lost() bool {
	n := r.node
	n.step()
	lost := !n.world.holds(r.lease)
	n.observe(fmt.Sprintf("lost %q %d", r.lease.Name, r.lease.Token), fmt.Sprint(lost))
	if lost {
		n.world.log("%s: finds that it lost %s, token %d", n.name, r.lease.Name, r.lease.Token)
	} else {
		n.world.log("%s: still has %s, token %d", n.name, r.lease.Name, r.lease.Token)
	}
	return lost
}

// Stop ends the renewals but not the lease, which then runs out by itself.
func (r *Renewal) Stop() {
	n := r.node
	n.step()
	if n.world.kept[r.lease.Name].token == r.lease.Token {
		delete(n.world.kept, r.lease.Name)
	}
	n.observe(fmt.Sprintf("stop renewing %q %d", r.lease.Name, r.lease.Token), "")
	n.world.log("%s: stops renewing %s, token %d", n.name, r.lease.Name, r.lease.Token)
}

// waitFor lets the other client run until nobody keeps the lease alive.
func (n *Node) waitFor(name string) {
	for {
		if _, ok := n.world.kept[name]; !ok {
			n.waiting = false
			return
		}
		if !n.waiting {
			n.world.log("%s: waits for %s", n.name, name)
		}
		n.waiting = true
		n.step()
	}
}

// moveTo moves the clock, and renews the leases that are kept alive.
func (w *world) moveTo(now time.Duration) {
	w.now = max(w.now, now)
	for name, k := range w.kept {
		lease := w.leases[name]
		lease.Expires = max(lease.Expires, w.now+k.ttl)
		w.leases[name] = lease
	}
}

// stopRenewing ends every renewal by a client that is paused or done.
func (w *world) stopRenewing(owner string) {
	for name, k := range w.kept {
		if k.owner == owner {
			delete(w.kept, name)
		}
	}
}

// holds says whether the lease has not ended.
func (w *world) holds(lease Lease) bool {
	held, ok := w.leases[lease.Name]
	return ok && held.Token == lease.Token && w.now < held.Expires
}
