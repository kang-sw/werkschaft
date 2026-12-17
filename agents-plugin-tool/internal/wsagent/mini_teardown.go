package wsagent

import (
	"context"
	"errors"
	"sync"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// SetMiniManager binds the daemon's lifecycle owner once before requests.
func (r *Runner) SetMiniManager(m *MiniManager) { r.mini = m }

// Call outside resumeMu: closing the separate mini also takes that lock.
// A failed mini close must keep its owner record available for a retry.
func (r *Runner) closeOwnedMini(id string) error {
	if r.mini == nil {
		return nil
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok || !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" {
		return nil
	}
	return r.mini.CloseForLead(context.Background(), rec.ReplyID)
}

// closeOwnedMiniForClose closes any owned mini and returns an admission fence
// release so no mini can be recreated while owner close is in flight.
func (r *Runner) closeOwnedMiniForClose(id string) (func(), error) {
	if r.mini == nil {
		return func() {}, nil
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok || !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" {
		return func() {}, nil
	}
	return r.mini.beginOwnerClose(context.Background(), rec.ReplyID)
}

// railCloseMiniInfo is the memory-only preview of an owner's mini-assistant
// mapping. It never creates an entry and never touches disk.
func (r *Runner) railCloseMiniInfo(id string) (managed bool, miniID string, complete bool) {
	if r.mini == nil {
		return false, "", true
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok || !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" {
		return false, "", true
	}
	m := r.mini
	m.mu.Lock()
	e := m.leads[id]
	storeOK := m.store != nil
	m.mu.Unlock()
	if !storeOK {
		return true, "", false
	}
	if e == nil {
		return true, "", true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.recoveryErr != nil || e.closing > 0 {
		return true, e.rec.MiniReplyID, false
	}
	miniID = e.rec.MiniReplyID
	if miniID != "" {
		mrec, ok := r.memoryRecordOf(miniID)
		if !ok || miniOwnedRecord(id, mrec) != nil {
			return true, miniID, false
		}
	}
	return true, miniID, true
}

type railMiniCloseFence struct {
	m              *MiniManager
	e              *miniEntry
	leadID         string
	expectedMiniID string
	once           sync.Once
}

// fenceRailCloseMini reserves the owner's mini admission before resumeMu is
// taken, without closing the mini yet. Closing happens under resumeMu in the
// previewed order, avoiding recursive CloseConversation deadlock.
func (r *Runner) fenceRailCloseMini(managed bool, id, expectedMiniID string) (*railMiniCloseFence, bool, error) {
	if !managed || r.mini == nil {
		return nil, false, nil
	}
	m := r.mini
	e := m.entry(id)
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := m.lead(id, true); err != nil {
		return nil, true, errRailMiniCloseStale
	}
	if e.recoveryErr != nil {
		return nil, true, errRailMiniCloseStale
	}
	if m.store == nil {
		return nil, false, errors.New("mini-assistant metadata store is not configured")
	}
	if e.closing > 0 || e.rec.MiniReplyID != expectedMiniID {
		return nil, true, errRailMiniCloseStale
	}
	if expectedMiniID != "" {
		mrec, ok := r.memoryRecordOf(expectedMiniID)
		if !ok || miniOwnedRecord(id, mrec) != nil {
			return nil, true, errRailMiniCloseStale
		}
	}
	e.closing++
	e.railClosing = true
	return &railMiniCloseFence{m: m, e: e, leadID: id, expectedMiniID: expectedMiniID}, false, nil
}

func (f *railMiniCloseFence) release() {
	if f == nil {
		return
	}
	f.once.Do(func() {
		f.e.mu.Lock()
		if f.e.closing > 0 {
			f.e.closing--
		}
		f.e.railClosing = false
		f.e.mu.Unlock()
	})
}

func (f *railMiniCloseFence) finish(ctx context.Context) error {
	if f == nil {
		return nil
	}
	f.e.mu.Lock()
	defer f.e.mu.Unlock()
	if f.e.rec.MiniReplyID != f.expectedMiniID {
		return errRailMiniCloseStale
	}
	if f.m.store == nil {
		return errors.New("mini-assistant metadata store is not configured")
	}
	if err := f.m.store.DeleteMiniAssistant(ctx, f.leadID); err != nil {
		return err
	}
	f.e.rec = wsmeta.MiniAssistantRecord{LeadReplyID: f.leadID}
	f.e.saved = f.e.rec
	return nil
}

// MiniHarnessAvailability is called only while refreshing the resident catalog,
// never while reading mini State. It uses companion lead admission.
func (r *Runner) MiniHarnessAvailability(harness string) string {
	return r.companionHarnessGap(harness)
}
