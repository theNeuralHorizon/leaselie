# leaselie guide

The details behind the [README](../README.md).

## rules for a client

A client must do the same thing each time it gets the same answers, so it must not depend on the
real clock, random numbers or variables it keeps between runs. When `Explore` sees it do something
else, it returns `ErrNondeterministic`. It can only see this where two schedules give the same
answers.

A check that counts successes holds trivially for a client that never succeeds. So `Explore`
returns `ErrNeverSucceeded` in that case, and `Result.Succeeded` says in how many schedules each
client succeeded.

## renewing in the background

Many lock libraries keep a lease alive with a timer while you work. `KeepAlive` does the same:

```go
lease := n.Acquire("account", 10*time.Second)
renewal := n.KeepAlive(lease, 10*time.Second)
defer renewal.Stop()
```

While the client runs, the lease does not end and `Acquire` makes the other client wait. A pause
stops the renewals too, because they are part of the same process. So the lease can still end, and the
client wakes up without knowing. `renewal.Lost()` asks, but the client can be paused right after the
answer. In the tests:

| the deposit | result |
|---|---|
| renews in the background | loses a deposit |
| also asks `Lost` just before writing | loses a deposit |
| also sends its fencing token with the write | loses a deposit |
| sends its fencing token with the read and the write | holds, also with two pauses, crashes and lost replies |

Renewal makes it rarer to lose a lease. It does not make it safe to act as if you cannot.

The renewal starts one step after `Acquire`. If the other client asks for the lease in between, it
waits for the lease to run out, as it does for any lease that nobody renews.

If each client waits for a lease that the other keeps alive, `Explore` returns a failure with
`ErrDeadlock` and the steps that led there.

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
[examples/redislock](../examples/redislock) does that with [redislock](https://github.com/bsm/redislock),
a Redis lock for Go. A deposit takes the lock and extends it just before writing, and still loses
money, because the pause can come after the extension. The same failure is then replayed against an
in-process Redis that runs the library's own scripts. Making the database refuse a write based on an
old read fixes it, in every schedule with up to two pauses.

This is not a bug in redislock. A lock that expires cannot protect a store that never checks it.

[examples/redsync](../examples/redsync) runs [redsync](https://github.com/go-redsync/redsync), which makes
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
