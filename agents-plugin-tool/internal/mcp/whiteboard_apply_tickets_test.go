package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsindex"
)

const applyTicketsStem = "261225-feat-apply-tickets"

func TestWhiteboardApplyTicketsLeaseResolver(t *testing.T) {
	t.Parallel()
	loads := 0
	view := &ownershipView{
		state:        wsindex.ViewFresh,
		caller:       wsindex.Owner{Email: "me@example.com", CloneID: "c1"},
		leases:       map[string]*wsindex.Lease{applyTicketsStem: {Email: "other@example.com", CloneID: "c2", Track: "t", Phase: "implement", TouchedAt: time.Unix(1, 0)}},
		originClosed: map[string]bool{"closed-stem": true},
	}
	r := &whiteboardApplyTickets{root: t.TempDir(), load: func() *ownershipView { loads++; return view }}
	if started, known := r.TicketStarted(applyTicketsStem); !started || !known {
		t.Fatalf("leased: started=%v known=%v", started, known)
	}
	if started, known := r.TicketStarted("unleased-stem"); started || !known {
		t.Fatalf("unleased: started=%v known=%v", started, known)
	}
	if started, known := r.TicketStarted("closed-stem"); !started || !known {
		t.Fatalf("origin closed: started=%v known=%v", started, known)
	}
	r.TicketStarted(applyTicketsStem)
	if loads != 1 {
		t.Fatalf("view loaded %d times, want 1", loads)
	}
}

func TestWhiteboardApplyTicketsFailOpen(t *testing.T) {
	t.Parallel()
	for name, v := range map[string]*ownershipView{
		"nil":     nil,
		"absent":  {state: wsindex.ViewAbsent},
		"unknown": {state: wsindex.ViewUnknown},
	} {
		r := &whiteboardApplyTickets{root: t.TempDir(), load: func() *ownershipView { return v }}
		if started, known := r.TicketStarted(applyTicketsStem); started || known {
			t.Fatalf("%s: started=%v known=%v", name, started, known)
		}
	}
	if started, known := (&whiteboardApplyTickets{root: t.TempDir()}).TicketStarted("x"); started || known {
		t.Fatal("nil loader must be unknown")
	}
}

func TestWhiteboardUpdateWarnsWaitingOnReadyUnstartedTicket(t *testing.T) {
	f := newWhiteboardFixture(t)
	dir := filepath.Join(f.root, "ai-docs", "tickets", "ready")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, applyTicketsStem+".md"), []byte("---\ntitle: x\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := f.update(t, `<wb:topic name="w" label="W"><wb:log>waiting</wb:log><wb:state value="waiting" on="ticket:`+applyTicketsStem+`"/></wb:topic>`)
	if !strings.Contains(out, "info:") || !strings.Contains(out, `waiting_ready_unstarted: "W" (ticket:`+applyTicketsStem+`)`) {
		t.Fatalf("missing warning: %s", out)
	}
}
