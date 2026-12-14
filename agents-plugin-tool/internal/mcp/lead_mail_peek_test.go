package mcp

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

type peekTestQueueHold struct {
	held atomic.Bool
}

func (h *peekTestQueueHold) Enqueued()         {}
func (h *peekTestQueueHold) Held() bool        { return h.held.Load() }
func (h *peekTestQueueHold) HoldGroup() string { return "" }
func (h *peekTestQueueHold) Removed()          {}

func TestLeadMailboxPeekMailSendersClaimsNothing(t *testing.T) {
	setupMailboxTestEnv(t)
	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	mail := NewLeadMailbox(stateDir)
	defer mail.server.Close()

	// Append slightly out of SentAt order to verify stable SentAt sorting matches Drain.
	envelopes := []wsmailbox.Envelope{
		{From: "id:senderfrom", Content: "from id", SentAt: "2026-12-14T10:00:02Z"},
		{ReplyTo: "id:senderreply", Content: "from replyto", SentAt: "2026-12-14T10:00:01Z"},
		{From: "id:remote-abcd1234", Content: "from remote", SentAt: "2026-12-14T10:00:03Z"},
		{From: "worker@machine", Content: "from slug", SentAt: "2026-12-14T10:00:04Z"},
		{Label: "agent:childone", Content: "completion", SentAt: "2026-12-14T10:00:05Z"},
	}
	if err := mail.server.mailboxPaths().Store().WithReplyLock(func(store *wsmailbox.ReplyStore) error {
		replyID := wsmailbox.ReplyID(key)
		for _, env := range envelopes {
			store.Queues = wsmailbox.AppendQueue(store.Queues, replyID, env)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	got, err := mail.PeekMailSenders(root, key)
	if err != nil {
		t.Fatalf("PeekMailSenders: %v", err)
	}
	want := []string{"senderreply", "senderfrom", "", "", ""}
	if !slices.Equal(got, want) {
		t.Fatalf("PeekMailSenders = %q, want %q", got, want)
	}

	// Second peek sees the exact same entries; nothing was claimed or recorded in history.
	again, err := mail.PeekMailSenders(root, key)
	if err != nil {
		t.Fatalf("second PeekMailSenders: %v", err)
	}
	if !slices.Equal(again, want) {
		t.Fatalf("second PeekMailSenders = %q, want %q", again, want)
	}
	history, err := readMailboxHistory("", key)
	if err != nil {
		t.Fatalf("readMailboxHistory: %v", err)
	}
	if len(history) != 0 {
		t.Fatalf("PeekMailSenders wrote history: %+v", history)
	}

	claimed, err := mail.Drain(root, key, nil)
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if len(claimed) != len(want) {
		t.Fatalf("Drain count = %d, want %d", len(claimed), len(want))
	}
	if claimed[0].Sender != got[0] || claimed[1].Sender != got[1] || claimed[4].Sender != "" {
		t.Fatalf("Drain senders = [%q %q ... %q], want [%q %q ... %q]", claimed[0].Sender, claimed[1].Sender, claimed[4].Sender, got[0], got[1], "")
	}
	wantBodies := []string{"from replyto", "from id", "from remote", "from slug", "completion"}
	for i, body := range wantBodies {
		if !strings.Contains(claimed[i].Text, body) {
			t.Fatalf("claimed[%d].Text = %q, want substring %q", i, claimed[i].Text, body)
		}
	}

	afterDrain, err := mail.PeekMailSenders(root, key)
	if err != nil {
		t.Fatalf("PeekMailSenders after Drain: %v", err)
	}
	if len(afterDrain) != 0 {
		t.Fatalf("PeekMailSenders after Drain = %q, want empty", afterDrain)
	}
}

func TestLeadMailboxPeekSkipsHeldEntries(t *testing.T) {
	setupMailboxTestEnv(t)
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })

	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	mail := NewLeadMailbox(stateDir)
	defer mail.server.Close()

	hold := &peekTestQueueHold{}
	hold.held.Store(true)
	replyID := wsmailbox.ReplyID(key)
	store := mail.server.mailboxPaths().Store()
	if err := store.Update("enqueue", func(tx *wsmailbox.Tx) error {
		if err := tx.Enqueue("", replyID, wsmailbox.Envelope{From: "id:heldsender", Content: "held", SentAt: "2026-12-14T10:00:01Z"}, hold); err != nil {
			return err
		}
		return tx.Enqueue("", replyID, wsmailbox.Envelope{From: "id:visiblesender", Content: "visible", SentAt: "2026-12-14T10:00:02Z"}, nil)
	}); err != nil {
		t.Fatal(err)
	}

	got, err := mail.PeekMailSenders(root, key)
	if err != nil {
		t.Fatalf("PeekMailSenders while held: %v", err)
	}
	if !slices.Equal(got, []string{"visiblesender"}) {
		t.Fatalf("PeekMailSenders while held = %q, want [visiblesender]", got)
	}

	hold.held.Store(false)
	got, err = mail.PeekMailSenders(root, key)
	if err != nil {
		t.Fatalf("PeekMailSenders after release: %v", err)
	}
	if !slices.Equal(got, []string{"heldsender", "visiblesender"}) {
		t.Fatalf("PeekMailSenders after release = %q, want [heldsender visiblesender]", got)
	}

	claimed, err := mail.Drain(root, key, nil)
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if len(claimed) != 2 || claimed[0].Sender != "heldsender" || claimed[1].Sender != "visiblesender" {
		t.Fatalf("Drain after release = %+v", claimed)
	}
}

func TestLeadMailboxWatchWakesDuringPauseWithoutClaim(t *testing.T) {
	for _, kind := range []string{"wake", "nudge"} {
		t.Run(kind, func(t *testing.T) {
			setupMailboxTestEnv(t)
			stateDir, err := wsdashboard.Dir("")
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			initGit(t, root)
			key, err := NewAgentKeyStore().MintLead(root)
			if err != nil {
				t.Fatal(err)
			}
			mail := NewLeadMailbox(stateDir)
			defer mail.server.Close()
			mail.wake = &wswake.Hub{}

			if err := mail.server.mailboxPaths().Store().WithReplyLock(func(store *wsmailbox.ReplyStore) error {
				store.Queues = wsmailbox.AppendQueue(store.Queues, wsmailbox.ReplyID(key), wsmailbox.Envelope{From: "id:childone", Content: "first", SentAt: "2026-12-14T10:00:01Z"})
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			var calls atomic.Int32
			firstSignal := make(chan struct{})
			secondSignal := make(chan struct{})
			stop := mail.Watch(root, key, func() {
				// Intentionally do not drain: simulates debouncing child-only mail.
				switch calls.Add(1) {
				case 1:
					close(firstSignal)
				case 2:
					close(secondSignal)
				}
			})
			defer stop()

			wstestutil.WaitSignal(t, "first changed callback", firstSignal)

			if err := mail.server.mailboxPaths().Store().WithReplyLock(func(store *wsmailbox.ReplyStore) error {
				store.Queues = wsmailbox.AppendQueue(store.Queues, wsmailbox.ReplyID(key), wsmailbox.Envelope{From: "id:peerone", Content: "second", SentAt: "2026-12-14T10:00:02Z"})
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if kind == "wake" {
				mail.wake.Wake()
			} else {
				mail.wake.Nudge()
			}

			wstestutil.WaitSignal(t, "second changed callback during pause", secondSignal)
		})
	}
}

func TestLeadMailboxWatchKeepsWakeFiredInChangedPausegap(t *testing.T) {
	setupMailboxTestEnv(t)
	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	mail := NewLeadMailbox(stateDir)
	defer mail.server.Close()
	mail.wake = &wswake.Hub{}

	if err := mail.server.mailboxPaths().Store().WithReplyLock(func(store *wsmailbox.ReplyStore) error {
		store.Queues = wsmailbox.AppendQueue(store.Queues, wsmailbox.ReplyID(key), wsmailbox.Envelope{From: "id:childone", Content: "first", SentAt: "2026-12-14T10:00:01Z"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	secondSignal := make(chan struct{})
	stop := mail.Watch(root, key, func() {
		switch calls.Add(1) {
		case 1:
			// Fire wake inside changed() itself (after changed starts, before pause),
			// leaving mail unclaimed so only the buffered hub signal rescues pause.
			mail.wake.Wake()
		case 2:
			close(secondSignal)
		}
	})
	defer stop()

	wstestutil.WaitSignal(t, "second changed callback after changed->pause gap wake", secondSignal)
}
