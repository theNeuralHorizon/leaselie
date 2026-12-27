# leaselie

[![ci](https://github.com/theNeuralHorizon/leaselie/actions/workflows/ci.yml/badge.svg)](https://github.com/theNeuralHorizon/leaselie/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/theNeuralHorizon/leaselie.svg)](https://pkg.go.dev/github.com/theNeuralHorizon/leaselie)

A Go library that finds code which trusts a lock after it has expired.

A lock with a time limit says "this is yours for 10 seconds". Then your process pauses for 15
(garbage collection, a slow disk, a suspended VM), wakes up, and carries on as if it still held it.

This is a deposit that uses a real Redis lock library, and extends the lock right before it writes.
leaselie runs two of them and finds the order that loses money:

```
balance is 110, want 120
  A: acquire account at 0s, token 1
  A: read balance = "100" at version 0
  A: renew account until 10s, token 1
  A: paused until 10s
  B: acquire account at 10s, token 2
  B: read balance = "100" at version 0
  A: resumes
  A: write balance = "110"
  ...
  B: write balance = "110"
```

The Redis library is not at fault. A lock that expires cannot protect a store that never checks it.
[See the example](examples/redislock), which also has the fix.

**Want to feel it first?** [Break the Bank](https://theneuralhorizon.github.io/break-the-bank/) is a
browser game that runs on leaselie. You choose which server runs next, and try to lose the money.

## try it

Needs Go 1.26 or newer.

```
go get github.com/theNeuralHorizon/leaselie
```

Save this as `deposit_test.go` and run `go test`. It fails, and prints the steps that lose a deposit.

```go
package deposit

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/theNeuralHorizon/leaselie"
)

func deposit(n *leaselie.Node) error {
	lease := n.Acquire("account", 10*time.Second)
	defer n.Release(lease)
	balance, err := strconv.Atoi(n.Read("balance"))
	if err != nil {
		return err
	}
	return n.WriteFenced("balance", strconv.Itoa(balance+10), lease.Token)
}

func TestDeposit(t *testing.T) {
	start := map[string]string{"balance": "100"}
	_, err := leaselie.Explore(start, deposit, deposit, func(o leaselie.Outcome) error {
		want := 100
		for _, err := range o.Errs {
			if err == nil {
				want += 10 // this deposit reported success, so it must count
			}
		}
		if got := o.Values["balance"]; got != strconv.Itoa(want) {
			return fmt.Errorf("balance is %s, want %d", got, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
```

To fix it, read with `n.ReadFenced("balance", lease.Token)`, which also returns an error to check. The
store then knows about the newer lock before the old holder writes.

## how it works

leaselie runs two clients against a simulated lease service and store. It pauses one before every
step, past the end of its lease, and lets the other run for every possible number of steps. It checks
the result each time. Then it does it all again with the other client's clock set back. There is no
real waiting, and the same code always gives the same result.

## what it can try

| what goes wrong | how to ask for it |
|---|---|
| a client pauses past the end of its lease | always on |
| the other client's clock is set back | always on |
| both clients pause | `leaselie.WithPauses(2)` |
| a client dies half way | `leaselie.WithCrashes()` |
| a reply is lost, so the client cannot tell if the call worked | `leaselie.WithLostReplies()` |

It also works for code that renews its lock in the background, for code with no lock that writes only if a value is unchanged, for code that calls from
other goroutines, and one move at a time by hand. The [guide](docs/guide.md) covers these, the rules a
client must follow, and which common fixes hold.

## examples

- [redislock](examples/redislock): the deposit above, with the real library
- [redsync](examples/redsync): an option that lets a lock be extended after someone else had it
- [a job queue and a leader election](examples_test.go), each broken and then fixed

## what it cannot find

- Two clients, and one pause per schedule unless you ask for more. A bug that needs a third client
  will not be found.
- The only clock jump is one client's clock going back by exactly the length of the pause. Forward
  jumps, other sizes, drift and a lease service whose own clock jumps are not modelled.
- Steps take no time. The clock moves only for a pause or a wait.
- Background renewals fail only when the client pauses, and `Lost` always knows the truth. Real code
  hears about a lost lease late, so a pass does not cover acting on old news.
- No time passes between two calls to `TryAcquire`.
- Code that uses Redis, etcd or a real store needs a small adapter to run on a `Node`. The ones in the
  examples cover only the calls they use, for one key per lock and one Redis server.

## run the tests

```
go test ./...
go -C examples/redislock test ./...
go -C examples/redsync test ./...
```

## prior work

Martin Kleppmann's
[How to do distributed locking](https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html)
explains the pause problem and fencing tokens.

MIT licensed.
