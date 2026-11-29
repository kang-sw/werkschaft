package mcp

import (
	"encoding/json"
	"strings"
	"testing"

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

func TestMailboxHistoryTitleSkipsCompanionBrainNote(t *testing.T) {
	if got := mailboxHistoryTitle(testBrainNote + "Auth lead needs review\nmore"); got != "Auth lead needs review" {
		t.Fatalf("title = %q", got)
	}
}

func TestComposeFanOutKeepsCompanionBrainNoteFirst(t *testing.T) {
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
