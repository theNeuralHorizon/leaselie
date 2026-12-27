package leaselie

import (
	"maps"
	"slices"
	"time"
)

// Sim runs two clients under a schedule you choose, one move at a time. Explore
// tries schedules for you; use a Sim to replay one, or to show it to someone.
// Clients are numbered 0 and 1. Moves on a client that is done do nothing.
type Sim struct {
	world   *world
	runners [2]*runner
}

// NewSim starts both clients and stops them before their first step. Call Close
// when you are finished with it.
func NewSim(values map[string]string, a, b Client) *Sim {
	s := &Sim{world: newWorld(values)}
	for i, c := range [2]Client{a, b} {
		s.runners[i] = start(names[i], s.world, c, &behaviour{})
	}
	return s
}

// Close stops any client that is not done.
func (s *Sim) Close() {
	for _, r := range s.runners {
		r.stop()
	}
}

// Step lets client i take one step. If it waits for a lease that the other client
// keeps alive, nothing happens.
func (s *Sim) Step(i int) {
	if r := s.runners[i]; !r.done {
		r.step()
	}
}

// StepWithoutReply is Step, but if the step can fail for lack of a reply it
// does: it takes effect and the client gets ErrNoReply.
func (s *Sim) StepWithoutReply(i int) {
	n := s.runners[i].node
	n.lose = loss{client: i, call: n.sent + 1, arrives: true}
	s.Step(i)
	n.lose = loss{}
}

// Pause stops client i for long enough that every lease expires.
func (s *Sim) Pause(i int) {
	if !s.runners[i].done {
		pause(s.world, i, false, false)
	}
}

// Crash stops client i for good, and lets every lease expire.
func (s *Sim) Crash(i int) {
	r := s.runners[i]
	if r.done {
		return
	}
	pause(s.world, i, false, true)
	r.stop()
	r.done, r.err = true, ErrCrashed
}

// Done says whether client i has returned or crashed.
func (s *Sim) Done(i int) bool { return s.runners[i].done }

// Now returns how much time has passed.
func (s *Sim) Now() time.Duration { return s.world.now }

// Outcome returns the state so far. A client that is not done has no error yet.
func (s *Sim) Outcome() Outcome {
	return Outcome{Values: maps.Clone(s.world.values), Errs: [2]error{s.runners[0].err, s.runners[1].err}}
}

// Trace returns what has happened so far.
func (s *Sim) Trace() []string { return slices.Clone(s.world.trace) }
