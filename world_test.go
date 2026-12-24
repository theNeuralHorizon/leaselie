package leaselie

import (
	"errors"
	"testing"
)

func TestExploreTriesBothClientsAsTheSlowOne(t *testing.T) {
	good, bad := deposit(fencedRead, fencedWrite), deposit(plainRead, plainWrite)
	for _, pair := range [][2]Client{{good, bad}, {bad, good}} {
		start := map[string]string{"balance": "100"}
		if _, err := Explore(start, pair[0], pair[1], everyDepositCounts); err == nil {
			t.Error("missed the client that ignores its token")
		}
	}
}

func TestExplorePausesEachClientPastItsLease(t *testing.T) {
	// The idle client never takes the lease, so only a pause can move the clock.
	idle := func(*Node) error { return nil }
	overrun := errors.New("acted after the lease expired")
	holder := func(n *Node) error {
		lease := n.Acquire("l", ttl)
		if n.Now() >= lease.Expires {
			return overrun
		}
		return nil
	}
	check := func(o Outcome) error { return errors.Join(o.Errs[0], o.Errs[1]) }
	for _, pair := range [][2]Client{{holder, idle}, {idle, holder}} {
		if _, err := Explore(nil, pair[0], pair[1], check); !errors.Is(err, overrun) {
			t.Errorf("the holder was never paused past its lease: %v", err)
		}
	}
}

func TestExploreStopsEndlessClients(t *testing.T) {
	spin := func(n *Node) error {
		for {
			n.Now()
		}
	}
	_, err := Explore(nil, spin, spin, func(Outcome) error { return nil })
	if !errors.Is(err, ErrTooManySteps) {
		t.Fatalf("got %v", err)
	}
}

func TestLeaseIsExclusiveUntilItExpires(t *testing.T) {
	w := newWorld(nil)
	first := w.acquire("l", ttl)
	second := w.acquire("l", ttl)
	if second.Token <= first.Token || w.now < first.Expires {
		t.Fatalf("second lease granted early: %+v then %+v at %v", first, second, w.now)
	}
	w.release(first) // stale, so it must not free the second lease
	third := w.acquire("l", ttl)
	if w.now < second.Expires {
		t.Fatal("a stale release freed someone else's lease")
	}
	w.release(third)
	before := w.now
	if w.acquire("l", ttl); w.now != before {
		t.Fatal("release did not free the lease")
	}
}

func TestFenceRejectsOnlyOlderTokens(t *testing.T) {
	w := newWorld(nil)
	for _, step := range []struct {
		key   string
		token uint64
		stale bool
	}{{"a", 2, false}, {"a", 2, false}, {"a", 1, true}, {"b", 1, false}, {"a", 3, false}} {
		if err := w.fence(step.key, step.token); errors.Is(err, ErrStale) != step.stale {
			t.Errorf("%+v: got %v", step, err)
		}
	}
}
