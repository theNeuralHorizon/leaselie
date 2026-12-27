package leaselie

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var errLost = errors.New("lost the lease")

// keptDeposit adds 10 to the balance under a lease renewed in the background.
func keptDeposit(checkLost bool, read readFunc, write writeFunc) Client {
	return func(n *Node) error {
		lease := n.Acquire("account", ttl)
		renewal := n.KeepAlive(lease, ttl)
		defer renewal.Stop()
		text, err := read(n, lease)
		if err != nil {
			return err
		}
		balance, err := strconv.Atoi(text)
		if err != nil {
			return err
		}
		if checkLost && renewal.Lost() {
			return errLost
		}
		if err := write(n, lease, strconv.Itoa(balance+10)); err != nil {
			return err
		}
		n.Release(lease)
		return nil
	}
}

// crashedMayCount is everyDepositCounts, except that a client which crashed or
// got no reply cannot say whether its deposit was made.
func crashedMayCount(o Outcome) error {
	err := everyDepositCounts(o)
	for i, clientErr := range o.Errs {
		if err != nil && (errors.Is(clientErr, ErrCrashed) || errors.Is(clientErr, ErrNoReply)) {
			o.Errs[i] = nil
			err = everyDepositCounts(o)
		}
	}
	return err
}

func TestExploreBackgroundRenewal(t *testing.T) {
	start := map[string]string{"balance": "100"}
	for _, tc := range []struct {
		name  string
		c     Client
		holds bool
	}{
		{"alone", keptDeposit(false, plainRead, plainWrite), false},
		{"checked before the write", keptDeposit(true, plainRead, plainWrite), false},
		{"with a fenced write", keptDeposit(true, plainRead, fencedWrite), false},
		{"with a fenced read and write", keptDeposit(false, fencedRead, fencedWrite), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Explore(start, tc.c, tc.c, crashedMayCount, WithPauses(2), WithCrashes(), WithLostReplies())
			var failure *Failure
			if tc.holds && err != nil || !tc.holds && !errors.As(err, &failure) {
				t.Fatalf("holds should be %v, got %v", tc.holds, err)
			}
			t.Log(res, err)
		})
	}
}

// keeper holds a renewed lease while it takes one more step.
func keeper(n *Node) error {
	lease := n.Acquire("l", ttl)
	renewal := n.KeepAlive(lease, ttl)
	if renewal.Lost() {
		return errLost
	}
	n.Release(lease)
	return nil
}

func taker(n *Node) error {
	n.Acquire("l", ttl)
	return nil
}

func TestOnlyAPauseEndsARenewedLease(t *testing.T) {
	for _, paused := range []bool{false, true} {
		s := NewSim(nil, keeper, taker)
		defer s.Close()
		s.Step(0)
		s.Step(0)
		if paused {
			s.Pause(0)
		}
		s.Step(1)
		s.Step(1)
		if s.Done(1) != paused {
			t.Errorf("paused %v: taker got in: %v\n%v", paused, s.Done(1), s.Trace())
		}
		for range 3 {
			s.Step(0)
		}
		s.Step(1)
		if got := s.Outcome().Errs[0]; errors.Is(got, errLost) != paused || !s.Done(1) {
			t.Errorf("paused %v: got %v, taker done %v", paused, got, s.Done(1))
		}
	}
}

func TestRenewedLeaseOutlivesTheOthersPause(t *testing.T) {
	s := NewSim(nil, keeper, taker)
	defer s.Close()
	s.Step(0)
	s.Step(0)
	s.Pause(1)
	s.Step(0)
	if err := s.Outcome().Errs[0]; err != nil || s.Now() == 0 {
		t.Fatalf("lost it while the other client was paused: %v at %v", err, s.Now())
	}
}

func TestRenewalEndsWhenStoppedOrReturned(t *testing.T) {
	stops := func(n *Node) error {
		n.KeepAlive(n.Acquire("l", ttl), ttl).Stop()
		n.Read("x")
		return nil
	}
	returns := func(n *Node) error {
		n.KeepAlive(n.Acquire("l", ttl), ttl)
		return nil
	}
	for _, holder := range []Client{stops, returns} {
		s := NewSim(nil, holder, taker)
		defer s.Close()
		for range 3 {
			s.Step(0)
		}
		s.Step(1)
		if !s.Done(1) || s.Now() != ttl {
			t.Errorf("taker should wait out the lease: done %v at %v", s.Done(1), s.Now())
		}
	}
}

func TestExploreFindsADeadlock(t *testing.T) {
	both := func(first, second string) Client {
		return func(n *Node) error {
			for _, name := range []string{first, second} {
				defer n.KeepAlive(n.Acquire(name, ttl), ttl).Stop()
			}
			return nil
		}
	}
	anything := func(Outcome) error { return nil }
	_, err := Explore(nil, both("x", "y"), both("y", "x"), anything, WithPauses(2))
	var failure *Failure
	if !errors.Is(err, ErrDeadlock) || !errors.As(err, &failure) || !slices.Contains(failure.Trace, "A: waits for y") {
		t.Fatalf("want a deadlock with a trace, got %v", err)
	}
	t.Log(err)
	if _, err := Explore(nil, both("x", "y"), both("x", "y"), anything, WithPauses(2), WithCrashes()); err != nil {
		t.Fatalf("the same order cannot deadlock: %v", err)
	}
	if _, err := Explore(nil, both("x", "x"), taker, anything); !errors.Is(err, ErrDeadlock) {
		t.Fatalf("waited for its own lease: %v", err)
	}
}

// Without a pause, a lease must work like a plain lock in every order of steps
// once its renewal has begun. Before that it can still run out. The same deposit without renewal shows that the orders are hard enough.
func TestRenewedLeaseIsALockWithoutPauses(t *testing.T) {
	start := map[string]string{"balance": "100"}
	const choices = 12
	broken := func(c Client) (count, inGap int) {
		for order := range 1 << choices {
			s := NewSim(start, c, c)
			for bit := range choices {
				s.Step(order >> bit & 1)
			}
			for range 2 * choices {
				s.Step(0)
				s.Step(1)
			}
			if !s.Done(0) || !s.Done(1) {
				t.Fatalf("order %b did not finish\n%v", order, s.Trace())
			}
			if everyDepositCounts(s.Outcome()) != nil {
				count++
				if slices.ContainsFunc(s.Trace(), func(line string) bool { return strings.Contains(line, "cannot keep the lease alive") }) {
					inGap++
				}
			}
			s.Close()
		}
		return count, inGap
	}
	n, inGap := broken(keptDeposit(false, plainRead, plainWrite))
	if n != inGap {
		t.Errorf("%d orders broke a lease after its renewal began", n-inGap)
	}
	t.Logf("%d orders end the lease before its renewal begins", inGap)
	if n, _ = broken(deposit(plainRead, plainWrite)); n == 0 {
		t.Error("no order broke the lease that is not renewed")
	}
	t.Logf("%d of %d orders break the lease that is not renewed", n, 1<<choices)
}

func TestKeepAliveWorksFromOtherGoroutines(t *testing.T) {
	client := Concurrent(func(call Call) error {
		var err error
		if stopped := call(func(n *Node) { err = keptDeposit(false, fencedRead, fencedWrite)(n) }); stopped != nil {
			return stopped
		}
		return err
	})
	if _, err := Explore(map[string]string{"balance": "100"}, client, client, everyDepositCounts, WithPauses(2)); err != nil {
		t.Fatal(err)
	}
}

func TestTryAcquireSeesARenewedLease(t *testing.T) {
	try := func(n *Node) error {
		_, err := n.TryAcquire("l", ttl)
		return err
	}
	s := NewSim(nil, keeper, try)
	defer s.Close()
	s.Step(0)
	s.Step(0)
	s.world.moveTo(5 * ttl)
	s.Step(1)
	if err := s.Outcome().Errs[1]; !errors.Is(err, ErrHeld) {
		t.Fatalf("want ErrHeld, got %v", err)
	}
}

func TestExploreGivesUpOnAHolderThatNeverStops(t *testing.T) {
	forever := func(n *Node) error {
		n.KeepAlive(n.Acquire("l", ttl), ttl)
		for {
			n.Read("x")
		}
	}
	anything := func(Outcome) error { return nil }
	_, err := Explore(nil, taker, forever, anything)
	var failure *Failure
	if !errors.Is(err, ErrTooManySteps) || errors.As(err, &failure) {
		t.Fatalf("want ErrTooManySteps and no failure, got %v", err)
	}
}

func TestExploreRejectsADeadlockItCannotReplay(t *testing.T) {
	runs := 0
	fickle := func(n *Node) error {
		runs++
		for range 2 {
			n.KeepAlive(n.Acquire("l", ttl), time.Duration(runs)*ttl)
		}
		return nil
	}
	anything := func(Outcome) error { return nil }
	n := &explorer{clients: [2]Client{fickle, taker}, check: anything, past: [2]*behaviour{{}, {}}}
	var errs []error
	for range 2 {
		_, err := n.run(schedule{turns: []int{0, 0}})
		errs = append(errs, err)
	}
	if !errors.Is(errs[0], ErrDeadlock) || !errors.Is(errs[1], ErrNondeterministic) {
		t.Fatalf("want a deadlock, then ErrNondeterministic, got %v", errs)
	}
}

func TestReleaseEndsTheRenewal(t *testing.T) {
	s := NewSim(nil, func(n *Node) error {
		lease := n.Acquire("l", ttl)
		n.KeepAlive(lease, ttl)
		n.Release(lease)
		n.Read("x")
		return nil
	}, taker)
	defer s.Close()
	for range 3 {
		s.Step(0)
	}
	s.Step(1)
	if s.Done(0) || !s.Done(1) || s.Now() != 0 {
		t.Fatalf("taker should get a released lease at once: %v", s.Trace())
	}
}

func TestStopLeavesTheNextHoldersRenewalAlone(t *testing.T) {
	loser := func(n *Node) error {
		n.KeepAlive(n.Acquire("l", ttl), ttl).Stop()
		n.Acquire("l", ttl)
		return nil
	}
	s := NewSim(nil, loser, keeper)
	defer s.Close()
	s.Step(0)
	s.Step(0)
	s.Pause(0)
	s.Step(1)
	s.Step(1)
	s.Step(0) // stops the renewal of a lease that keeper has by now
	s.Step(0)
	if s.Done(0) {
		t.Fatalf("took a lease that is still renewed: %v", s.Trace())
	}
}
