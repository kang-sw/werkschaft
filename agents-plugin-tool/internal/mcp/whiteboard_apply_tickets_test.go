package mcp

import (
	"context"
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
	caller := wsindex.Owner{Email: "me@example.com", CloneID: "c1", Track: "main"}
	lease := func(email, clone, track string) *wsindex.Lease {
		return &wsindex.Lease{Email: email, CloneID: clone, Track: track, Phase: "implement", TouchedAt: time.Unix(1, 0)}
	}
	for _, state := range []wsindex.ViewState{wsindex.ViewFresh, wsindex.ViewStale} {
		loads := 0
		view := &ownershipView{
			state:  state,
			caller: caller,
			leases: map[string]*wsindex.Lease{
				"self-stem":      lease("me@example.com", "c1", "main"),
				"local-stem":     lease("me@example.com", "c1", "other-track"),
				applyTicketsStem: lease("other@example.com", "c2", "t"),
			},
			originClosed: map[string]bool{"closed-stem": true},
			overlay:      wsindex.NewIndex(),
		}
		r := &whiteboardApplyTickets{whiteboardTickets: whiteboardTickets{root: t.TempDir()}, load: func() *ownershipView { loads++; return view }}
		for stem, want := range map[string]bool{
			"self-stem":      true,
			"local-stem":     true,
			applyTicketsStem: true, // remote
			"closed-stem":    true,
			"unleased-stem":  false,
		} {
			if started, known := r.TicketStarted(stem); started != want || !known {
				t.Fatalf("%s %s: started=%v known=%v, want started=%v", state, stem, started, known, want)
			}
		}
		r.TicketStarted(applyTicketsStem)
		if loads != 1 {
			t.Fatalf("%s: view loaded %d times, want 1", state, loads)
		}
	}
}

func TestWhiteboardApplyTicketsFailOpen(t *testing.T) {
	t.Parallel()
	for name, v := range map[string]*ownershipView{
		"nil":     nil,
		"absent":  {state: wsindex.ViewAbsent},
		"unknown": {state: wsindex.ViewUnknown},
		// The overlay failed after the cached view read: its empty lease
		// map must not read the leased stem as unleased.
		"partial": {state: wsindex.ViewFresh, leases: map[string]*wsindex.Lease{}},
	} {
		r := &whiteboardApplyTickets{whiteboardTickets: whiteboardTickets{root: t.TempDir()}, load: func() *ownershipView { return v }}
		if started, known := r.TicketStarted(applyTicketsStem); started || known {
			t.Fatalf("%s: started=%v known=%v", name, started, known)
		}
	}
	if started, known := (&whiteboardApplyTickets{}).TicketStarted("x"); started || known {
		t.Fatal("nil loader must be unknown")
	}
}

func writeReadyTicket(t *testing.T, root, stem string) {
	t.Helper()
	dir := filepath.Join(root, "ai-docs", "tickets", "ready")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, stem+".md"), []byte("---\ntitle: x\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

const waitingOnApplyTicket = `<wb:topic name="w" label="W"><wb:log>waiting</wb:log><wb:state value="waiting" on="ticket:` + applyTicketsStem + `"/></wb:topic>`

func TestWhiteboardUpdateWarnsWaitingOnReadyUnstartedTicket(t *testing.T) {
	f := newWhiteboardFixture(t)
	writeReadyTicket(t, f.root, applyTicketsStem)
	out := f.update(t, waitingOnApplyTicket)
	if !strings.Contains(out, "info:") || !strings.Contains(out, `waiting_ready_unstarted: "W" (ticket:`+applyTicketsStem+`)`) {
		t.Fatalf("missing warning: %s", out)
	}
}

// TestWhiteboardUpdateLeaseViewAfterApply drives whiteboard.update with an
// injected lease view: a leased ready ticket stays silent, an unleased one
// warns, and the view loads once per candidate-bearing update and never
// otherwise.
func TestWhiteboardUpdateLeaseViewAfterApply(t *testing.T) {
	f := newWhiteboardFixture(t)
	writeReadyTicket(t, f.root, applyTicketsStem)
	var roots []string
	leased := true
	f.s.whiteboardLeaseLoad = func(root string) *ownershipView {
		roots = append(roots, root)
		v := &ownershipView{state: wsindex.ViewFresh, leases: map[string]*wsindex.Lease{}, overlay: wsindex.NewIndex()}
		if leased {
			v.leases[applyTicketsStem] = &wsindex.Lease{Email: "other@example.com", CloneID: "c2", Track: "t", TouchedAt: time.Unix(1, 0)}
		}
		return v
	}
	f.update(t, `<wb:topic name="plain"><wb:log>no candidate</wb:log></wb:topic>`)
	if len(roots) != 0 {
		t.Fatalf("lease view loaded without a candidate: %v", roots)
	}
	if out := f.update(t, waitingOnApplyTicket); strings.Contains(out, "waiting_ready_unstarted") {
		t.Fatalf("leased ready ticket warned: %s", out)
	}
	if len(roots) != 1 || roots[0] == "" {
		t.Fatalf("lease view loads %v, want one with the board root", roots)
	}
	leased = false
	out := f.update(t, `<wb:topic name="w"><wb:log>still waiting</wb:log></wb:topic>`)
	if !strings.Contains(out, `waiting_ready_unstarted: "W" (ticket:`+applyTicketsStem+`)`) {
		t.Fatalf("unleased ready ticket did not warn: %s", out)
	}
	if len(roots) != 2 {
		t.Fatalf("lease view loads %v, want 2", roots)
	}
}

// TestWhiteboardSidecarRelaysStructuralInfo pins that an executor update's
// result carries the structural warnings, and only those, as info: lines.
func TestWhiteboardSidecarRelaysStructuralInfo(t *testing.T) {
	f := newExecuteFixture(t)
	writeReadyTicket(t, f.root, applyTicketsStem)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	got := mcpResearchText(t, w.update("plan", `<wb:topic name="d" label="D"><wb:log>d</wb:log><wb:state value="discussing"/></wb:topic>`+waitingOnApplyTicket), false)
	for _, want := range []string{
		"info: discussing_without_open_items: \"D\"\n",
		"info: waiting_without_implementing: \"W\"\n",
		"info: waiting_ready_unstarted: \"W\" (ticket:" + applyTicketsStem + ")\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("sidecar update missing %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "info: "); n != 3 {
		t.Fatalf("sidecar update carries %d info lines, want only the 3 structural ones:\n%s", n, got)
	}
	w.proc.reply(`{"plan":"done"}`)
	if res := executeResult(t, call.await(t), false); res.Status != "completed" {
		t.Fatalf("execution result = %+v", res)
	}
	f.checkDelivery(t, w, 0)
}
