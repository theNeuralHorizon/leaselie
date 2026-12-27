package leaselie

import (
	"errors"
	"testing"
	"time"
)

func TestTryAcquire(t *testing.T) {
	client := func(n *Node) error {
		first, err := n.TryAcquire("l", time.Second)
		if err != nil {
			return err
		}
		if _, err := n.TryAcquire("l", time.Second); !errors.Is(err, ErrHeld) {
			return errors.New("took a lease that is held")
		}
		if now := n.Now(); now != 0 {
			return errors.New("waited for the lease")
		}
		n.Release(first)
		second, err := n.TryAcquire("l", time.Second)
		if err != nil {
			return err
		}
		n.world.expireAll()
		third, err := n.TryAcquire("l", time.Second)
		if err != nil {
			return err
		}
		if first.Token >= second.Token || second.Token >= third.Token {
			return errors.New("tokens did not grow")
		}
		return nil
	}
	r := start("A", newWorld(nil), client, &behaviour{})
	defer r.stop()
	if advance([2]*runner{r}, 0, MaxSteps); !r.done || r.err != nil {
		t.Fatal(r.done, r.err)
	}
}

// A lost reply can leave the lease held by a client that does not know it.
func TestTryAcquireCanLoseItsReply(t *testing.T) {
	client := func(n *Node) error {
		if _, err := n.TryAcquire("l", time.Second); !errors.Is(err, ErrNoReply) {
			return nil
		}
		if _, err := n.TryAcquire("l", time.Second); errors.Is(err, ErrHeld) {
			n.Write("stuck", "yes")
		}
		return nil
	}
	stuck := false
	idle := func(n *Node) error { return nil }
	_, err := Explore(nil, client, idle, func(o Outcome) error {
		stuck = stuck || o.Values["stuck"] == "yes"
		return nil
	}, WithLostReplies())
	if err != nil || !stuck {
		t.Fatalf("want the lease held after a lost reply, got %v, %v", stuck, err)
	}
}
