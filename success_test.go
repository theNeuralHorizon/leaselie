package leaselie

import (
	"errors"
	"strings"
	"testing"
)

// A check that only counts reported successes holds for a client that never
// succeeds, so Explore must not call that a pass.
func TestExploreRejectsAClientThatNeverSucceeds(t *testing.T) {
	boom := errors.New("boom")
	fails := func(n *Node) error { n.Read("x"); return boom }
	works := func(n *Node) error { n.Read("x"); return nil }
	ok := func(Outcome) error { return nil }

	tests := []struct {
		name string
		a, b Client
		who  string
	}{
		{"first", fails, works, "client A"},
		{"second", works, fails, "client B"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Explore(nil, tt.a, tt.b, ok)
			if !errors.Is(err, ErrNeverSucceeded) || !errors.Is(err, boom) {
				t.Fatalf("want ErrNeverSucceeded wrapping the client's error, got %v", err)
			}
			if !strings.Contains(err.Error(), tt.who) {
				t.Fatalf("want %s named, got %v", tt.who, err)
			}
			if res.Schedules == 0 {
				t.Fatal("want the schedules that ran to be counted")
			}
		})
	}
}

func TestExploreCountsSuccesses(t *testing.T) {
	works := func(n *Node) error { n.Read("x"); return nil }
	res, err := Explore(nil, works, works, func(Outcome) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if res.Succeeded != [2]int{res.Schedules, res.Schedules} {
		t.Fatalf("want every schedule counted for both, got %+v", res)
	}
}

// A failed check says more than a client that never succeeds, so it wins.
func TestExploreReportsTheFailedCheckFirst(t *testing.T) {
	fails := func(n *Node) error { n.Read("x"); return errors.New("boom") }
	_, err := Explore(nil, fails, fails, func(Outcome) error { return errors.New("broken") })
	var failure *Failure
	if !errors.As(err, &failure) {
		t.Fatalf("want a Failure, got %v", err)
	}
}
