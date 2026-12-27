package statement

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-redsync/redsync/v4"
	"github.com/go-redsync/redsync/v4/redis"

	"github.com/theNeuralHorizon/leaselie"
)

const expiry = 10 * time.Second

// fake is one Redis server, answered from a Node. The Lua is not run: each
// script is recognised and does the same to a lease.
type fake struct {
	redis.Conn // nil, so that any other call panics
	call       leaselie.Call
	held       map[string]leaselie.Lease // by the lock's value
}

func (f *fake) Get(context.Context) (redis.Conn, error) { return conn{f}, nil }

type conn struct{ *fake }

func (conn) Get(string) (string, error) { panic("not used") }
func (conn) Close() error               { return nil }

func (c conn) SetNX(name, value string, ttl time.Duration) (bool, error) {
	var lease leaselie.Lease
	var err error
	if stopped := c.call(func(n *leaselie.Node) { lease, err = n.TryAcquire(name, ttl) }); stopped != nil {
		return false, stopped
	}
	if errors.Is(err, leaselie.ErrHeld) {
		return false, nil
	}
	if err == nil {
		c.held[value] = lease
	}
	return err == nil, err
}

func (c conn) Eval(script *redis.Script, args ...any) (any, error) {
	name, value := args[0].(string), args[1].(string)
	if strings.Contains(script.Src, `"DEL"`) {
		// Release does not say whether the lease was still held, but Renew does.
		var err error
		stopped := c.call(func(n *leaselie.Node) {
			if _, err = n.Renew(c.held[value], expiry); err == nil {
				n.Release(c.held[value])
			}
		})
		if errors.Is(err, leaselie.ErrLost) {
			return int64(0), stopped
		}
		return int64(1), errors.Join(stopped, err)
	}
	if !strings.Contains(script.Src, `"PEXPIRE"`) {
		panic("unexpected script: " + script.Src)
	}
	ttl := time.Duration(args[2].(int)) * time.Millisecond
	var err error
	if stopped := c.call(func(n *leaselie.Node) { _, err = n.Renew(c.held[value], ttl) }); stopped != nil {
		return nil, stopped
	}
	if !errors.Is(err, leaselie.ErrLost) {
		return int64(1), err
	}
	if !strings.Contains(script.Src, `"NX"`) {
		return int64(0), nil
	}
	// The script does this in the same step. Two steps change nothing: once
	// the lease is lost it stays lost, so only the second one matters.
	locked, err := c.SetNX(name, value, ttl)
	if locked {
		return int64(1), err
	}
	return int64(0), err
}

// store is a Store on a Node.
type store struct{ call leaselie.Call }

func (s store) Read(key string) (value string, err error) {
	err = s.call(func(n *leaselie.Node) { value = n.Read(key) })
	return value, err
}

func (s store) Write(key, value string) error {
	return s.call(func(n *leaselie.Node) { n.Write(key, value) })
}

type job func(context.Context, *redsync.Mutex, Store) error

func onNode(f job, opts ...redsync.Option) leaselie.Client {
	return leaselie.Concurrent(func(call leaselie.Call) error {
		locks := redsync.New(&fake{call: call, held: map[string]leaselie.Lease{}})
		opts := append([]redsync.Option{redsync.WithExpiry(expiry)}, opts...)
		return f(context.Background(), locks.NewMutex("account", opts...), store{call})
	})
}

// nothingChanged wants the balance to be the same at the top and the bottom if
// both sides were told that they had the lock all along.
func nothingChanged(o leaselie.Outcome) error {
	if s := o.Values["statement"]; o.Errs == [2]error{} && s == "100 110" {
		return fmt.Errorf("the statement was printed with two balances: %s", s)
	}
	return nil
}

func TestPrint(t *testing.T) {
	start := map[string]string{"balance": "100"}

	res, err := leaselie.Explore(start, onNode(Print), onNode(Deposit), nothingChanged, leaselie.WithPauses(2))
	if err != nil {
		t.Fatalf("want the default Extend to notice a lost lock, got %v", err)
	}
	t.Logf("%+v", res)

	_, err = leaselie.Explore(start, onNode(Print, redsync.WithSetNXOnExtend()), onNode(Deposit), nothingChanged)
	var failure *leaselie.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("want WithSetNXOnExtend to hide it, got %v", err)
	}
	t.Log(err)
}
