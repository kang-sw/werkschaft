package wsmailbox

import (
	"fmt"
	"slices"
)

// QueueHold follows a slot in the live mailbox instance. Its callbacks
// run under the store lock and must not read mail. No hold is serialized.
type QueueHold interface {
	Enqueued()
	Held() bool
	HoldGroup() string
	Removed()
}

type queueSlot struct {
	path string // empty for the reply registry
	name string
}

func (tx *Tx) queue(path, name string) (queueSlot, *map[string][]Envelope, error) {
	if path == "" {
		return queueSlot{name: name}, tx.stagedReplyQueues(), nil
	}
	slot := queueSlot{tx.in.key(path), name}
	store, err := tx.Named(slot.path)
	if err != nil {
		return slot, nil, err
	}
	return slot, &store.Queues, nil
}

func (tx *Tx) holds(slot queueSlot) []QueueHold {
	if holds, ok := tx.queueHolds[slot]; ok {
		return holds
	}
	return tx.in.queueHolds[slot]
}

func (tx *Tx) setHolds(slot queueSlot, holds []QueueHold) {
	if tx.queueHolds == nil {
		tx.queueHolds = make(map[queueSlot][]QueueHold)
	}
	tx.queueHolds[slot] = holds
}

// Enqueue preserves the identity of held entries through queue copies
// and trims, including when adjacent envelopes have identical contents.
func (tx *Tx) Enqueue(path, name string, env Envelope, hold QueueHold) error {
	slot, queues, err := tx.queue(path, name)
	if err != nil {
		return err
	}
	return tx.enqueue(slot, queues, env, hold)
}

// enqueue appends to a staged queue, preserving the committed prefix.
func (tx *Tx) enqueue(slot queueSlot, queues *map[string][]Envelope, env Envelope, hold QueueHold) error {
	name := slot.name
	if privateMigrationKey(name) {
		return fmt.Errorf("cannot enqueue to private mailbox storage")
	}
	if tx.in.moveHeld(slot, tx.named[slot.path]) {
		return tx.enqueueMove(slot, *queues, env, hold)
	}
	if len((*queues)[migrationPrefix+name]) != 0 {
		if queueSize(*queues, name) >= MaxQueueLen {
			return ErrMoveMailCapacity
		}
		if err := restorePrefix(*queues, name); err != nil {
			return err
		}
	}
	queue, holds := (*queues)[name], tx.holds(slot)
	if hold == nil && len(holds) == 0 {
		*queues = AppendQueue(*queues, name, env)
		return nil
	}
	next := make([]QueueHold, len(queue)+1)
	copy(next, holds)
	next[len(queue)] = hold
	queue = append(queue, env)
	// The ordinary backlog limit still applies. Collection slots survive
	// that limit until consumed, including between release and the claim.
	excess := len(next) - MaxQueueLen
	if excess > 0 {
		for _, tag := range next {
			if tag != nil {
				excess--
			}
		}
	}
	if excess > 0 {
		entries := make([]Envelope, 0, len(queue)-excess)
		kept := next[:0]
		for i, tag := range next {
			if tag == nil && excess > 0 {
				excess--
				continue
			}
			entries = append(entries, queue[i])
			kept = append(kept, tag)
		}
		queue, next = entries, kept
	}
	if *queues == nil {
		*queues = make(map[string][]Envelope)
	}
	(*queues)[name] = queue
	tx.setHolds(slot, next)
	if hold != nil {
		tx.queueCallbacks = append(tx.queueCallbacks, hold.Enqueued)
	}
	return nil
}

// PrependReply returns claimed mail without restoring its former holds.
func (tx *Tx) PrependReply(name string, returned []Envelope) {
	tx.insertReply(name, 0, returned)
}

// insertReply restores already accepted mail without applying the new-send
// backlog cap. Shift destination holds with their slots on a private copy.
func (tx *Tx) insertReply(name string, pos int, returned []Envelope) {
	slot := queueSlot{name: name}
	_, queues, _ := tx.queue("", name)
	if holds := tx.holds(slot); len(holds) > 0 {
		next := make([]QueueHold, len(holds)+len(returned))
		copy(next, holds[:pos])
		copy(next[pos+len(returned):], holds[pos:])
		tx.setHolds(slot, next)
	}
	if *queues == nil {
		*queues = make(map[string][]Envelope)
	}
	(*queues)[name] = slices.Insert((*queues)[name], pos, returned...)
}

// ClaimQueue takes deliverable entries for automatic consumers and every
// entry for explicit pulls. Claims notify holds only after commit.
func (tx *Tx) ClaimQueue(path, name string, automatic bool) ([]Envelope, error) {
	slot, queues, err := tx.queue(path, name)
	if err != nil {
		return nil, err
	}
	if privateMigrationKey(name) || tx.in.moveHeld(slot, tx.named[slot.path]) {
		return nil, nil
	}
	if path == "" {
		// A pre-redirect crash may leave an admission witness. With no
		// startup fence, this session still owns its original queues.
		delete(*queues, migrationAdmission+name)
	}
	if err := restorePrefix(*queues, name); err != nil {
		return nil, err
	}
	queue, holds := (*queues)[name], tx.holds(slot)
	if len(holds) == 0 || !automatic {
		delete(*queues, name)
		if len(holds) > 0 {
			tx.removeHolds(holds)
			tx.setHolds(slot, nil)
		}
		return queue, nil
	}
	var claimed, held []Envelope
	var kept []QueueHold
	for i, env := range queue {
		hold := holds[i]
		if tx.visibility.held(hold) {
			held = append(held, env)
			kept = append(kept, hold)
		} else {
			claimed = append(claimed, env)
			if hold != nil {
				tx.queueCallbacks = append(tx.queueCallbacks, hold.Removed)
			}
		}
	}
	(*queues)[name] = held
	tx.setHolds(slot, kept)
	return claimed, nil
}

func (tx *Tx) removeHolds(holds []QueueHold) {
	for _, hold := range holds {
		if hold != nil {
			tx.queueCallbacks = append(tx.queueCallbacks, hold.Removed)
		}
	}
}

func (tx *Tx) commitHolds() {
	for guard, n := range tx.charges {
		guard.remaining -= n
	}
	for slot, holds := range tx.queueHolds {
		tagged := slices.ContainsFunc(holds, func(h QueueHold) bool { return h != nil })
		if !tagged {
			delete(tx.in.queueHolds, slot)
			continue
		}
		if tx.in.queueHolds == nil {
			tx.in.queueHolds = make(map[queueSlot][]QueueHold)
		}
		tx.in.queueHolds[slot] = holds
	}
	for _, callback := range tx.queueCallbacks {
		callback()
	}
}

func (in *instance) visibleQueue(slot queueSlot, queue []Envelope, automatic bool) []Envelope {
	holds := in.queueHolds[slot]
	if !automatic || len(holds) == 0 {
		return slices.Clone(queue)
	}
	var visible []Envelope
	var visibility queueVisibility
	for i, entry := range queue {
		if !visibility.held(holds[i]) {
			visible = append(visible, entry)
		}
	}
	return visible
}

// A claim samples readiness once per group, including when it drains both
// named and reply queues. A release racing the scan cannot split its group.
type queueVisibility map[string]bool

func (v *queueVisibility) held(hold QueueHold) bool {
	if hold == nil {
		return false
	}
	group := hold.HoldGroup()
	if group == "" {
		return hold.Held()
	}
	if held, ok := (*v)[group]; ok {
		return held
	}
	held := hold.Held()
	if *v == nil {
		*v = make(queueVisibility)
	}
	(*v)[group] = held
	return held
}
