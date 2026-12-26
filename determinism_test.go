package leaselie

import (
	"errors"
	"testing"
)

func TestExploreRejectsAClientThatChanges(t *testing.T) {
	// Each client depends on something other than what its Node tells it.
	calls := 0
	steps := func(n *Node) error {
		calls++
		for range calls % 3 {
			n.Read("x")
		}
		return nil
	}
	writes := 0
	value := func(n *Node) error {
		writes++
		n.Write("x", string(rune('a'+writes%2)))
		return nil
	}
	returns := 0
	result := func(n *Node) error {
		n.Read("x")
		if returns++; returns%2 == 0 {
			return errors.New("boom")
		}
		return nil
	}
	works := func(n *Node) error { n.Read("x"); return nil }

	for name, client := range map[string]Client{"steps": steps, "value": value, "result": result} {
		t.Run(name, func(t *testing.T) {
			// The check always fails: a schedule that cannot be replayed must
			// not be reported as a bug in the code under test.
			for _, ok := range []bool{true, false} {
				check := func(Outcome) error {
					if ok {
						return nil
					}
					return errors.New("broken")
				}
				_, err := Explore(nil, works, client, check)
				var failure *Failure
				if ok && !errors.Is(err, ErrNondeterministic) {
					t.Fatalf("want ErrNondeterministic, got %v", err)
				}
				if !ok && !errors.As(err, &failure) && !errors.Is(err, ErrNondeterministic) {
					t.Fatalf("got %v", err)
				}
			}
		})
	}
}

// Different answers may lead to different steps: that is not a change.
func TestExploreAllowsStepsThatDependOnAnswers(t *testing.T) {
	client := func(n *Node) error {
		if n.Read("x") == "" {
			n.Write("x", "seen")
		}
		return nil
	}
	if _, err := Explore(nil, client, client, func(Outcome) error { return nil }); err != nil {
		t.Fatal(err)
	}
}
