package leaselie

import "errors"

// ErrStopped means the client crashed or its schedule ended, so the call was
// not made. The code under test should return as it would for any other error.
var ErrStopped = errors.New("client stopped")

// Call runs do with the client's Node and waits for it to return. It can be
// used from any goroutine. It returns ErrStopped if do did not finish.
type Call func(do func(n *Node)) error

// Concurrent makes a Client from code that uses goroutines. Only the Node calls
// are explored: the code must wait for one before it makes the next, or their
// order depends on the Go scheduler and Explore may return ErrNondeterministic.
func Concurrent(f func(call Call) error) Client {
	type request struct {
		do   func(n *Node)
		done chan struct{}
	}
	return func(n *Node) error {
		requests := make(chan request)
		stopped := make(chan struct{})
		defer close(stopped) // also when step unwinds this client

		call := func(do func(n *Node)) error {
			r := request{do: do, done: make(chan struct{})}
			select {
			case requests <- r:
			case <-stopped:
				return ErrStopped
			}
			select {
			case <-r.done:
				return nil
			case <-stopped:
				return ErrStopped
			}
		}

		result := make(chan error, 1)
		go func() { result <- f(call) }()
		for {
			select {
			case r := <-requests:
				r.do(n)
				close(r.done)
			case err := <-result:
				return err
			}
		}
	}
}
