package leaselie

import (
	"errors"
	"fmt"
	"maps"
	"strings"
)

// MaxSteps is how many steps one client may take in a single schedule.
const MaxSteps = 1000

// ErrTooManySteps means a client did not finish, so nothing was proved.
var ErrTooManySteps = errors.New("client took too many steps")

// ErrNeverSucceeded means a client returned an error in every schedule, so a
// check that counts its successes had nothing to hold it to.
var ErrNeverSucceeded = errors.New("client never succeeded")

// ErrCrashed is what Outcome.Errs holds for a client that Explore crashed. Any
// writes it had already made are still there.
var ErrCrashed = errors.New("client crashed")

// Outcome is the state after both clients returned or crashed.
type Outcome struct {
	Values map[string]string
	Errs   [2]error // what each client returned
}

// Check returns an error if the outcome breaks a promise.
type Check func(Outcome) error

// Failure is a schedule that broke the check.
type Failure struct {
	Trace []string
	Err   error
}

func (f *Failure) Error() string {
	return fmt.Sprintf("%v\n  %s", f.Err, strings.Join(f.Trace, "\n  "))
}

func (f *Failure) Unwrap() error { return f.Err }

// Result says how much was explored.
type Result struct {
	Schedules int
	Succeeded [2]int // schedules in which a, then b, returned no error
}

// Option changes which schedules Explore runs.
type Option func(*options)

type options struct {
	pauses      int
	crashes     bool
	lostReplies bool
}

// WithPauses allows up to n pauses in a schedule instead of one. The clients
// take turns, and each turn but the last ends with a pause. The number of
// schedules grows quickly with n. It panics if n is less than 1.
func WithPauses(n int) Option {
	if n < 1 {
		panic("leaselie: WithPauses needs at least 1")
	}
	return func(o *options) { o.pauses = n }
}

// WithCrashes adds schedules in which the last client to be paused never comes
// back: it stops for good before some step, and the other client finishes.
func WithCrashes() Option {
	return func(o *options) { o.crashes = true }
}

// Explore runs clients a and b from the start values under every schedule with
// one long pause: the slow client stops before some step, every lease it holds
// expires, the other client takes some number of steps, then the slow client
// finishes, then the other does. Each client gets a turn as the slow one.
// Options add more kinds of schedule after these.
//
// If the slow client has to wait for a lease the other holds, the clock moves
// to that lease's expiry, so the other client has then overrun its lease too.
// If the other client keeps the lease alive, it runs until it stops doing so.
//
// Then it runs them all again with one clock jump: when the pause ends the
// slow client's lease, the other client's clock is set back by as much as the
// pause moved time, so it does not notice that any passed. These runs come
// second, so a failure with no jump in its trace needed only the pause.
//
// It returns a *Failure for the first schedule that breaks the check, or in which
// the clients wait for each other for ever. If the
// check always holds but a client never once succeeds, it returns
// ErrNeverSucceeded wrapping that client's last error.
func Explore(start map[string]string, a, b Client, check Check, opts ...Option) (Result, error) {
	o := options{pauses: 1}
	for _, opt := range opts {
		opt(&o)
	}
	e := &explorer{start: start, clients: [2]Client{a, b}, check: check, past: [2]*behaviour{{}, {}}}
	if err := e.exploreAll(o.pauses, schedule{}); err != nil {
		return e.res, err
	}
	if o.crashes {
		if err := e.exploreAll(o.pauses, schedule{crash: true}); err != nil {
			return e.res, err
		}
	}
	if o.lostReplies {
		if err := e.exploreLosses(o.pauses); err != nil {
			return e.res, err
		}
	}
	for i, name := range names {
		if e.res.Succeeded[i] == 0 {
			return e.res, fmt.Errorf("client %s: %w: %w", name, ErrNeverSucceeded, e.lastErrs[i])
		}
	}
	return e.res, nil
}

var names = [2]string{"A", "B"}

// explorer is one call to Explore.
type explorer struct {
	start    map[string]string
	clients  [2]Client
	check    Check
	past     [2]*behaviour
	res      Result
	lastErrs [2]error
	lost     bool // whether any schedule reached the call it was to lose
}

// exploreAll tries s with up to the given number of pauses, the clocks agreeing
// or not, and each client going first.
func (e *explorer) exploreAll(pauses int, s schedule) error {
	for n := 1; n <= pauses; n++ {
		for _, s.setBack = range []bool{false, true} {
			for s.first = range e.clients {
				s.turns = make([]int, n+1)
				if _, err := e.explore(s, 0); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// schedule says who runs when. The clients take turns, starting with first,
// and are paused at the end of every turn but the last. Then the client whose
// turn is next finishes, and the other one after it.
type schedule struct {
	first   int
	turns   []int // steps taken in each turn
	setBack bool  // whether the other client's clock misses each pause
	crash   bool  // whether the last pause never ends
	lose    loss  // the call that gets no reply
}

// client returns the index of the client that takes the given turn.
func (s schedule) client(turn int) int { return (s.first + turn) % 2 }

// explore tries every length of the given turn and those after it. It returns
// which clients had finished by the end of each turn in the last run.
func (e *explorer) explore(s schedule, turn int) (done []bool, err error) {
	if turn == len(s.turns) {
		return e.run(s)
	}
	for s.turns[turn] = 0; ; s.turns[turn]++ {
		if done, err = e.explore(s, turn+1); err != nil || done[turn] {
			return done, err
		}
	}
}

// run runs one schedule and counts it.
func (e *explorer) run(s schedule) (done []bool, err error) {
	w := newWorld(e.start)
	var runners [2]*runner
	for i, c := range e.clients {
		runners[i] = start(names[i], w, c, e.past[i])
		defer runners[i].stop()
	}

	runners[s.lose.client].node.lose = s.lose
	paused := [2]bool{}
	final := len(s.turns) - 1
	for turn, steps := range s.turns {
		if s.crash && turn == final {
			// Nothing interrupts the survivor any more, so one length will do.
			done = append(done, true)
			break
		}
		i := s.client(turn)
		resume(w, i, &paused)
		if err := advance(runners, i, steps); err != nil {
			return done, e.stuck(w, runners, err)
		}
		done = append(done, runners[i].done)
		if turn == final || runners[i].done {
			continue
		}
		if s.crash && turn == final-1 {
			runners[i].err = ErrCrashed
		}
		pause(w, i, s.setBack, runners[i].err == ErrCrashed)
		paused[i] = true
	}
	if s.crash && done[final-1] {
		return done, nil // the client finished before it could crash
	}
	for turn := len(s.turns); turn < len(s.turns)+2; turn++ {
		i := s.client(turn)
		if runners[i].err == ErrCrashed {
			continue
		}
		resume(w, i, &paused)
		if err := advance(runners, i, MaxSteps); err != nil {
			return done, e.stuck(w, runners, err)
		}
		if !runners[i].done {
			return done, ErrTooManySteps
		}
	}
	if s.lose.call > 0 {
		if !runners[s.lose.client].node.lost() {
			return done, nil // the same as a schedule that loses nothing
		}
		e.lost = true
	}
	return done, e.judge(w, runners)
}

// pause stops client i, lets every lease expire, and with setBack hides that from the client
// that is still running.
func pause(w *world, i int, setBack, crashed bool) {
	began, other := w.now, names[1-i]
	w.stopRenewing(names[i])
	w.expireAll()
	if crashed {
		w.log("%s: crashes, and every lease has ended by %v", names[i], w.now)
	} else {
		w.log("%s: paused until %v", names[i], w.now)
	}
	if passed := w.now - began; setBack && passed > 0 {
		w.skew[other] -= passed
		w.log("%s: clock set back %v", other, passed)
	}
}

func resume(w *world, i int, paused *[2]bool) {
	if paused[i] {
		w.log("%s: resumes", names[i])
		paused[i] = false
	}
}

// judge checks and counts a schedule that has ended.
func (e *explorer) judge(w *world, runners [2]*runner) error {
	// Said before the check: a failure that cannot be replayed proves nothing.
	if err := changed(runners); err != nil {
		return err
	}

	out := Outcome{Values: maps.Clone(w.values), Errs: [2]error{runners[0].err, runners[1].err}}
	if err := e.check(out); err != nil {
		return &Failure{Trace: w.trace, Err: err}
	}
	e.res.Schedules++
	for i, err := range out.Errs {
		if err == nil {
			e.res.Succeeded[i]++
		} else {
			e.lastErrs[i] = err
		}
	}
	return nil
}

func changed(runners [2]*runner) error {
	for i, r := range runners {
		if r.node.changed {
			return fmt.Errorf("client %s: %w", names[i], ErrNondeterministic)
		}
	}
	return nil
}

// stuck reports a schedule that did not end. Only a deadlock breaks a promise.
func (e *explorer) stuck(w *world, runners [2]*runner, err error) error {
	if err := changed(runners); err != nil {
		return err
	}
	if errors.Is(err, ErrTooManySteps) {
		return err
	}
	return &Failure{Trace: w.trace, Err: err}
}

// advance runs client i for up to n steps, stopping early if it returns. While
// it waits for a lease that the other client renews, the other one runs.
func advance(runners [2]*runner, i, n int) error {
	r, other := runners[i], runners[1-i]
	for taken, waited := 0, 0; taken < n && !r.done; {
		if r.step(); !r.node.waiting {
			taken++
			continue
		}
		if waited++; waited > MaxSteps {
			return ErrTooManySteps
		}
		if other.done {
			return ErrDeadlock
		}
		if other.step(); other.node.waiting {
			return ErrDeadlock
		}
	}
	return nil
}
