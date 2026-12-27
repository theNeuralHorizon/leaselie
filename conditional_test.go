package leaselie

import (
	"errors"
	"strconv"
	"testing"
)

// versionedDeposit adds 10 without any lease, retrying until its write lands.
func versionedDeposit(n *Node) error {
	for {
		text, version := n.ReadVersion("balance")
		balance, err := strconv.Atoi(text)
		if err != nil {
			return err
		}
		err = n.WriteIf("balance", strconv.Itoa(balance+10), version)
		if !errors.Is(err, ErrConflict) {
			return err
		}
	}
}

func TestExploreConditionalWrite(t *testing.T) {
	start := map[string]string{"balance": "100"}
	res, err := Explore(start, versionedDeposit, versionedDeposit, everyDepositCounts)
	if err != nil {
		t.Fatal(err)
	}
	if res.Succeeded != [2]int{res.Schedules, res.Schedules} {
		t.Fatalf("a retried deposit should always land, got %+v", res)
	}
}

func TestWriteIf(t *testing.T) {
	// Each step changes the key and then expects the old version to be refused,
	// whichever kind of write made the change, even one storing the same value.
	writes := map[string]func(n *Node) error{
		"Write":       func(n *Node) error { n.Write("k", "same"); return nil },
		"WriteFenced": func(n *Node) error { return n.WriteFenced("k", "same", 1) },
		"WriteIf": func(n *Node) error {
			_, v := n.ReadVersion("k")
			return n.WriteIf("k", "same", v)
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			client := func(n *Node) error {
				_, old := n.ReadVersion("k")
				if err := write(n); err != nil {
					return err
				}
				if err := n.WriteIf("k", "stale", old); !errors.Is(err, ErrConflict) {
					return errors.New("stale version was accepted")
				}
				if value, _ := n.ReadVersion("k"); value != "same" {
					return errors.New("refused write changed the value")
				}
				return nil
			}
			r := start("A", newWorld(map[string]string{"k": "same"}), client, &behaviour{})
			defer r.stop()
			if advance([2]*runner{r}, 0, MaxSteps); !r.done || r.err != nil {
				t.Fatal(r.done, r.err)
			}
		})
	}
}
