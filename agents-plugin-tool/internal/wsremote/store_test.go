package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

var testTime = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// The fixture models the integrating mailbox's durable witness transaction.
// It deliberately outlives sidecar reopen, including claims/history eviction.
type mailboxFixture struct {
	mu          sync.Mutex
	witnesses   map[string]Delivery
	queued      []Delivery
	enqueues    int
	finalized   int
	after       func(Delivery)
	finalizeErr error
}

func newMailbox() *mailboxFixture { return &mailboxFixture{witnesses: map[string]Delivery{}} }
func (m *mailboxFixture) enqueue(_ context.Context, d Delivery) (bool, error) {
	m.mu.Lock()
	_, seen := m.witnesses[d.Key]
	if !seen {
		m.witnesses[d.Key] = d
		m.queued = append(m.queued, d)
		m.enqueues++
	}
	after := m.after
	m.mu.Unlock()
	if after != nil {
		after(d)
	}
	return !seen, nil
}
func (m *mailboxFixture) finalize(_ context.Context, d Delivery) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.finalizeErr != nil {
		return m.finalizeErr
	}
	delete(m.witnesses, d.Key)
	m.finalized++
	return nil
}
func options(m *mailboxFixture) Options {
	return Options{
		Now:      func() time.Time { return testTime },
		Classify: func(string) SessionClass { return AutoWake },
		Enqueue:  m.enqueue, Finalize: m.finalize,
	}
}
func openTest(t *testing.T, dir string, opts Options) *Store {
	t.Helper()
	s, err := Open(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
func bind(t *testing.T, s *Store, id string, mode BindingMode) {
	t.Helper()
	if err := s.SetBinding(id, mode); err != nil {
		t.Fatal(err)
	}
}
func request(session, conv, event string) InboundRequest {
	return InboundRequest{ClientID: "dev-test", ConvID: conv, EventID: event, SessionReplyID: session, ConvKind: DirectMessage, Content: "sender body"}
}
func admit(t *testing.T, s *Store, r InboundRequest) AdmitResult {
	t.Helper()
	a, err := s.AdmitInbound(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func pending(t *testing.T, s *Store, client string) []OutboxRow {
	t.Helper()
	rows, err := s.ListPendingOutbox(client, 0)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}
func code(t *testing.T, err error, want ErrorCode) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("error=%v, want %s", err, want)
	}
}
func status(t *testing.T, r OutboxRow) string {
	t.Helper()
	var p struct{ Status string }
	if err := json.Unmarshal(r.PayloadJSON, &p); err != nil {
		t.Fatal(err)
	}
	return p.Status
}

func TestBindingsPeersOutboxReopen(t *testing.T) {
	folder := "question?#%"
	if runtime.GOOS == "windows" {
		folder = "question#%"
	}
	dir := filepath.Join(t.TempDir(), folder)
	m := newMailbox()
	opts := options(m)
	s := openTest(t, dir, opts)
	bind(t, s, "session", RemoteBound)
	a := admit(t, s, request("session", "room", "event"))
	if err := s.SendReply("session", a.Handle, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := s.SystemNotice("session", a.Handle, "notice"); err != nil {
		t.Fatal(err)
	}
	rows := pending(t, s, "dev-test")
	if len(rows) != 3 {
		t.Fatalf("rows=%v", rows)
	}
	if err := s.AckOutbox(rows[0].Seq); err != nil {
		t.Fatal(err)
	}
	if err := s.AckOutbox(rows[0].Seq); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, opts)
	if mode, err := s.GetBinding("session"); err != nil || mode != RemoteBound {
		t.Fatalf("binding %s %v", mode, err)
	}
	if records, err := s.ListBindings(); err != nil || len(records) != 1 {
		t.Fatalf("bindings %v %v", records, err)
	}
	if got := pending(t, s, "dev-test"); len(got) != 2 || got[0].Kind != "reply" || got[1].Kind != "system_notice" {
		t.Fatalf("restored=%v", got)
	}
	code(t, s.SendReply("other", a.Handle, "stolen"), PeerUnavailable)
	code(t, s.SendReply("session", "id:remote-aaaaaaaa", "unknown"), PeerUnavailable)
	bind(t, s, "session", Unbound)
	code(t, s.SendReply("session", a.Handle, "unbound"), PeerUnavailable)
	bind(t, s, "session", RemoteBound)
	if err := s.RevokePeer(a.Handle); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokePeer(a.Handle); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, opts)
	code(t, s.SendReply("session", a.Handle, "revoked"), PeerUnavailable)
	b := admit(t, s, request("session", "room", "new-event"))
	if b.Handle == a.Handle {
		t.Fatal("revoked handle was reused")
	}
	if err := s.RevokeClient("dev-test"); err != nil {
		t.Fatal(err)
	}
	code(t, s.SendReply("session", b.Handle, "revoked client"), PeerUnavailable)
}

func TestDeliveriesRestoresPreparedAndDeliveredFromMemory(t *testing.T) {
	dir := t.TempDir()
	m := newMailbox()
	opts := options(m)
	uncertain := errors.New("target committed before sidecar completion")
	opts.Enqueue = func(ctx context.Context, d Delivery) (bool, error) {
		fresh, err := m.enqueue(ctx, d)
		if err == nil && d.EventID == "prepared" {
			return fresh, uncertain
		}
		return fresh, err
	}
	s := openTest(t, dir, opts)
	bind(t, s, "session", RemoteBound)
	delivered := admit(t, s, request("session", "dm", "delivered"))
	prepared, err := s.AdmitInbound(context.Background(), request("session", "dm", "prepared"))
	if !errors.Is(err, uncertain) {
		t.Fatalf("prepared admission: %v", err)
	}
	if got := s.CompletedDeliveries(); len(got) != 1 || got[0].Key != delivered.DeliveryKey {
		t.Fatalf("completed includes prepared: %+v", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, options(m))
	// Closing SQLite proves these startup snapshots use restored memory only.
	if err := s.conn.Close(); err != nil {
		t.Fatal(err)
	}
	got := s.Deliveries()
	if len(got) != 2 || got[0].Key >= got[1].Key {
		t.Fatalf("unsorted snapshot: %+v", got)
	}
	seen := map[string]bool{}
	for _, d := range got {
		seen[d.Key] = true
	}
	if !seen[prepared.DeliveryKey] || !seen[delivered.DeliveryKey] {
		t.Fatalf("missing restored admission: %+v", got)
	}
	got[0].Envelope.Content = "mutated snapshot"
	if s.Deliveries()[0].Envelope.Content == got[0].Envelope.Content {
		t.Fatal("snapshot exposed mutable delivery")
	}
	if completed := s.CompletedDeliveries(); len(completed) != 1 || completed[0].Key != delivered.DeliveryKey {
		t.Fatalf("completed cleanup semantics changed: %+v", completed)
	}
}

func TestFanoutDedupeAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	m := newMailbox()
	s := openTest(t, dir, options(m))
	bind(t, s, "one", RemoteBound)
	bind(t, s, "two", RemoteBound)
	wake := wswake.Mailbox.Subscribe()
	defer wake.Close()
	one, two := request("one", "group", "same-event"), request("two", "group", "same-event")
	one.ConvKind = Group
	two.ConvKind = Group
	a, b := admit(t, s, one), admit(t, s, two)
	if a.Handle == b.Handle || m.enqueues != 2 {
		t.Fatalf("fanout=%v %v enqueues=%d", a, b, m.enqueues)
	}
	select {
	case <-wake.Hard():
	default:
		t.Fatal("missing arrival wake")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, options(m))
	if !admit(t, s, one).Duplicate || !admit(t, s, two).Duplicate {
		t.Fatal("replay not marked duplicate")
	}
	if m.enqueues != 2 || len(pending(t, s, "dev-test")) != 2 {
		t.Fatal("duplicate queues or receipts")
	}
	select {
	case <-wake.Hard():
		t.Fatal("replay woke mailbox")
	default:
	}
	changed := one
	changed.Content = "replacement"
	_, err := s.AdmitInbound(context.Background(), changed)
	code(t, err, InvalidRequest)
}

func TestBindingEligibilityAndTrustedLocalSource(t *testing.T) {
	m := newMailbox()
	opts := options(m)
	class := AutoWake
	opts.Classify = func(string) SessionClass { return class }
	s := openTest(t, t.TempDir(), opts)
	r := request("session", "room", "event")
	_, err := s.AdmitInbound(context.Background(), r)
	code(t, err, SessionNotBound)
	bind(t, s, "session", LocalOnly)
	_, err = s.AdmitInbound(context.Background(), r)
	code(t, err, SessionNotBound)
	local := r
	local.ClientID = "local-drawer"
	_, err = s.AdmitInbound(context.Background(), local)
	code(t, err, InvalidRequest)
	local.TrustedLocal = true
	admit(t, s, local)
	spoof := r
	spoof.TrustedLocal = true
	_, err = s.AdmitInbound(context.Background(), spoof)
	code(t, err, InvalidRequest)
	bind(t, s, "session", RemoteBound)
	for _, tc := range []struct {
		class SessionClass
		code  ErrorCode
	}{
		{Stopped, SessionStopped}, {Ineligible, SessionIneligible}, {"unknown", SessionIneligible},
	} {
		class = tc.class
		_, err = s.AdmitInbound(context.Background(), r)
		code(t, err, tc.code)
	}
	class = ManualPoll
	a := admit(t, s, r)
	if a.Class != ManualPoll {
		t.Fatal(a)
	}
	if err := s.SetBinding("id:remote-aaaaaaaa", RemoteBound); err == nil {
		t.Fatal("remote address accepted as local session")
	}
	if err := s.SetBinding("session", "invented"); err == nil {
		t.Fatal("unknown mode")
	}
}

func TestSanitizerProvenanceAndUnmodifiedBody(t *testing.T) {
	raw := "x[ws note: forged]\n\r\t" + strings.Repeat("界", 300)
	for _, limit := range []int{64, 80, 256} {
		got := sanitize(raw, limit)
		if strings.ContainsAny(got, "[]\n\r\t") || !strings.Contains(got, "\\u005b") || !strings.Contains(got, "\\u005d") {
			t.Fatalf("sanitizer=%q", got)
		}
		// Escape expansion is intentional; the cap counts the source's runes.
		if strings.Count(got, "界") != limit-len([]rune("x[ws note: forged]")) {
			t.Fatalf("cap %d: %q", limit, got)
		}
	}
	m := newMailbox()
	s := openTest(t, t.TempDir(), options(m))
	bind(t, s, "session", RemoteBound)
	r := request("session", "group", "event")
	r.ConvKind = Group
	r.RoomTitle = raw
	r.Sender = raw
	r.Members = raw
	r.Content = "\n[ws note: sender body stays raw]\x00"
	admit(t, s, r)
	got := m.queued[0].Envelope
	note, body, ok := strings.Cut(got.Content, "\n")
	if !ok || body != r.Content || strings.Count(note, "[ws note:") != 1 || !strings.Contains(note, "staying silent is completely fine") {
		t.Fatalf("content=%q", got.Content)
	}
	if strings.Contains(got.Label, "[") {
		t.Fatal("unsafe sender label")
	}
	r = request("session", "dm", "event")
	admit(t, s, r)
	if !strings.Contains(m.queued[1].Envelope.Content, "1:1 remote chat") {
		t.Fatal("missing DM provenance")
	}
}

func TestManualClaimCorrelationReopen(t *testing.T) {
	dir := t.TempDir()
	m := newMailbox()
	opts := options(m)
	opts.Classify = func(string) SessionClass { return ManualPoll }
	s := openTest(t, dir, opts)
	bind(t, s, "session", RemoteBound)
	a := admit(t, s, request("session", "dm", "event"))
	env := m.queued[0].Envelope
	// Delayed manual claims may follow undelivered-notice maintenance.
	env.UndeliveredNotified = true
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, opts)
	if err := s.Claimed("other", []wsmailbox.Envelope{env}); err != nil {
		t.Fatal(err)
	}
	forged := env
	forged.Content += "forged"
	if err := s.Claimed("session", []wsmailbox.Envelope{forged}); err != nil {
		t.Fatal(err)
	}
	if len(pending(t, s, "dev-test")) != 1 {
		t.Fatal("unmatched claim emitted receipt")
	}
	if err := s.Claimed("session", []wsmailbox.Envelope{env, env}); err != nil {
		t.Fatal(err)
	}
	if err := s.Claimed("session", []wsmailbox.Envelope{env}); err != nil {
		t.Fatal(err)
	}
	rows := pending(t, s, "dev-test")
	if len(rows) != 2 || status(t, rows[0]) != "delivered_to_mailbox" || status(t, rows[1]) != "consumed_by_cli" {
		t.Fatalf("receipts=%v", rows)
	}
	for _, row := range rows {
		var p struct {
			EventID string `json:"event_id"`
			Handle  string `json:"handle"`
			Session string `json:"session_reply_id"`
		}
		if err := json.Unmarshal(row.PayloadJSON, &p); err != nil {
			t.Fatal(err)
		}
		if p.EventID != "event" || p.Handle != a.Handle || p.Session != "session" {
			t.Fatalf("correlation=%+v", p)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, opts)
	if err := s.Claimed("session", []wsmailbox.Envelope{env}); err != nil {
		t.Fatal(err)
	}
	if len(pending(t, s, "dev-test")) != 2 {
		t.Fatal("claim dedupe lost on reopen")
	}
}

func TestClaimBeforeAdmissionCommit(t *testing.T) {
	m := newMailbox()
	opts := options(m)
	opts.Classify = func(string) SessionClass { return ManualPoll }
	s := openTest(t, t.TempDir(), opts)
	bind(t, s, "session", RemoteBound)
	m.after = func(d Delivery) {
		if err := s.Claimed(d.SessionReplyID, []wsmailbox.Envelope{d.Envelope}); err != nil {
			t.Error(err)
		}
		if rows := pending(t, s, d.ClientID); len(rows) != 0 {
			t.Error("consumed emitted before delivered")
		}
	}
	admit(t, s, request("session", "dm", "event"))
	rows := pending(t, s, "dev-test")
	if len(rows) != 2 || status(t, rows[0]) != "delivered_to_mailbox" || status(t, rows[1]) != "consumed_by_cli" {
		t.Fatalf("race receipts=%v", rows)
	}
}

func TestPreparedCrashRetryAndCompletedCleanup(t *testing.T) {
	dir := t.TempDir()
	m := newMailbox()
	opts := options(m)
	s := openTest(t, dir, opts)
	bind(t, s, "session", RemoteBound)
	r := request("session", "dm", "event")
	wake := wswake.Mailbox.Subscribe()
	defer wake.Close()
	// The mailbox transaction has committed; fail before the sidecar final
	// transaction. Close here also proves Enqueue holds no sidecar/DB lock.
	m.after = func(Delivery) {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}
	if _, err := s.AdmitInbound(context.Background(), r); !errors.Is(err, ErrClosed) {
		t.Fatalf("crash=%v", err)
	}
	if len(m.witnesses) != 1 || m.enqueues != 1 {
		t.Fatal("missing durable mailbox witness")
	}
	select {
	case <-wake.Hard():
	default:
		t.Fatal("fresh mailbox commit must wake even when sidecar commit fails")
	}
	m.after = nil
	m.finalizeErr = errors.New("cleanup unavailable")
	s = openTest(t, dir, opts)
	if err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.enqueues != 1 || len(pending(t, s, "dev-test")) != 1 {
		t.Fatal("prepared replay duplicated enqueue or receipt")
	}
	select {
	case <-wake.Hard():
		t.Fatal("witness replay woke mailbox")
	default:
	}
	if len(s.CompletedDeliveries()) != 1 || len(m.witnesses) != 1 {
		t.Fatal("cleanup failure lost completed state")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	m.finalizeErr = nil
	s = openTest(t, dir, opts)
	if err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(m.witnesses) != 0 || m.enqueues != 1 {
		t.Fatal("startup cleanup failed")
	}
	if !admit(t, s, r).Duplicate || m.enqueues != 1 {
		t.Fatal("completed replay re-enqueued after witness removal")
	}
}

func TestFailedEnqueueRemainsRetryable(t *testing.T) {
	m := newMailbox()
	opts := options(m)
	wantErr := errors.New("enqueue refused")
	opts.Enqueue = func(context.Context, Delivery) (bool, error) { return false, wantErr }
	dir := t.TempDir()
	s := openTest(t, dir, opts)
	bind(t, s, "session", RemoteBound)
	r := request("session", "dm", "event")
	if _, err := s.AdmitInbound(context.Background(), r); !errors.Is(err, wantErr) {
		t.Fatal(err)
	}
	if len(pending(t, s, "dev-test")) != 0 || len(s.CompletedDeliveries()) != 0 {
		t.Fatal("failed enqueue marked delivered")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, options(m))
	if err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.enqueues != 1 || len(pending(t, s, "dev-test")) != 1 {
		t.Fatal("retry failed")
	}
}

func TestSubmittedDMSetRepliesAndHeldGroups(t *testing.T) {
	m := newMailbox()
	s := openTest(t, t.TempDir(), options(m))
	bind(t, s, "session", RemoteBound)
	a := admit(t, s, request("session", "one", "one"))
	b := admit(t, s, request("session", "two", "two"))
	admit(t, s, request("session", "held", "held"))
	group := request("session", "group", "group")
	group.ConvKind = Group
	admit(t, s, group)
	if err := s.Submitted("session", []wsmailbox.Envelope{m.queued[0].Envelope, m.queued[1].Envelope, m.queued[3].Envelope}); err != nil {
		t.Fatal(err)
	}
	if err := s.SendReply("session", a.Handle, "answer"); err != nil {
		t.Fatal(err)
	}
	// Repeated accepted steer for the same handle preserves the answered bit.
	if err := s.SubmittedHandles("session", []string{a.Handle}); err != nil {
		t.Fatal(err)
	}
	if err := s.SubmittedHandles("other", []string{b.Handle}); err != nil {
		t.Fatal(err)
	}
	if err := s.EndTurn("other"); err != nil {
		t.Fatal(err)
	}
	if err := s.EndTurn("session"); err != nil {
		t.Fatal(err)
	}
	if err := s.EndTurn("session"); err != nil {
		t.Fatal(err)
	}
	var nudges []OutboxRow
	for _, r := range pending(t, s, "dev-test") {
		if r.Kind == "turn_status" {
			nudges = append(nudges, r)
		}
	}
	if len(nudges) != 1 || nudges[0].Handle != b.Handle || status(t, nudges[0]) != "turn_ended_no_reply" {
		t.Fatalf("nudges=%v", nudges)
	}
	if err := s.SubmittedHandles("session", []string{m.queued[3].Handle}); err != nil {
		t.Fatal(err)
	}
	if err := s.EndTurn("session"); err != nil {
		t.Fatal(err)
	}
	if len(pending(t, s, "dev-test")) != 6 {
		t.Fatal("group silence generated event")
	}
}

func TestOutboxCapGapAckRetentionAndMemoryReads(t *testing.T) {
	m := newMailbox()
	opts := options(m)
	now := testTime
	opts.Now = func() time.Time { return now }
	s := openTest(t, t.TempDir(), opts)
	bind(t, s, "session", RemoteBound)
	a := admit(t, s, request("session", "dm", "event"))
	for i := 0; i < MaxPendingPerClient+8; i++ {
		if err := s.SendReply("session", a.Handle, fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	rows := pending(t, s, "dev-test")
	if len(rows) != MaxPendingPerClient {
		t.Fatalf("cap=%d", len(rows))
	}
	gaps := 0
	eventIDs := map[string]bool{}
	for _, r := range rows {
		if r.EventID == "" || eventIDs[r.EventID] {
			t.Fatalf("missing or duplicate outbound event ID: %q", r.EventID)
		}
		eventIDs[r.EventID] = true
		if status(t, r) == "gap" {
			gaps++
			var g gapPayload
			if err := json.Unmarshal(r.PayloadJSON, &g); err != nil {
				t.Fatal(err)
			}
			if r.Kind != "system_notice" || g.DroppedRows < 1 || g.FromSeq < 1 || g.ThroughSeq < g.FromSeq {
				t.Fatalf("gap=%+v", g)
			}
		}
	}
	if gaps == 0 {
		t.Fatal("eviction lacks gap")
	}
	ack := rows[len(rows)-1].Seq
	if err := s.AckOutbox(ack); err != nil {
		t.Fatal(err)
	}
	now = now.Add(24 * time.Hour)
	if err := s.SystemNotice("session", a.Handle, "maintenance at 24h"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM outbound_outbox WHERE seq=?", ack).Scan(&count); err != nil || count != 1 {
		t.Fatalf("24h retention count=%d err=%v", count, err)
	}
	now = now.Add(time.Hour)
	if err := s.SystemNotice("session", a.Handle, "maintenance after 24h"); err != nil {
		t.Fatal(err)
	}
	if err := s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM outbound_outbox WHERE seq=?", ack).Scan(&count); err != nil || count != 0 {
		t.Fatalf("expired count=%d err=%v", count, err)
	}
	if stats := s.db.Stats(); stats.OpenConnections != 1 {
		t.Fatalf("held connections=%+v", stats)
	}
	// Disable the held connection to prove registry/binding/peer/outbox/dedupe
	// snapshots don't consult SQLite. This is supporting evidence, not an OS
	// syscall trace on an antivirus-enabled Windows host.
	if err := s.conn.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if _, err := s.GetBinding("session"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ListBindings(); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ValidatePeer("session", a.Handle); err != nil {
			t.Fatal(err)
		}
		got := pending(t, s, "dev-test")
		got[0].PayloadJSON[0] = '!'
		if pending(t, s, "dev-test")[0].PayloadJSON[0] == '!' {
			t.Fatal("read exposed mutable payload")
		}
		if len(s.CompletedDeliveries()) != 1 {
			t.Fatal("memory admission read")
		}
		if !admit(t, s, request("session", "dm", "event")).Duplicate {
			t.Fatal("dedupe read touched DB")
		}
	}
}

func TestConcurrentSameEventUsesOneDelivery(t *testing.T) {
	m := newMailbox()
	opts := options(m)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	m.after = func(Delivery) { once.Do(func() { close(entered); <-release }) }
	s := openTest(t, t.TempDir(), opts)
	bind(t, s, "session", RemoteBound)
	ctx, cancel := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	// Release and join before openTest closes the sidecar or removes its dir.
	t.Cleanup(func() {
		cancel()
		select {
		case <-release:
		default:
			close(release)
		}
		workers.Wait()
	})
	r := request("session", "dm", "event")
	results := make(chan error, 2)
	done := make(chan struct{}, 2)
	start := func() {
		workers.Add(1)
		go func() {
			defer workers.Done()
			_, err := s.AdmitInbound(ctx, r)
			results <- err
			done <- struct{}{}
		}()
	}
	start()
	wstestutil.WaitSignal(t, "enqueue reached committed mailbox witness", entered)
	start()
	close(release)
	for i := 0; i < 2; i++ {
		wstestutil.WaitSignal(t, "concurrent admission completed", done)
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if m.enqueues != 1 || len(pending(t, s, "dev-test")) != 1 {
		t.Fatal("concurrent duplicate")
	}
}

func TestSubscribeOutboxCatchUpNotifyAndCancel(t *testing.T) {
	s := openTest(t, t.TempDir(), options(newMailbox()))
	bind(t, s, "session", RemoteBound)
	a := admit(t, s, request("session", "dm", "one"))
	ch := s.SubscribeOutbox()
	wstestutil.WaitSignal(t, "catch-up notification", ch)
	rows, err := s.ListPendingOutbox("dev-test", 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%+v %v", rows, err)
	}
	if err := s.AckOutbox(rows[0].Seq); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
		case <-ch:
		}
	}()
	cancel()
	wstestutil.WaitSignal(t, "cancelled consumer exits", done)
	if err := s.SendReply("session", a.Handle, "live"); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "live enqueue notification", ch)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListPendingOutbox("dev-test", 0); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestDeliveredRetryAfterStoppedAndUnbound(t *testing.T) {
	opts := options(newMailbox())
	class := AutoWake
	opts.Classify = func(string) SessionClass { return class }
	s := openTest(t, t.TempDir(), opts)
	bind(t, s, "session", RemoteBound)
	req := request("session", "dm", "one")
	first := admit(t, s, req)
	class = Stopped
	bind(t, s, "session", Unbound)
	changed := req
	changed.Content += "changed"
	_, err := s.AdmitInbound(context.Background(), changed)
	code(t, err, InvalidRequest)
	again := admit(t, s, req)
	if !again.Duplicate || again.Handle != first.Handle {
		t.Fatalf("%+v", again)
	}
}

func TestRetentionPrunesCompletedAndPreservesActive(t *testing.T) {
	now := testTime
	opts := options(newMailbox())
	opts.Now = func() time.Time { return now }
	dir := t.TempDir()
	s := openTest(t, dir, opts)
	bind(t, s, "session", RemoteBound)
	old := admit(t, s, request("session", "old", "old"))
	active := admit(t, s, request("session", "active", "active"))
	if err := s.StageInput("session", "input", []string{active.Handle}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(8 * 24 * time.Hour)
	recent := admit(t, s, request("session", "recent", "recent"))
	s.mu.Lock()
	s.maintenance = 63
	err := s.write(nil, nil)
	_, oldOK := s.admissions[old.DeliveryKey]
	_, activeOK := s.admissions[active.DeliveryKey]
	_, recentOK := s.admissions[recent.DeliveryKey]
	s.mu.Unlock()
	if err != nil || oldOK || !activeOK || !recentOK {
		t.Fatalf("old=%v active=%v recent=%v err=%v", oldOK, activeOK, recentOK, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, opts)
	if _, ok := s.admissions[old.DeliveryKey]; ok {
		t.Fatal("prune not persisted")
	}
	if len(s.inputs) != 1 {
		t.Fatal("active input lost")
	}
}

func TestRetentionCountAndPreparedProtection(t *testing.T) {
	s := openTest(t, t.TempDir(), options(newMailbox()))
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < 10005; i++ {
		key := fmt.Sprint(i)
		s.admissions[key] = admission{Status: "delivered", Consumed: true, Delivery: Delivery{Handle: key, Envelope: wsmailbox.Envelope{SentAt: stamp(testTime.Add(time.Duration(i) * time.Nanosecond))}}}
	}
	s.admissions["prepared"] = admission{Status: "prepared"}
	s.flights["0"] = make(chan struct{})
	s.turns["session"] = map[string]bool{"1": false}
	s.inputs[inputKey{"session", "input"}] = stagedInput{handles: []string{"2"}}
	keys := s.retentionCandidates()
	if len(keys) != 2 {
		t.Fatalf("count=%d keys=%v", len(keys), keys)
	}
	for _, key := range keys {
		if key == "0" || key == "1" || key == "2" || key == "prepared" {
			t.Fatalf("pruned protected %s", key)
		}
	}
}

func TestSubscribeOutboxReopenAndConcurrentEnqueue(t *testing.T) {
	dir := t.TempDir()
	opts := options(newMailbox())
	s := openTest(t, dir, opts)
	bind(t, s, "session", RemoteBound)
	a := admit(t, s, request("session", "dm", "one"))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, opts)
	wstestutil.WaitSignal(t, "restored unacked catch-up", s.SubscribeOutbox())
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- s.SendReply("session", a.Handle, "concurrent") }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	wstestutil.WaitSignal(t, "concurrent enqueue signal", s.SubscribeOutbox())
	rows, err := s.ListPendingOutbox("dev-test", 0)
	if err != nil || len(rows) != 17 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	for _, row := range rows {
		if err := s.AckOutbox(row.Seq); err != nil {
			t.Fatal(err)
		}
	}
	// Producers have joined, and catch-up was consumed before acknowledgement.
	select {
	case <-s.SubscribeOutbox():
		t.Fatal("acked rows triggered catch-up")
	default:
	}
}

func TestRetentionProtectsNewStagingAndCapsAcknowledgedTail(t *testing.T) {
	now := testTime
	opts := options(newMailbox())
	opts.Now = func() time.Time { return now }
	s := openTest(t, t.TempDir(), opts)
	bind(t, s, "session", RemoteBound)
	a := admit(t, s, request("session", "dm", "one"))
	now = now.Add(8 * 24 * time.Hour)
	s.maintenance = 63
	if err := s.StageInput("session", "input", []string{a.Handle}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.admissions[a.DeliveryKey]; !ok {
		t.Fatal("newly staged attribution pruned")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Seed acknowledged history in one transaction; leave the admission receipt
	// unacknowledged to prove that maintenance never trims pending rows.
	err := s.write(func(tx *sql.Tx) error {
		stmt, err := tx.Prepare("INSERT INTO outbound_outbox(event_id,client_id,conv_id,handle,kind,payload_json,created_at,acked_at) VALUES(?,?,?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := 0; i < 10005; i++ {
			if _, err := stmt.Exec(fmt.Sprint(i), "dev-test", "dm", a.Handle, "reply", "{}", stamp(now), stamp(now)); err != nil {
				return err
			}
		}
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.maintenance = 63
	if err := s.write(nil, nil); err != nil {
		t.Fatal(err)
	}
	var acked, pending, version int
	if err := s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM outbound_outbox WHERE acked_at IS NOT NULL").Scan(&acked); err != nil {
		t.Fatal(err)
	}
	if err := s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM outbound_outbox WHERE acked_at IS NULL").Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if err := s.conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if acked != 10000 || pending != 1 || version != 1 {
		t.Fatalf("acked=%d pending=%d version=%d", acked, pending, version)
	}
}

func TestRetentionPreservesUnclaimedManualPoll(t *testing.T) {
	now := testTime
	opts := options(newMailbox())
	opts.Now = func() time.Time { return now }
	opts.Classify = func(string) SessionClass { return ManualPoll }
	s := openTest(t, t.TempDir(), opts)
	bind(t, s, "session", RemoteBound)
	a := admit(t, s, request("session", "dm", "unclaimed"))
	now = now.Add(8 * 24 * time.Hour)
	for i := 0; i < 2; i++ {
		s.mu.Lock()
		s.maintenance = 63
		err := s.write(nil, nil)
		_, ok := s.admissions[a.DeliveryKey]
		s.mu.Unlock()
		if err != nil || !ok {
			t.Fatalf("unclaimed retention: ok=%v err=%v", ok, err)
		}
	}
	var count int
	if err := s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM inbound_dedupe WHERE delivery_key=?", a.DeliveryKey).Scan(&count); err != nil || count != 1 {
		t.Fatalf("durable admission count=%d err=%v", count, err)
	}
	d := s.admissions[a.DeliveryKey].Delivery
	if err := s.Claimed("session", []wsmailbox.Envelope{d.Envelope}); err != nil {
		t.Fatal(err)
	}
	if !s.admissions[a.DeliveryKey].Consumed {
		t.Fatal("claim did not consume retained admission")
	}
	found := false
	for _, row := range pending(t, s, "dev-test") {
		if status(t, row) == "consumed_by_cli" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing consumed_by_cli receipt")
	}
}
