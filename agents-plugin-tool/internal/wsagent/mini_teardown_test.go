package wsagent

import (
	"context"
	"testing"
)

func TestMiniOwnerCloseCascadesBeforeRecordPrune(t *testing.T) {
	f := newMiniFixture(t)
	f.r.SetMiniManager(f.manager)
	a, b := f.lead(t, BackendClaude), f.lead(t, BackendCodex)
	one, two := f.ensure(t, a), f.ensure(t, b)
	if _, err := f.r.CloseConversation(a); err != nil {
		t.Fatal(err)
	}
	if miniRecord(t, f.r, one.MiniReplyID).ClosedAt == "" {
		t.Fatal("owner closed before its mini")
	}
	if miniRecord(t, f.r, two.MiniReplyID).ClosedAt != "" {
		t.Fatal("closed another lead's mini")
	}
	snap, err := f.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.MiniAssistants[a]; ok {
		t.Fatal("owner close retained mini mapping")
	}
	if !f.r.ForgetClosed(a) {
		t.Fatal("closed owner could not be pruned")
	}
	if !f.manager.IsMiniSession(one.MiniReplyID) {
		t.Fatal("closed mini lost privacy marker")
	}
	if err := f.manager.VerifyMiniOwnership(b, one.MiniReplyID); err == nil {
		t.Fatal("closed mini crossed owners")
	}
}

func TestMiniOwnerCloseRefusesForeignMappingAndCanRetry(t *testing.T) {
	f := newMiniFixture(t)
	f.r.SetMiniManager(f.manager)
	a, b := f.lead(t, BackendClaude), f.lead(t, BackendCodex)
	one, two := f.ensure(t, a), f.ensure(t, b)
	entry := f.manager.entry(a)
	entry.mu.Lock()
	entry.rec.MiniReplyID = two.MiniReplyID
	entry.mu.Unlock()
	if _, err := f.r.CloseConversation(a); err == nil {
		t.Fatal("closed owner with a foreign mini mapping")
	}
	if miniRecord(t, f.r, a).ClosedAt != "" || miniRecord(t, f.r, two.MiniReplyID).ClosedAt != "" {
		t.Fatal("failed close changed owner or foreign mini")
	}
	entry.mu.Lock()
	entry.rec.MiniReplyID = one.MiniReplyID
	entry.mu.Unlock()
	if _, err := f.r.CloseConversation(a); err != nil {
		t.Fatal(err)
	}
	if miniRecord(t, f.r, one.MiniReplyID).ClosedAt == "" {
		t.Fatal("retry did not close owned mini")
	}
}
