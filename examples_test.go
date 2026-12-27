package leaselie_test

import (
	"errors"
	"fmt"
	"time"

	"github.com/theNeuralHorizon/leaselie"
)

// A worker takes a job, sends its email and marks the job done. The email must
// go out exactly once, even if a worker dies or a reply is lost.
func Example_jobQueue() {
	worker := func(send func(n *leaselie.Node) error) leaselie.Client {
		return func(n *leaselie.Node) error {
			lease := n.Acquire("job", 10*time.Second)
			if n.Read("job") == "done" {
				return nil
			}
			if err := send(n); err != nil {
				return err
			}
			return n.WriteFenced("job", "done", lease.Token)
		}
	}
	// The mail service sends whatever it is given.
	plain := func(n *leaselie.Node) error {
		sent, version := n.ReadVersion("emails")
		return n.WriteIf("emails", sent+"x", version)
	}
	// The mail service ignores a second request with the same key.
	withKey := func(n *leaselie.Node) error {
		err := n.WriteIf("emails", "x", 0)
		if errors.Is(err, leaselie.ErrConflict) {
			return nil
		}
		return err
	}
	sentOnce := func(o leaselie.Outcome) error {
		if o.Values["job"] == "done" && o.Values["emails"] != "x" || len(o.Values["emails"]) > 1 {
			return fmt.Errorf("job is %q after %d emails", o.Values["job"], len(o.Values["emails"]))
		}
		return nil
	}

	for _, c := range []struct {
		name string
		send func(n *leaselie.Node) error
	}{{"plain", plain}, {"with a key", withKey}} {
		w := worker(c.send)
		_, err := leaselie.Explore(nil, w, w, sentOnce, leaselie.WithCrashes(), leaselie.WithLostReplies())
		fmt.Printf("%s: broken %v\n", c.name, err != nil)
	}
	// Output:
	// plain: broken true
	// with a key: broken false
}

// Two servers take turns as the leader, and the leader publishes the
// configuration. An old leader must not replace what a newer one published.
func Example_leader() {
	leader := func(publish func(n *leaselie.Node, config string, term uint64) error) leaselie.Client {
		return func(n *leaselie.Node) error {
			lease, err := n.TryAcquire("leader", 10*time.Second)
			if err != nil {
				return err // someone else leads
			}
			if lease, err = n.Renew(lease, 10*time.Second); err != nil {
				return err
			}
			return publish(n, fmt.Sprintf("from term %d", lease.Token), lease.Token)
		}
	}
	unchecked := func(n *leaselie.Node, config string, _ uint64) error {
		n.Write("config", config)
		return nil
	}
	fenced := func(n *leaselie.Node, config string, term uint64) error {
		return n.WriteFenced("config", config, term)
	}
	newestWins := func(o leaselie.Outcome) error {
		if o.Errs[0] == nil && o.Errs[1] == nil && o.Values["config"] != "from term 2" {
			return fmt.Errorf("both published, but the configuration is %s", o.Values["config"])
		}
		return nil
	}

	for _, c := range []struct {
		name    string
		publish func(n *leaselie.Node, config string, term uint64) error
	}{{"renew, then write", unchecked}, {"fenced write", fenced}} {
		l := leader(c.publish)
		_, err := leaselie.Explore(nil, l, l, newestWins)
		fmt.Printf("%s: broken %v\n", c.name, err != nil)
	}
	// Output:
	// renew, then write: broken true
	// fenced write: broken false
}
