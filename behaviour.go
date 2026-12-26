package leaselie

import "errors"

// ErrNondeterministic means a client did something else after getting the same
// answers, so its schedules cannot be replayed and nothing was proved.
var ErrNondeterministic = errors.New("client is not deterministic")

// behaviour records what a client did after each history of answers, across
// every schedule.
type behaviour struct {
	action string
	after  map[string]*behaviour // by the answer to action
}

// observe notes that the client took action and got answer.
func (n *Node) observe(action, answer string) {
	b := n.past
	switch b.action {
	case "":
		b.action, b.after = action, map[string]*behaviour{}
	case action:
	default:
		n.changed = true
		b.action, b.after = action, map[string]*behaviour{}
	}
	if b.after[answer] == nil {
		b.after[answer] = &behaviour{}
	}
	n.past = b.after[answer]
}
