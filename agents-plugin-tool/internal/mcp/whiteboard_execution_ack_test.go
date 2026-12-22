package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Exercise the session-key reservation -> reply-ID daemon bridge with an actual
// board and the production settle timer. No later board/index event re-pokes it.
func TestWhiteboardExecutionAnswerCheckBridge(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		t.Run(fmt.Sprintf("answer_recorded_%t", recorded), func(t *testing.T) {
			f := newWhiteboardFixture(t)
			f.update(t, `<wb:topic name="ack"><wb:add class="policy"><wb:title>Proceed?</wb:title><wb:option>a</wb:option></wb:add></wb:topic>`)
			b := f.s.sessions.boards
			dir, id := t.TempDir(), f.replyID()
			sessionDir := wsdashboard.SessionDir(dir, id)
			if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{ReplyID: id, Project: f.root, HeartbeatAt: time.Now().UTC().Format(time.RFC3339)}); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			through := now.Add(-time.Minute).UnixMilli()
			seed, err := json.Marshal(map[string]int64{"through": through})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(sessionDir, "ack-check.json"), seed, 0o600); err != nil {
				t.Fatal(err)
			}
			snap, err := json.Marshal(wslive.Snapshot{SchemaVersion: 1, ReplyID: id, Adapter: "claude", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000, Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(wslive.SnapshotPath(sessionDir), snap, 0o600); err != nil {
				t.Fatal(err)
			}
			inbox := wsinbox.Dir(sessionDir)
			if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Chips: []wsinbox.Chip{{ID: "01", Answer: "a"}}}, now.Add(-30*time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := wsinbox.Drain(inbox); err != nil {
				t.Fatal(err)
			}
			if err := wslive.AppendRing(wslive.RingDir(sessionDir), []wslive.RingEntry{{Kind: wslive.RingTurn, DurationMs: 10000}}); err != nil {
				t.Fatal(err)
			}
			p := &boardExecution{boardKey: f.key}
			if err := b.reserveExecution(p); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { b.releaseExecution(p) })
			src := dashboardPageSource(t, nil, b)
			src.stateDir = func() (string, error) { return dir, nil }
			checks := make(chan struct{}, 8)
			var meta *wsmeta.Store
			d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
				Dir: dir, Home: t.TempDir(), ScratchCapture: true, Sessions: src, PollInterval: time.Hour,
				BoardExecutionActive: func(replyID string) bool {
					active := b.ExecutionActiveForReplyID(replyID)
					if replyID == id && active {
						select {
						case checks <- struct{}{}:
						default:
						}
					}
					return active
				},
				OnMetaReady: func(_ *wsdashboard.Daemon, store *wsmeta.Store, _ *wsmeta.Snapshot) { meta = store },
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			b.SetExecutionReleased(func(replyID string) {
				if replyID != id || b.ExecutionActiveForReplyID(replyID) {
					t.Error("release did not publish the cleared reply ID")
				}
				d.PokeAnswerCheck(replyID)
			})
			t.Cleanup(func() { b.SetExecutionReleased(nil) })
			wstestutil.WaitSignal(t, "daemon initial refresh", d.InitialRefreshDone())
			d.Index().Settle()
			if _, ok := d.Index().PeekSession(id); !ok {
				t.Fatal("board session not indexed")
			}
			readThrough := func() int64 {
				t.Helper()
				snapshot, err := meta.Load(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				var rec struct {
					Through int64 `json:"through"`
				}
				if err := json.Unmarshal(snapshot.AckChecks[id], &rec); err != nil {
					t.Fatal(err)
				}
				return rec.Through
			}
			for range 2 {
				d.PokeAnswerCheck(id)
				wstestutil.WaitSignal(t, "reply ID check suppressed by session-key reservation", checks)
				if held, err := wsinbox.Held(inbox); err != nil || len(held) != 0 || readThrough() != through {
					t.Fatalf("suppressed check consumed batch or nudged: held=%+v err=%v", held, err)
				}
			}
			if recorded {
				f.update(t, `<wb:answer id="1" value="a">a</wb:answer>`)
			}
			done := make(chan struct{})
			go func() { b.releaseExecution(p); close(done) }()
			wstestutil.WaitSignal(t, "release callback reenters store and re-pokes daemon", done)
			wstestutil.Wait(t, "post-release check consumes retained answer batch", func() (bool, string) { return readThrough() > through, "batch still pending" })
			if !recorded {
				// Through is persisted before Send, so wait for publication separately.
				wstestutil.Wait(t, "missed-answer nudge published", func() (bool, string) {
					held, err := wsinbox.Held(inbox)
					return err == nil && len(held) == 1, fmt.Sprintf("held=%d err=%v", len(held), err)
				})
			}
			held, err := wsinbox.Held(inbox)
			if err != nil {
				t.Fatal(err)
			}
			if recorded {
				if len(held) != 0 {
					t.Fatalf("recorded answer nudged: %+v", held)
				}
			} else if len(held) != 1 || !wsdashboard.IsAnswerCheckNudge(held[0].Entry) {
				t.Fatalf("missed answer did not produce exactly one nudge: %+v", held)
			}
		})
	}
}
