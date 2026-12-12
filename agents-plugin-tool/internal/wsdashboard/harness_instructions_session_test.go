package wsdashboard

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHarnessInstructionsHeadRegionRendering(t *testing.T) {
	now := testNow
	s := liveSession("hilead", "/a", now)
	s.Hosted = true

	renderHead := func(hi *AgentHarnessInstructionsStatus) string {
		t.Helper()
		v := buildSessionView(pageInputs{
			Session:             s,
			Snapshot:            liveSnap(now, wslive.Lead{}),
			Now:                 now,
			Lookup:              lookupOf(nil, nil),
			HarnessInstructions: hi,
		})
		regions, err := renderSessionRegions(v, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(regions[regionHead].HTML)
	}

	// Nil and current render no chip.
	if head := renderHead(nil); strings.Contains(head, "hi-chip") {
		t.Fatalf("nil status should not render hi-chip:\n%s", head)
	}
	if head := renderHead(&AgentHarnessInstructionsStatus{State: "current"}); strings.Contains(head, "hi-chip") {
		t.Fatalf("current status should not render hi-chip:\n%s", head)
	}

	// Pending harness level.
	head := renderHead(&AgentHarnessInstructionsStatus{State: "pending", Stale: []string{"harness"}})
	if !strings.Contains(head, `class="chip hi-chip is-pending"`) ||
		!strings.Contains(head, `data-hi-state="pending"`) ||
		!strings.Contains(head, `data-hi-stale="harness"`) ||
		!strings.Contains(head, `Harness instructions pending`) {
		t.Fatalf("unexpected pending harness head:\n%s", head)
	}

	// Pending model level with applied_model.
	head = renderHead(&AgentHarnessInstructionsStatus{
		State:        "pending",
		Stale:        []string{"model"},
		AppliedModel: "vendor/model-prev",
	})
	if !strings.Contains(head, `data-hi-stale="model"`) ||
		!strings.Contains(head, `data-hi-applied-model="vendor/model-prev"`) ||
		!strings.Contains(head, `Model instructions pending (applied for vendor/model-prev)`) {
		t.Fatalf("unexpected pending model+applied_model head:\n%s", head)
	}

	// Pending both levels with applied_model.
	head = renderHead(&AgentHarnessInstructionsStatus{
		State:        "pending",
		Stale:        []string{"harness", "model"},
		AppliedModel: "vendor/model-old",
	})
	if !strings.Contains(head, `data-hi-stale="harness,model"`) ||
		!strings.Contains(head, `data-hi-applied-model="vendor/model-old"`) ||
		!strings.Contains(head, `Harness &amp; model instructions pending (applied for vendor/model-old)`) {
		t.Fatalf("unexpected pending both+applied_model head:\n%s", head)
	}

	// Unknown renders distinctly from current and pending.
	head = renderHead(&AgentHarnessInstructionsStatus{State: "unknown"})
	if !strings.Contains(head, `class="chip hi-chip is-unknown"`) ||
		!strings.Contains(head, `data-hi-state="unknown"`) ||
		!strings.Contains(head, `Instructions not verified`) ||
		strings.Contains(head, `is-pending`) {
		t.Fatalf("unexpected unknown head:\n%s", head)
	}
}

type stubHarnessMetaHost struct {
	stubAgentHost
	mu   sync.RWMutex
	meta map[string]AgentSessionMeta
}

func (h *stubHarnessMetaHost) SessionMeta(replyID string) (AgentSessionMeta, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	m, ok := h.meta[replyID]
	if !ok {
		return AgentSessionMeta{}, false
	}
	if m.HarnessInstructions != nil {
		cp := *m.HarnessInstructions
		cp.Stale = append([]string(nil), cp.Stale...)
		m.HarnessInstructions = &cp
	}
	return m, true
}

func (h *stubHarnessMetaHost) setStatus(replyID string, st *AgentHarnessInstructionsStatus) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.meta[replyID]
	m.Hosted = true
	m.HasProcess = st != nil
	m.HarnessInstructions = st
	h.meta[replyID] = m
}

func TestSessionStampInvalidatesOnHarnessInstructionsChange(t *testing.T) {
	host := &stubHarnessMetaHost{meta: map[string]AgentSessionMeta{}}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Agents = host })
	id := "livesession"
	reader := f.d.pagesIn("en")

	_, in, ok := reader.readSession(id)
	if !ok {
		t.Fatalf("readSession: ok=%v", ok)
	}

	stamp := func() string {
		t.Helper()
		s, ok := reader.sessionStamp(id, in)
		if !ok {
			t.Fatal("sessionStamp returned ok=false")
		}
		return s
	}

	sNil := stamp()
	host.setStatus(id, &AgentHarnessInstructionsStatus{State: "current"})
	sCurrent := stamp()
	host.setStatus(id, &AgentHarnessInstructionsStatus{State: "pending", Stale: []string{"harness"}})
	sPendingH := stamp()
	host.setStatus(id, &AgentHarnessInstructionsStatus{State: "pending", Stale: []string{"harness", "model"}})
	sPendingHM := stamp()
	host.setStatus(id, &AgentHarnessInstructionsStatus{State: "pending", Stale: []string{"model"}, AppliedModel: "m1"})
	sPendingModel := stamp()
	host.setStatus(id, &AgentHarnessInstructionsStatus{State: "unknown"})
	sUnknown := stamp()

	seen := map[string]string{
		sNil:          "nil",
		sCurrent:      "current",
		sPendingH:     "pending-harness",
		sPendingHM:    "pending-both",
		sPendingModel: "pending-model",
		sUnknown:      "unknown",
	}
	if len(seen) != 6 {
		t.Fatalf("expected 6 distinct stamps across status transitions, got %d", len(seen))
	}
}

func TestHarnessInstructionsLiveSSEHeadSwap(t *testing.T) {
	id := "livesession"
	host := &stubHarnessMetaHost{meta: map[string]AgentSessionMeta{}}
	host.setStatus(id, &AgentHarnessInstructionsStatus{State: "current"})
	f := startPageFixture(t, func(o *DaemonOptions) { o.Agents = host })

	events := openSSE(t, f.base+"/s/"+id+"/events")

	waitHead := func(desc, wantSubstr string) string {
		t.Helper()
		ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 15*time.Second))
		defer cancel()
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatalf("SSE stream closed while waiting for head (%s)", desc)
				}
				if ev.name != "region" {
					continue
				}
				var r regionEvent
				if json.Unmarshal([]byte(ev.data), &r) != nil || r.Name != regionHead {
					continue
				}
				if strings.Contains(string(r.HTML), wantSubstr) {
					return string(r.HTML)
				}
			case <-ctx.Done():
				t.Fatalf("timed out waiting for head frame (%s) containing %q", desc, wantSubstr)
			}
		}
	}

	// Wait for the initial head frame (current -> no hi-chip).
	initial := waitHead("initial current", "tph-chips")
	if strings.Contains(initial, "hi-chip") {
		t.Fatalf("initial current head unexpectedly had hi-chip:\n%s", initial)
	}

	// Flip to pending harness + wake broker (same path Runner.HarnessInstructionsChanged uses).
	host.setStatus(id, &AgentHarnessInstructionsStatus{State: "pending", Stale: []string{"harness"}})
	f.d.agentChanged(id, "")
	waitHead("pending harness", `data-hi-stale="harness"`)

	// Flip to pending model with applied_model + wake broker.
	host.setStatus(id, &AgentHarnessInstructionsStatus{State: "pending", Stale: []string{"model"}, AppliedModel: "vendor/prev-model"})
	f.d.agentChanged(id, "")
	waitHead("pending model switch", `data-hi-applied-model="vendor/prev-model"`)

	// Flip to unknown + wake broker.
	host.setStatus(id, &AgentHarnessInstructionsStatus{State: "unknown"})
	f.d.agentChanged(id, "")
	waitHead("unknown", `data-hi-state="unknown"`)
}
