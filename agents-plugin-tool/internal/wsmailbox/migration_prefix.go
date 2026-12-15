package wsmailbox

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// These names cannot be addressed as slugs or reply IDs. Each envelope is
// wrapped separately so an enqueue remains a delta append. The old daemon
// imports and exports the wrappers unchanged, with no sender to notify.
const (
	migrationAdmission = "_ws_migration_admission:"
	migrationPrefix    = "_ws_migration_prefix:"
	migrationBatch     = "_ws_migration_batch:"
)

func privateMigrationKey(name string) bool {
	return strings.HasPrefix(name, migrationPrefix) || strings.HasPrefix(name, migrationBatch) ||
		strings.HasPrefix(name, migrationReceiptPrefix) || strings.HasPrefix(name, migrationAdmission)
}

func wrapMail(mail []Envelope) ([]Envelope, error) {
	if len(mail) > MaxQueueLen {
		return nil, ErrMoveMailCapacity
	}
	out := make([]Envelope, len(mail))
	for i, env := range mail {
		raw, err := json.Marshal(env)
		if err != nil {
			return nil, err
		}
		out[i] = Envelope{Content: string(raw), UndeliveredNotified: true}
	}
	return out, nil
}

func unwrapMail(wrapped, suffix []Envelope) ([]Envelope, error) {
	if len(wrapped) == 0 {
		return suffix, nil
	}
	out := make([]Envelope, len(wrapped), len(wrapped)+len(suffix))
	for i, env := range wrapped {
		if !env.UndeliveredNotified || json.Unmarshal([]byte(env.Content), &out[i]) != nil {
			return nil, fmt.Errorf("invalid protected mailbox entry")
		}
	}
	return append(out, suffix...), nil
}

// A reservation has no authority to change ownership before the redirect.
// Keep a prefix in its original store, even for named inboxes. If startup
// finds no retry to fence, a normal claim can take it there. A downgrade
// can independently enqueue a suffix without evicting the admitted mail.
// In-memory collection holds always index the combined logical queue.
func protectPrefix(queues map[string][]Envelope, name string, count int) error {
	if count == 0 {
		return nil
	}
	key := migrationPrefix + name
	if len(queues[key])+count > MaxQueueLen {
		return ErrMoveMailCapacity
	}
	wrapped, err := wrapMail(queues[name][:count])
	if err != nil {
		return err
	}
	queues[key] = append(queues[key], wrapped...)
	queues[name] = queues[name][count:]
	return nil
}

func restorePrefix(queues map[string][]Envelope, name string) error {
	key := migrationPrefix + name
	if len(queues[key]) == 0 {
		return nil
	}
	mail, err := unwrapMail(queues[key], queues[name])
	if err != nil {
		return err
	}
	delete(queues, key)
	queues[name] = mail
	return nil
}

// Never persist a legacy-visible queue longer than MaxQueueLen, even if
// the old daemon accepted more mail after a full batch was protected.
func splitReply(queues map[string][]Envelope, name string) error {
	if len(queues[name]) > 2*MaxQueueLen {
		return ErrMoveMailCapacity
	}
	if len(queues[name]) <= MaxQueueLen {
		return nil
	}
	return protectPrefix(queues, name, MaxQueueLen)
}

func (in *instance) migrationOwner(slot queueSlot, named *StoreFile) string {
	if slot.path == "" {
		return slot.name
	}
	if named == nil {
		store := in.st.Named[slot.path]
		named = &store
	}
	if key := named.Presence[slot.name].Owner; key != "" {
		return ReplyID(key)
	}
	return ""
}

func (in *instance) moveHeld(slot queueSlot, named *StoreFile) bool {
	return len(in.moves) != 0 && len(in.moves[in.migrationOwner(slot, named)]) != 0
}

// Charge the reservation in the same transaction as the append, including
// multiple sends within one Update. Aborted transactions spend no slots.
func (tx *Tx) enqueueMove(slot queueSlot, queues map[string][]Envelope, env Envelope, hold QueueHold) error {
	owner := tx.in.migrationOwner(slot, tx.named[slot.path])
	guards := tx.in.moves[owner]
	if len(guards) != 1 {
		return ErrMoveMailCapacity
	}
	for _, guard := range guards {
		if guard.remaining <= tx.charges[guard] {
			return ErrMoveMailCapacity
		}
		if tx.charges == nil {
			tx.charges = make(map[*moveGuard]int)
		}
		tx.charges[guard]++
	}
	key := migrationPrefix + slot.name
	if len(queues[key]) >= MaxQueueLen || len(queues[slot.name]) != 0 {
		return ErrMoveMailCapacity
	}
	wrapped, err := wrapMail([]Envelope{env})
	if err != nil {
		return err
	}
	if tags := tx.holds(slot); hold != nil || len(tags) != 0 {
		next := make([]QueueHold, len(queues[key])+1)
		copy(next, tags)
		next[len(queues[key])] = hold
		tx.setHolds(slot, next)
	}
	if hold != nil {
		tx.queueCallbacks = append(tx.queueCallbacks, hold.Enqueued)
	}
	queues[key] = append(queues[key], wrapped...)
	return nil
}

// Queue views use the same fence and prefix order as ClaimQueue.
func (in *instance) migrationView(slot queueSlot, queues map[string][]Envelope, automatic bool) ([]Envelope, error) {
	if privateMigrationKey(slot.name) || in.moveHeld(slot, nil) {
		return nil, nil
	}
	queue, err := unwrapMail(queues[migrationPrefix+slot.name], queues[slot.name])
	if err != nil {
		return nil, err
	}
	return in.visibleQueue(slot, queue, automatic), nil
}

func (tx *Tx) takeMoveQueue(slot queueSlot) ([]Envelope, error) {
	_, queues, err := tx.queue(slot.path, slot.name)
	if err != nil {
		return nil, err
	}
	if err := restorePrefix(*queues, slot.name); err != nil {
		return nil, err
	}
	queue := (*queues)[slot.name]
	delete(*queues, slot.name)
	if holds := tx.holds(slot); len(holds) > 0 {
		tx.removeHolds(holds)
		tx.setHolds(slot, nil)
	}
	return slices.Clip(queue), nil
}
