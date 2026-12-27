# leaselie

A Go library that finds code which trusts a lock or lease after it has expired.

A lease says "you have this for 10 seconds". Then your process pauses for 15 (garbage
collection, a slow disk, a suspended VM), wakes up, and carries on as if it still held it.

leaselie runs two clients against a simulated lease service and store. It pauses one client
before every step, past the end of its lease, lets the other run for every possible number of
steps, and checks the result each time. Then it does it all again with the other client's clock
set back by the length of the pause.

## use it

```go
deposit := func(n *leaselie.Node) error {
	lease := n.Acquire("account", 10*time.Second)
	balance, _ := strconv.Atoi(n.Read("balance"))
	if err := n.WriteFenced("balance", strconv.Itoa(balance+10), lease.Token); err != nil {
		return err
	}
	n.Release(lease)
	return nil
}

start := map[string]string{"balance": "100"}
_, err := leaselie.Explore(start, deposit, deposit, func(o leaselie.Outcome) error {
	// return an error if o.Values does not match the deposits that succeeded
})
```

A client must do the same thing each time it gets the same answers, so it must not depend on the
real clock, random numbers or variables it keeps between runs. When `Explore` sees it do something
else, it returns `ErrNondeterministic`. It can only see this where two schedules give the same
answers.

A check that counts successes holds trivially for a client that never succeeds. So `Explore`
returns `ErrNeverSucceeded` in that case, and `Result.Succeeded` says in how many schedules each
client succeeded.

## without a lease

If your store can write only when a value is unchanged, such as `UPDATE ... WHERE version = ?`,
model that with `ReadVersion` and `WriteIf`. `WriteIf` returns `ErrConflict` if the key was written
in between. In the tests, two deposits that retry on a conflict hold in every schedule with no
lease at all.

## more than one pause

`Explore(start, a, b, check, leaselie.WithPauses(2))` also tries schedules where a client is paused,
and then the other one is too. Some bugs need that: a client that handles one conflict and gives up
on the second passes every one-pause schedule. Each extra pause multiplies the number of schedules.

## crashes

`leaselie.WithCrashes()` also tries stopping a client for good before every step, then letting the
other one finish. The crashed client's error is `ErrCrashed`, and whatever it had written stays
written. In the tests this catches a transfer that takes money out of one account and dies before
paying it into the other, although no pause can break it.

## lost replies

`leaselie.WithLostReplies()` also tries losing one reply per schedule. `TryAcquire`, `Renew`,
`WriteFenced` or `WriteIf` returns `ErrNoReply`, and the call either took effect or never arrived. The client cannot
tell which. In the tests, a deposit that retries pays twice and one that assumes success pays
nothing. One that writes its own id next to the balance, and looks for it before retrying, holds.

## real code

Code that reaches the outside world through an interface can run on a `Node` unchanged.
[examples/redislock](examples/redislock) does that with [redislock](https://github.com/bsm/redislock),
a Redis lock for Go. A deposit takes the lock and extends it just before writing, and still loses
money, because the pause can come after the extension. The same failure is then replayed against an
in-process Redis that runs the library's own scripts. Making the database refuse a write based on an
old read fixes it, in every schedule with up to two pauses.

This is not a bug in redislock. A lock that expires cannot protect a store that never checks it.

[examples/redsync](examples/redsync) runs [redsync](https://github.com/go-redsync/redsync), which makes
each call in a new goroutine. One client reads a balance twice, extends the lock to be sure nobody
else had it, and prints both. With redsync's defaults that holds in every schedule with up to two
pauses. With its `WithSetNXOnExtend` option it does not: the lock can expire, someone else can take
it, change the balance and give it back, and the extension still reports success. That is how the
option is meant to work, since it sets the key again if it is gone. But it means that a successful
extension no longer says that you had the lock all along. The same thing is then shown on three
in-process Redis servers running redsync's own scripts.

If the code makes its calls from other goroutines, wrap it with `leaselie.Concurrent`. It must still
wait for one call before making the next, and must not wait on the real clock.

## by hand

`Explore` picks the schedules. With `leaselie.NewSim` you pick: step, pause or crash either client, or
lose a reply, and look at the state after each move.

## examples

[examples_test.go](examples_test.go) has two more, each broken and then fixed:

- a job queue that must send an email exactly once, even if a worker dies or a reply is lost
- two servers taking turns as leader, where the old one must not overwrite the new one's work

## what it found

Two clients each add 10 to a balance of 100. If both report success it must be 120.

| the client | result |
|---|---|
| takes the lease, then reads and writes | loses a deposit |
| also checks the expiry just before writing | loses a deposit |
| renews the lease just before writing | loses a deposit |
| takes the lease and sends its fencing token with the write | loses a deposit |
| sends its fencing token with the read and the write | holds in all 100 schedules |
| fences both with a timestamp from its own clock | loses a deposit, but only when a clock jumps |
| makes that timestamp unique to the client | holds in all 99 schedules |

The fourth row is easy to miss. The store can only reject an old token after it has seen a
newer one, and a plain read does not show it one:

```
balance is 110, want 120
  A: acquire account at 0s, token 1
  A: paused until 10s
  B: acquire account at 10s, token 2
  B: read balance = "100"
  A: resumes
  A: read balance = "100"
  A: write balance = "110" with token 1
  A: release account, token 1
  B: write balance = "110" with token 2
  B: release account, token 2
```

The sixth row passes every schedule where the clocks agree. It breaks when the second holder's
clock is set back and reads the same time the first one saw. Both then carry the same token, and
the store cannot tell them apart:

```
balance is 110, want 120
  A: acquire account at 0s, token 1
  A: now is 0s
  A: paused until 10s
  B: clock set back 10s
  B: acquire account at 10s, token 2
  B: now is 0s
  B: read balance = "100" with token 0
  A: resumes
  A: read balance = "100" with token 0
  A: write balance = "110" with token 0
  B: write balance = "110" with token 0
```

Schedules without a clock jump run first, so if a trace mentions one, pauses alone were not enough.

## run the tests

Needs Go 1.26 or newer.

```
go test -v ./...
```

## what is missing

- Two clients, and one pause per schedule unless you ask for more. A bug that needs a third client
  will not be found.
- The only clock jump is one client's clock going back by exactly the length of the pause. Forward
  jumps, other sizes, drift and a lease service whose own clock jumps are not modelled.
- Steps take no time. The clock moves only for a pause or a wait.
- `Renew` never runs in the background, and no time passes between two calls to `TryAcquire`.
- Code that uses Redis, etcd or a real store needs a small adapter to run on a `Node`. The ones in the
  examples cover only the calls they use, for one key per lock and one Redis server.

## prior work

Martin Kleppmann's
[How to do distributed locking](https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html)
explains the pause problem and fencing tokens.
