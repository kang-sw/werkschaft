package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// historyOut is mailbox.history's JSON entry shape as a caller parses it;
// Body is a pointer so a test can tell an omitted body from an empty one.
type historyOut struct {
	ID           string  `json:"id"`
	Direction    string  `json:"direction"`
	Counterparty string  `json:"counterparty"`
	Time         string  `json:"time"`
	Title        string  `json:"title"`
	Body         *string `json:"body"`
}

func historyJSON(t *testing.T, s *Server, id int, key string, args map[string]any) []historyOut {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	args["format"] = "json"
	raw := callToolWithKey(t, s, id, key, "mailbox.history", args)
	var out []historyOut
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("mailbox.history JSON: %v: %s", err, raw)
	}
	if out == nil {
		t.Fatalf("mailbox.history JSON is null, want an array: %s", raw)
	}
	return out
}

// historyFixture is two sessions sharing one root: A owns alice@worktree,
// B has no named inbox.
type historyFixture struct {
	root             string
	serverA, serverB *Server
	keyA, keyB       string
}

func newHistoryFixture(t *testing.T, at time.Time) historyFixture {
	t.Helper()
	setupMailboxTestEnv(t)
	t.Setenv(envMailboxAuto, "")
	setMailboxClock(t, at)
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	initGit(t, root)
	t.Setenv(envMailbox, "alice@worktree")
	serverA := NewServer(root, "test")
	t.Cleanup(serverA.Close)
	keyA := mailboxLogin(t, serverA, 1, root)
	t.Setenv(envMailbox, "")
	serverB := NewServer(root, "test")
	t.Cleanup(serverB.Close)
	keyB := mailboxLogin(t, serverB, 1, root)
	return historyFixture{root: root, serverA: serverA, serverB: serverB, keyA: keyA, keyB: keyB}
}

func mustSend(t *testing.T, s *Server, id int, key, to, content string) {
	t.Helper()
	if out := callToolWithKey(t, s, id, key, "mailbox.send", map[string]any{"to": to, "content": content}); !strings.HasPrefix(out, "sent to ") {
		t.Fatalf("mailbox.send to %s failed: %s", to, out)
	}
}

// historyEntryNames lists key's history window entry names, newest first.
func historyEntryNames(t *testing.T, key string) []string {
	t.Helper()
	entries, err := (wsmailbox.Paths{}).Store().History(key)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names
}

// TestMailboxHistoryRecordsSendAndRecvFromBothQueues pins the ring's
// sources: a send appends the sent message to the sender's ring with the
// normalized target as counterparty, and a recv appends what it drained
// from both the named inbox and the reply-id queue, with the sender's return
// handle as counterparty and this session's drain time, not sent_at.
func TestMailboxHistoryRecordsSendAndRecvFromBothQueues(t *testing.T) {
	t0 := time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC)
	f := newHistoryFixture(t, t0)
	replyA := wsmailbox.ReplyIDPrefix + wsmailbox.ReplyID(f.keyA)
	replyB := wsmailbox.ReplyIDPrefix + wsmailbox.ReplyID(f.keyB)

	if got := historyJSON(t, f.serverA, 2, f.keyA, nil); len(got) != 0 {
		t.Fatalf("a session that exchanged nothing has history: %#v", got)
	}

	// B -> alice@worktree (named inbox). A -> B's reply-id opens A's own
	// reply-id; B -> A's reply-id fills A's reply-id queue.
	mustSend(t, f.serverB, 3, f.keyB, "alice@worktree", "to the inbox\nsecond line")
	mustSend(t, f.serverA, 4, f.keyA, replyB, "to b")
	mustSend(t, f.serverB, 5, f.keyB, replyA, "to the reply id")

	t1 := t0.Add(10 * time.Minute)
	setMailboxClock(t, t1)
	recv := callToolWithKey(t, f.serverA, 6, f.keyA, "mailbox.recv", nil)
	if !strings.Contains(recv, "to the inbox") || !strings.Contains(recv, "to the reply id") {
		t.Fatalf("A did not drain both queues: %s", recv)
	}

	gotA := historyJSON(t, f.serverA, 7, f.keyA, map[string]any{"body": true})
	if len(gotA) != 3 {
		t.Fatalf("A history = %d entries, want 3 (one sent, two drained): %#v", len(gotA), gotA)
	}
	// Newest first: the two drained (drain order reversed), then the send.
	// Every fixture session is a top-level lead, so each stored body carries
	// the peer-lead note line in front of what the sender wrote.
	if gotA[2].Direction != "sent" || gotA[2].Counterparty != replyB || !strings.HasSuffix(*gotA[2].Body, "\nto b") || gotA[2].Time != t0.Format(time.RFC3339) {
		t.Fatalf("A's sent entry = %#v", gotA[2])
	}
	recvBodies := map[string]historyOut{}
	for _, e := range gotA[:2] {
		if e.Direction != "recv" || e.Counterparty != replyB || e.Time != t1.Format(time.RFC3339) {
			t.Fatalf("A's recv entry = %#v, want direction recv, counterparty %s, time %s (drain time)", e, replyB, t1.Format(time.RFC3339))
		}
		recvBodies[e.Title] = e
	}
	if e, ok := recvBodies["to the inbox"]; !ok || !strings.HasSuffix(*e.Body, "\nto the inbox\nsecond line") {
		t.Fatalf("named-inbox message missing from A's history: %#v", gotA)
	}
	if e, ok := recvBodies["to the reply id"]; !ok || !strings.HasSuffix(*e.Body, "\nto the reply id") {
		t.Fatalf("reply-id message missing from A's history: %#v", gotA)
	}

	gotB := historyJSON(t, f.serverB, 8, f.keyB, nil)
	if len(gotB) != 2 || gotB[0].Counterparty != replyA || gotB[1].Counterparty != "alice@worktree" || gotB[0].Direction != "sent" || gotB[1].Direction != "sent" {
		t.Fatalf("B history = %#v, want its two sends newest first", gotB)
	}
	if gotB[1].Title != "to the inbox" {
		t.Fatalf("title is not the first body line: %#v", gotB[1])
	}

	text := callToolWithKey(t, f.serverB, 9, f.keyB, "mailbox.history", nil)
	want := "[" + t0.Format(time.RFC3339) + "] sent to alice@worktree (" + gotB[1].ID + "): to the inbox\n"
	if gotB[1].ID == "" {
		t.Fatalf("mailbox.history JSON omitted id: %#v", gotB[1])
	}
	if !strings.Contains(text, want) || strings.Contains(text, "second line") {
		t.Fatalf("text history = %q, want it to contain %q and no body", text, want)
	}
	textBody := callToolWithKey(t, f.serverB, 10, f.keyB, "mailbox.history", map[string]any{"body": true})
	if !strings.Contains(textBody, want) || !strings.Contains(textBody, "\nto the inbox\nsecond line\n---\n") {
		t.Fatalf("text history with body = %q", textBody)
	}
}

// TestMailboxHistoryCapOrderAndArguments pins the ring's capacity (100) and
// default limit (10), order (one multi-message drain keeps queue order; only the
// newest 100 survive in the window) and the read arguments: body, direction, limit
// (including below 1 and above the stored count), and that history consumes and
// changes nothing.
func TestMailboxHistoryCapOrderAndArguments(t *testing.T) {
	if mailboxHistoryCap != 100 {
		t.Fatalf("mailboxHistoryCap = %d, want 100", mailboxHistoryCap)
	}
	f := newHistoryFixture(t, time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC))
	totalSent := mailboxHistoryCap + 2
	for i := 0; i < totalSent; i++ {
		mustSend(t, f.serverB, 10+i, f.keyB, "alice@worktree", fmt.Sprintf("m%03d\nbody %03d", i, i))
	}
	recv := callToolWithKey(t, f.serverA, 300, f.keyA, "mailbox.recv", nil)
	if !strings.Contains(recv, "m000") || !strings.Contains(recv, fmt.Sprintf("m%03d", totalSent-1)) {
		t.Fatalf("A did not drain all %d: %s", totalSent, recv)
	}

	if names := historyEntryNames(t, f.keyA); len(names) != mailboxHistoryCap {
		t.Fatalf("A window = %d entries, want %d: %v", len(names), mailboxHistoryCap, names)
	}
	if names := historyEntryNames(t, f.keyB); len(names) != mailboxHistoryCap {
		t.Fatalf("B window = %d entries, want %d: %v", len(names), mailboxHistoryCap, names)
	}

	got := historyJSON(t, f.serverA, 310, f.keyA, nil)
	if len(got) != mailboxHistoryDefaultLimit {
		t.Fatalf("default history = %d entries, want default limit %d", len(got), mailboxHistoryDefaultLimit)
	}
	for i, e := range got {
		want := fmt.Sprintf("m%03d", totalSent-1-i)
		if e.Title != want || e.Direction != "recv" || e.ID == "" {
			t.Fatalf("history[%d] = %#v, want title %s (newest first, queue order kept)", i, e, want)
		}
		if e.Body != nil {
			t.Fatalf("body:false returned a body: %#v", e)
		}
	}

	withBody := historyJSON(t, f.serverA, 320, f.keyA, map[string]any{"body": true})
	if withBody[0].Body == nil || !strings.HasSuffix(*withBody[0].Body, fmt.Sprintf("\nm%03d\nbody %03d", totalSent-1, totalSent-1)) {
		t.Fatalf("body:true did not return the full body: %#v", withBody[0])
	}

	if got := historyJSON(t, f.serverA, 330, f.keyA, map[string]any{"limit": 3}); len(got) != 3 || got[0].Title != fmt.Sprintf("m%03d", totalSent-1) || got[2].Title != fmt.Sprintf("m%03d", totalSent-3) {
		t.Fatalf("limit 3 = %#v", got)
	}
	for i, limit := range []any{0, -4} {
		if got := historyJSON(t, f.serverA, 340+i, f.keyA, map[string]any{"limit": limit}); len(got) != mailboxHistoryDefaultLimit {
			t.Fatalf("limit %v = %d entries, want the default %d", limit, len(got), mailboxHistoryDefaultLimit)
		}
	}
	if got := historyJSON(t, f.serverA, 360, f.keyA, map[string]any{"limit": 200}); len(got) != mailboxHistoryCap {
		t.Fatalf("limit above the stored count = %d entries, want every entry (%d)", len(got), mailboxHistoryCap)
	}

	// direction: A has only recv entries; one send makes the filter visible.
	mustSend(t, f.serverA, 370, f.keyA, wsmailbox.ReplyIDPrefix+wsmailbox.ReplyID(f.keyB), "reply\nmore")
	if got := historyJSON(t, f.serverA, 380, f.keyA, map[string]any{"direction": "sent"}); len(got) != 1 || got[0].Title != "reply" {
		t.Fatalf("direction sent = %#v", got)
	}
	recvOnly := historyJSON(t, f.serverA, 390, f.keyA, map[string]any{"direction": "recv", "limit": 200})
	if len(recvOnly) != mailboxHistoryCap-1 {
		t.Fatalf("direction recv = %d entries, want %d (the send pushed one recv out): %#v", len(recvOnly), mailboxHistoryCap-1, recvOnly)
	}
	for _, e := range recvOnly {
		if e.Direction != "recv" {
			t.Fatalf("direction recv returned %#v", e)
		}
	}
	if got := historyJSON(t, f.serverA, 400, f.keyA, map[string]any{"direction": "all", "limit": 200}); len(got) != mailboxHistoryCap || got[0].Direction != "sent" {
		t.Fatalf("direction all = %#v", got)
	}
	if out := callToolWithKey(t, f.serverA, 410, f.keyA, "mailbox.history", map[string]any{"direction": "both"}); !strings.Contains(out, "direction must be") {
		t.Fatalf("an invalid direction was not refused: %s", out)
	}

	// Read-only: history neither drains a queue nor changes the ring.
	mustSend(t, f.serverB, 420, f.keyB, "alice@worktree", "pending")
	before := historyEntryNames(t, f.keyA)
	historyJSON(t, f.serverA, 430, f.keyA, map[string]any{"body": true})
	callToolWithKey(t, f.serverA, 440, f.keyA, "mailbox.history", nil)
	after := historyEntryNames(t, f.keyA)
	if strings.Join(before, ",") != strings.Join(after, ",") {
		t.Fatalf("history changed the ring: before %v after %v", before, after)
	}
	if recv := callToolWithKey(t, f.serverA, 450, f.keyA, "mailbox.recv", nil); !strings.Contains(recv, "pending") {
		t.Fatalf("history consumed queued mail: %s", recv)
	}
}

// TestMailboxHistoryMissingDirectoryReadsEmpty pins that a session with no
// exchange gets an empty window, not an error.
func TestMailboxHistoryMissingDirectoryReadsEmpty(t *testing.T) {
	f := newHistoryFixture(t, time.Date(2026, 11, 6, 11, 0, 0, 0, time.UTC))
	if out := callToolWithKey(t, f.serverB, 2, f.keyB, "mailbox.history", nil); out != "no mailbox history\n" {
		t.Fatalf("missing dir text = %q", out)
	}
	if got := historyJSON(t, f.serverB, 3, f.keyB, nil); len(got) != 0 {
		t.Fatalf("missing dir JSON = %#v", got)
	}
}

// TestMailboxHistoryTitle pins the one title rule: first line, a leading
// peer-lead note line skipped, empty body empty, cut at 120 runes.
func TestMailboxHistoryTitle(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("가", 130)
	cases := []struct{ name, body, want string }{
		{"first line", "subject\nrest", "subject"},
		{"crlf", "subject\r\nrest", "subject"},
		{"empty", "", ""},
		{"peer-lead note skipped", stampPeerLeadNote("subject\nrest", "codex", RuntimeNamespace()), "subject"},
		{"wsflow note skipped", "[wsflow note: from a peer lead session (not a worker), with the same authority as yours]\nhello", "hello"},
		{"note only", "[ws note: from a peer lead session (not a worker), with the same authority as yours]", ""},
		{"exactly 120 runes", strings.Repeat("a", 120), strings.Repeat("a", 120)},
		{"long line cut", long + "\nrest", strings.Repeat("가", 120) + "…"},
	}
	for _, c := range cases {
		if got := mailboxHistoryTitle(c.body); got != c.want {
			t.Errorf("%s: title = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestMailboxHistoryStoresStampedBodyAndTitleSkipsNote pins that the ring
// keeps the body as delivered, peer-lead note line included, while the
// title is the sender's own first line.
func TestMailboxHistoryStoresStampedBodyAndTitleSkipsNote(t *testing.T) {
	f := newHistoryFixture(t, time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC))
	mustSend(t, f.serverB, 2, f.keyB, "alice@worktree", "hello alice\nbody")
	callToolWithKey(t, f.serverA, 3, f.keyA, "mailbox.recv", nil)
	for _, side := range []struct {
		s   *Server
		key string
	}{{f.serverB, f.keyB}, {f.serverA, f.keyA}} {
		got := historyJSON(t, side.s, 4, side.key, map[string]any{"body": true})
		if len(got) != 1 || !hasPeerLeadNote(*got[0].Body) || !strings.HasSuffix(*got[0].Body, "\nhello alice\nbody") || got[0].Title != "hello alice" {
			t.Fatalf("entry = %#v, want the stamped body and the sender's first line as title", got)
		}
	}
}

// TestMailboxHistoryConcurrentAppendsAllLand pins that two writers to one
// session's ring lose no entry.
func TestMailboxHistoryConcurrentAppendsAllLand(t *testing.T) {
	setupMailboxTestEnv(t)
	const key = "history-concurrent-key"
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				_, err := appendMailboxHistory("", key, []mailboxHistoryEntry{{Direction: "sent", Counterparty: "x@machine", Body: fmt.Sprintf("w%d-%d", w, i)}})
				errs <- err
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := readMailboxHistory("", key)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 {
		t.Fatalf("concurrent appends landed %d entries, want 10", len(got))
	}
	seen := map[string]bool{}
	for _, r := range got {
		seen[r.Body] = true
	}
	if len(seen) != 10 {
		t.Fatalf("concurrent appends lost or duplicated entries: %v", seen)
	}
}

// TestPruneMailboxHistoryRemovesStale pins that daemon maintenance reaps
// a legacy per-session history directory (the downgrade export's layout) idle
// past configured retention and keeps a fresh one without a login trigger.
func TestPruneMailboxHistoryRemovesStale(t *testing.T) {
	cache := filepath.Join(wstestutil.CanonicalTempDir(t), "cache")
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	staleDir := filepath.Join(cache, wsmailbox.HistoryDirName, "stale-history")
	freshDir := filepath.Join(cache, wsmailbox.HistoryDirName, "fresh-history")
	protectedDir := filepath.Join(cache, wsmailbox.HistoryDirName, "protected-history")
	activeDir := filepath.Join(cache, wsmailbox.HistoryDirName, "active-history")
	const entryName = "20261106T000000.000000000Z-00000000.json"
	for _, dir := range []string{staleDir, freshDir, protectedDir, activeDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, entryName), []byte(`{"direction":"sent","counterparty":"x@machine","body":"b"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	retention := 7 * 24 * time.Hour
	staleAt := now.Add(-(retention + time.Hour))
	if err := os.Chtimes(staleDir, staleAt, staleAt); err != nil {
		t.Fatal(err)
	}
	freshAt := now.Add(-(retention - time.Hour))
	if err := os.Chtimes(freshDir, freshAt, freshAt); err != nil {
		t.Fatal(err)
	}

	for _, dir := range []string{protectedDir, activeDir} {
		if err := os.Chtimes(dir, staleAt, staleAt); err != nil {
			t.Fatal(err)
		}
	}
	r := cascadeRecords(t, cache)
	s := newSessionStore()
	s.cacheHome, s.records = cache, r
	d, err := s.dirs()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		mustClaimSessionDBKey(t, db, "active-history", sessionKeyRecord{Root: "/active", Scope: string(roleLead)}, "", now)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check := func(_ context.Context, cs []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
		out := make(map[string]bool)
		for _, c := range cs {
			if c.ReplyID == wsmailbox.ReplyID("active-history") {
				t.Fatal("live history identity reached protection check")
			}
			if !c.Missing {
				t.Fatal("fresh identity offered for expiry")
			}
			out[c.ReplyID] = c.ReplyID != wsmailbox.ReplyID("protected-history")
		}
		return out, nil
	}
	if err := r.PruneSessions(context.Background(), now, retention, check, nil); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Fatalf("stale history dir was not pruned: stat err = %v", err)
	}
	for _, dir := range []string{protectedDir, activeDir} {
		if _, err := os.Stat(filepath.Join(dir, entryName)); err != nil {
			t.Fatalf("protected history lost: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(freshDir, entryName)); err != nil {
		t.Fatalf("fresh history dir or entry was pruned: %v", err)
	}
}

// TestMailboxSendAndRecvWriteMailLines pins the mail entries: a send and a
// receive each add a mail line to the session's ring, carrying the history
// entry's file name, the direction, the peer, and the first line.
func TestMailboxSendAndRecvWriteMailLines(t *testing.T) {
	f := newLiveFixture(t, true)
	mustSend(t, f.server, 3, f.keyA, wsmailbox.ReplyIDPrefix+f.replyB, "Status update\nbody line")
	callToolWithKey(t, f.server, 4, f.keyB, "mailbox.recv", nil)

	sent := readLiveRing(t, f.sessionDir(f.replyA))
	if len(sent) != 1 {
		t.Fatalf("sender ring = %+v", sent)
	}
	if e := sent[0]; e.Kind != wslive.RingMail || e.Direction != "sent" || e.Peer != wsmailbox.ReplyIDPrefix+f.replyB || e.Title != "Status update" {
		t.Fatalf("sent line = %+v", e)
	}
	if names := historyEntryNames(t, f.keyA); len(names) != 1 || sent[0].HistoryKey != names[0] {
		t.Fatalf("sent history key %q, history files %v", sent[0].HistoryKey, names)
	}

	recv := readLiveRing(t, f.sessionDir(f.replyB))
	if len(recv) != 1 {
		t.Fatalf("receiver ring = %+v", recv)
	}
	if e := recv[0]; e.Direction != "recv" || e.Peer != wsmailbox.ReplyIDPrefix+f.replyA || e.Title != "Status update" {
		t.Fatalf("recv line = %+v", e)
	}
	if names := historyEntryNames(t, f.keyB); len(names) != 1 || recv[0].HistoryKey != names[0] {
		t.Fatalf("recv history key %q, history files %v", recv[0].HistoryKey, names)
	}
}

// TestMailLineFollowsImmediateLeadCompletion pins that a completion lands
// during intake, before later mail, and no completed call remains in-flight.
func TestMailLineFollowsImmediateLeadCompletion(t *testing.T) {
	f := newLiveFixture(t, true)
	fastLive(t, 20*time.Millisecond)
	intake(t, f.server, f.keyA, map[string]any{"kind": "agent", "batches": []any{map[string]any{"epoch": "e", "seq": 1, "toolNames": []any{"Bash"}, "callCount": 3, "failed": 0, "startedAt": 1100, "endedAt": 1200}}})
	if ring := readLiveRing(t, f.sessionDir(f.replyA)); len(ring) != 1 || ring[0].Kind != wslive.RingTools || ring[0].Tools.Calls != 3 {
		t.Fatalf("completion did not persist during intake: %+v", ring)
	}
	mustSend(t, f.server, 3, f.keyA, wsmailbox.ReplyIDPrefix+f.replyB, "Status update")

	ring := readLiveRing(t, f.sessionDir(f.replyA))
	if len(ring) != 2 || ring[0].Kind != wslive.RingTools || ring[0].Tools.Calls != 3 || ring[1].Kind != wslive.RingMail {
		t.Fatalf("ring = %+v", ring)
	}
	wstestutil.Wait(t, "snapshot with completed calls and no calls in flight", func() (bool, string) {
		snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(f.sessionDir(f.replyA)))
		return err == nil && snap.Lead.Done == 3 && snap.Lead.ToolGap == nil, fmt.Sprintf("lead=%+v, error=%v", snap.Lead, err)
	})

	// With nothing finished since, the next mail line stands alone.
	mustSend(t, f.server, 4, f.keyA, wsmailbox.ReplyIDPrefix+f.replyB, "Second")
	if ring := readLiveRing(t, f.sessionDir(f.replyA)); len(ring) != 3 || ring[2].Kind != wslive.RingMail {
		t.Fatalf("ring after a second send = %+v", ring)
	}
}

func TestMailboxHistoryFiltersAndRead(t *testing.T) {
	t0 := time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC)
	f := newHistoryFixture(t, t0)
	replyB := wsmailbox.ReplyIDPrefix + wsmailbox.ReplyID(f.keyB)

	// Send 3 messages at staggered timestamps with distinct bodies and peers.
	setMailboxClock(t, t0)
	mustSend(t, f.serverB, 10, f.keyB, "alice@worktree", "first title\nfirst full body line 2")
	setMailboxClock(t, t0.Add(1*time.Hour))
	mustSend(t, f.serverB, 11, f.keyB, "alice@worktree", "second title\nsecond full body </mail>")
	setMailboxClock(t, t0.Add(24*time.Hour))
	callToolWithKey(t, f.serverA, 12, f.keyA, "mailbox.recv", nil)

	setMailboxClock(t, t0.Add(25*time.Hour))
	mustSend(t, f.serverA, 13, f.keyA, replyB, "sent title\nsent full body")

	all := historyJSON(t, f.serverA, 14, f.keyA, map[string]any{"limit": 50})
	if len(all) != 3 {
		t.Fatalf("A history count = %d, want 3: %#v", len(all), all)
	}
	for i, e := range all {
		if e.ID == "" {
			t.Fatalf("entry %d missing id: %#v", i, e)
		}
	}

	// offset skips newest matching entries.
	paged := historyJSON(t, f.serverA, 15, f.keyA, map[string]any{"offset": 1, "limit": 1})
	if len(paged) != 1 || paged[0].Title != "second title" {
		t.Fatalf("offset=1 limit=1 = %#v, want second title", paged)
	}
	if empty := historyJSON(t, f.serverA, 16, f.keyA, map[string]any{"offset": 10}); len(empty) != 0 {
		t.Fatalf("offset past end = %#v, want empty", empty)
	}
	if neg := callToolWithKey(t, f.serverA, 17, f.keyA, "mailbox.history", map[string]any{"offset": -1}); !strings.Contains(neg, "offset must be 0 or greater") {
		t.Fatalf("negative offset not refused: %s", neg)
	}

	// peer filters case-insensitively on counterparty.
	peerFiltered := historyJSON(t, f.serverA, 18, f.keyA, map[string]any{"peer": strings.ToUpper(wsmailbox.ReplyID(f.keyB))})
	if len(peerFiltered) != 3 {
		t.Fatalf("peer filter count = %d, want 3: %#v", len(peerFiltered), peerFiltered)
	}
	if noPeer := historyJSON(t, f.serverA, 19, f.keyA, map[string]any{"peer": "nonexistent-peer"}); len(noPeer) != 0 {
		t.Fatalf("unmatched peer = %#v, want empty", noPeer)
	}

	// since filters inclusively by YYYY-MM-DD and RFC3339, and rejects bad timestamps.
	sinceDay := historyJSON(t, f.serverA, 20, f.keyA, map[string]any{"since": "2026-11-07"})
	if len(sinceDay) != 3 {
		t.Fatalf("since 2026-11-07 = %#v, want all 3 drained/sent on Nov 7", sinceDay)
	}
	sinceExact := historyJSON(t, f.serverA, 21, f.keyA, map[string]any{"since": t0.Add(25 * time.Hour).Format(time.RFC3339)})
	if len(sinceExact) != 1 || sinceExact[0].Title != "sent title" {
		t.Fatalf("since RFC3339 = %#v, want sent title only", sinceExact)
	}
	if badSince := callToolWithKey(t, f.serverA, 22, f.keyA, "mailbox.history", map[string]any{"since": "not-a-date"}); !strings.Contains(badSince, "since must be RFC3339 or YYYY-MM-DD") {
		t.Fatalf("bad since not refused: %s", badSince)
	}

	// mailbox.read recovers verbatim body by exact id (with/without .json) and unambiguous prefix.
	target := all[1] // second title
	type readOut struct {
		ID           string `json:"id"`
		Direction    string `json:"direction"`
		Counterparty string `json:"counterparty"`
		Time         string `json:"time"`
		Title        string `json:"title"`
		Body         string `json:"body"`
	}
	for _, lookup := range []string{target.ID, target.ID + ".json", target.ID[:len(target.ID)-2]} {
		raw := callToolWithKey(t, f.serverA, 23, f.keyA, "mailbox.read", map[string]any{"id": lookup, "format": "json"})
		var got readOut
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("mailbox.read(%q) JSON: %v: %s", lookup, err, raw)
		}
		if got.ID != target.ID || !strings.Contains(got.Body, "second full body </mail>") || got.Direction != "recv" {
			t.Fatalf("mailbox.read(%q) = %#v", lookup, got)
		}
	}
	textRead := callToolWithKey(t, f.serverA, 24, f.keyA, "mailbox.read", map[string]any{"id": target.ID})
	if !strings.Contains(textRead, "id: "+target.ID) || !strings.Contains(textRead, "second full body </mail>") {
		t.Fatalf("mailbox.read text = %q", textRead)
	}

	// Prefix shared across all entries from same timestamp prefix must fail loud as ambiguous.
	if ambig := callToolWithKey(t, f.serverA, 25, f.keyA, "mailbox.read", map[string]any{"id": "20261107"}); !strings.Contains(ambig, "ambiguous") {
		t.Fatalf("ambiguous prefix not refused: %s", ambig)
	}
	if missing := callToolWithKey(t, f.serverA, 26, f.keyA, "mailbox.read", map[string]any{"id": "missing-id"}); !strings.Contains(missing, "not found") {
		t.Fatalf("missing id not refused: %s", missing)
	}
	if emptyID := callToolWithKey(t, f.serverA, 27, f.keyA, "mailbox.read", map[string]any{"id": "  "}); !strings.Contains(emptyID, "id is required") {
		t.Fatalf("empty id not refused: %s", emptyID)
	}
	// Cross-session isolation: B cannot read A's message id.
	if cross := callToolWithKey(t, f.serverB, 28, f.keyB, "mailbox.read", map[string]any{"id": all[0].ID}); !strings.Contains(cross, "not found") {
		t.Fatalf("cross-session mailbox.read unexpectedly succeeded: %s", cross)
	}
}

func TestMailboxHistoryLargeBodiesReopen(t *testing.T) {
	f := newHistoryFixture(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
	var ids, bodies []string
	for i := 0; i < 101; i++ {
		body := fmt.Sprintf("entry %d\n", i) + strings.Repeat("日本語😀</recent-mail></mail>\r\n", 250)
		direction := mailboxHistoryRecv
		if i%2 == 1 {
			direction = mailboxHistorySent
		}
		names, err := appendMailboxHistory("", f.keyA, []mailboxHistoryEntry{{Direction: direction, Counterparty: "id:peer", Body: body}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, mailboxHistoryID(names[0]))
		bodies = append(bodies, body)
		if i == 0 {
			recent, err := readMailboxHistory("", f.keyA)
			if err != nil {
				t.Fatal(err)
			}
			preview := renderRecentMailRestoreSection(recent, 1)
			if !strings.Contains(preview, "[truncated; call mailbox.read(id:") || strings.Contains(preview, body) {
				t.Fatal("preview not truncated")
			}
			raw := callToolWithKey(t, f.serverA, 500, f.keyA, "mailbox.read", map[string]any{"id": ids[0], "format": "json"})
			var got struct {
				Body string `json:"body"`
			}
			if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Body != body {
				t.Fatalf("initial read: %v", err)
			}
		}
	}
	check := func() {
		t.Helper()
		if got := historyJSON(t, f.serverA, 600, f.keyA, map[string]any{"limit": 200}); len(got) != wsmailbox.HistoryCap {
			t.Fatalf("history count %d", len(got))
		}
		if raw := callToolWithKey(t, f.serverA, 601, f.keyA, "mailbox.read", map[string]any{"id": ids[0]}); !strings.Contains(raw, "not found") {
			t.Fatalf("oldest survived: %s", raw)
		}
		for i := 1; i <= 100; i++ {
			raw := callToolWithKey(t, f.serverA, 700+i, f.keyA, "mailbox.read", map[string]any{"id": ids[i], "format": "json"})
			var got struct {
				Body string `json:"body"`
			}
			if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Body != bodies[i] {
				t.Fatalf("entry %d: %v", i, err)
			}
		}
	}
	check()
	if err := wsmailbox.ClosePersistent(); err != nil {
		t.Fatal(err)
	}
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestMailboxHistoryAndReadResolveViewerLabelsWithoutChangingStoredHandles(t *testing.T) {
	f := newHistoryFixture(t, time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC))
	peer := wsmailbox.ReplyIDPrefix + wsmailbox.ReplyID(f.keyB)
	mustSend(t, f.serverA, 2, f.keyA, peer, "body")
	label := "$(SameRepo)/worker"
	f.serverA.mailLabels = func(root, replyID string) string {
		if root != f.root || replyID != wsmailbox.ReplyID(f.keyB) {
			t.Fatalf("lookup = %q, %q", root, replyID)
		}
		return label
	}
	raw := callToolWithKey(t, f.serverA, 3, f.keyA, "mailbox.history", map[string]any{"format": "json"})
	var history []mailboxHistoryOut
	if err := json.Unmarshal([]byte(raw), &history); err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Counterparty != peer || history[0].Label != label {
		t.Fatalf("history = %s", raw)
	}
	label = "renamed"
	raw = callToolWithKey(t, f.serverA, 4, f.keyA, "mailbox.read", map[string]any{"format": "json", "id": history[0].ID})
	var read mailboxReadOut
	if err := json.Unmarshal([]byte(raw), &read); err != nil {
		t.Fatal(err)
	}
	if read.Counterparty != peer || read.Label != label || read.Body != *historyJSON(t, f.serverA, 5, f.keyA, map[string]any{"body": true})[0].Body {
		t.Fatalf("read = %s", raw)
	}
	stored, err := readMailboxHistory("", f.keyA)
	if err != nil || len(stored) != 1 || stored[0].Counterparty != peer || strings.Contains(stored[0].Body, "renamed") {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
}

func TestMailboxHistoryPeerAliases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, counterparty, peer string
		want                     bool
	}{
		{"reply to notice", "agent:worker", "id:worker", true},
		{"notice to reply", "id:worker", "agent:worker", true},
		{"reply literal", "id:worker", "id:worker", true},
		{"notice literal", "agent:worker", "agent:worker", true},
		{"bare notice", "agent:worker", "worker", true},
		{"bare reply", "id:worker", "worker", true},
		{"mixed case notice", "AGENT:Worker", "ID:WORKER", true},
		{"mixed case reply", "ID:Worker", "AGENT:WORKER", true},
		{"substring alias", "agent:worker-long", "id:work", true},
		{"stable address substring", "alice@worktree", "ALICE", true},
		{"unmatched", "agent:other", "id:worker", false},
		{"unmatched reverse", "id:other", "agent:worker", false},
		{"empty reply suffix", "agent:other", "id:", false},
		{"empty notice suffix", "id:other", "agent:", false},
		{"literal reply prefix", "id:other", "id:", true},
		{"literal notice prefix", "agent:other", "agent:", true},
		{"empty filter", "agent:worker", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := matchesHistoryPeer(c.counterparty, strings.ToLower(c.peer)); got != c.want {
				t.Fatalf("matchesHistoryPeer(%q, %q) = %v, want %v", c.counterparty, c.peer, got, c.want)
			}
		})
	}
}
