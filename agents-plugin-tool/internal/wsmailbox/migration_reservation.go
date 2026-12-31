package wsmailbox

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ErrMoveMailCapacity means the old reader's per-queue bound would be
// exceeded. No part of the attempted transfer or enqueue was committed.
var ErrMoveMailCapacity = errors.New("drain mailbox backlog below 200 messages before moving")

type moveKey struct{ op, recipient string }

type moveGuard struct {
	source    string
	remaining int
	implicit  bool // standalone transfer, released at publication or rollback
}

// Multiple unresolved transfers can fence the same recipient. Index both
// ends so ordinary enqueues and claims never scan other queues or moves.
func (in *instance) installMove(key moveKey, guard *moveGuard) {
	if in.moves == nil {
		in.moves = make(map[string]map[moveKey]*moveGuard)
	}
	for _, id := range []string{guard.source, key.recipient} {
		if id == "" {
			continue
		}
		if in.moves[id] == nil {
			in.moves[id] = make(map[moveKey]*moveGuard)
		}
		in.moves[id][key] = guard
	}
}

func (in *instance) removeMove(key moveKey, guard *moveGuard) {
	for _, id := range []string{guard.source, key.recipient} {
		delete(in.moves[id], key)
		if len(in.moves[id]) == 0 {
			delete(in.moves, id)
		}
	}
}

// A pre-sweep crash leaves no transfer receipt yet. Keep proof of the
// admission, including the all-claimed case with no queues to protect.
// One witness per source, replaced by its next admission and forgotten
// on transfer, release or the source's next unfenced claim.
func admissionWitness(op string, claimed int) Envelope {
	return Envelope{Content: op, Label: strconv.Itoa(claimed), UndeliveredNotified: true}
}

// FenceMoveMail is also used for quarantined chains. Until ReserveMoveMail
// accounts for outstanding claims, the fence has no spare capacity.
func (s Store) FenceMoveMail(opID, recipient string) error {
	return s.with(func(in *instance) error {
		key := moveKey{opID, recipient}
		if guard := in.moves[recipient][key]; guard != nil {
			guard.implicit = false
		} else {
			src, _, _ := strings.Cut(opID, ":")
			in.installMove(key, &moveGuard{source: src})
		}
		return nil
	})
}

type moveQueues struct {
	source, destination []queueSlot
	count               int
}

func queueSize(queues map[string][]Envelope, name string) int {
	return len(queues[name]) + len(queues[migrationPrefix+name])
}

// Called at preview, admission and sweep boundaries only. Inspect named
// presence in memory and copy only the stores that actually have mail.
func (in *instance) moveQueues(src, dst string) moveQueues {
	q := moveQueues{source: []queueSlot{{name: src}}, count: queueSize(in.st.Reply.Queues, src)}
	if dst != "" {
		q.destination = []queueSlot{{name: dst}}
		q.count += queueSize(in.st.Reply.Queues, dst)
	}
	for path, store := range in.st.Named {
		for name, presence := range store.Presence {
			n := queueSize(store.Queues, name)
			if presence.Owner == "" || n == 0 {
				continue
			}
			slot := queueSlot{path, name}
			switch ReplyID(presence.Owner) {
			case src:
				q.source = append(q.source, slot)
			case dst:
				q.destination = append(q.destination, slot)
			default:
				continue
			}
			q.count += n
		}
	}
	slices.SortFunc(q.source, func(a, b queueSlot) int {
		return cmp.Or(cmp.Compare(a.path, b.path), cmp.Compare(a.name, b.name))
	})
	return q
}

func (s Store) CheckMoveMail(src string, claimed int) error {
	return s.read(func(in *instance) error {
		if claimed < 0 || claimed > MaxQueueLen-in.moveQueues(src, "").count {
			return ErrMoveMailCapacity
		}
		return nil
	})
}

// A committed batch owns the claims. When an old writer independently
// added destination mail after admission, leave that suffix separate.
// It cannot justify a new admission or a larger source batch.
func (q moveQueues) capacity(queues map[string][]Envelope, op, src, dst string, claimed int) (int, error) {
	batch := len(queues[migrationBatch+op])
	if len(queues[migrationReceiptPrefix+op]) != 0 {
		claimed = 0
	}
	remaining := MaxQueueLen - q.count - batch
	if claimed < 0 || claimed > MaxQueueLen {
		return 0, ErrMoveMailCapacity
	}
	if claimed <= remaining {
		return remaining - claimed, nil
	}
	witness := queues[migrationAdmission+src]
	admitted := batch > 0 || len(witness) == 1 && witness[0] == admissionWitness(op, claimed)
	extra := claimed - remaining
	if admitted && extra <= min(MaxQueueLen, queueSize(queues, dst)) {
		return 0, nil
	}
	return 0, ErrMoveMailCapacity
}

// ReserveMoveMail atomically protects the admitted backlog even across a
// downgrade between the redirect commit and the first TransferMigrationMail.
func (s Store) ReserveMoveMail(opID, src, dst string, claimed int) error {
	if opID == "" || src == "" || dst == "" || src == dst {
		return fmt.Errorf("invalid mailbox migration reservation")
	}
	return s.Update("migrate-reserve", func(tx *Tx) error {
		key := moveKey{opID, dst}
		if guard := tx.in.moves[dst][key]; guard != nil && guard.source != src {
			return fmt.Errorf("mismatched mailbox migration reservation")
		}
		receipt, _, err := readReceipt(tx.in.st.Reply.Queues, opID)
		if err != nil {
			return err
		}
		if receipt.OpID != "" && (receipt.Source != src || receipt.Destination != dst) {
			return fmt.Errorf("mismatched mailbox migration receipt")
		}
		q := tx.in.moveQueues(src, dst)
		remaining, err := q.capacity(tx.in.st.Reply.Queues, opID, src, dst, claimed)
		if err != nil {
			return err
		}
		if receipt.OpID == "" {
			(*tx.stagedReplyQueues())[migrationAdmission+src] = []Envelope{admissionWitness(opID, claimed)}
		}
		for _, slot := range append(q.source, q.destination...) {
			_, queues, err := tx.queue(slot.path, slot.name)
			if err != nil {
				return err
			}
			count := min(len((*queues)[slot.name]), MaxQueueLen-len((*queues)[migrationPrefix+slot.name]))
			if err := protectPrefix(*queues, slot.name, count); err != nil {
				return err
			}
		}
		tx.queueCallbacks = append(tx.queueCallbacks, func() {
			tx.in.installMove(key, &moveGuard{source: src, remaining: remaining})
		})
		return nil
	})
}

// ReleaseMoveMail also restores original queues if admission was aborted
// before any transfer. Other incoming obligations keep their own fences.
func (s Store) ReleaseMoveMail(opID, recipient string) error {
	return s.Update("migrate-release", func(tx *Tx) error {
		key := moveKey{opID, recipient}
		guard := tx.in.moves[recipient][key]
		if guard == nil {
			return nil
		}
		q := tx.in.moveQueues(guard.source, recipient)
		for _, slot := range append(q.source, q.destination...) {
			if len(tx.in.moves[tx.in.migrationOwner(slot, nil)]) != 1 {
				continue
			}
			_, queues, err := tx.queue(slot.path, slot.name)
			if err != nil {
				return err
			}
			if queueSize(*queues, slot.name) <= MaxQueueLen {
				if err := restorePrefix(*queues, slot.name); err != nil {
					return err
				}
			}
		}
		marker := migrationAdmission + guard.source
		queues := tx.stagedReplyQueues()
		if witness := (*queues)[marker]; len(witness) == 1 && witness[0].Content == opID {
			delete(*queues, marker)
		}
		tx.queueCallbacks = append(tx.queueCallbacks, func() { tx.in.removeMove(key, guard) })
		return nil
	})
}
