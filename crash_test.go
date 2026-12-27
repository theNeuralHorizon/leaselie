package leaselie

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// Two accounts hold 100 between them, whatever happens to a transfer.
func totalIs100(o Outcome) error {
	var from, to int
	if both, ok := o.Values["both"]; ok {
		fmt.Sscanf(both, "%d %d", &from, &to)
	} else {
		fmt.Sscan(o.Values["from"], &from)
		fmt.Sscan(o.Values["to"], &to)
	}
	if from+to != 100 {
		return fmt.Errorf("total is %d, want 100", from+to)
	}
	return nil
}

// twoWrites moves 10 with every read and write fenced, one account at a time.
func twoWrites(n *Node) error {
	lease := n.Acquire("transfer", 10*time.Second)
	var from, to int
	text, err := n.ReadFenced("from", lease.Token)
	if err != nil {
		return err
	}
	fmt.Sscan(text, &from)
	if text, err = n.ReadFenced("to", lease.Token); err != nil {
		return err
	}
	fmt.Sscan(text, &to)
	if err := n.WriteFenced("from", fmt.Sprint(from-10), lease.Token); err != nil {
		return err
	}
	return n.WriteFenced("to", fmt.Sprint(to+10), lease.Token)
}

// oneWrite moves 10 by replacing both accounts at once.
func oneWrite(n *Node) error {
	var from, to int
	text, version := n.ReadVersion("both")
	fmt.Sscanf(text, "%d %d", &from, &to)
	return n.WriteIf("both", fmt.Sprintf("%d %d", from-10, to+10), version)
}

func TestExploreWithCrashes(t *testing.T) {
	// Nobody else moves money, so a pause does no harm here. Only a crash does.
	watch := func(n *Node) error { n.Read("from"); return nil }
	accounts := map[string]string{"from": "100", "to": "0"}
	if _, err := Explore(accounts, twoWrites, watch, totalIs100); err != nil {
		t.Fatal(err)
	}
	_, err := Explore(accounts, twoWrites, watch, totalIs100, WithCrashes())
	var failure *Failure
	if !errors.As(err, &failure) {
		t.Fatalf("want a crash between the writes to lose money, got %v", err)
	}
	t.Log(err)

	start := map[string]string{"both": "100 0"}
	plain, err := Explore(start, oneWrite, oneWrite, totalIs100)
	if err != nil {
		t.Fatal(err)
	}
	crashed := 0
	res, err := Explore(start, oneWrite, oneWrite, func(o Outcome) error {
		for i, err := range o.Errs {
			if errors.Is(err, ErrCrashed) {
				crashed++
				if o.Errs[1-i] != nil {
					return fmt.Errorf("the survivor failed: %w", o.Errs[1-i])
				}
			}
		}
		return totalIs100(o)
	}, WithCrashes())
	if err != nil {
		t.Fatal(err)
	}
	// Each client has 2 steps to die before, with the clocks agreeing or not.
	if crashed != 8 || res.Schedules != plain.Schedules+crashed {
		t.Fatalf("want 8 crashes on top of %d schedules, got %d in %d", plain.Schedules, crashed, res.Schedules)
	}
}
