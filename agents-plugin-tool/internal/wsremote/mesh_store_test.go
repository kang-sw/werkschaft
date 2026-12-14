package wsremote

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

type meshTestGate struct {
	detector          *MeshLoopDetector
	localErr, peerErr error
	checks, records   int
}

func (g *meshTestGate) LocalAllowed(string) error { return g.localErr }
func (g *meshTestGate) PeerAllowed(string) error  { return g.peerErr }
func (g *meshTestGate) LoopCheck(e MeshEdge, text string) LoopVerdict {
	g.checks++
	return g.detector.Check(e, text)
}
func (g *meshTestGate) LoopRecord(e MeshEdge, text string) { g.records++; g.detector.Record(e, text) }

type meshFixture struct {
	s       *Store
	dir     string
	opts    Options
	m       *mailboxFixture
	gate    *meshTestGate
	now     time.Time
	context MeshContext
}

func newMeshFixture(t *testing.T, class SessionClass) *meshFixture {
	t.Helper()
	f := &meshFixture{dir: t.TempDir(), m: newMailbox(), now: testTime}
	f.opts = options(f.m)
	f.opts.Now = func() time.Time { return f.now }
	f.opts.Classify = func(string) SessionClass { return class }
	f.gate = &meshTestGate{detector: NewMeshLoopDetector(f.opts.Now)}
	f.context = MeshContext{HostID: "host-local", SessionLabel: func(string) string { return "Local" }, PauseGeneration: func() int64 { return 17 }}
	f.s = openTest(t, f.dir, f.opts)
	f.configure()
	bind(t, f.s, "local", RemoteBound)
	return f
}
func (f *meshFixture) configure() {
	f.s.SetMeshContext(f.context)
	f.s.SetMeshGate(f.gate)
	f.s.SetMeshDirectory([]MeshPeerSession{{"host-peer", "Peer", "remote", "Remote"}})
}
func (f *meshFixture) reopen(t *testing.T) {
	t.Helper()
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	f.s = openTest(t, f.dir, f.opts)
	f.configure()
}
func meshRows(t *testing.T, s *Store) []MeshOutboxRow {
	t.Helper()
	rows, err := s.PendingMeshOutbox(0)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}
func meshPayload(t *testing.T, r MeshOutboxRow) MeshPayload {
	t.Helper()
	p, disposition, err := DecodeMeshPayload(r.PayloadJSON)
	if err != nil || disposition != MeshDecoded {
		t.Fatalf("decode: %v %v", err, disposition)
	}
	return p
}
func meshReq() MeshInbound {
	return MeshInbound{SrcHostID: "host-peer", SrcHostLabel: "Peer", MailID: strings.Repeat("a", 32),
		FromSession: "remote", FromLabel: "Remote", ToSession: "local", Text: "hello", Hops: 4}
}
func meshAdmit(t *testing.T, s *Store, r MeshInbound) MeshAdmitResult {
	t.Helper()
	result, err := s.AdmitMesh(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func assertMeshTablesIsolated(t *testing.T, s *Store) {
	t.Helper()
	for _, table := range []string{"remote_peers", "inbound_dedupe", "outbound_outbox", "remote_inputs"} {
		var n int
		if err := s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("%s has %d mesh rows", table, n)
		}
	}
	var version int
	if err := s.conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("version %d %v", version, err)
	}
}

func TestMeshHandlesDirectoryAndCollision(t *testing.T) {
	f := newMeshFixture(t, AutoWake)
	wantSum := sha256.Sum256([]byte("ws-remote-mesh-v1/handle\nlocal\nhost-peer\nremote"))
	want := "id:remote-" + hex.EncodeToString(wantSum[:])[:24]
	views := f.s.MeshPeers("local")
	if len(views) != 1 || views[0].Address != want {
		t.Fatalf("views: %+v", views)
	}
	if meshHandle("other", "host-peer", "remote") == want {
		t.Fatal("handle not owner-scoped")
	}
	if len(f.s.mesh.peers) != 0 {
		t.Fatal("discovery persisted a peer")
	}
	if len(f.s.MeshPeers("other")) != 0 {
		t.Fatal("unbound discovery")
	}
	f.s.SetMeshDirectory([]MeshPeerSession{
		{"host-zeta", "Z", "z", "A"}, {"host-beta", "A", "b", "Z"}, {"host-peer", "A", "remote", "A"},
		{"host-peer", "A", "remote", "A"},
	})
	got := f.s.MeshPeers("local")
	if len(got) != 3 || got[0].SessionLabel != "A" || got[1].SessionLabel != "Z" || got[2].HostLabel != "Z" {
		t.Fatalf("sort: %+v", got)
	}
	f.s.peers[want] = PeerRecord{Handle: want, SessionReplyID: "other", ConvKind: DirectMessage}
	for _, v := range f.s.MeshPeers("local") {
		if v.Address == want {
			t.Fatal("browser collision listed")
		}
	}
	_, err := f.s.ValidatePeer("local", want)
	code(t, err, PeerUnavailable)
	r := meshReq()
	if _, err := f.s.AdmitMesh(context.Background(), r); err == nil {
		t.Fatal("inbound collision admitted")
	}
	if len(f.s.mesh.admissions) != 0 || len(f.s.mesh.outbox) != 0 || f.gate.records != 0 {
		t.Fatal("collision recorded data")
	}
}

func TestMeshSendRefusalMatrixExact(t *testing.T) {
	until := testTime.Add(10 * time.Minute)
	for _, tc := range []struct {
		name   string
		setup  func(*meshFixture, string)
		owner  string
		code   ErrorCode
		detail string
	}{
		{"paused", func(f *meshFixture, _ string) {
			f.gate.localErr = refusal(MeshPaused, "agent mesh is paused for this account")
		}, "local", MeshPaused, "agent mesh is paused for this account"},
		{"disabled", func(f *meshFixture, _ string) {
			f.gate.localErr = refusal(MeshDisabled, "agent mesh is disabled on this server")
		}, "local", MeshDisabled, "agent mesh is disabled on this server"},
		{"unbound", func(f *meshFixture, _ string) { bind(t, f.s, "local", LocalOnly) }, "local", SessionNotBound, "only remote-bound sessions may use the agent mesh"},
		{"peer", func(f *meshFixture, _ string) {
			f.gate.peerErr = refusal(PeerUnavailable, "mesh peer server is not an active member of this account")
		}, "local", PeerUnavailable, "mesh peer server is not an active member of this account"},
		{"breaker", func(f *meshFixture, _ string) {
			f.gate.detector.InstallPeerBreaker(MeshEdge{MeshEndpoint{"host-local", "local"}, MeshEndpoint{"host-peer", "remote"}}, until)
		}, "local", MeshLoopBreaker, "agent mesh loop breaker is open for this pair until " + until.Format(time.RFC3339)},
		{"owner", func(f *meshFixture, h string) {
			if err := f.s.SendReply("local", h, "seed"); err != nil {
				t.Fatal(err)
			}
			if _, err := f.s.DiscardMeshOutbox(""); err != nil {
				t.Fatal(err)
			}
		}, "other", PeerUnavailable, "mesh peer server is not an active member of this account"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMeshFixture(t, AutoWake)
			h := f.s.MeshPeers("local")[0].Address
			tc.setup(f, h)
			beforeRecords := f.gate.records
			for _, err := range []error{func() error { _, err := f.s.ValidatePeer(tc.owner, h); return err }(), f.s.SendReply(tc.owner, h, "body")} {
				var e *Error
				if !errors.As(err, &e) || e.Code != tc.code || e.Detail != tc.detail {
					t.Fatalf("got %v; want %s / %s", err, tc.code, tc.detail)
				}
			}
			if len(meshRows(t, f.s)) != 0 || f.gate.records != beforeRecords {
				t.Fatal("refusal wrote mail or observation")
			}
			assertMeshTablesIsolated(t, f.s)
		})
	}
}

func TestMeshSenderFirstTripHookAndNoMail(t *testing.T) {
	f := newMeshFixture(t, AutoWake)
	h := f.s.MeshPeers("local")[0].Address
	trips := []MeshTrip{}
	f.context.OnTrip = func(trip MeshTrip) {
		trips = append(trips, trip)
		// Reenter Store to prove the hook runs after unlock; this is the engine seam.
		if err := f.s.QueueMeshBreaker(trip.Peer.HostID, MeshBreaker{trip.Edge.Src.SessionID, trip.Edge.Dst.SessionID, stamp(trip.Until)}); err != nil {
			t.Error(err)
		}
	}
	f.s.SetMeshContext(f.context)
	for i := 0; i < 2; i++ {
		if err := f.s.SendReply("local", h, " same "); err != nil {
			t.Fatal(err)
		}
	}
	before := len(f.s.mesh.peers)
	code(t, f.s.SendReply("local", h, "SAME"), MeshLoopBreaker)
	rows := meshRows(t, f.s)
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.Kind]++
	}
	if counts["mail"] != 2 || counts["breaker"] != 1 || f.gate.records != 3 || len(trips) != 1 || len(f.s.mesh.peers) != before {
		t.Fatalf("counts %v observations %d trips %+v", counts, f.gate.records, trips)
	}
	if len(f.gate.detector.OpenBreakers()) != 1 {
		t.Fatal("sender breaker not opened")
	}
	code(t, f.s.SendReply("local", h, "different"), MeshLoopBreaker)
	if f.gate.records != 3 || len(trips) != 1 {
		t.Fatal("already-open breaker observed again")
	}
}

func TestMeshOutboxLifecycleAndPauseDiscard(t *testing.T) {
	f := newMeshFixture(t, AutoWake)
	h := f.s.MeshPeers("local")[0].Address
	signal := f.s.SubscribeMeshOutbox()
	if err := f.s.SendReply("local", h, "one"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-signal:
	default:
		t.Fatal("no outbox signal")
	}
	rows := meshRows(t, f.s)
	mail := rows[0]
	if mail.State != "pending" || mail.PauseGen != 17 || meshPayload(t, mail).Mail.Hops != 0 {
		t.Fatalf("mail: %+v", mail)
	}
	rows[0].PayloadJSON[0] = 'x'
	if meshPayload(t, meshRows(t, f.s)[0]).Mail.Text != "one" {
		t.Fatal("consumer mutated Store")
	}
	if err := f.s.MeshAccepted(mail.Seq); err != nil {
		t.Fatal(err)
	}
	if err := f.s.MeshAccepted(mail.Seq); err != nil {
		t.Fatal(err)
	}
	if len(meshRows(t, f.s)) != 0 || f.s.mesh.outbox[mail.Seq].State != "accepted" {
		t.Fatal("mail not awaiting receipt")
	}
	f.reopen(t)
	if f.s.mesh.outbox[mail.Seq].State != "accepted" {
		t.Fatal("accepted state not restored")
	}
	if row, err := f.s.MeshReceipt("wrong-host", mail.MailID, "delivered", ""); err != nil || row != nil {
		t.Fatalf("cross-host receipt: %+v %v", row, err)
	}
	row, err := f.s.MeshReceipt("host-peer", mail.MailID, "delivered", "")
	if err != nil || row == nil || row.Seq != mail.Seq {
		t.Fatalf("receipt: %+v %v", row, err)
	}
	if row, err := f.s.MeshReceipt("host-peer", mail.MailID, "consumed", ""); err != nil || row != nil {
		t.Fatalf("late consumed: %+v %v", row, err)
	}
	meshAdmit(t, f.s, meshReq())
	if err := f.s.SendReply("local", h, "two"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.QueueMeshBreaker("host-peer", MeshBreaker{"local", "remote", stamp(f.now.Add(time.Minute))}); err != nil {
		t.Fatal(err)
	}
	if limited, err := f.s.PendingMeshOutbox(1); err != nil || len(limited) != 1 {
		t.Fatalf("limit %v %v", limited, err)
	}
	f.gate.localErr = refusal(MeshDisabled, "agent mesh is disabled on this server")
	if len(meshRows(t, f.s)) != 3 {
		t.Fatal("OFF stopped outbox drain")
	}
	discarded, err := f.s.DiscardMeshOutbox("host-peer")
	if err != nil || len(discarded) != 3 {
		t.Fatalf("discard: %+v %v", discarded, err)
	}
	count := 0
	for _, r := range discarded {
		if r.Kind == "mail" {
			count++
		}
	}
	if count != 1 || len(meshRows(t, f.s)) != 0 {
		t.Fatalf("notice count=%d", count)
	}
	f.reopen(t)
	if len(f.s.mesh.outbox) != 0 {
		t.Fatal("discard not durable")
	}
	assertMeshTablesIsolated(t, f.s)
}

func TestMeshAcceptedExpiryAndDedupeRetention(t *testing.T) {
	f := newMeshFixture(t, AutoWake)
	h := f.s.MeshPeers("local")[0].Address
	if err := f.s.SendReply("local", h, "old"); err != nil {
		t.Fatal(err)
	}
	row := meshRows(t, f.s)[0]
	if err := f.s.MeshAccepted(row.Seq); err != nil {
		t.Fatal(err)
	}
	meshAdmit(t, f.s, meshReq())
	f.now = f.now.Add(7*24*time.Hour + time.Nanosecond)
	f.reopen(t)
	if len(f.s.mesh.admissions) != 0 || len(f.s.mesh.outbox) != 1 {
		t.Fatalf("expiry dedupe=%d rows=%d", len(f.s.mesh.admissions), len(f.s.mesh.outbox))
	}
	var n int
	if err := f.s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM remote_mesh_outbox WHERE kind='mail'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("accepted expiry %d %v", n, err)
	}
	// The completed cap protects prepared and unclaimed manual admissions.
	f.s.mu.Lock()
	for i := 0; i < 10002; i++ {
		req := meshReq()
		req.MailID = fmt.Sprintf("%032x", i)
		f.s.mesh.admissions[meshDeliveryKey(req)] = meshAdmission{Request: req, Status: "refused", CreatedAt: f.now}
	}
	candidates := f.s.meshRetentionCandidates()
	f.s.mu.Unlock()
	if len(candidates) != 2 {
		t.Fatalf("completed cap candidates=%d", len(candidates))
	}
}

func TestMeshSendSizeFailureAndTransientCommit(t *testing.T) {
	f := newMeshFixture(t, AutoWake)
	h := f.s.MeshPeers("local")[0].Address
	err := f.s.SendReply("local", h, strings.Repeat("x", MeshCiphertextLimit))
	var e *Error
	if !errors.As(err, &e) || e.Code != InvalidRequest || e.Detail != "message too large for the agent mesh" {
		t.Fatal(err)
	}
	if len(f.s.mesh.peers) != 0 || len(meshRows(t, f.s)) != 0 || f.gate.records != 0 {
		t.Fatal("oversize side effects")
	}
	if _, err = f.s.conn.ExecContext(context.Background(), "CREATE TRIGGER fail_mesh_send BEFORE INSERT ON remote_mesh_outbox BEGIN SELECT RAISE(ABORT,'fixture transient'); END"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.SendReply("local", h, "retry"); err == nil {
		t.Fatal("commit did not fail")
	}
	if len(f.s.mesh.peers) != 0 || len(meshRows(t, f.s)) != 0 || f.gate.records != 0 {
		t.Fatal("failed commit side effects")
	}
	if _, err = f.s.conn.ExecContext(context.Background(), "DROP TRIGGER fail_mesh_send"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.SendReply("local", h, "retry"); err != nil {
		t.Fatal(err)
	}
	f.reopen(t)
	if err = f.s.SystemNotice("local", h, "ignored"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.SubmittedHandles("local", []string{h}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.StageInput("local", "input", []string{h}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.EndTurn("local"); err != nil {
		t.Fatal(err)
	}
	if len(meshRows(t, f.s)) != 1 {
		t.Fatal("notice/turn created mesh mail")
	}
	assertMeshTablesIsolated(t, f.s)
}

// The older reader knows schema 1 and only its original mailbox tables.
// Running its unchanged restore against mesh-populated state preserves all rows.
func TestMeshLegacyRestoreLeavesAdditions(t *testing.T) {
	f := newMeshFixture(t, ManualPoll)
	meshAdmit(t, f.s, meshReq())
	if err := f.s.SendReply("local", f.s.MeshPeers("local")[0].Address, "new mesh outbox"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.setMeshEngineMarker(7, 17); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.discardMeshOutbox("", "pause_discard"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SendReply("local", f.s.MeshPeers("local")[0].Address, "retained mesh outbox"); err != nil {
		t.Fatal(err)
	}
	// Seed real legacy traffic alongside every mesh table before downgrading.
	browser := admit(t, f.s, request("local", "browser-conv", "browser-event"))
	if err := f.s.SendReply("local", browser.Handle, "browser reply"); err != nil {
		t.Fatal(err)
	}
	tables := []string{"remote_mesh_peers", "remote_mesh_dedupe", "remote_mesh_outbox", "remote_mesh_engine", "remote_mesh_notices"}
	before := meshDowngradeRows(t, f.s.conn, tables...)
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(f.dir, DBName)))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	conn, err := old.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var version int
	if err := conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("older schema reader refused version %d: %v", version, err)
	}
	// restore is the unchanged pre-mesh reader: no mesh initialization runs.
	legacy := &Store{conn: conn, opts: f.opts, bindings: map[string]BindingRecord{}, peers: map[string]PeerRecord{},
		active: map[string]string{}, admissions: map[string]admission{}, correlation: map[string]string{}, pending: map[int64]OutboxRow{}}
	if err := legacy.restore(); err != nil {
		t.Fatal(err)
	}
	if len(legacy.peers) != 1 || len(legacy.admissions) != 1 || len(legacy.pending) != 2 || legacy.peers[browser.Handle].ConvKind != DirectMessage {
		t.Fatal("legacy failed to load browser traffic or saw mesh rows")
	}
	if err := legacy.SetBinding("oldersession", LocalOnly); err != nil {
		t.Fatal(err)
	}
	if err := legacy.SendReply("local", browser.Handle, "reply after downgrade"); err != nil {
		t.Fatal(err)
	}
	if got := meshDowngradeRows(t, conn, tables...); !reflect.DeepEqual(before, got) {
		t.Fatal("older reader/writer mutated mesh additions")
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	f.s = openTest(t, f.dir, f.opts)
	f.configure()
	if got := meshDowngradeRows(t, f.s.conn, tables...); !reflect.DeepEqual(before, got) {
		t.Fatal("mesh additions lost after re-upgrade")
	}
	if binding, err := f.s.GetBinding("oldersession"); err != nil || binding != LocalOnly {
		t.Fatal("older binding write did not survive re-upgrade")
	}
	if rows := pending(t, f.s, "dev-test"); len(rows) != 3 {
		t.Fatalf("older browser reply lost after re-upgrade: %+v", rows)
	}
}

// Keep the delta failure fixture SQL transactional and explicit.
func meshSQL(t *testing.T, s *Store, stmt string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.conn.ExecContext(context.Background(), stmt); err != nil {
		t.Fatal(err)
	}
}
