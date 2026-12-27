package deposit

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bsm/redislock"
	"github.com/redis/go-redis/v9"

	"github.com/theNeuralHorizon/leaselie"
)

// scripter answers the scripts redislock sends to Redis from a Node. The Lua
// is not run: each script is recognised and does the same to a lease. It
// handles one key per lock.
type scripter struct {
	redis.Scripter // nil, so that any other call panics
	node           *leaselie.Node
	held           map[string]leaselie.Lease // by the lock's value
}

// EvalSha says the script is not loaded, so redislock sends its source.
func (s *scripter) EvalSha(ctx context.Context, _ string, _ []string, _ ...any) *redis.Cmd {
	cmd := redis.NewCmd(ctx)
	cmd.SetErr(redis.ErrNoScript)
	return cmd
}

func (s *scripter) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	cmd := redis.NewCmd(ctx)
	value := args[0].(string)
	var err error
	switch {
	case strings.Contains(script, `"msetnx"`):
		var lease leaselie.Lease
		if lease, err = s.node.TryAcquire(keys[0], millis(args[2])); err == nil {
			s.held[value] = lease
		}
	case strings.Contains(script, `"pexpire"`):
		_, err = s.node.Renew(s.held[value], millis(args[1]))
	case strings.Contains(script, `"del"`):
		s.node.Release(s.held[value])
	default:
		panic("unexpected script: " + script)
	}
	switch {
	case errors.Is(err, leaselie.ErrHeld), errors.Is(err, leaselie.ErrLost):
		cmd.SetErr(redis.Nil) // the script returned false
	case err != nil:
		cmd.SetErr(err)
	default:
		cmd.SetVal("OK")
	}
	return cmd
}

func millis(arg any) time.Duration {
	n, err := strconv.Atoi(arg.(string))
	if err != nil {
		panic(err)
	}
	return time.Duration(n) * time.Millisecond
}

type depositFunc func(context.Context, *redislock.Client, Store) error

func onNode(f depositFunc) leaselie.Client {
	return func(n *leaselie.Node) error {
		locks := redislock.New(&scripter{node: n, held: map[string]leaselie.Lease{}})
		return f(context.Background(), locks, n)
	}
}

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

func TestDeposit(t *testing.T) {
	start := map[string]string{"balance": "100"}

	_, err := leaselie.Explore(start, onNode(Locked), onNode(Locked), everyDepositCounts)
	var failure *leaselie.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("want the lock alone to lose a deposit, got %v", err)
	}
	t.Log(err)

	res, err := leaselie.Explore(start, onNode(Checked), onNode(Checked), everyDepositCounts, leaselie.WithPauses(2))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", res)
}
