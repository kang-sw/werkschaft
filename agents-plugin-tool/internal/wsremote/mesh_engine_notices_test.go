package wsremote

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

type meshNoticeFault struct {
	fail     atomic.Bool
	attempts atomic.Int32
}

func (s *meshNoticeFault) Post(key, session, text string, at time.Time) error {
	s.attempts.Add(1)
	if s.fail.Load() {
		return errors.New("PostSystem unavailable")
	}
	return (meshSystemNotices{}).Post(key, session, text, at)
}
func (*meshNoticeFault) Finalize(key string) error {
	return (meshSystemNotices{}).Finalize(key)
}

func TestMeshEngineDiscardNoticesRetryAndRestart(t *testing.T) {
	for _, kind := range []string{"pause_discard", "account_left"} {
		for _, failure := range []string{"post", "later_transition", "reconnect", "crash_before_post", "posted_checkpoint", "retire_after_finalize"} {
			t.Run(kind+"/"+failure, func(t *testing.T) {
				t.Setenv("WS_CACHE_HOME", t.TempDir())
				t.Setenv("WS_CONFIG_HOME", t.TempDir())
				wsmailbox.EnablePersistent()
				t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
				if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
					t.Fatal(err)
				}
				mail := (wsmailbox.Paths{}).Store()
				a, b := newMeshEnginePair(t)
				quietMeshEngine(t, a)
				quietMeshEngine(t, b)
				if err := a.mailbox.SendReply("session", meshEngineAddress(t, a, b), "discard me"); err != nil {
					t.Fatal(err)
				}
				if err := a.mailbox.MeshAccepted(meshRows(t, a.mailbox)[0].Seq); err != nil {
					t.Fatal(err)
				}
				if err := a.bridge.Close(); err != nil {
					t.Fatal(err)
				}
				sink := &meshNoticeFault{}
				a.opts.MeshNotices = sink
				var err error
				a.bridge, err = NewBridge(a.opts)
				if err != nil {
					t.Fatal(err)
				}
				e := a.bridge.Mesh()
				if err = e.refresh(); err != nil {
					t.Fatal(err)
				}
				state := a.store.accountState()
				pause, err := account.SignMeshPause(state.ApproverPrivate, account.MeshPause{
					AccountID: state.AccountID, PauseSeq: 2, Paused: false, Issuer: "cert:" + state.OwnCertID,
				})
				if err != nil {
					t.Fatal(err)
				}
				if kind == "account_left" {
					// Changing a relay URL commits a new epoch while keeping
					// valid membership, so the restarted engine can reconnect.
					alias := httptest.NewServer(a.server.Config.Handler)
					t.Cleanup(alias.Close)
					state.RelayURL = alias.URL
					cfg := a.store.ServeConfig()
					cfg.RelayURL = alias.URL
					if err = a.store.saveAccount(state, &cfg); err != nil {
						t.Fatal(err)
					}
				}
				switch failure {
				case "post", "later_transition", "reconnect":
					sink.fail.Store(true)
				case "posted_checkpoint":
					meshSQL(t, a.mailbox, "CREATE TRIGGER notice_fault BEFORE UPDATE ON remote_mesh_notices BEGIN SELECT RAISE(ABORT,'checkpoint unavailable'); END")
				case "retire_after_finalize":
					meshSQL(t, a.mailbox, "CREATE TRIGGER notice_fault BEFORE DELETE ON remote_mesh_notices BEGIN SELECT RAISE(ABORT,'retire unavailable'); END")
				}
				wake := wswake.Mailbox.Subscribe()
				defer wake.Close()
				if failure == "crash_before_post" {
					if kind == "pause_discard" {
						if err = a.store.SetHeldMeshPause(state.AccountID, pause); err != nil {
							t.Fatal(err)
						}
					}
					// This is the committed discard boundary used by both
					// transitions, with no opportunity to notify before death.
					_, err = a.mailbox.discardMeshOutbox("", kind)
				} else if kind == "pause_discard" {
					err = e.applyPause(context.Background(), pause)
				} else {
					err = e.refresh()
				}
				if err != nil {
					t.Fatal(err)
				}
				notices := a.mailbox.pendingMeshNotices()
				if len(notices) != 1 || notices[0].Kind != kind || notices[0].Count != 1 || len(a.mailbox.mesh.outbox) != 0 {
					t.Fatalf("discard intent not retained: %+v", notices)
				}
				if failure != "crash_before_post" {
					epoch, seq := a.mailbox.meshEngineMarker()
					if epoch != a.store.meshBinding().Epoch || kind == "pause_discard" && seq != 2 {
						t.Fatal("durable notices blocked the applied transition")
					}
					if err := e.LocalAllowed("session"); err != nil {
						t.Fatalf("durable notice blocked gap-resume or new epoch gate: %v", err)
					}
				}
				deliveredBefore := failure == "posted_checkpoint" || failure == "retire_after_finalize"
				if deliveredBefore {
					queue, err := mail.ReplyQueue("session")
					if err != nil || len(queue) != 1 || queue[0].Label != "remote-mesh" || queue[0].From != "" || queue[0].ReplyTo != "" {
						t.Fatalf("senderless notice=%+v err=%v", queue, err)
					}
					select {
					case <-wake.Hard():
					default:
						t.Fatal("notice did not hard-wake")
					}
					// The recipient can consume the notice before the sender
					// checkpoints it; retries must still not deliver again.
					if err := mail.Update("claim", func(tx *wsmailbox.Tx) error {
						_, err := tx.ClaimQueue("", "session", false)
						return err
					}); err != nil {
						t.Fatal(err)
					}
				}
				if failure == "posted_checkpoint" || failure == "retire_after_finalize" {
					meshSQL(t, a.mailbox, "DROP TRIGGER notice_fault")
				}
				sink.fail.Store(false)
				if failure == "later_transition" || failure == "reconnect" {
					// Start with the failed intent still pending, then hold
					// the actor inside one call so the trigger is deterministic.
					sink.fail.Store(true)
					if err := a.bridge.Start(context.Background()); err != nil {
						t.Fatal(err)
					}
					wstestutil.Wait(t, "notice engine started", func() (bool, string) {
						return e.started.Load(), "not started"
					})
					if err := e.call(context.Background(), func(ctx context.Context) error {
						sink.fail.Store(false)
						if failure == "reconnect" {
							e.disconnect()
							return e.connect(ctx)
						}
						// The call dispatcher retries after every mutation.
						return e.bridge.opts.Store.SetMeshEnabled(false)
					}); err != nil {
						t.Fatal(err)
					}
					if len(a.mailbox.pendingMeshNotices()) != 0 {
						t.Fatal("later transition/reconnect did not retry intent")
					}
				}
				// Reopen the real mailbox ring as well as both SQLite stores.
				if err := wsmailbox.ClosePersistent(); err != nil {
					t.Fatal(err)
				}
				if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
					t.Fatal(err)
				}
				restartMeshEngine(t, a, true)
				wstestutil.Wait(t, "restarted discard notice retired", func() (bool, string) {
					pending := a.mailbox.pendingMeshNotices()
					return len(pending) == 0, fmt.Sprint(pending)
				})
				checkQueue := func(want int) {
					t.Helper()
					queue, err := mail.ReplyQueue("session")
					if err != nil || len(queue) != want {
						t.Fatalf("notice queue=%+v err=%v want=%d", queue, err, want)
					}
					if want == 1 && !strings.Contains(queue[0].Content, "1 outgoing mesh message(s)") {
						t.Fatal(queue)
					}
				}
				want := 1
				if deliveredBefore {
					want = 0
				}
				checkQueue(want)
				before := sink.attempts.Load()
				// Later transitions, explicit reconnect, and another restart
				// must not post an already retired intent.
				if _, err := a.bridge.Mesh().SetEnabled(true); err != nil {
					t.Fatal(err)
				}
				if err := a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
					a.bridge.Mesh().disconnect()
					return a.bridge.Mesh().connect(ctx)
				}); err != nil {
					t.Fatal(err)
				}
				restartMeshEngine(t, a, true)
				checkQueue(want)
				if after := sink.attempts.Load(); after != before {
					t.Fatalf("successful intent replayed: attempts %d -> %d", before, after)
				}
			})
		}
	}
}
