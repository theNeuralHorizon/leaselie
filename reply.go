package leaselie

import "errors"

// ErrNoReply means a call got no answer. It may or may not have taken effect.
var ErrNoReply = errors.New("no reply")

// loss picks the one call in a schedule that gets no reply.
type loss struct {
	client  int
	call    int  // which of the client's calls that can fail, from 1, or 0 for none
	arrives bool // whether the call still takes effect
}

// WithLostReplies adds schedules in which one TryAcquire, Renew, WriteFenced
// or WriteIf returns ErrNoReply. Each such call is tried both ways: it took effect and
// the reply was lost, or it never arrived. These schedules have no crashes.
func WithLostReplies() Option {
	return func(o *options) { o.lostReplies = true }
}

// exploreLosses loses each call of each client in turn, until a client makes
// no more calls in any schedule.
func (e *explorer) exploreLosses(pauses int) error {
	for client := range e.clients {
		for _, arrives := range []bool{true, false} {
			for call := 1; ; call++ {
				e.lost = false
				if err := e.exploreAll(pauses, schedule{lose: loss{client, call, arrives}}); err != nil {
					return err
				}
				if !e.lost {
					break
				}
			}
		}
	}
	return nil
}

// send makes a call that can fail, unless this is the one to lose. do carries
// the call out and returns its answer.
func (n *Node) send(action string, do func() (answer string, err error)) error {
	n.sent++
	if n.sent != n.lose.call {
		answer, err := do()
		if err != nil {
			answer = "rejected " + err.Error()
		}
		n.observe(action, answer)
		return err
	}
	if n.lose.arrives {
		do()
		n.world.log("%s: the reply is lost", n.name)
	} else {
		n.world.log("%s: %s never arrives", n.name, action)
	}
	n.observe(action, "no reply")
	return ErrNoReply
}

// lost says whether the call to lose was reached.
func (n *Node) lost() bool { return n.lose.call > 0 && n.sent >= n.lose.call }
