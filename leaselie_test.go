package leaselie

import (
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"
)

const ttl = 10 * time.Second

type readFunc func(*Node, Lease) (string, error)
type writeFunc func(*Node, Lease, string) error

// deposit adds 10 to the balance using the given way to read and write.
func deposit(read readFunc, write writeFunc) Client {
	return func(n *Node) error {
		lease := n.Acquire("account", ttl)
		text, err := read(n, lease)
		if err != nil {
			return err
		}
		balance, err := strconv.Atoi(text)
		if err != nil {
			return err
		}
		if err := write(n, lease, strconv.Itoa(balance+10)); err != nil {
			return err
		}
		n.Release(lease)
		return nil
	}
}

func plainRead(n *Node, _ Lease) (string, error)  { return n.Read("balance"), nil }
func fencedRead(n *Node, l Lease) (string, error) { return n.ReadFenced("balance", l.Token) }
func fencedWrite(n *Node, l Lease, v string) error {
	return n.WriteFenced("balance", v, l.Token)
}
func plainWrite(n *Node, _ Lease, v string) error {
	n.Write("balance", v)
	return nil
}
func checkedWrite(n *Node, l Lease, v string) error {
	if n.Now() >= l.Expires {
		return errors.New("lease expired")
	}
	n.Write("balance", v)
	return nil
}

// everyDepositCounts wants 10 added for each client that reported success.
func everyDepositCounts(o Outcome) error {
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

func TestExploreDeposits(t *testing.T) {
	tests := []struct {
		name   string
		client Client
		safe   bool
	}{
		{"lease only", deposit(plainRead, plainWrite), false},
		{"expiry checked before the write", deposit(plainRead, checkedWrite), false},
		{"fenced write, plain read", deposit(plainRead, fencedWrite), false},
		{"fenced read and write", deposit(fencedRead, fencedWrite), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := map[string]string{"balance": "100"}
			res, err := Explore(start, tt.client, tt.client, everyDepositCounts)
			var failure *Failure
			if !tt.safe && !errors.As(err, &failure) {
				t.Fatalf("want a Failure, got %v", err)
			}
			if tt.safe && err != nil {
				t.Fatal(err)
			}
			t.Log(res.Schedules, err)
		})
	}
}
