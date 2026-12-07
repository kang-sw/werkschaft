package wsremote

import (
	"context"
	"errors"
	"os"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
)

// ExpireTransfers drives the injected-clock deadline without a real-time wait.
func (s *Store) ExpireTransfers(now time.Time) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	var purge []string
	var result error
	for _, t := range s.transfers {
		if t.Status == "pending_approval" && !now.Before(t.ExpiresAt) {
			t.Status = "expired"
			t.Reason = "approval expired"
			if err := s.transferWriteLocked(t, nil, nil, nil); err != nil {
				result = errors.Join(result, err)
				continue
			}
		}
		if s.transferCleanup[t.ID] {
			purge = append(purge, t.ID)
		}
	}
	s.mu.Unlock()
	for _, id := range purge {
		result = errors.Join(result, s.purgeTransfer(id))
	}
	return result
}
func (b *Bridge) admitTransferDecision(slot string, raw []byte) bool {
	owner := false
	for _, s := range b.AttachOwnerSlots() {
		if s.SlotID == slot {
			owner = true
			break
		}
	}
	if !owner {
		return true
	}
	d, err := ParseTransferApprovalDecision(raw)
	if err != nil {
		return true
	}
	if s, ok := b.opts.Mailbox.(*Store); ok {
		return s.DecideTransfer(slot, d) == nil
	}
	return true
}
func (b *Bridge) wakeTransfers() {
	if s, ok := b.opts.Mailbox.(*Store); ok {
		signalBridge(s.transferWake)
	}
}
func (b *Bridge) startTransfers() {
	s, ok := b.opts.Mailbox.(*Store)
	if !ok {
		return
	}
	b.workers.Add(1)
	go func() { defer b.workers.Done(); b.transferWorker(s) }()
}
func (b *Bridge) transferWorker(s *Store) {
	for {
		if b.ctx.Err() != nil {
			return
		}
		if err := s.ExpireTransfers(b.opts.Now()); err != nil {
			b.warn("remote transfer expiry failed")
		}
		s.mu.Lock()
		var ids []string
		c := s.attachments
		ready := c.Capable != nil && c.Capable()
		if ready {
			for id, t := range s.transfers {
				if t.Status == "approved" && !s.transferFlights[id] {
					ids = append(ids, id)
				}
			}
		}
		s.mu.Unlock()
		sort.Strings(ids)
		for _, id := range ids {
			if err := s.ReleaseTransfer(b.ctx, id); err != nil && !errors.Is(err, context.Canceled) {
				b.warn("remote transfer release checkpoint failed")
			}
		}
		if err := b.retryTransferNotices(s); err != nil {
			b.warn("remote transfer notice delivery failed; will retry")
		}
		select {
		case <-b.ctx.Done():
			return
		case <-s.transferWake:
		}
	}
}

// isMeshMailKind keeps attachment mail in the existing receipt, discard and
// account-gate lifecycle rather than treating it as an ephemeral control row.
func isMeshMailKind(kind string) bool { return kind == "mail" || kind == "attach_mail" }

// Keep the room seam's descriptor type explicit in Store without importing the
// attachment package into store.go's already broad recovery implementation.
type roomTransferReleaseFunc func(transferRecord, []wsattach.Descriptor) error

func (s *Store) purgeTransfer(id string) error {
	err := os.RemoveAll(s.transferDir(id))
	if err == nil {
		s.mu.Lock()
		delete(s.transferCleanup, id)
		s.mu.Unlock()
	}
	return err
}
