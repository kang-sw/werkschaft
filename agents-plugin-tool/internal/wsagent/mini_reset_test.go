package wsagent

import (
	"context"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"strings"
	"testing"
)

func TestMiniResetViaOwnerTeardown(t *testing.T) {
	t.Parallel()
	for _, running := range []bool{false, true} {
		t.Run(map[bool]string{false: "settled", true: "running"}[running], func(t *testing.T) {
			f := newMiniFixture(t)
			lead := f.lead(t, BackendClaude)
			first := f.ensure(t, lead)
			p := f.send(t, lead, "old question", f.claude)
			if !running {
				settleMini(t, f.r, first.MiniReplyID, p, "old answer")
			}
			c := f.r.conv(first.MiniReplyID)
			for i := 0; i < 2; i++ {
				if err := f.manager.CloseForLead(context.Background(), lead); err != nil {
					t.Fatal(err)
				}
			}
			p.mu.Lock()
			closed := p.closed
			p.mu.Unlock()
			if !closed {
				t.Fatal("reset left process alive")
			}
			wstestutil.Wait(t, "mini mail observer detached", func() (bool, string) {
				c.mu.Lock()
				defer c.mu.Unlock()
				return c.mailStopped && c.stopMail == nil, "mail observer still attached"
			})
			if miniRecord(t, f.r, first.MiniReplyID).ClosedAt == "" {
				t.Fatal("mini not closed")
			}
			if miniRecord(t, f.r, lead).ClosedAt != "" {
				t.Fatal("owner closed")
			}
			st, err := f.manager.State(context.Background(), lead)
			if err != nil || st.MiniReplyID != "" || st.Active || st.Running {
				t.Fatalf("reset state %+v %v", st, err)
			}
			snap, err := f.store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := snap.MiniAssistants[lead]; ok {
				t.Fatal("binding persisted after reset")
			}
			next := f.ensure(t, lead)
			if next.MiniReplyID == first.MiniReplyID {
				t.Fatal("reused old session")
			}
			if strings.Contains(miniRing(t, f, next.MiniReplyID), "old question") {
				t.Fatal("old history reused")
			}
		})
	}
}
