package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// The existing transport binary relays private local pipes to the real worker.
// No SSH executable, daemon, credentials, or remote host participates.
func TestPostFetchControllerSyncRunFetch(t *testing.T) {
	for _, tc := range []struct {
		name, sync, fetch, preserve string
		policy                      *wslockremote.DiskGuard
		bare, forged, badDest       bool
		ack                         bool
		code                        int
	}{
		{name: "omitted", sync: "tree", fetch: "tree/result", ack: true},
		{name: "false", sync: "tree", fetch: "tree/result", policy: &wslockremote.DiskGuard{}, ack: true},
		{name: "opt_in", sync: "tree", fetch: "tree/result", policy: &wslockremote.DiskGuard{PostFetchCleanup: true}, ack: true},
		{name: "full_root", sync: ".", fetch: "tree/result", policy: &wslockremote.DiskGuard{PostFetchCleanup: true}, ack: true},
		{name: "full_root_reused", sync: ".", fetch: "tree/result", policy: &wslockremote.DiskGuard{PostFetchCleanup: true}, ack: true},
		{name: "payload_failure_retrieved", sync: ".", fetch: "tree/result", policy: &wslockremote.DiskGuard{PostFetchCleanup: true}, ack: true, code: 23},
		{name: "old_finish", sync: "tree", fetch: "tree/result", policy: &wslockremote.DiskGuard{PostFetchCleanup: true}, bare: true, ack: true, preserve: "acknowledgement"},
		{name: "typed_missing_forged_finish", sync: "tree", fetch: "missing", policy: &wslockremote.DiskGuard{PostFetchCleanup: true}, forged: true, preserve: "missing"},
		{name: "partial", sync: "tree", fetch: "tree/result,missing", policy: &wslockremote.DiskGuard{PostFetchCleanup: true}, preserve: "missing"},
		{name: "absent", sync: "tree", policy: &wslockremote.DiskGuard{PostFetchCleanup: true}, preserve: "no declared fetch"},
		{name: "failed", sync: "tree", fetch: "tree/result", policy: &wslockremote.DiskGuard{PostFetchCleanup: true}, badDest: true, preserve: "acknowledgement"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newControllerFixture(t)
			if tc.policy != nil {
				diskGuardStorePolicy(t, tc.policy)
			}
			controllerPut(t, filepath.Join(f.work, "tree", "input"), "sync input")
			opts := f.opts
			if tc.name == "full_root_reused" {
				work := filepath.Join(f.remote, "Projects", "my-project", wslockremote.WorktreeKey(f.work)+"__heavy")
				controllerPut(t, filepath.Join(work, "stale"), "prior workspace")
			}
			opts.Payload = []string{f.self, "remote-fixture", "normal", strconv.Itoa(tc.code)}
			opts.Remote.Sync = []string{tc.sync}
			if tc.fetch != "" {
				opts.Remote.Fetch = strings.Split(tc.fetch, ",")
			}
			if tc.badDest {
				controllerPut(t, filepath.Join(f.work, "blocked"), "file")
				opts.Remote.FetchDest = "blocked/child"
			}
			var finishes []wslockremote.Control
			a := f.start(t, opts, lockRemoteControllerDeps{
				LookRsync: func() string { return "" },
				SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
					if m.Type == wslockremote.ControlFinish {
						finishes = append(finishes, m)
						if tc.bare {
							m.FetchSucceeded = false
						}
						if tc.forged {
							m.FetchSucceeded = true
						}
					}
					return c.SendControl(m)
				},
			})
			a.wait(t, tc.code)
			outcome, status, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, tc.code)
			wantState := wslock.FetchOK
			if tc.fetch == "" {
				wantState = wslock.FetchSkipped
			}
			if tc.badDest {
				wantState = wslock.FetchFailed
			}
			if strings.Contains(tc.fetch, "missing") {
				wantState = wslock.FetchPartial
			}
			if !ok || outcome != wslock.OutcomeFromExit(tc.code) || status == nil || status.State != wantState {
				t.Fatalf("outcome=%s status=%+v parsed=%v want fetch=%s", outcome, status, ok, wantState)
			}
			if len(finishes) != 1 || finishes[0].FetchSucceeded != tc.ack {
				t.Fatalf("finish=%+v want ack=%v", finishes, tc.ack)
			}
			work := filepath.Join(f.remote, "Projects", "my-project", wslockremote.WorktreeKey(f.work)+"__heavy")
			cleanup := tc.policy != nil && tc.policy.PostFetchCleanup && tc.preserve == ""
			pruneExists(t, work, !cleanup)
			diagnostic := a.stderr.String()
			if tc.preserve != "" {
				if !strings.Contains(diagnostic, "post-fetch cleanup preserved workspace") || !strings.Contains(diagnostic, tc.preserve) {
					t.Fatalf("preservation diagnostic=%s", diagnostic)
				}
			} else if strings.Contains(diagnostic, "post-fetch cleanup preserved workspace") {
				t.Fatalf("unexpected preservation: %s", diagnostic)
			}
			if tc.ack && !tc.badDest {
				body, err := os.ReadFile(filepath.Join(f.work, "tree", "result"))
				if err != nil || string(body) != "artifact" {
					t.Fatalf("retrieved=%q err=%v", body, err)
				}
			}
			remoteEmpty(t, f.root, "heavy", opts.Domain)
		})
	}
}
