package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWhiteboardExecuteWaitingCheckpoint(t *testing.T) {
	for _, mode := range []string{"before admission", "already claimed", "inline"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecuteRecovery(t)
			atAdmission := make(chan struct{})
			if mode == "before admission" {
				// Fail every admission attempt until the old runner is gone.
				// Keep the actual mailbox ring untouched for recovery.
				blocked := wsmailbox.Paths{
					Config: wsconfig.Options{ConfigHome: t.TempDir()},
					State:  wsstate.Options{CacheHome: t.TempDir()},
				}.Store()
				if err := os.WriteFile(blocked.RingIdentity(), nil, 0600); err != nil {
					t.Fatal(err)
				}
				store := f.opts.ChildMailStore
				var armed atomic.Bool
				attempt := sync.OnceFunc(func() { close(atAdmission) })
				f.opts.ChildMailStore = func() wsmailbox.Store {
					if armed.Load() {
						attempt()
						return blocked
					}
					return store()
				}
				f.restart(t)
				f.opts.ChildMailStore = store
				armed.Store(true)
			}
			call := f.execute(t, context.Background(), executeArgs())
			w := f.worker(t, call)
			mcpResearchText(t, w.update("plan", executeCommands), false)
			before := f.bound(t, w)
			revision := f.boards.Revision(f.root, f.key)
			if revision == 0 || !before.TurnOpen || before.BoardSidecarRequest != w.request {
				t.Fatal("missing initial board commit or open dispatch")
			}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			retiring := make(chan struct{})
			reject := sync.OnceFunc(func() { close(retiring) })
			if !f.host.OnBoardSidecarWriteForTest(w.id, func(next wsagent.Record) error {
				if next.TurnOpen || next.LastTurn == nil {
					return nil
				}
				select {
				case <-entered:
					if mode == "already claimed" && next.BoardSidecarRequest == "" {
						reject()
						return errors.New("stop before retirement")
					}
				default:
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			}) {
				t.Fatal("executor missing")
			}
			w.proc.reply(`{"plan":"done"}`)
			wstestutil.WaitSignal(t, "waiting owner inside final write", entered)
			if mode != "inline" {
				f.detach(t, call, w, true) // must return while the write is still blocked
			}
			unblock()
			switch mode {
			case "before admission":
				wstestutil.WaitSignal(t, "mail attempted", atAdmission)
				f.host.Close()
				f.mail(t, w, "")
			case "already claimed":
				wstestutil.WaitSignal(t, "retirement after admission", retiring)
				f.host.Close()
				mail, err := NewLeadMailbox(f.dir).Drain(f.root, f.key, nil)
				if err != nil || len(mail) != 1 || mail[0].Sender != w.id {
					t.Fatalf("claim: %+v, %v", mail, err)
				}
				var got boardExecuteResult
				start := strings.Index(mail[0].Text, "{")
				if start < 0 || json.Unmarshal([]byte(mail[0].Text[start:]), &got) != nil ||
					got.RequestID != w.request || got.AgentID != "id:"+w.id ||
					got.Status != "completed" || !slices.Equal(got.Results["plan"].IDs, []int{41}) {
					t.Fatalf("unexpected completion: %s", mail[0].Text)
				}
			case "inline":
				got := executeResult(t, call.await(t), false)
				if got.Status != "completed" || got.RequestID != w.request || !slices.Equal(got.Results["plan"].IDs, []int{41}) {
					t.Fatal(got)
				}
				f.host.Close() // orderly close joins the synchronous retirement
			}
			rec := f.bound(t, w)
			if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != wsagent.TurnDone {
				t.Fatal("missing closed turn checkpoint")
			}
			if mode != "inline" && (rec.BoardSidecarAdmissionKey == "" || rec.BoardSidecarRequest != w.request || rec.BoardSidecarInterruption != before.BoardSidecarInterruption ||
				rec.BoardSidecarMark != before.BoardSidecarMark || !rec.BoardSidecarJSON) {
				t.Fatal("waiting checkpoint lost the detached delivery obligation")
			}
			if mode == "already claimed" {
				if ok, err := f.opts.ChildMailStore().HasAdmission(rec.BoardSidecarAdmissionKey); err != nil || !ok {
					t.Fatalf("missing admission witness after claim: %v", err)
				}
			}
			f.restart(t)
			f.awaitSettlement(t, w)
			if after := f.bound(t, w); after.BoardSidecarAdmissionKey != "" || after.BoardSidecarInterruption != "" {
				t.Fatal("settled executor retained a delivery obligation")
			}
			if mode == "before admission" {
				got := f.mail(t, w, "partial")
				item := got.Results["plan"]
				if item.Status != "partial" || !slices.Equal(item.IDs, []int{41}) || !slices.Equal(item.Panels, []string{"p1"}) || !slices.Equal(item.Entries, []string{"e3"}) {
					t.Fatalf("lost committed IDs: %+v", got)
				}
			} else {
				f.mail(t, w, "")
			}
			f.restart(t)
			f.mail(t, w, "")
			if len(f.backend.snapshot()) != 1 || len(w.proc.sent()) != 1 || f.boards.Revision(f.root, f.key) != 0 {
				t.Fatal("recovery replayed executor work or opened the board")
			}
			if _, err := f.server.sessions.readWhiteboard(f.key); err != nil || f.boards.Revision(f.root, f.key) != revision {
				t.Fatalf("board revision changed across restarts: %v", err)
			}
		})
	}
}
