package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Run the actual tool handler. Register release before joining so a failed
// assertion cannot strand a sender behind a fixture's store or Move gate.
func startRoutingCall(t *testing.T, release func(), call func() response) func() string {
	t.Helper()
	done := make(chan struct{})
	var resp response
	go func() {
		defer close(done)
		resp = call()
	}()
	t.Cleanup(func() {
		release()
		wstestutil.WaitSignal(t, "mail handler exit", done)
	})
	return func() string {
		t.Helper()
		wstestutil.WaitSignal(t, "mail handler result", done)
		raw, err := json.Marshal(resp)
		if err != nil || resp.Error != nil {
			t.Fatalf("mail handler returned %s, %v", raw, err)
		}
		return string(raw)
	}
}

type observedRoutingHost struct {
	*wsagent.Runner
	before  func(string)
	waiting func()
}

func (h observedRoutingHost) LookupMailRedirect(id string) (string, <-chan struct{}, error) {
	if h.before != nil {
		h.before(id)
	}
	target, done, err := h.Runner.LookupMailRedirect(id)
	if done != nil && h.waiting != nil {
		h.waiting()
	}
	return target, done, err
}

type pausedRoutingStores struct {
	*SessionMigrationStores
	pause   func(dst string)
	clone   bool
	sweep   int
	pauseAt int
	steps   []string
}

func (s *pausedRoutingStores) ReserveMoveMail(ctx context.Context, op, src, dst string, claimed int) error {
	s.steps = append(s.steps, "reserve")
	return s.SessionMigrationStores.ReserveMoveMail(ctx, op, src, dst, claimed)
}

func (s *pausedRoutingStores) ClearMailReceipt(ctx context.Context, op string) error {
	s.steps = append(s.steps, "clear")
	return s.SessionMigrationStores.ClearMailReceipt(ctx, op)
}

func (s *pausedRoutingStores) ReleaseMoveMail(op, dst string) error {
	s.steps = append(s.steps, "release")
	return s.SessionMigrationStores.ReleaseMoveMail(op, dst)
}

func (s *pausedRoutingStores) CopyAgenda(ctx context.Context, src, dst string) error {
	if s.clone {
		s.pause(wsmailbox.ReplyID(dst))
	}
	return s.SessionMigrationStores.CopyAgenda(ctx, src, dst)
}

func (s *pausedRoutingStores) TransferMail(ctx context.Context, op, src, dst string, claimed []string) error {
	s.steps = append(s.steps, "transfer")
	s.sweep++
	if s.sweep == s.pauseAt {
		s.pause(dst)
	}
	return s.SessionMigrationStores.TransferMail(ctx, op, src, dst, claimed)
}

func TestSessionMigrationRoutingDuringRealSend(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mode    wsdashboard.SessionMigrationMode
		pauseAt int
		cancel  bool
	}{
		{"cancel before mailbox commit", wsdashboard.MigrationMove, 1, true},
		{"through second sweep", wsdashboard.MigrationMove, 2, false},
		{"cancel clone during copy", wsdashboard.MigrationClone, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stores, paths, _ := migrationTestMailbox(t)
			root, target := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
			initGit(t, root)
			initGit(t, target)
			s := NewServer(root, "test")
			t.Cleanup(s.Close)
			sender := mailboxLogin(t, s, 1, root)
			stores.boards = NewWhiteboardStores(stores.dashboardDir, io.Discard)
			t.Cleanup(func() { _ = stores.boards.Close() })
			entered, gate := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			var dst string
			paused := &pausedRoutingStores{SessionMigrationStores: stores, clone: tc.mode == wsdashboard.MigrationClone, pauseAt: tc.pauseAt,
				pause: func(id string) {
					dst = id
					close(entered)
					<-gate
				}}
			keys := NewAgentKeyStore()
			backend := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
			backend.Backend = &lifecycleBackend{}
			// No automatic watcher: observe the surviving queue before claim.
			r := wsagent.NewRunner(wsagent.Options{Dir: stores.dashboardDir, Keys: keys, LeadKeys: keys, Holders: lifecycleHolders{}, SessionMigration: paused,
				Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: backend}})
			r.Start(nil)
			t.Cleanup(r.Close)
			src, err := r.CreateLead(wsagent.BackendClaude, root, wsagent.LeadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			waiting := make(chan struct{})
			s.agents = observedRoutingHost{Runner: r, waiting: sync.OnceFunc(func() { close(waiting) })}
			ctx, cancel := context.WithCancel(context.Background())
			moved := make(chan struct{})
			var moveErr error
			go func() {
				defer close(moved)
				_, moveErr = r.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{
					Mode: tc.mode, SourceReplyID: src.ID, TargetRoot: target,
				})
			}()
			t.Cleanup(func() {
				cancel()
				release()
				wstestutil.WaitSignal(t, "migration exit", moved)
			})
			budget, stop := wstestutil.WaitContext(t)
			defer stop()
			select {
			case <-entered:
			case <-moved:
				t.Fatalf("migration ended before pause: %v", moveErr)
			case <-budget.Done():
				t.Fatal("migration did not reach its pause")
			}
			send := func(to any) response {
				return s.handleMailboxSend(json.RawMessage("2"), map[string]any{"session_key": sender, "to": to, "content": "racing mail"})
			}
			direct := startRoutingCall(t, release, func() response { return send("id:" + dst) })()
			if !toolIsError(t, direct) {
				t.Fatalf("provisional destination accepted mail: %s", direct)
			}
			var finish func() string
			if !paused.clone {
				finish = startRoutingCall(t, release, func() response { return send([]string{"id:" + src.ID}) })
				wstestutil.WaitSignal(t, "group preflight observed tentative source", waiting)
			}
			if tc.cancel {
				cancel()
			}
			release()
			wstestutil.WaitSignal(t, "migration settlement", moved)
			if tc.cancel && !errors.Is(moveErr, context.Canceled) || !tc.cancel && moveErr != nil {
				t.Fatalf("migration result: %v", moveErr)
			}
			wantSteps := "reserve transfer transfer clear release"
			if paused.clone {
				wantSteps = ""
			} else if tc.cancel {
				wantSteps = "reserve transfer release"
			}
			if got := strings.Join(paused.steps, " "); got != wantSteps {
				t.Fatalf("mailbox operation order = %q, want %q", got, wantSteps)
			}
			if tc.cancel {
				dropped := startRoutingCall(t, release, func() response { return send("id:" + dst) })()
				if !toolIsError(t, dropped) {
					t.Fatalf("discarded destination accepted mail: %s", dropped)
				}
			}
			if paused.clone {
				return
			}
			raw := finish()
			if toolIsError(t, raw) || strings.Contains(raw, "redirected_to") == tc.cancel {
				t.Fatalf("incorrect send receipt: %s", raw)
			}
			survivor, other := dst, src.ID
			if tc.cancel {
				survivor, other = src.ID, dst
			}
			queue := func(id string) []wsmailbox.Envelope {
				t.Helper()
				q, err := paths.Store().ReplyQueue(id)
				if err != nil {
					t.Fatal(err)
				}
				return q
			}
			got := queue(survivor)
			if len(got) != 1 || !strings.Contains(got[0].Content, "racing mail") || len(queue(other)) != 0 {
				t.Fatalf("survivor=%v other=%v", got, queue(other))
			}
			_, gid := fanOutMarker(t, got[0].Content, hasSenderNote(got[0].Content, s.runtimeNamespace()), 1)
			g, ok := s.mailGroups.get(gid)
			if !ok || len(g.to) != 1 || g.to[0].route.queue != survivor {
				t.Fatalf("wrong group audience: %+v", g)
			}
			nudges := queue(wsmailbox.ReplyID(sender))
			if tc.cancel && len(nudges) != 0 || !tc.cancel && (len(nudges) != 1 || !strings.Contains(nudges[0].Content, dst)) {
				t.Fatalf("wrong redirect hints: %v", nudges)
			}
		})
	}
}

func TestMailboxRedirectColdLookupAllowsUnrelatedRecv(t *testing.T) {
	_, paths, _ := migrationTestMailbox(t)
	root := wstestutil.CanonicalTempDir(t)
	initGit(t, root)
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	sender := mailboxLogin(t, s, 1, root)
	receiver := mailboxLogin(t, s, 2, root)
	if err := paths.Store().PostSystem(wsmailbox.ReplyID(receiver), wsmailbox.SystemLabel, "unrelated", mailboxNow()); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	locked, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	var armed atomic.Bool
	store, err := wsmeta.Open(dir, wsmeta.Options{Observe: func(stage string) {
		if stage == "before-commit" && armed.CompareAndSwap(true, false) {
			close(locked)
			<-gate
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.CloseBeforeTempDir(t, store.Close)
	ctx := context.Background()
	if _, err := store.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := wsagent.NewRunner(wsagent.Options{Dir: dir})
	r.SetMeta(store, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	entered := make(chan struct{})
	s.callerBinding = observedRoutingHost{Runner: r, before: func(id string) {
		if id == "coldsource" {
			close(entered)
		}
	}}
	armed.Store(true)
	written := make(chan struct{})
	var writeErr error
	go func() {
		defer close(written)
		writeErr = store.PutSessionRedirect(ctx, wsmeta.SessionRedirect{SourceReplyID: "coldsource", TargetReplyID: "coldtarget", RetiredAt: 1})
	}()
	t.Cleanup(func() { release(); wstestutil.WaitSignal(t, "metadata writer exit", written) })
	wstestutil.WaitSignal(t, "metadata writer held before commit", locked)
	sent := startRoutingCall(t, release, func() response {
		return s.handleMailboxSend(json.RawMessage("3"), map[string]any{"session_key": sender, "to": "id:coldsource", "content": "delayed"})
	})
	wstestutil.WaitSignal(t, "sender entering cold lookup", entered)
	got := startRoutingCall(t, release, func() response {
		return s.handleMailboxRecv(json.RawMessage("4"), map[string]any{"session_key": receiver})
	})()
	if toolIsError(t, got) || !strings.Contains(got, "unrelated") {
		t.Fatalf("unrelated receive: %s", got)
	}
	release()
	wstestutil.WaitSignal(t, "metadata write complete", written)
	if raw := sent(); writeErr != nil || toolIsError(t, raw) || !strings.Contains(raw, "id:coldtarget") {
		t.Fatalf("send after %v: %s", writeErr, raw)
	}
}

// Inject an arrival at the last boundary before the real reservation.
// Observe durable state inside the call so a later rollback cannot conceal
// premature retirement.
type racingMoveReservation struct {
	*SessionMigrationStores
	meta *wsmeta.Store
	dst  string
}

func (s *racingMoveReservation) ReserveMoveMail(ctx context.Context, op, src, dst string, claimed int) error {
	if _, found, err := s.meta.SessionRedirect(ctx, src); err != nil || found {
		return errors.New("source already retired before admission")
	}
	if retries, err := s.meta.SessionMigrationRetries(ctx); err != nil || len(retries) != 0 {
		return errors.New("retry already published before admission")
	}
	s.dst = dst
	if err := s.mailbox.server.mailboxPaths().Store().Update("racing send", func(tx *wsmailbox.Tx) error {
		return tx.Enqueue("", dst, wsmailbox.Envelope{Content: "racing"}, nil)
	}); err != nil {
		return err
	}
	return s.SessionMigrationStores.ReserveMoveMail(ctx, op, src, dst, claimed)
}

func TestSessionMigrationRacingSendBeforeAdmission(t *testing.T) {
	stores, paths, reopen := migrationTestMailbox(t)
	root, target := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	initGit(t, root)
	initGit(t, target)
	stores.boards = NewWhiteboardStores(stores.dashboardDir, io.Discard)
	wstestutil.CloseBeforeTempDir(t, stores.boards.Close)
	meta := moveTestMeta(t, stores.dashboardDir, wsmeta.Options{})
	ctx := context.Background()
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	racing := &racingMoveReservation{SessionMigrationStores: stores, meta: meta}
	keys := NewAgentKeyStore()
	backend := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	backend.Backend = &lifecycleBackend{}
	r := wsagent.NewRunner(wsagent.Options{Dir: stores.dashboardDir, Keys: keys, LeadKeys: keys, Holders: lifecycleHolders{}, SessionMigration: racing,
		Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: backend}})
	r.SetMeta(meta, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	src, err := r.CreateLead(wsagent.BackendClaude, root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	texts := moveMessages(200)
	sendMoveMail(t, paths.Store(), "", src.ID, texts...)
	if ready, err := r.SessionMigrationReadiness(ctx, src.ID); err != nil || !ready.MoveReady || !ready.CloneReady {
		t.Fatalf("preview at 200 = %+v, err %v", ready, err)
	}
	result, err := r.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{Mode: wsdashboard.MigrationMove, SourceReplyID: src.ID, TargetRoot: target})
	var refusal *wsdashboard.SessionMigrationRefusal
	if !errors.As(err, &refusal) || len(refusal.Blockers) != 1 || refusal.Blockers[0].Kind != wsdashboard.BlockMailCapacity || result.SourceRetired || racing.dst == "" {
		t.Fatalf("admission after arrival: result=%+v, err=%+v, refused=%+v", result, err, refusal)
	}
	if _, found, err := meta.SessionRedirect(ctx, src.ID); err != nil || found {
		t.Fatalf("source retired: found=%v err=%v", found, err)
	}
	if rows, err := meta.SessionMigrationRetries(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("unexpected retries=%v err=%v", rows, err)
	}
	if ready, err := r.SessionMigrationReadiness(ctx, src.ID); err != nil || !ready.MoveReady || !ready.CloneReady {
		t.Fatalf("source after refusal = %+v, err %v", ready, err)
	}
	reopen()
	assertMoveClaim(t, paths.Store(), "", src.ID, false, texts...)
	assertMoveClaim(t, paths.Store(), "", racing.dst, false, "racing")
}
