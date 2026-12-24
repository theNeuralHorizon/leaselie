# leaselie

A Go library that finds code which trusts a lock or lease after it has expired.

A lease says "you have this for 10 seconds". Then your process pauses for 15 (garbage
collection, a slow disk, a suspended VM), wakes up, and carries on as if it still held it.

leaselie runs two clients against a simulated lease service and store. It pauses one client
before every step, past the end of its lease, lets the other run for every possible number of
steps, and checks the result each time.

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

## what it found

Two clients each add 10 to a balance of 100. If both report success it must be 120.

| the client | result |
|---|---|
| takes the lease, then reads and writes | loses a deposit |
| also checks the expiry just before writing | loses a deposit |
| also sends its fencing token with the write | loses a deposit |
| sends its fencing token with the read and the write | holds in all 50 schedules |

The third row is easy to miss. The store can only reject an old token after it has seen a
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

## run the tests

Needs Go 1.26 or newer.

```
go test -v ./...
```

## what is missing

- Two clients and one pause per schedule. A bug that needs more will not be found.
- Both clients read the same clock, and it never jumps.
- Steps take no time. The clock moves only for a pause or a wait.
- `Acquire` always waits. There is no try-lock, renewal or lost reply.
- Clients must be written against `Node`. There is no adapter for Redis, etcd or a real store.

## prior work

Martin Kleppmann's
[How to do distributed locking](https://martin.kleppmann.com/2016/02/08/how-to-do-distributed-locking.html)
explains the pause problem and fencing tokens.
