package leaselie

import (
	"errors"
	"testing"
	"time"
)

func TestSimReplaysAFailureByHand(t *testing.T) {
	client := deposit(plainRead, fencedWrite)
	s := NewSim(map[string]string{"balance": "100"}, client, client)
	defer s.Close()

	s.Step(0)  // A takes the lease
	s.Pause(0) // and loses it
	if s.Now() != 10*time.Second {
		t.Fatalf("want the lease to have ended, now is %v", s.Now())
	}
	s.Step(1) // B takes it
	s.Step(1) // and reads
	for !s.Done(0) {
		s.Step(0)
	}
	for !s.Done(1) {
		s.Step(1)
	}
	if out := s.Outcome(); everyDepositCounts(out) == nil {
		t.Fatalf("want a deposit lost, got %v", out)
	}
	if len(s.Trace()) == 0 {
		t.Fatal("want a trace")
	}
	s.Step(0) // does nothing once the client is done
}

func TestSimCrash(t *testing.T) {
	write := func(n *Node) error { n.Write("k", "1"); n.Write("k", "2"); return nil }
	s := NewSim(nil, write, write)
	defer s.Close()
	s.Step(0)
	s.Crash(0)
	s.Step(0)
	if out := s.Outcome(); !s.Done(0) || !errors.Is(out.Errs[0], ErrCrashed) || out.Values["k"] != "1" {
		t.Fatalf("want A stopped after its first write, got %v", out)
	}
}

func TestSimLosesOnlyAReply(t *testing.T) {
	var got []error
	client := func(n *Node) error {
		n.Read("k")
		got = append(got, n.WriteIf("k", "1", 0), n.WriteIf("k", "2", 1))
		return nil
	}
	s := NewSim(nil, client, func(*Node) error { return nil })
	defer s.Close()
	s.StepWithoutReply(0) // a read always gets its reply
	s.StepWithoutReply(0)
	s.Step(0)
	if len(got) != 2 || !errors.Is(got[0], ErrNoReply) || got[1] != nil {
		t.Fatalf("want only the first write unanswered, got %v", got)
	}
}
