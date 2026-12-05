package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

// Both startup orderings must publish the persisted Brain after reconciliation:
// a new drawer receives a snapshot, and an already connected drawer receives
// the active-Brain change as a delta without another refresh or notification.
func TestCompanionRemoteStartupReattachDirectory(t *testing.T) {
	for _, reattachFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("reattach_first=%v", reattachFirst), func(t *testing.T) {
			f := newCompanionFixture(t, "rules")
			brain, err := f.rt.EnsureBrainSession(f.daemon)
			if err != nil {
				t.Fatal(err)
			}
			store, err := wsremote.Open(f.dir, wsremote.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if err := store.SetBinding(brain.ReplyID, wsremote.RemoteBound); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			f.rt.Close()
			f.daemon.Close()

			// Reconstruct runner, index and runtime from disk: no active-Brain identity
			// or in-memory binding from the first daemon is carried into startup.
			keys := mcp.NewAgentKeyStore()
			regs := wsagent.BuiltinBackendRegistrations()
			for name, reg := range regs {
				reg.Backend = wsagent.WrapDurableBackend(f.backend)
				reg.ProcessKind = wsagent.ProcessDurable
				regs[name] = reg
			}
			agents := wsagent.NewRunner(wsagent.Options{Dir: f.dir, Backends: regs, Keys: keys, LeadKeys: keys})
			d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
				Dir: f.dir, Port: 0, Version: version, Log: io.Discard, Agents: agents,
				Sessions: mcp.NewDashboardSessionSource(nil),
				Config:   &wsdashboard.ConfigBackend{LoadCompanion: func() (wsdashboard.CompanionConfig, error) { return *f.configSource.Load(), nil }},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			rec, ok := agents.AgentRecord(brain.ReplyID)
			if !ok || rec.CompanionRole != mcp.CompanionRoleWork || rec.ClosedAt != "" || rec.HandedOffAt != "" {
				t.Fatalf("persisted open Brain lost: %+v known=%v", rec, ok)
			}
			rt := newCompanionRuntime(f.dir, f.root, agents, func() *wsdashboard.Daemon { return d }, io.Discard)
			t.Cleanup(rt.Close)
			mail := newRemoteMailbox(io.Discard)
			wsmailbox.EnablePersistent()
			t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
			if err := mail.open(f.dir, d, agents); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = mail.close() })
			assertRemoteBinding(t, mail.store.Load(), brain.ReplyID, wsremote.RemoteBound)
			remote := newRemoteBridge(io.Discard)
			if err := remote.open(f.dir, d, mail); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = remote.close() })
			if d.CompanionBrainReplyID() != "" {
				t.Fatal("Brain identity survived in memory")
			}

			reattach := func() {
				t.Helper()
				rt.workLaunchMu.Lock()
				id, key := rt.reattachWorkLocked(d)
				rt.workLaunchMu.Unlock()
				if id != brain.ReplyID || key != rec.WSKey || d.CompanionBrainReplyID() != brain.ReplyID {
					t.Fatalf("reattach id=%s key=%s active=%s", id, key, d.CompanionBrainReplyID())
				}
			}
			if reattachFirst {
				reattach()
			}
			started := make(chan struct{})
			stop := startRemoteMailAfterRefresh(context.Background(), d.InitialRefreshDone(), mail.reconcile, func(ctx context.Context) error {
				err := remote.start(ctx)
				if err != nil {
					t.Error(err)
				}
				close(started)
				return err
			}, io.Discard)
			t.Cleanup(stop)
			wstestutil.WaitSignal(t, "real bridge started after mailbox reconciliation", started)
			if !mail.ready.Load() {
				t.Fatal("mailbox not reconciled")
			}

			base := fmt.Sprintf("http://127.0.0.1:%d", d.Endpoint().Port)
			req, _ := http.NewRequest(http.MethodPost, base+"/auth/cookie", nil)
			req.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var cookie struct{ Name, Value string }
			err = json.NewDecoder(resp.Body).Decode(&cookie)
			resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("cookie: %d %v", resp.StatusCode, err)
			}
			cfg, err := websocket.NewConfig(fmt.Sprintf("ws://127.0.0.1:%d/api/remote/local/ws", d.Endpoint().Port), base)
			if err != nil {
				t.Fatal(err)
			}
			cfg.Header.Set("Cookie", (&http.Cookie{Name: cookie.Name, Value: cookie.Value}).String())
			ws, err := websocket.DialConfig(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			// The bounded read waits on bridge publication, never elapsed settling time.
			deadline := wstestutil.Deadline(t, 5*time.Second)
			if err := ws.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			receive := func() struct {
				Type    string                           `json:"type"`
				Entries []wsremote.SessionDirectoryEntry `json:"entries"`
				Upsert  []wsremote.SessionDirectoryEntry `json:"upsert"`
			} {
				t.Helper()
				var frame struct {
					Type    string                           `json:"type"`
					Entries []wsremote.SessionDirectoryEntry `json:"entries"`
					Upsert  []wsremote.SessionDirectoryEntry `json:"upsert"`
				}
				if err := websocket.JSON.Receive(ws, &frame); err != nil {
					t.Fatal(err)
				}
				return frame
			}
			snapshot := receive()
			if snapshot.Type != "directory_snapshot" {
				t.Fatalf("first publication=%+v", snapshot)
			}
			entries := snapshot.Entries
			if !reattachFirst {
				for _, entry := range entries {
					if entry.SessionReplyID == brain.ReplyID {
						t.Fatal("inactive Brain published before reattach")
					}
				}
				// Receipt of the initial snapshot establishes a connected subscriber
				// before reattach; the only subsequent stimulus is the real setter.
				reattach()
				for {
					frame := receive()
					if frame.Type == "directory_delta" {
						entries = frame.Upsert
						break
					}
				}
			}
			for _, entry := range entries {
				if entry.SessionReplyID == brain.ReplyID {
					if entry.SessionLabel != "Companion Brain" {
						t.Fatalf("Brain label=%q", entry.SessionLabel)
					}
					if entry.BindingMode != wsremote.RemoteBound {
						t.Fatalf("published Brain binding=%s", entry.BindingMode)
					}
					return
				}
			}
			t.Fatalf("reconciled directory publication omitted Brain %s: %+v", brain.ReplyID, entries)
		})
	}
}
