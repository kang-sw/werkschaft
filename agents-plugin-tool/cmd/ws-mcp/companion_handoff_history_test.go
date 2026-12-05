package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

func brainRing(f *companionFixture, id string) string {
	return wslive.RingDir(wsdashboard.SessionDir(f.dir, id))
}

func brainChat(t *testing.T, f *companionFixture, id, tag string, n int) {
	t.Helper()
	var entries []wslive.RingEntry
	for i := 0; i < n; i++ {
		kind := wslive.RingUser
		if i%2 == 1 {
			kind = wslive.RingReply
		}
		entries = append(entries, wslive.RingEntry{Kind: kind, Text: fmt.Sprintf("%s-%03d", tag, i)})
	}
	if err := wslive.AppendRing(brainRing(f, id), entries); err != nil {
		t.Fatal(err)
	}
}

func brainRecords(t *testing.T, f *companionFixture, id string) []wslive.RingRecord {
	t.Helper()
	page, err := wslive.ReadRingPage(brainRing(f, id), "", wslive.RingHistoryCap)
	if err != nil {
		t.Fatal(err)
	}
	return page.Records
}

func useBrainModel(f *companionFixture, model string) {
	f.rt.resolveLaunch = func(string) (companionLaunchSpec, bool) {
		return companionLaunchSpec{Backend: wsagent.BackendClaude, Model: model}, true
	}
}

// TestCompanionHandoffCarriesChatHistory drives A -(spec change)-> B
// -(crash recovery)-> C through the real runtime and daemon: each new
// Brain's ring, and so its /s/<id> history, opens on the earlier
// conversation; a chained hop writes no duplicate; and no carried row is
// ever sent to a Brain process (each has only the checkpoint in its prompt).
func TestCompanionHandoffCarriesChatHistory(t *testing.T) {
	f := newCompanionFixture(t, "agent")
	useBrainModel(f, "claude-sonnet-4-6")
	a, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatal(err)
	}
	brainChat(t, f, a.ReplyID, "a", 6)
	namesA := map[string]string{}
	for _, rec := range brainRecords(t, f, a.ReplyID) {
		namesA[rec.Text] = rec.Name
	}

	useBrainModel(f, "claude-opus-4-6")
	b, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil || b.ReplyID == a.ReplyID {
		t.Fatalf("handoff to B = %+v, %v", b, err)
	}
	recsB := brainRecords(t, f, b.ReplyID)
	if len(recsB) != 6 {
		t.Fatalf("B ring holds %d rows, want the 6 carried", len(recsB))
	}
	for _, rec := range recsB {
		if namesA[rec.Text] != rec.Name {
			t.Fatalf("B row %q is not A's entry %q", rec.Name, namesA[rec.Text])
		}
	}
	// The page reader serves the carried rows on the new Brain's history.
	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/s/%s/history", f.daemon.Endpoint().Port, b.ReplyID), nil)
	req.AddCookie(f.authCookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var hist struct {
		HTML string `json:"html"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&hist)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(hist.HTML, `data-entry="`+namesA["a-005"]+`"`) {
		t.Fatalf("B history status %d lacks carried row: %s", resp.StatusCode, hist.HTML)
	}

	// B talks on, then crashes; the next ensure recovers onto C from B's ring.
	brainChat(t, f, b.ReplyID, "b", 2)
	f.rt.OnCompanionClose(mcp.CompanionRoleWork, b.ReplyID, b.WSKey, "crash")
	c, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil || c.ReplyID == b.ReplyID || c.ReplyID == a.ReplyID {
		t.Fatalf("recovery to C = %+v, %v", c, err)
	}
	recsC := brainRecords(t, f, c.ReplyID)
	seen := map[string]bool{}
	for _, rec := range recsC {
		if seen[rec.Name] {
			t.Fatalf("C holds %s twice", rec.Name)
		}
		seen[rec.Name] = true
	}
	if len(recsC) != 8 || recsC[0].Name != namesA["a-000"] || recsC[7].Text != "b-001" {
		t.Fatalf("C ring = %d rows (%+v)", len(recsC), recsC)
	}
	f.rt.mu.Lock()
	handoffs := f.rt.workHandoffs
	f.rt.mu.Unlock()
	if handoffs != 2 {
		t.Fatalf("workHandoffs = %d, want 2", handoffs)
	}

	// Invariant: the carried rows reach rings only, never a Brain process.
	for _, p := range f.backend.procsFor(mcp.CompanionRoleWork) {
		for _, sent := range p.receivedSends() {
			if strings.Contains(sent, "a-00") || strings.Contains(sent, "b-00") {
				t.Fatalf("a carried row was delivered to a Brain process: %q", sent)
			}
		}
	}
}

// TestCompanionRestartWithUnchangedSpecReattaches models a daemon restart: a
// fresh runtime (no in-memory Brain state) over the surviving Brain, with a
// fully specified and unchanged harness/model/effort, reattaches the same
// replyID on Start and on the next ensure without launching or handing off.
func TestCompanionRestartWithUnchangedSpecReattaches(t *testing.T) {
	f := newCompanionFixture(t, "agent")
	spec := companionLaunchSpec{Backend: wsagent.BackendClaude, Model: "claude-sonnet-4-6", Effort: "high"}
	f.rt.resolveLaunch = func(string) (companionLaunchSpec, bool) { return spec, true }
	a, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := f.agents.CompanionRecord(a.ReplyID)
	if !companionSpecMatches(rec, spec) {
		t.Fatalf("launched record %s/%s/%s does not match its own spec", rec.Backend, rec.Model, rec.Effort)
	}
	brainChat(t, f, a.ReplyID, "a", 2)

	f.daemon.SetCompanionBrainReplyID("")
	rt := newCompanionRuntime(f.dir, f.root, f.agents, func() *wsdashboard.Daemon { return f.daemon }, &testLogWriter{t: t})
	rt.resolveLaunch = f.rt.resolveLaunch
	t.Cleanup(rt.Close)
	rt.Start()
	waitCompanionUntil(t, 5*time.Second, "brain reattached on Start", func() bool {
		return f.daemon.CompanionBrainReplyID() == a.ReplyID
	})
	got, err := rt.EnsureBrainSession(f.daemon)
	if err != nil || got.ReplyID != a.ReplyID || got.WSKey != a.WSKey {
		t.Fatalf("ensure after restart = %+v, %v; want %s", got, err, a.ReplyID)
	}
	rt.mu.Lock()
	launches, handoffs := rt.workLaunches, rt.workHandoffs
	rt.mu.Unlock()
	if launches != 0 || handoffs != 0 || !f.agents.IsConversationOpen(a.ReplyID) {
		t.Fatalf("restart launched %d, handed off %d, open %v", launches, handoffs, f.agents.IsConversationOpen(a.ReplyID))
	}
	if n := len(brainRecords(t, f, a.ReplyID)); n != 2 {
		t.Fatalf("reattached ring holds %d rows, want 2 (nothing reseeded)", n)
	}
}

func TestCompanionBrainExplicitCloseStartsFresh(t *testing.T) {
	for _, crash := range []bool{false, true} {
		t.Run(fmt.Sprintf("crash=%v", crash), func(t *testing.T) {
			testCompanionBrainExplicitCloseStartsFresh(t, crash)
		})
	}
}

func testCompanionBrainExplicitCloseStartsFresh(t *testing.T, crash bool) {
	f := newCompanionFixture(t, "rules")
	if _, _, err := f.daemon.CompanionPhone().EnqueueUserMessage("legacy crimson kite"); err != nil {
		t.Fatal(err)
	}
	a, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil || !a.SeededFromLegacy {
		t.Fatalf("initial legacy seed: %+v %v", a, err)
	}
	brainChat(t, f, a.ReplyID, "closed-history", 4)
	if crash {
		f.rt.OnCompanionClose(mcp.CompanionRoleWork, a.ReplyID, a.WSKey, "crash")
		// An unrelated close cannot discard the pending crash recovery.
		f.rt.OnCompanionClose(mcp.CompanionRoleWork, "unrelated", "", "close")
		f.rt.mu.Lock()
		prev, skip := f.rt.workPrevID, f.rt.workSkipLegacySeed
		f.rt.mu.Unlock()
		if prev != a.ReplyID || skip || f.daemon.CompanionBrainReplyID() != a.ReplyID {
			t.Fatal("unrelated close changed crash recovery")
		}
	}
	if _, err := f.agents.CloseConversation(a.ReplyID); err != nil {
		t.Fatal(err)
	}
	// No async wait: CloseConversation must publish the fresh-session state
	// before a following Brain handshake can run.
	if got := f.daemon.CompanionBrainReplyID(); got != "" {
		t.Fatalf("closed Brain still registered: %q", got)
	}
	f.rt.mu.Lock()
	prev, skipReset := f.rt.workPrevID, f.rt.workSkipLegacySeed
	f.rt.mu.Unlock()
	if prev != "" || !skipReset {
		t.Fatalf("reset state: prev=%q skip=%v", prev, skipReset)
	}
	b, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil || b.ReplyID == a.ReplyID || b.SeededFromLegacy {
		t.Fatalf("fresh Brain: %+v %v", b, err)
	}
	if rows := brainRecords(t, f, b.ReplyID); len(rows) != 0 {
		t.Fatalf("fresh Brain inherited ring: %+v", rows)
	}
	rec, _ := f.agents.CompanionRecord(b.ReplyID)
	if strings.Contains(rec.CompanionSystemPrompt, companionHandoffPreamble) || strings.Contains(rec.CompanionSystemPrompt, "closed-history") || strings.Contains(rec.CompanionSystemPrompt, "legacy crimson kite") {
		t.Fatalf("fresh Brain inherited prompt: %s", rec.CompanionSystemPrompt)
	}
	f.rt.mu.Lock()
	skip, seeded := f.rt.workSkipLegacySeed, f.rt.workSeededFromLegacy
	f.rt.mu.Unlock()
	if skip || seeded {
		t.Fatalf("launch did not consume reset: skip=%v seeded=%v", skip, seeded)
	}
	brainChat(t, f, b.ReplyID, "fresh", 2)
	f.rt.OnCompanionClose(mcp.CompanionRoleWork, b.ReplyID, b.WSKey, "crash")
	c, err := f.rt.EnsureBrainSession(f.daemon)
	if err != nil {
		t.Fatal(err)
	}
	if rows := brainRecords(t, f, c.ReplyID); len(rows) != 2 || rows[0].Text != "fresh-000" {
		t.Fatalf("post-reset crash carry: %+v", rows)
	}
}
