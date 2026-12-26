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

// Outcome is the state after both clients returned.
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

// Explore runs clients a and b from the start values under every schedule with
// one long pause: the slow client stops before some step, every lease it holds
// expires, the other client takes some number of steps, then the slow client
// finishes, then the other does. Each client gets a turn as the slow one.
//
// If the slow client has to wait for a lease the other holds, the clock moves
// to that lease's expiry, so the other client has then overrun its lease too.
//
// Then it runs them all again with one clock jump: when the pause ends the
// slow client's lease, the other client's clock is set back by as much as the
// pause moved time, so it does not notice that any passed. These runs come
// second, so a failure with no jump in its trace needed only the pause.
//
// It returns a *Failure for the first schedule that breaks the check. If the
// check always holds but a client never once succeeds, it returns
// ErrNeverSucceeded wrapping that client's last error.
func Explore(start map[string]string, a, b Client, check Check) (Result, error) {
	var res Result
	clients := [2]Client{a, b}
	past := [2]*behaviour{{}, {}}
	var lastErrs [2]error
	for _, setBack := range []bool{false, true} {
		for slow := range clients {
			if err := res.explore(start, clients, schedule{slow: slow, setBack: setBack}, check, &lastErrs, past); err != nil {
				return res, err
			}
		}
	}
	for i, name := range [2]string{"A", "B"} {
		if res.Succeeded[i] == 0 {
			return res, fmt.Errorf("client %s: %w: %w", name, ErrNeverSucceeded, lastErrs[i])
		}
	}
	return res, nil
}

// explore tries s with every pause point and every length of the other's turn.
func (res *Result) explore(start map[string]string, clients [2]Client, s schedule, check Check, lastErrs *[2]error, past [2]*behaviour) error {
	for more := true; more; s.before++ {
		for s.during = 0; ; s.during++ {
			end, err := s.run(start, clients, check, past)
			if err != nil {
				return err
			}
			res.Schedules++
			for i, err := range end.errs {
				if err == nil {
					res.Succeeded[i]++
				} else {
					lastErrs[i] = err
				}
			}
			more = !end.slowDone
			if end.otherDone {
				break
			}
		}
	}
	return nil
}

type schedule struct {
	slow    int  // index of the client that is paused
	before  int  // steps it takes before the pause
	during  int  // steps the other client takes during the pause
	setBack bool // whether the other client's clock misses the pause
}

// reached says which clients had already finished when the pause ended, and
// what each returned.
type reached struct {
	slowDone, otherDone bool
	errs                [2]error
}

func (s schedule) run(values map[string]string, clients [2]Client, check Check, past [2]*behaviour) (reached, error) {
	w := newWorld(values)
	names := [2]string{"A", "B"}
	var runners [2]*runner
	for i, c := range clients {
		runners[i] = start(names[i], w, c, past[i])
		defer runners[i].stop()
	}
	slow, other := runners[s.slow], runners[1-s.slow]

	advance(slow, s.before)
	end := reached{slowDone: slow.done}
	if !slow.done {
		began := w.now
		w.expireAll()
		w.log("%s: paused until %v", names[s.slow], w.now)
		if passed := w.now - began; s.setBack && passed > 0 {
			w.skew[names[1-s.slow]] = -passed
			w.log("%s: clock set back %v", names[1-s.slow], passed)
		}
	}
	advance(other, s.during)
	end.otherDone = other.done
	if !slow.done {
		w.log("%s: resumes", names[s.slow])
	}
	for _, r := range []*runner{slow, other} {
		if advance(r, MaxSteps); !r.done {
			return end, ErrTooManySteps
		}
	}

	// Said before the check: a failure that cannot be replayed proves nothing.
	for i, r := range runners {
		if r.node.changed {
			return end, fmt.Errorf("client %s: %w", names[i], ErrNondeterministic)
		}
	}

	end.errs = [2]error{runners[0].err, runners[1].err}
	out := Outcome{Values: maps.Clone(w.values), Errs: end.errs}
	if err := check(out); err != nil {
		return end, &Failure{Trace: w.trace, Err: err}
	}
	return end, nil
}

// advance runs up to n steps, stopping early if the client returns.
func advance(r *runner, n int) {
	for i := 0; i < n && !r.done; i++ {
		r.step()
	}
}
