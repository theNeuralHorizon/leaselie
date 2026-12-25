package leaselie

import (
	"errors"
	"testing"
	"time"
)

// renewing wraps a write so that the lease is renewed just before it.
func renewing(write writeFunc) writeFunc {
	return func(n *Node, l Lease, v string) error {
		renewed, err := n.Renew(l, ttl)
		if err != nil {
			return err
		}
		return write(n, renewed, v)
	}
}

func TestExploreRenewalDoesNotReplaceFencing(t *testing.T) {
	start := map[string]string{"balance": "100"}
	unfenced := deposit(plainRead, renewing(plainWrite))
	_, err := Explore(start, unfenced, unfenced, everyDepositCounts)
	var failure *Failure
	if !errors.As(err, &failure) {
		t.Fatalf("missed the pause between renewing and writing: %v", err)
	}
	t.Log(err)

	fenced := deposit(fencedRead, renewing(fencedWrite))
	res, err := Explore(start, fenced, fenced, everyDepositCounts)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(res.Schedules)
}

func TestRenewExtendsOnlyALiveLease(t *testing.T) {
	w := newWorld(nil)
	first := w.acquire("l", ttl)
	w.now = first.Expires - time.Second
	renewed, err := w.renew(first, ttl)
	if err != nil || renewed.Token != first.Token || renewed.Expires != w.now+ttl {
		t.Fatalf("got %+v, %v", renewed, err)
	}
	second := w.acquire("l", ttl) // waits for the renewed lease, not the old one
	if w.now != renewed.Expires {
		t.Fatalf("second holder got in at %v, want %v", w.now, renewed.Expires)
	}
	if _, err := w.renew(renewed, ttl); !errors.Is(err, ErrLost) {
		t.Errorf("renewed a lease someone else holds: %v", err)
	}
	w.now = second.Expires
	if _, err := w.renew(second, ttl); !errors.Is(err, ErrLost) {
		t.Errorf("renewed an expired lease: %v", err)
	}
	third := w.acquire("l", ttl)
	w.release(third)
	if _, err := w.renew(third, ttl); !errors.Is(err, ErrLost) {
		t.Errorf("renewed a released lease: %v", err)
	}
}
