package wsdashboard

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type staticAgentSessionMeta map[string]AgentSessionMeta

func (m staticAgentSessionMeta) SessionMeta(replyID string) (AgentSessionMeta, bool) {
	meta, ok := m[replyID]
	return meta, ok
}

func TestRailRowReviveSuppressedWhenRetired(t *testing.T) {
	now := time.Now()
	ended := now.Add(-72 * time.Hour)
	base := func() railInput {
		in := railInput{
			Session:   railSession("movedsrc", "/w/repo", ended.Add(-time.Hour), ended),
			Repo:      "/w/repo",
			CanRevive: true,
			Harnesses: testHarnessTraits(),
		}
		in.Session.Resumable = true
		return in
	}

	cases := []struct {
		name           string
		edit           func(*railInput)
		wantRevive     string
		wantBlocked    string
		wantRowRetired bool
	}{
		{
			name: "closed hosted retired via authoritative AgentSessionMeta overlay",
			edit: func(in *railInput) {
				in.Session.Hosted = true
				in.Session.RetiredNonRecoverable = false // simulates old writer dropping registration flag
				in.AgentMeta = staticAgentSessionMeta{
					"movedsrc": {Closed: true, Hosted: true, RetiredNonRecoverable: true, RedirectTo: "moveddst"},
				}
			},
			wantRevive:     "",
			wantBlocked:    "",
			wantRowRetired: true,
		},
		{
			name: "closed hosted retired via Registration flag without AgentMeta",
			edit: func(in *railInput) {
				in.Session.Hosted = true
				in.Session.RetiredNonRecoverable = true
				in.Session.RedirectTo = "moveddst"
			},
			wantRevive:     "",
			wantBlocked:    "",
			wantRowRetired: true,
		},
		{
			name: "terminal ended session retired via AgentSessionMeta overlay",
			edit: func(in *railInput) {
				in.AgentMeta = staticAgentSessionMeta{
					"movedsrc": {Closed: true, RetiredNonRecoverable: true, RedirectTo: "moveddst"},
				}
			},
			wantRevive:     "",
			wantBlocked:    "",
			wantRowRetired: true,
		},
		{
			name: "retired threaded directly on railInput",
			edit: func(in *railInput) {
				in.Session.Hosted = true
				in.Retired = true
			},
			wantRevive:     "",
			wantBlocked:    "",
			wantRowRetired: true,
		},
		{
			name: "non-retired closed hosted still offers reopen",
			edit: func(in *railInput) {
				in.Session.Hosted = true
				in.AgentMeta = staticAgentSessionMeta{
					"movedsrc": {Closed: true, Hosted: true},
				}
			},
			wantRevive:     ReviveReopen,
			wantBlocked:    "",
			wantRowRetired: false,
		},
		{
			name: "non-retired terminal still offers takeover",
			edit: func(in *railInput) {
				in.AgentMeta = staticAgentSessionMeta{}
			},
			wantRevive:     ReviveTakeover,
			wantBlocked:    "",
			wantRowRetired: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			tc.edit(&in)
			revive, blocked := railRevive(in)
			if revive != tc.wantRevive || blocked != tc.wantBlocked {
				t.Fatalf("railRevive = (%q, %q), want (%q, %q)", revive, blocked, tc.wantRevive, tc.wantBlocked)
			}
			row := railRow(in, in.Session.Registration.Live(now), now)
			if row.Revive != tc.wantRevive || row.ReviveBlocked != tc.wantBlocked || row.Retired != tc.wantRowRetired {
				t.Fatalf("railRow = Revive=%q Blocked=%q Retired=%v, want (%q, %q, %v)",
					row.Revive, row.ReviveBlocked, row.Retired, tc.wantRevive, tc.wantBlocked, tc.wantRowRetired)
			}
		})
	}
}

func openImportedDashboardMeta(t *testing.T, dir string) *wsmeta.Store {
	t.Helper()
	store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("wsmeta.Open: %v", err)
	}
	wstestutil.CloseBeforeTempDir(t, store.Close)
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatalf("wsmeta.Cutover: %v", err)
	}
	return store
}

func TestSessionRedirectsSurvivePruneAndWorktreePurge(t *testing.T) {
	ctx := context.Background()
	recordJSON := func(t *testing.T, id, key, root string) []byte {
		t.Helper()
		data, err := json.Marshal(map[string]any{
			"schema_version": 1, "reply_id": id, "ws_session_key": key, "root": root,
		})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	t.Run("PruneRegistrationsFor", func(t *testing.T) {
		dir := t.TempDir()
		store := openImportedDashboardMeta(t, dir)
		project := t.TempDir()
		reg := register(t, dir, "prunesrc", project, testNow.Add(-2*RegistryRetention))

		recJSON := recordJSON(t, reg.ReplyID, "k1", project)
		if err := store.PutRecord(ctx, reg.ReplyID, "gen1", recJSON); err != nil {
			t.Fatal(err)
		}
		if err := store.SetLabel(ctx, reg.ReplyID, "moved-session"); err != nil {
			t.Fatal(err)
		}
		want := wsmeta.SessionRedirect{
			SourceReplyID: reg.ReplyID,
			TargetReplyID: "prunedst",
			RetiredAt:     testNow.Add(-2 * RegistryRetention).UnixMilli(),
			Reason:        wsmeta.SessionRedirectMove,
		}
		if err := store.PutSessionRedirect(ctx, want); err != nil {
			t.Fatal(err)
		}

		x := registrationIndex(t, dir)
		x.Refresh()
		d := &Daemon{dir: dir, index: x, meta: store, log: io.Discard}
		if n, handled := d.PruneRegistrationsFor(dir, testNow, RegistryRetention); !handled || n != 1 {
			t.Fatalf("PruneRegistrationsFor = (%d, %v), want (1, true)", n, handled)
		}

		if _, err := os.Stat(SessionDir(dir, reg.ReplyID)); !os.IsNotExist(err) {
			t.Fatalf("pruned session directory still exists: err=%v", err)
		}
		if _, found, err := store.Record(ctx, reg.ReplyID); err != nil || found {
			t.Fatalf("expected DeleteSession to remove agent_records row: found=%v err=%v", found, err)
		}
		rows, err := store.SessionRedirects(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0] != want {
			t.Fatalf("after PruneRegistrationsFor: SessionRedirects = %+v, want [%+v]", rows, want)
		}
	})

	t.Run("purgeWorktreeSessions", func(t *testing.T) {
		dir := t.TempDir()
		store := openImportedDashboardMeta(t, dir)
		worktree := t.TempDir()
		reg := register(t, dir, "purgesrc", worktree, testNow.Add(-2*time.Hour))

		recJSON := recordJSON(t, reg.ReplyID, "k2", worktree)
		if err := store.PutRecord(ctx, reg.ReplyID, "gen1", recJSON); err != nil {
			t.Fatal(err)
		}
		want := wsmeta.SessionRedirect{
			SourceReplyID: reg.ReplyID,
			TargetReplyID: "purgedst",
			RetiredAt:     testNow.Add(-2 * time.Hour).UnixMilli(),
			Reason:        wsmeta.SessionRedirectMove,
		}
		if err := store.PutSessionRedirect(ctx, want); err != nil {
			t.Fatal(err)
		}

		x := registrationIndex(t, dir)
		x.Refresh()
		d := &Daemon{dir: dir, index: x, meta: store, log: io.Discard}
		before := map[string]bool{reg.ReplyID: true}
		d.purgeWorktreeSessions(worktree, worktree, before, testNow)

		if _, err := os.Stat(SessionDir(dir, reg.ReplyID)); !os.IsNotExist(err) {
			t.Fatalf("purged session directory still exists: err=%v", err)
		}
		if _, found, err := store.Record(ctx, reg.ReplyID); err != nil || found {
			t.Fatalf("expected DeleteSession to remove agent_records row: found=%v err=%v", found, err)
		}
		rows, err := store.SessionRedirects(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0] != want {
			t.Fatalf("after purgeWorktreeSessions: SessionRedirects = %+v, want [%+v]", rows, want)
		}
	})
}
