package wsmailbox

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The ring and legacy export both preserve nonempty queues. This key is
// outside the reply-id alphabet and never gets a discoverable ReplyEntry.
const migrationReceiptPrefix = "_ws_migration_receipt:"

type migrationReceipt struct {
	OpID          string `json:"op_id"`
	Source        string `json:"src_reply_id"`
	Destination   string `json:"dst_reply_id"`
	TransferredAt string `json:"transferred_at"`
}

// Reversal returns the protected mail to the original queue, but the
// forward receipt must still suppress stale claims if rollback crashes.
const reversedReceipt = "reversed"

func readReceipt(queues map[string][]Envelope, op string) (migrationReceipt, int, error) {
	var receipt migrationReceipt
	q := queues[migrationReceiptPrefix+op]
	if len(q) == 0 {
		return receipt, 0, nil
	}
	if len(q) != 1 || json.Unmarshal([]byte(q[0].Content), &receipt) != nil ||
		receipt.OpID != op || receipt.Source == "" || receipt.Destination == "" || receipt.Source == receipt.Destination {
		return receipt, 0, fmt.Errorf("transfer mail: invalid receipt for %q", op)
	}
	if q[0].Label == reversedReceipt {
		return receipt, -1, nil
	}
	pos, err := strconv.Atoi(q[0].Label)
	if err != nil || pos < 0 {
		return receipt, 0, fmt.Errorf("transfer mail: invalid receipt position for %q", op)
	}
	return receipt, pos, nil
}

// TransferMigrationMail escrows claimed texts, then each sweep's reply
// and owned named queues, ahead of destination mail. A blank operation
// reverses an earlier transfer or does a standalone immediate prepend.
func (s Store) TransferMigrationMail(opID, src, dst string, claimed []Envelope) (bool, error) {
	moved := false
	err := s.Update("migrate", func(tx *Tx) error {
		if opID == "" {
			op := dst + ":" + src
			receipt, _, err := readReceipt(tx.in.st.Reply.Queues, op)
			if err != nil {
				return err
			}
			if receipt.OpID != "" {
				if receipt.Source != dst || receipt.Destination != src {
					return fmt.Errorf("transfer mail: mismatched rollback receipt")
				}
				if err := tx.unstageMail(op, src); err != nil {
					return err
				}
				(*tx.stagedReplyQueues())[migrationReceiptPrefix+op][0].Label = reversedReceipt
				tx.finishMove(moveKey{op, src})
			}
			q := tx.in.moveQueues(src, dst)
			queues := tx.stagedReplyQueues()
			batch, err := tx.takeSource(q, claimed)
			if err != nil || len(batch) == 0 {
				return err
			}
			if err := restorePrefix(*queues, dst); err != nil {
				return err
			}
			tx.insertReply(dst, 0, batch)
			moved = true
			return splitReply(*queues, dst)
		}
		receipt, pos, err := readReceipt(tx.in.st.Reply.Queues, opID)
		if err != nil {
			return err
		}
		if receipt.OpID != "" {
			if receipt.Source != src || receipt.Destination != dst {
				return fmt.Errorf("transfer mail: mismatched receipt for %q", opID)
			}
			claimed = nil
		}
		q := tx.in.moveQueues(src, dst)
		remaining, err := q.capacity(tx.in.st.Reply.Queues, opID, src, dst, len(claimed))
		if err != nil {
			return err
		}
		queues := tx.stagedReplyQueues()
		batch, err := tx.takeSource(q, claimed)
		if err != nil {
			return err
		}
		move := moveKey{opID, dst}
		guard := tx.in.moves[dst][move]
		empty := len(batch) == 0 && queueSize(*queues, dst) == 0
		// Even an empty reserved Move needs a final sweep if a source
		// enqueue lands after the last transfer, before receipt cleanup.
		if empty && guard == nil && receipt.OpID == "" {
			return nil
		}
		if guard != nil && guard.source != src {
			return fmt.Errorf("mismatched mailbox migration source")
		}
		tx.queueCallbacks = append(tx.queueCallbacks, func() {
			if guard == nil {
				tx.in.installMove(move, &moveGuard{source: src, remaining: remaining, implicit: true})
			} else {
				guard.remaining = remaining
			}
		})
		if receipt.OpID != "" && len(batch) == 0 && len((*queues)[dst]) == 0 && pos >= 0 {
			return nil
		}
		delete(*queues, migrationAdmission+src)
		if err := tx.unstageMail(opID, dst); err != nil {
			return err
		}
		// R1 placed its prefix in the public queue, where it might have
		// been consumed before upgrade. Never reconstruct it from claims.
		pos = min(max(0, pos), len((*queues)[dst]))
		if len(batch) != 0 {
			tx.insertReply(dst, pos, batch)
		}
		if err := tx.stageMail(opID, dst); err != nil {
			return err
		}
		key := migrationReceiptPrefix + opID
		if receipt.OpID == "" {
			now := storeNow().Format(time.RFC3339Nano)
			payload, err := json.Marshal(migrationReceipt{opID, src, dst, now})
			if err != nil {
				return err
			}
			(*queues)[key] = []Envelope{{Content: string(payload), SentAt: now, UndeliveredNotified: true}}
		}
		(*queues)[key][0].Label = strconv.Itoa(pos + len(batch))
		moved = !empty
		return nil
	})
	return moved && err == nil, err
}

func (tx *Tx) takeSource(q moveQueues, claimed []Envelope) ([]Envelope, error) {
	batch := slices.Clip(claimed)
	for _, slot := range q.source {
		mail, err := tx.takeMoveQueue(slot)
		if err != nil {
			return nil, err
		}
		batch = append(batch, mail...)
	}
	return batch, nil
}

// Keep the destination's collection tags with their exact entries across
// sweeps. Only the migration transaction can access this private slot.
func (tx *Tx) stageMail(op, dst string) error {
	queues := *tx.stagedReplyQueues()
	key := migrationBatch + op
	n := min(MaxQueueLen, len(queues[dst]))
	mail, err := wrapMail(queues[dst][:n])
	if err != nil {
		return err
	}
	queues[key] = mail
	queues[dst] = queues[dst][n:]
	if tags := tx.holds(queueSlot{name: dst}); len(tags) > 0 {
		tx.setHolds(queueSlot{name: key}, tags[:n])
		tx.setHolds(queueSlot{name: dst}, tags[n:])
	}
	return protectPrefix(queues, dst, len(queues[dst]))
}

func (tx *Tx) unstageMail(op, dst string) error {
	queues := *tx.stagedReplyQueues()
	if err := restorePrefix(queues, dst); err != nil {
		return err
	}
	key := migrationBatch + op
	batch := queues[key]
	if len(batch) == 0 {
		return nil
	}
	mail, err := unwrapMail(batch, queues[dst])
	if err != nil {
		return err
	}
	left, right := tx.holds(queueSlot{name: key}), tx.holds(queueSlot{name: dst})
	if len(left)+len(right) != 0 {
		tags := make([]QueueHold, len(mail))
		copy(tags, left)
		copy(tags[len(batch):], right)
		tx.setHolds(queueSlot{name: dst}, tags)
		tx.setHolds(queueSlot{name: key}, nil)
	}
	queues[dst] = mail
	delete(queues, key)
	return nil
}

// MigrationReceiptIDs copies only the private keys. The caller checks
// durable metadata after read releases the mailbox mutex.
func (s Store) MigrationReceiptIDs() ([]string, error) {
	var ids []string
	err := s.read(func(in *instance) error {
		for key := range in.st.Reply.Queues {
			if opID, ok := strings.CutPrefix(key, migrationReceiptPrefix); ok {
				ids = append(ids, opID)
			}
		}
		return nil
	})
	return ids, err
}

// After publication a send to the retired source must retry routing,
// even in the narrow window before the caller releases the live fence.
func (tx *Tx) finishMove(key moveKey) {
	if guard := tx.in.moves[key.recipient][key]; guard != nil {
		tx.queueCallbacks = append(tx.queueCallbacks, func() {
			if guard.implicit {
				tx.in.removeMove(key, guard)
			} else {
				guard.remaining = 0
			}
		})
	}
}

// ClearMigrationReceipt publishes and removes the replay guard in one
// commit, after the source claims and durable retry have both cleared.
func (s Store) ClearMigrationReceipt(opID string) error {
	return s.Update("migrate-clear", func(tx *Tx) error {
		receipt, pos, err := readReceipt(tx.in.st.Reply.Queues, opID)
		if err != nil || receipt.OpID == "" {
			return err
		}
		queues := tx.stagedReplyQueues()
		if pos >= 0 {
			src, dst := receipt.Source, receipt.Destination
			if err := tx.unstageMail(opID, dst); err != nil {
				return err
			}
			// Include arrivals between the second sweep and publication.
			late, err := tx.takeSource(tx.in.moveQueues(src, dst), nil)
			if err != nil {
				return err
			}
			if len(late) > 0 {
				tx.insertReply(dst, min(pos, len((*queues)[dst])), late)
			}
			if err := splitReply(*queues, dst); err != nil {
				return err
			}
		}
		tx.finishMove(moveKey{opID, receipt.Destination})
		delete(*queues, migrationReceiptPrefix+opID)
		return nil
	})
}
