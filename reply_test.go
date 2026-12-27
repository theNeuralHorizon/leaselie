package leaselie

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// signedDeposit adds 10 and the client's id, so the value says who has paid.
// noReply decides what to do when the write gets no answer.
func signedDeposit(id string, noReply func(seen string) (done bool)) Client {
	return func(n *Node) error {
		unsure := false
		for {
			text, version := n.ReadVersion("balance")
			if unsure && noReply(text) {
				return nil
			}
			var balance int
			var paid string
			fmt.Sscan(text, &balance, &paid)
			err := n.WriteIf("balance", fmt.Sprintf("%d %s%s", balance+10, paid, id), version)
			if err == nil {
				return nil
			}
			unsure = unsure || errors.Is(err, ErrNoReply)
		}
	}
}

func TestExploreWithLostReplies(t *testing.T) {
	check := func(o Outcome) error {
		if !strings.HasPrefix(o.Values["balance"], "120 ") {
			return fmt.Errorf("balance is %s, want 120", o.Values["balance"])
		}
		return nil
	}
	start := map[string]string{"balance": "100 -"}
	tests := []struct {
		name    string
		noReply func(id string) func(string) bool
		wantLog string // in the trace of the failure, or "" if it should hold
	}{
		{"tries again", func(string) func(string) bool {
			return func(string) bool { return false }
		}, "reply is lost"},
		{"assumes it worked", func(string) func(string) bool {
			return func(string) bool { return true }
		}, "write rejected"}, // and the reply that said so was lost
		{"looks for its own id", func(id string) func(string) bool {
			return func(seen string) bool { return strings.Contains(seen, id) }
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := signedDeposit("a", tt.noReply("a")), signedDeposit("b", tt.noReply("b"))
			plain, err := Explore(start, a, b, check)
			if err != nil {
				t.Fatalf("want it to hold while every reply arrives, got %v", err)
			}
			res, err := Explore(start, a, b, check, WithLostReplies())
			if tt.wantLog == "" {
				if err != nil || res.Schedules <= plain.Schedules {
					t.Fatalf("want it to hold in more than %d schedules, got %d, %v", plain.Schedules, res.Schedules, err)
				}
				return
			}
			var failure *Failure
			if !errors.As(err, &failure) || !strings.Contains(err.Error(), tt.wantLog) {
				t.Fatalf("want a failure with %q in its trace, got %v", tt.wantLog, err)
			}
			t.Log(err)
		})
	}
}

// Each call that can go unanswered does so, both before and after it works.
func TestWithLostRepliesCoversEveryCall(t *testing.T) {
	calls := map[string]func(n *Node) error{
		"WriteIf":     func(n *Node) error { return n.WriteIf("k", "new", 0) },
		"WriteFenced": func(n *Node) error { return n.WriteFenced("k", "new", 1) },
		"Renew": func(n *Node) error {
			_, err := n.Renew(n.Acquire("l", time.Second), time.Second)
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			got := map[string]bool{}
			client := func(n *Node) error { return call(n) }
			idle := func(n *Node) error { return nil }
			_, err := Explore(nil, client, idle, func(o Outcome) error {
				if errors.Is(o.Errs[0], ErrNoReply) {
					got[o.Values["k"]] = true
				}
				return nil
			}, WithLostReplies())
			if err != nil {
				t.Fatal(err)
			}
			if name == "Renew" && !got[""] || name != "Renew" && (!got[""] || !got["new"]) {
				t.Fatalf("missing a way to lose the reply, got %v", got)
			}
		})
	}
}
