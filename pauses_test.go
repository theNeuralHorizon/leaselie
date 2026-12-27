package leaselie

import (
	"errors"
	"strconv"
	"testing"
)

// givesUp retries a conflict once, then writes without looking.
func givesUp(n *Node) error {
	for try := 0; ; try++ {
		text, version := n.ReadVersion("balance")
		balance, err := strconv.Atoi(text)
		if err != nil {
			return err
		}
		sum := strconv.Itoa(balance + 10)
		if try == 1 {
			n.Write("balance", sum)
			return nil
		}
		if err := n.WriteIf("balance", sum, version); !errors.Is(err, ErrConflict) {
			return err
		}
	}
}

func TestExploreWithPauses(t *testing.T) {
	twice := func(n *Node) error { return errors.Join(versionedDeposit(n), versionedDeposit(n)) }
	check := func(o Outcome) error {
		if got := o.Values["balance"]; got != "130" {
			return errors.New("balance is " + got + ", want 130")
		}
		return nil
	}
	start := map[string]string{"balance": "100"}

	one, err := Explore(start, givesUp, twice, check)
	if err != nil {
		t.Fatalf("one pause cannot interrupt it twice, got %v", err)
	}
	_, err = Explore(start, givesUp, twice, check, WithPauses(2))
	var failure *Failure
	if !errors.As(err, &failure) {
		t.Fatalf("want two pauses to break it, got %v", err)
	}
	t.Log(err)

	two, err := Explore(start, versionedDeposit, twice, check, WithPauses(2))
	if err != nil {
		t.Fatal(err)
	}
	if two.Schedules <= one.Schedules {
		t.Fatalf("want more schedules than %d, got %d", one.Schedules, two.Schedules)
	}
}

func TestWithPausesRejectsLessThanOne(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("want a panic")
		}
	}()
	WithPauses(0)
}
