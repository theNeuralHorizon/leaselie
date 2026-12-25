package leaselie

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

// timestampDeposit fences with a stamp made from its own clock instead of the
// lease's token. It gives up if the lease has run out, so while all clocks
// agree a later holder always has a later stamp.
func timestampDeposit(stamp func(now time.Duration) uint64) Client {
	return func(n *Node) error {
		lease := n.Acquire("account", ttl)
		now := n.Now()
		if now >= lease.Expires {
			return errors.New("lease expired")
		}
		lease.Token = stamp(now)
		text, err := fencedRead(n, lease)
		if err != nil {
			return err
		}
		balance, err := strconv.Atoi(text)
		if err != nil {
			return err
		}
		return fencedWrite(n, lease, strconv.Itoa(balance+10))
	}
}

const clockSetBack = "clock set back"

func TestExploreFindsCodeThatOnlyAClockJumpBreaks(t *testing.T) {
	client := timestampDeposit(func(now time.Duration) uint64 { return uint64(now) })
	start := map[string]string{"balance": "100"}
	_, err := Explore(start, client, client, everyDepositCounts)
	var failure *Failure
	if !errors.As(err, &failure) {
		t.Fatalf("want a Failure, got %v", err)
	}
	// Schedules without a jump run first, so a jump in the trace means that
	// pauses alone did not break it.
	if !strings.Contains(err.Error(), clockSetBack) {
		t.Fatalf("a pause alone broke it: %v", err)
	}
	t.Log(err)
}

// The jump does its damage by giving both holders the same stamp. If the
// clients can never pick equal stamps, the store can still tell them apart.
func TestExploreAllowsUniqueTimestamps(t *testing.T) {
	stampedBy := func(id uint64) Client {
		return timestampDeposit(func(now time.Duration) uint64 { return uint64(now)*2 + id })
	}
	start := map[string]string{"balance": "100"}
	res, err := Explore(start, stampedBy(0), stampedBy(1), everyDepositCounts)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(res.Schedules)
}

func TestExploreBlamesThePauseWhenThatIsEnough(t *testing.T) {
	// This one breaks only when the pause ends a lease, which is also when the
	// clock would jump.
	client := deposit(plainRead, fencedWrite)
	start := map[string]string{"balance": "100"}
	_, err := Explore(start, client, client, everyDepositCounts)
	if err == nil || strings.Contains(err.Error(), clockSetBack) {
		t.Fatalf("want a failure without a clock jump, got %v", err)
	}
}
