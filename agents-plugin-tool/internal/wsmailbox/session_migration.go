package wsmailbox

import (
	"encoding/json"
	"fmt"
	"maps"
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

// TransferMigrationMail moves claimed texts, then the reply queue, then
// owned named queues in path/name order. Each sweep and its receipt share a
// single ring commit. Claims release source collection holds as usual.
// A blank operation is a rollback without a receipt.
func (s Store) TransferMigrationMail(opID, src, dst string, claimed []Envelope) (bool, error) {
	moved := false
	err := s.Update("migrate", func(tx *Tx) error {
		reply := tx.Reply()
		key := migrationReceiptPrefix + opID
		pos := 0
		if q, ok := reply.Queues[key]; opID != "" && ok {
			var receipt migrationReceipt
			if len(q) != 1 || json.Unmarshal([]byte(q[0].Content), &receipt) != nil ||
				receipt.OpID != opID || receipt.Source != src || receipt.Destination != dst {
				return fmt.Errorf("transfer mail: invalid receipt for %q", opID)
			}
			// The destination is fenced across sweeps. Its transferred
			// prefix may already have been consumed by the time we recover.
			prefix, err := strconv.Atoi(q[0].Label)
			if err != nil || prefix < 0 {
				return fmt.Errorf("transfer mail: invalid receipt position for %q", opID)
			}
			pos = min(prefix, len(reply.Queues[dst]))
			claimed = nil
		}

		queued, err := tx.ClaimQueue("", src, false)
		if err != nil {
			return err
		}
		batch := append(slices.Clip(claimed), queued...)
		for _, path := range slices.Sorted(maps.Keys(tx.in.st.Named)) {
			named, err := tx.Named(path)
			if err != nil {
				return err
			}
			var owned []string
			for name, p := range named.Presence {
				if p.Owner != "" && len(named.Queues[name]) > 0 && ReplyID(p.Owner) == src {
					owned = append(owned, name)
				}
			}
			slices.Sort(owned)
			for _, name := range owned {
				envs, err := tx.ClaimQueue(path, name, false)
				if err != nil {
					return err
				}
				batch = append(batch, envs...)
			}
		}
		if len(batch) == 0 {
			return nil
		}
		tx.insertReply(dst, pos, batch)
		if opID != "" {
			now := storeNow().Format(time.RFC3339Nano)
			payload, err := json.Marshal(migrationReceipt{opID, src, dst, now})
			if err != nil {
				return err
			}
			reply.Queues[key] = []Envelope{{
				Label: strconv.Itoa(pos + len(batch)), Content: string(payload),
				SentAt: now, UndeliveredNotified: true,
			}}
		}
		moved = true
		return nil
	})
	return moved && err == nil, err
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

// ClearMigrationReceipt is idempotent. The caller first durably clears
// both sources of replay (claimed mail and the retry obligation).
func (s Store) ClearMigrationReceipt(opID string) error {
	return s.Update("migrate-clear", func(tx *Tx) error {
		delete(tx.Reply().Queues, migrationReceiptPrefix+opID)
		return nil
	})
}
