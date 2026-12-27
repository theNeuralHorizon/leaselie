package leaselie_test

import (
	"fmt"
	"strconv"
	"time"

	"github.com/theNeuralHorizon/leaselie"
)

// deposit adds 10 to the balance. It always fences the write, and fenceRead
// says whether it fences the read as well.
func deposit(fenceRead bool) leaselie.Client {
	return func(n *leaselie.Node) error {
		lease := n.Acquire("account", 10*time.Second)
		text := ""
		if fenceRead {
			var err error
			if text, err = n.ReadFenced("balance", lease.Token); err != nil {
				return err
			}
		} else {
			text = n.Read("balance")
		}
		balance, err := strconv.Atoi(text)
		if err != nil {
			return err
		}
		return n.WriteFenced("balance", strconv.Itoa(balance+10), lease.Token)
	}
}

// everyDepositCounts wants 10 added for each client that reported success.
func everyDepositCounts(o leaselie.Outcome) error {
	want := 100
	for _, err := range o.Errs {
		if err == nil {
			want += 10
		}
	}
	if got := o.Values["balance"]; got != strconv.Itoa(want) {
		return fmt.Errorf("balance is %s, want %d", got, want)
	}
	return nil
}

func ExampleExplore() {
	start := map[string]string{"balance": "100"}
	for _, fenceRead := range []bool{false, true} {
		client := deposit(fenceRead)
		_, err := leaselie.Explore(start, client, client, everyDepositCounts)
		fmt.Printf("fenced read: %v, broken: %v\n", fenceRead, err != nil)
	}
	// Output:
	// fenced read: false, broken: true
	// fenced read: true, broken: false
}

// Renewing a lease in the background does not help a client that is paused.
func ExampleNode_KeepAlive() {
	start := map[string]string{"balance": "100"}
	client := func(n *leaselie.Node) error {
		lease := n.Acquire("account", 10*time.Second)
		renewal := n.KeepAlive(lease, 10*time.Second)
		defer renewal.Stop()
		balance, err := strconv.Atoi(n.Read("balance"))
		if err != nil {
			return err
		}
		if renewal.Lost() {
			return leaselie.ErrLost
		}
		n.Write("balance", strconv.Itoa(balance+10)) // a pause just before this is enough
		return nil
	}
	_, err := leaselie.Explore(start, client, client, everyDepositCounts)
	fmt.Println("broken:", err != nil)
	// Output:
	// broken: true
}
