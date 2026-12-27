package leaselie

import (
	"errors"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// inGoroutine makes one call from a new goroutine and waits for it.
func inGoroutine(call Call, do func(n *Node)) error {
	done := make(chan error)
	go func() { done <- call(do) }()
	return <-done
}

// asyncDeposit makes every call to the store from a new goroutine.
func asyncDeposit(call Call) error {
	var text string
	var version uint64
	if err := inGoroutine(call, func(n *Node) { text, version = n.ReadVersion("balance") }); err != nil {
		return err
	}
	balance, err := strconv.Atoi(text)
	if err != nil {
		return err
	}
	var written error
	if err := inGoroutine(call, func(n *Node) {
		written = n.WriteIf("balance", strconv.Itoa(balance+10), version)
	}); err != nil {
		return err
	}
	return written
}

func TestConcurrentMatchesTheSameClientInOneGoroutine(t *testing.T) {
	start := map[string]string{"balance": "100"}
	direct := func(n *Node) error {
		text, version := n.ReadVersion("balance")
		balance, err := strconv.Atoi(text)
		if err != nil {
			return err
		}
		return n.WriteIf("balance", strconv.Itoa(balance+10), version)
	}
	want, err := Explore(start, direct, direct, everyDepositCounts, WithPauses(2))
	if err != nil {
		t.Fatal(err)
	}
	async := Concurrent(asyncDeposit)
	got, err := Explore(start, async, async, everyDepositCounts, WithPauses(2))
	if err != nil || got != want {
		t.Fatalf("want %+v, got %+v, %v", want, got, err)
	}
}

// A client that crashes, or is given up on, must not leave goroutines behind.
func TestConcurrentStopsWithItsSchedule(t *testing.T) {
	before := runtime.NumGoroutine()
	stopped := make(chan error, 1000)
	client := Concurrent(func(call Call) error {
		err := asyncDeposit(call)
		if errors.Is(err, ErrStopped) {
			stopped <- call(func(*Node) { t.Error("ran after the schedule ended") })
		}
		return err
	})
	anything := func(Outcome) error { return nil }
	if _, err := Explore(map[string]string{"balance": "100"}, client, client, anything, WithCrashes()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines left, want %d", runtime.NumGoroutine(), before)
		}
		time.Sleep(time.Millisecond)
	}
	if len(stopped) == 0 {
		t.Fatal("want some clients to be stopped")
	}
	for range len(stopped) {
		if err := <-stopped; !errors.Is(err, ErrStopped) {
			t.Fatalf("want ErrStopped again, got %v", err)
		}
	}
}
