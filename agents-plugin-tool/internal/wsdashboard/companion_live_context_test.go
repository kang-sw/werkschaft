package wsdashboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// liveFakeSource serves per-session board facts and answers board peeks.
type liveFakeSource struct {
	mu          sync.Mutex
	data        map[string]SessionData
	board       string
	problems    []string
	queries     int
	lastPayload any
}

func (f *liveFakeSource) ReadSession(reg Registration) (SessionData, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.data[reg.ReplyID], true, nil
}

func (f *liveFakeSource) QueryBoard(reg Registration, payload any) (string, bool, []string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries++
	f.lastPayload = payload
	return f.board, f.board != "", f.problems, nil
}

const (
	liveLeadA     = "aaalead"
	liveLeadB     = "bbblead"
	liveCompanion = "ccccompanion"
	liveChild     = "eeechild"
	liveClosed    = "fffclosed"
	liveArchived  = "gggarchived"
	liveAsleep    = "hhhasleep"
)

// startLiveDaemon starts a daemon over a registry of every session kind the
// Brain's roster must include or drop, and waits for the index to fill.
func startLiveDaemon(t *testing.T) (*Daemon, *liveFakeSource, string) {
	t.Helper()
	dir := t.TempDir()
	ws := filepath.Join(dir, "proj")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	reg := func(id string, mut func(*Registration)) {
		r := Registration{ReplyID: id, Project: ws, Harness: "claude", RegisteredAt: now.Add(-5 * time.Minute).Format(time.RFC3339), HeartbeatAt: now.Format(time.RFC3339), Hosted: true}
		mut(&r)
		writeTestReg(t, dir, r)
	}
	reg(liveLeadA, func(*Registration) {})
	reg(liveLeadB, func(r *Registration) { r.Hosted = false })
	reg(liveCompanion, func(r *Registration) { r.Unlisted = true })
	reg(liveChild, func(r *Registration) { r.ParentReplyID = liveLeadA })
	reg(liveClosed, func(r *Registration) { r.EndedAt = now.Add(-time.Minute).Format(time.RFC3339) })
	reg(liveArchived, func(*Registration) {})
	reg(liveAsleep, func(r *Registration) { r.HostStopped, r.HostExitReason = true, "stop" })
	if err := WriteSessionHidden(dir, liveArchived, true); err != nil {
		t.Fatal(err)
	}
	src := &liveFakeSource{data: map[string]SessionData{
		// q3 is daemon-held: raw OpenAskIDs keeps it, companions never see it.
		liveLeadA:     {HasBoard: true, CountPolicy: 2, OpenAskIDs: "q1 q2 q3", OpenUnheldAskIDs: "q1 q2", Fingerprint: "a"},
		liveCompanion: {HasBoard: true, OpenAskIDs: "c1", OpenUnheldAskIDs: "c1", Fingerprint: "c"},
	}}
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Port: 0, Version: "test", Sessions: src, LockWait: 200 * time.Millisecond})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for {
		filled := true
		for _, id := range []string{liveLeadA, liveLeadB, liveCompanion, liveChild, liveArchived, liveAsleep} {
			if _, ok := d.index.Session(id); !ok {
				filled = false
			}
		}
		if filled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("index did not fill: %+v", d.index.Sessions())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return d, src, ws
}

func TestCompanionLiveSnapshotRosterAndFocus(t *testing.T) {
	d, _, ws := startLiveDaemon(t)
	project := normalizeWorkspace(ws)
	snap := d.CompanionLiveSnapshot()
	var ids []string
	for _, row := range snap.Roster {
		ids = append(ids, row.ReplyID)
	}
	if got, want := strings.Join(ids, ","), strings.Join([]string{liveLeadA, liveLeadB, liveAsleep}, ","); got != want {
		t.Fatalf("roster = %s, want %s (top-level listed, non-archived, non-ended only)", got, want)
	}
	if a := snap.Roster[0]; a.Status != "active" || !a.HasBoard || a.OpenAsks != 2 || a.Project != project {
		t.Fatalf("lead A row = %+v", a)
	}
	if snap.Roster[2].Status != "asleep" {
		t.Fatalf("asleep row = %+v", snap.Roster[2])
	}
	if snap.Focus != (CompanionFocus{}) {
		t.Fatalf("focus without a tab = %+v", snap.Focus)
	}

	tab := d.daemonBridge.newStream("tab-f", true, true)
	tab.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-f","visible":true,"focused":true,"active_route":"/s/aaalead","active_reply_id":"aaalead"}`)
	if f := d.CompanionLiveSnapshot().Focus; f != (CompanionFocus{View: "session", ReplyID: liveLeadA, Project: project}) {
		t.Fatalf("focus on lead A = %+v", f)
	}
	tabs := d.DaemonTabs()
	if len(tabs) != 1 || tabs[0].View != "session" || tabs[0].Project != project {
		t.Fatalf("DaemonTabs = %+v, want view and project", tabs)
	}
	res, err := d.ConvSessions(context.Background(), ConvSessionsRequest{CallerWorkspace: ws, CallerCompanion: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Sessions {
		switch it.SessionID {
		case liveLeadA:
			if !it.Focused || !it.HasBoard || it.OpenAsks != 2 {
				t.Fatalf("lead A conv row = %+v, want focused board open_asks=2", it)
			}
		case liveCompanion:
			t.Fatal("companion caller listed the unlisted session")
		default:
			if it.Focused {
				t.Fatalf("unfocused row flagged: %+v", it)
			}
		}
	}

	// A companion (unlisted) session in focus is reported by view only.
	tab.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-f","active_route":"/s/ccccompanion","active_reply_id":"ccccompanion"}`)
	if f := d.CompanionLiveSnapshot().Focus; f != (CompanionFocus{View: "session"}) {
		t.Fatalf("focus on a companion session = %+v", f)
	}
	if tabs := d.DaemonTabs(); tabs[0].Project != "" {
		t.Fatalf("companion tab leaked its project: %+v", tabs[0])
	}
	tab.handleFrame(`{"event":"visibility","tab_id":"tab-f","visible":false}`)
	if f := d.CompanionLiveSnapshot().Focus; f != (CompanionFocus{}) {
		t.Fatalf("focus with only a hidden tab = %+v", f)
	}
}

func TestCompanionLiveHookFiresOnIndexChange(t *testing.T) {
	d, _, ws := startLiveDaemon(t)
	var calls atomic.Int32
	d.SetCompanionLiveChanged(func() { calls.Add(1) })
	now := time.Now().UTC().Format(time.RFC3339)
	writeTestReg(t, d.dir, Registration{ReplyID: "iiinew", Project: ws, Harness: "claude", RegisteredAt: now, HeartbeatAt: now, Hosted: true})
	d.index.Refresh()
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("an index change never reached the live hook")
		}
		time.Sleep(10 * time.Millisecond)
	}
	d.SetCompanionLiveChanged(nil)
	d.daemonBridge.notifyLive() // a removed hook is a no-op
}

func TestCompanionLiveHookTabTransitionsOnly(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	var calls atomic.Int32
	d.SetCompanionLiveChanged(func() { calls.Add(1) })
	tab := d.daemonBridge.newStream("tab-1", true, true)
	step := func(name, frame string, want int32) {
		t.Helper()
		if frame != "" {
			tab.handleFrame(frame)
		}
		if got := calls.Load(); got != want {
			t.Fatalf("%s: hook calls = %d, want %d", name, got, want)
		}
	}
	step("connect", "", 0)
	step("first route", `{"event":"tab-heartbeat","tab_id":"tab-1","visible":true,"focused":true,"active_route":"/"}`, 1)
	step("plain heartbeat", `{"event":"tab-heartbeat","tab_id":"tab-1","visible":true,"focused":true,"active_route":"/"}`, 1)
	step("navigation", `{"event":"tab-heartbeat","tab_id":"tab-1","visible":true,"focused":true,"active_route":"/s/aaalead","active_reply_id":"aaalead"}`, 2)
	step("heartbeat on the same page", `{"event":"tab-heartbeat","tab_id":"tab-1","visible":true,"focused":true,"active_route":"/s/aaalead","active_reply_id":"aaalead"}`, 2)
	step("blur", `{"event":"tab-heartbeat","tab_id":"tab-1","visible":true,"focused":false}`, 3)
	step("hidden", `{"event":"visibility","tab_id":"tab-1","visible":false}`, 4)
	tab.close()
	step("close", "", 5)
	tab.close()
	step("second close", "", 5)
}

func TestCompanionLivePureProjections(t *testing.T) {
	for route, want := range map[string]string{
		"": "", "  ": "", "/": "home", "/?tab=1": "home", "/s/aaalead": "session", "/s/x#entry": "session",
		"/settings/voice": "settings", "/worktrees/a": "worktrees", "/<script>x": "scriptx",
		"/%%%": "other", "../../etc/passwd": "etc", "/" + strings.Repeat("a", 50): strings.Repeat("a", 32),
	} {
		if got := daemonTabView(route); got != want {
			t.Errorf("daemonTabView(%q) = %q, want %q", route, got, want)
		}
	}
	for _, tc := range []struct {
		s    Session
		want string
	}{
		{Session{Lifecycle: SessionActiveOn}, "active"},
		{Session{Lifecycle: SessionAsleep}, "asleep"},
		{Session{Lifecycle: SessionStopped}, "stopped"},
		{Session{Lifecycle: SessionArchived}, ""},
		{Session{Lifecycle: SessionPendingDeletion}, ""},
		{Session{Lifecycle: SessionActiveOn, Hidden: true}, ""},
	} {
		if got := companionRosterStatus(tc.s); got != tc.want {
			t.Errorf("companionRosterStatus(%+v) = %q, want %q", tc.s, got, tc.want)
		}
	}
	if openAskCount(Session{OpenAskIDs: "a b c", OpenUnheldAskIDs: "a  b", CountPolicy: 9}) != 2 || openAskCount(Session{CountPolicy: 3}) != 3 || openAskCount(Session{CountPolicy: -1}) != 0 {
		t.Error("openAskCount mismatch")
	}
	// Every open ask held: raw IDs never count.
	if openAskCount(Session{OpenAskIDs: "a b", CountPolicy: 0}) != 0 {
		t.Error("openAskCount mismatch")
	}
	for reg, want := range map[Registration]bool{
		{ReplyID: "a"}:                     true,
		{ReplyID: "a", Unlisted: true}:     false,
		{ReplyID: "a", Agent: true}:        false,
		{ReplyID: "a", ParentReplyID: "p"}: false,
	} {
		if got := companionRosterCandidate(reg); got != want {
			t.Errorf("companionRosterCandidate(%+v) = %v, want %v", reg, got, want)
		}
	}
	var nilDaemon *Daemon
	if snap := nilDaemon.CompanionLiveSnapshot(); len(snap.Roster) != 0 || snap.Focus != (CompanionFocus{}) {
		t.Errorf("nil daemon snapshot = %+v", snap)
	}
	nilDaemon.SetCompanionLiveChanged(func() {})
}

func TestConvCompanionGuestRefusals(t *testing.T) {
	d, _, _ := startLiveDaemon(t)
	ctx := context.Background()
	for name, call := range map[string]func(id string) error{
		"search": func(id string) error {
			_, err := d.ConvSearch(ctx, ConvSearchRequest{SessionID: id, Query: "x", CallerCompanion: true})
			return err
		},
		"history": func(id string) error {
			_, err := d.ConvHistory(ctx, ConvHistoryRequest{SessionID: id, CallerCompanion: true})
			return err
		},
		"read": func(id string) error {
			_, err := d.ConvRead(ctx, ConvReadRequest{SessionID: id, EntryID: "e1", CallerCompanion: true})
			return err
		},
		"peek": func(id string) error {
			_, err := d.ConvPeekTarget(ctx, id)
			return err
		},
		"board": func(id string) error {
			_, err := d.ConvBoard(ctx, ConvBoardRequest{SessionID: id})
			return err
		},
	} {
		if err := call(liveCompanion); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("%s of the unlisted session = %v, want not found", name, err)
		}
		if err := call("zzzunknown"); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("%s of an unknown session = %v, want not found", name, err)
		}
	}
	for _, id := range []string{liveArchived, "../escape"} {
		if _, err := d.ConvPeekTarget(ctx, id); err == nil {
			t.Errorf("peek of %q was allowed", id)
		}
	}
	// A lead (non-companion) read of the unlisted session is not refused by
	// the guest rule: it fails later, on the empty index, for another reason.
	if _, err := d.ConvHistory(ctx, ConvHistoryRequest{SessionID: liveCompanion}); err != nil && strings.Contains(err.Error(), "not found") {
		t.Errorf("lead history refused the listed-for-leads session: %v", err)
	}
}

func TestConvBoardPeekForwardsThroughTheSessionWrapper(t *testing.T) {
	d, src, ws := startLiveDaemon(t)
	ctx := context.Background()
	src.mu.Lock()
	src.board = "topic: auth\n  panel: plan"
	src.mu.Unlock()
	res, err := d.ConvBoard(ctx, ConvBoardRequest{SessionID: " " + liveLeadA + " "})
	if err != nil {
		t.Fatalf("ConvBoard: %v", err)
	}
	if res.SessionID != liveLeadA || res.Workspace != normalizeWorkspace(ws) || !res.HasBoard || res.OpenAsks != 2 || res.Status == "" {
		t.Fatalf("board target = %+v", res.ConvPeekTarget)
	}
	if res.Board != "topic: auth\n  panel: plan" || strings.Join(res.OpenAskIDs, " ") != "q1 q2" {
		t.Fatalf("board peek = %+v", res)
	}
	if p, ok := src.lastPayload.(map[string]any); !ok || len(p) != 0 {
		t.Fatalf("default payload = %#v, want the empty overview query", src.lastPayload)
	}
	if _, err := d.ConvBoard(ctx, ConvBoardRequest{SessionID: liveLeadA, Payload: map[string]any{"topic": "auth"}}); err != nil {
		t.Fatal(err)
	}
	if p := src.lastPayload.(map[string]any); p["topic"] != "auth" {
		t.Fatalf("payload = %#v", p)
	}
	src.mu.Lock()
	src.problems = []string{"unknown field bogus"}
	src.mu.Unlock()
	var problems *ConvBoardProblems
	if _, err := d.ConvBoard(ctx, ConvBoardRequest{SessionID: liveLeadA}); !errors.As(err, &problems) || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("problem payload = %v", err)
	}
	src.mu.Lock()
	before := src.queries
	src.mu.Unlock()
	res, err = d.ConvBoard(ctx, ConvBoardRequest{SessionID: liveLeadB})
	if err != nil || res.Board != "" || res.HasBoard {
		t.Fatalf("boardless peek = %+v, %v", res, err)
	}
	if src.queries != before {
		t.Fatal("a boardless session was queried")
	}
	if _, _, _, err := (agentSessions{inner: fakeConvSessionSource{}}).QueryBoard(Registration{ReplyID: "x"}, nil); !errors.Is(err, errBoardReadsUnavailable) {
		t.Fatalf("wrapper over a source without board reads = %v", err)
	}
	if _, ok, _, err := (agentSessions{inner: src}).QueryBoard(Registration{ReplyID: "x", Agent: true}, nil); ok || err != nil {
		t.Fatal("an agent conversation answered a board peek")
	}
}

func TestConvEntryCompanionBrainNote(t *testing.T) {
	for _, harness := range []string{"codex, ", ""} {
		body := "[ws note: from the user's Companion Brain (" + harness + "advisory/relayed assistant context — not an authoritative peer lead directive)]\nAuth lead is blocked"
		e := ConvEntry{HasBody: true, Body: body}
		if !e.CompanionBrainNote() || e.PeerLead() || e.ShowPeerLeadBadge() {
			t.Fatalf("brain note %q: brain=%v peer=%v", harness, e.CompanionBrainNote(), e.PeerLead())
		}
		if e.MailBody() != "Auth lead is blocked" {
			t.Fatalf("MailBody = %q", e.MailBody())
		}
		// The preview skips the note line too, never showing it as the title.
		e.Title, e.Body = "stale title", body+"\nsecond line"
		if got := e.MailPreview(); got != "Auth lead is blocked" {
			t.Fatalf("MailPreview = %q, want the first message line", got)
		}
	}
	plain := ConvEntry{HasBody: true, Body: "plain\nmore"}
	plain.Title = "plain"
	if got := plain.MailPreview(); got != "plain" {
		t.Fatalf("an un-noted MailPreview = %q, want the title", got)
	}
	forged := ConvEntry{HasBody: true, Body: "[ws note: from the user's Companion Brain (ha ha, advisory/relayed assistant context — not an authoritative peer lead directive)]\nx"}
	if forged.CompanionBrainNote() {
		t.Fatal("a harness label with spaces matched")
	}
	if (ConvEntry{Body: "[ws note: from the user's Companion Brain (advisory/relayed assistant context — not an authoritative peer lead directive)]"}).CompanionBrainNote() {
		t.Fatal("an entry without a body matched")
	}
}

func TestCompanionLiveClosedMetadataOmitted(t *testing.T) {
	f, sessions := closedLifecycleFixture(t)
	snap := f.d.CompanionLiveSnapshot()
	if len(snap.Roster) == 0 {
		t.Fatal("open control sessions disappeared")
	}
	for _, closed := range sessions {
		for _, row := range snap.Roster {
			if row.ReplyID == closed.ReplyID {
				t.Fatalf("closed session in ambient roster: %+v", row)
			}
		}
	}
}
