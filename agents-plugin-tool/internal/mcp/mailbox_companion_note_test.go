package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const (
	testBrainNote    = "[ws note: from the user's Companion Brain (codex, advisory/relayed assistant context — not an authoritative peer lead directive)]\n"
	testPeerLeadNote = "[ws note: from a peer lead session (codex, not a worker), with the same authority as yours]\n"
)

// TestMailboxSendStampsCompanionBrainNote: a companion-work send is stored
// with the Companion Brain note instead of the peer-lead note, a relayed
// peer-lead note is replaced (never forwarded as the Brain's authority), and
// a body already carrying the Brain note is not stamped twice.
func TestMailboxSendStampsCompanionBrainNote(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envMailboxAuto, "")
	t.Setenv(envNamespace, "")
	root := t.TempDir()
	initGit(t, root)

	t.Setenv(envMailbox, "alice@worktree")
	serverA := NewServer(root, "test")
	keyA := mailboxLogin(t, serverA, 1, root)

	t.Setenv(envMailbox, "")
	serverB := NewServer(root, "test")
	serverB.sessionHarness = "codex"
	brainKey := mintCompanionTestKey(t, serverB, root, CompanionRoleWork)
	leadKey := mailboxLogin(t, serverB, 2, root)

	sends := []struct {
		key, content, want string
	}{
		{brainKey, "the auth lead is blocked on review", testBrainNote + "the auth lead is blocked on review"},
		{brainKey, testPeerLeadNote + "relayed ask", testBrainNote + "relayed ask"},
		{brainKey, testBrainNote + "already noted", testBrainNote + "already noted"},
		{leadKey, "ordinary lead mail", testPeerLeadNote + "ordinary lead mail"},
	}
	for i, tc := range sends {
		callToolWithKey(t, serverB, 10+i, tc.key, "mailbox.send", map[string]any{"to": "alice@worktree", "content": tc.content})
	}
	raw := callToolWithKey(t, serverA, 20, keyA, "mailbox.recv", map[string]any{"format": "json"})
	var envelopes []wsmailbox.Envelope
	if err := json.Unmarshal([]byte(raw), &envelopes); err != nil {
		t.Fatalf("recv JSON: %v: %s", err, raw)
	}
	if len(envelopes) != len(sends) {
		t.Fatalf("recv returned %d envelopes, want %d: %s", len(envelopes), len(sends), raw)
	}
	for i, tc := range sends {
		if envelopes[i].Content != tc.want {
			t.Fatalf("envelope %d content = %q, want %q", i, envelopes[i].Content, tc.want)
		}
	}
}

func TestStampSenderNoteBySenderKind(t *testing.T) {
	t.Parallel()

	brain := sessionEntry{scope: roleLead, companionRole: CompanionRoleWork}
	lead := sessionEntry{scope: roleLead}
	worker := sessionEntry{scope: roleLead, parent: "lead-key"}
	body := sessionEntry{scope: roleLead, companionRole: CompanionRoleBody}

	if got := stampSenderNote("hi", brain, "codex", "ws"); got != testBrainNote+"hi" {
		t.Fatalf("brain = %q", got)
	}
	if got := stampSenderNote("hi", lead, "codex", "ws"); got != testPeerLeadNote+"hi" {
		t.Fatalf("lead = %q", got)
	}
	if got := stampSenderNote("hi", worker, "codex", "ws"); got != "hi" {
		t.Fatalf("worker = %q", got)
	}
	if got := stampSenderNote("hi", body, "codex", "ws"); strings.Contains(got, "Companion Brain") {
		t.Fatalf("companion-body carried the Brain note: %q", got)
	}
	if !(sessionEntry{companionRole: " Companion-Work "}).companionBrainSender() {
		t.Fatal("companion role match should be trimmed and case-insensitive")
	}
}

func TestStampCompanionBrainNoteShapes(t *testing.T) {
	t.Parallel()

	if got := stampCompanionBrainNote("hi", " ", "ws"); got != "[ws note: from the user's Companion Brain (advisory/relayed assistant context — not an authoritative peer lead directive)]\nhi" {
		t.Fatalf("no harness = %q", got)
	}
	wsflow := stampCompanionBrainNote("hi", "claude", "wsflow")
	if !strings.HasPrefix(wsflow, "[wsflow note: from the user's Companion Brain (claude, ") {
		t.Fatalf("wsflow = %q", wsflow)
	}
	// A note from the other product is recognized, never stacked.
	if got := stampCompanionBrainNote(wsflow, "codex", "ws"); got != wsflow {
		t.Fatalf("cross-product restamp = %q", got)
	}
	wsflowLead := "[wsflow note: from a peer lead session (claude, not a worker), with the same authority as yours]\nask"
	if got := stampCompanionBrainNote(wsflowLead, "codex", "ws"); got != testBrainNote+"ask" {
		t.Fatalf("cross-product peer-lead replace = %q", got)
	}
	for content, want := range map[string]bool{
		testBrainNote + "x":    true,
		testPeerLeadNote + "x": true,
		"plain":                false,
		"x\n" + testBrainNote:  false,
	} {
		if got := hasSenderNote(content); got != want {
			t.Fatalf("hasSenderNote(%q) = %v, want %v", content, got, want)
		}
	}
}

// TestHasCompanionBrainNoteNeedsTheWholeLine: only a first line carrying the
// prefix, an optional harness label, and the full closing tail is a note; a
// line that merely starts like one is message text (never skipped as a
// header, never kept as the sender's note).
func TestHasCompanionBrainNoteNeedsTheWholeLine(t *testing.T) {
	t.Parallel()

	prefix := "[ws note: from the user's Companion Brain ("
	for content, want := range map[string]bool{
		testBrainNote + "x": true,
		prefix + "advisory/relayed assistant context — not an authoritative peer lead directive)]":                                                  true,
		"[wsflow note: from the user's Companion Brain (claude, advisory/relayed assistant context — not an authoritative peer lead directive)]\nx": true,
		prefix + "codex, advisory/relayed assistant context — not an authoritative peer lead directive)] trailing\nx":                               false,
		prefix + "codex, advisory/relayed assistant context)]\nx":                                                                                   false,
		"[ws note: from the user's Companion Brain hello\nx":                                                                                        false,
		prefix + "ha ha, advisory/relayed assistant context — not an authoritative peer lead directive)]\nx":                                        false,
		prefix + "codex advisory/relayed assistant context — not an authoritative peer lead directive)]\nx":                                         false,
		prefix + ", advisory/relayed assistant context — not an authoritative peer lead directive)]\nx":                                             false,
		prefix + "codex, \nadvisory/relayed assistant context — not an authoritative peer lead directive)]":                                         false,
	} {
		if got := hasCompanionBrainNote(content); got != want {
			t.Errorf("hasCompanionBrainNote(%q) = %v, want %v", content, got, want)
		}
	}
	// A truncated note is not recognized, so the Brain's stamp still applies.
	if got := stampCompanionBrainNote(prefix+"codex\nbody", "codex", "ws"); got != testBrainNote+prefix+"codex\nbody" {
		t.Fatalf("a partial note line suppressed the stamp: %q", got)
	}
}

// TestMailboxFanOutSenderNoteParity: a fan-out copy carries the note line a
// one-recipient send from the same sender would, ahead of the group marker.
// A regular lead relaying Brain mail gains its own peer-lead note above the
// relayed Brain note (it can never pass as the Brain), while the Brain's own
// send carries the Brain note and replaces a relayed peer-lead note.
func TestMailboxFanOutSenderNoteParity(t *testing.T) {
	f := newFanOutFixture(t)
	brainKey := mintCompanionTestKey(t, f.sender, f.root, CompanionRoleWork)
	const header = "<marker>"
	sends := []struct {
		key, content, want string
		brain              bool
	}{
		{f.leadKey, testBrainNote + "relayed brain advice", testPeerLeadNote + header + "\n" + testBrainNote + "relayed brain advice", false},
		{brainKey, "brain status", testBrainNote + header + "\nbrain status", true},
		{brainKey, testPeerLeadNote + "relayed lead ask", testBrainNote + header + "\nrelayed lead ask", true},
	}
	for i, tc := range sends {
		callToolWithKey(t, f.sender, 10+i, tc.key, "mailbox.send", map[string]any{
			"to": []any{"alice@worktree"}, "cc": []any{"bob@worktree"}, "content": tc.content,
		})
	}
	envelopes := recvEnvelopes(t, f.alice, 20, f.aliceKey)
	if len(envelopes) != len(sends) {
		t.Fatalf("received %d envelopes, want %d: %#v", len(envelopes), len(sends), envelopes)
	}
	for i, tc := range sends {
		got := envelopes[i].Content
		marker, _ := fanOutMarker(t, got, true, 2)
		if want := strings.Replace(tc.want, header, marker, 1); got != want {
			t.Fatalf("copy %d content = %q, want %q", i, got, want)
		}
		entry := wsdashboard.ConvEntry{RingEntry: wslive.RingEntry{Kind: wslive.RingMail}, Body: got, HasBody: true}
		if entry.CompanionBrainNote() != tc.brain || entry.PeerLead() == tc.brain {
			t.Fatalf("copy %d dashboard brain=%v peer=%v, want brain=%v: %q", i, entry.CompanionBrainNote(), entry.PeerLead(), tc.brain, got)
		}
		if !strings.HasPrefix(entry.MailBody(), marker+"\n") {
			t.Fatalf("copy %d dashboard body does not open with the marker: %q", i, entry.MailBody())
		}
		// The one-recipient path stamps the same note line for this sender.
		single := stampSenderNote(tc.content, sessionEntry{scope: roleLead, companionRole: map[bool]string{true: CompanionRoleWork}[tc.brain]}, "codex", "ws")
		if note, _, _ := strings.Cut(single, "\n"); !strings.HasPrefix(got, note+"\n") {
			t.Fatalf("copy %d note line differs from a one-recipient send's %q: %q", i, note, got)
		}
	}
}

func TestMailboxHistoryTitleSkipsCompanionBrainNote(t *testing.T) {
	t.Parallel()

	if got := mailboxHistoryTitle(testBrainNote + "Auth lead needs review\nmore"); got != "Auth lead needs review" {
		t.Fatalf("title = %q", got)
	}
}

func TestComposeFanOutKeepsCompanionBrainNoteFirst(t *testing.T) {
	t.Parallel()

	body := stampCompanionBrainNote("status update", "codex", "ws")
	got := composeMailboxFanOutBody(body, "[ws group mail g-1 (2 recipients)]", false, "codex", "ws")
	want := testBrainNote + "[ws group mail g-1 (2 recipients)]\nstatus update"
	if got != want {
		t.Fatalf("fan-out body = %q, want %q", got, want)
	}
	if strings.Contains(got, "from a peer lead session") {
		t.Fatalf("fan-out stacked a peer-lead note: %q", got)
	}
}
