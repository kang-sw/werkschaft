package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// idleReleaseReader models the runner capability. Runner regressions exercise
// the real atomic close; this fixture observes dispatch/holder/exec ordering.
type idleReleaseReader struct {
	fakeWorktreeChildren
	owner string
	fail  bool
	calls int
}

func (f *idleReleaseReader) CloseIdleWorktreeChildren(ctx context.Context, target, key string) error {
	f.calls++
	children := f.ActiveChildrenInWorktree(target)
	for _, c := range children {
		if key != f.owner || (c.State != wsagent.AgentIdle && c.State != wsagent.AgentWaiting) || f.fail {
			return fmt.Errorf("refused %s", c.Address)
		}
	}
	for i := range children {
		children[i].State = wsagent.AgentClosed
	}
	f.set(target, children...)
	return nil
}

func TestWorktreeReleaseSubleadIdleCapability(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"idle", "waiting", "running", "foreign_idle", "foreign_waiting", "force", "close_failure", "active_exec"} {
		t.Run(mode, func(t *testing.T) {
			s, base, root, _ := releaseGuardServer(t)
			entry, _ := s.sessions.lookup(root)
			sub, err := s.sessions.mint(entry.root, roleLead, root)
			if err != nil {
				t.Fatal(err)
			}
			acq := acquireForTest(t, s, 1, sub, base, "impl/test/idle-capability")
			draft := writeDraft(t, acq.Path)
			f := &idleReleaseReader{owner: sub, fail: mode == "close_failure"}
			state := wsagent.AgentIdle
			if mode == "waiting" || mode == "foreign_waiting" {
				state = wsagent.AgentWaiting
			}
			if mode == "running" {
				state = wsagent.AgentRunning
			}
			if mode == "foreign_idle" || mode == "foreign_waiting" {
				f.owner = root
			}
			f.set(acq.Path, wsagent.BoundWorktreeChild{Address: "id:quietchild", State: state, Cwd: acq.Path})
			s.worktreeChildren = f
			if mode == "active_exec" {
				// Exercise the reservation's exec guard before its mutating callback.
				caller := &worktreeReleaseCaller{LeadKey: sub, IsAncestor: s.sessions.isAncestor,
					CheckExecJobs: func(string) error { return fmt.Errorf("active exec") },
					CheckChildren: func(ctx context.Context, target string) error {
						return s.closeOwnedIdleWorktreeChildren(ctx, target, sub)
					}}
				_, _, unlock, err := reserveWorktreeRelease(context.Background(), s.gitRunner(), acq.Path, acq.Pool, caller)
				if unlock != nil {
					unlock()
				}
				if err == nil || f.calls != 0 {
					t.Fatalf("exec admission err=%v close calls=%d", err, f.calls)
				}
				return
			}
			rel := callToolOnce(t, s, 2, "worktree.release", map[string]any{"session_key": sub, "path": acq.Path, "force": mode == "force"})
			success := mode == "idle" || mode == "waiting"
			if toolIsError(t, rel) == success {
				t.Fatalf("success=%v response=%s", success, rel)
			}
			children := f.ActiveChildrenInWorktree(acq.Path)
			if success {
				if children[0].State != wsagent.AgentClosed {
					t.Fatal("occupant not closed")
				}
				if _, err := os.Stat(draft); !os.IsNotExist(err) {
					t.Fatalf("draft survived: %v", err)
				}
			} else {
				if children[0].State == wsagent.AgentClosed {
					t.Fatal("refusal closed occupant")
				}
				if _, err := os.Stat(draft); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestWorktreeReleaseOldDaemonIgnoresIdleClose(t *testing.T) {
	t.Parallel()

	for _, ack := range []string{"omitted", "false"} {
		t.Run(ack, func(t *testing.T) {
			target := t.TempDir()
			child := wsagent.BoundWorktreeChild{Address: "id:oldwaiting", State: wsagent.AgentWaiting, Cwd: target}
			var requested atomic.Bool
			daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Close bool `json:"close_owned_idle"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				if body.Close {
					requested.Store(true)
				}
				answer := map[string]any{"children": []wsagent.BoundWorktreeChild{child}}
				if ack == "false" {
					answer["closed_idle"] = false
				}
				_ = json.NewEncoder(w).Encode(answer)
			}))
			defer daemon.Close()
			s := NewServerWithOptions(ServerOptions{Root: target, Version: "test", Env: []string{wsagent.EnvPiToken + "=fixture", wsagent.EnvPiEndpoint + "=" + daemon.URL}})
			defer s.Close()
			err := s.closeOwnedIdleWorktreeChildren(context.Background(), target, "caller")
			if err == nil || !strings.Contains(err.Error(), child.Address) || !requested.Load() {
				t.Fatalf("missing safe refusal: %v", err)
			}
			occ, err := s.worktreeOccupancy(context.Background(), target)
			if err != nil || len(occ.Children) != 1 || occ.Children[0].State != wsagent.AgentWaiting {
				t.Fatalf("old daemon occupant changed: %+v %v", occ, err)
			}
		})
	}
}

func TestWorktreeReleaseExecFenceBeforeIdleClose(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"busy", "cleanup"} {
		t.Run(mode, func(t *testing.T) {
			s, base, key, _ := releaseGuardServer(t)
			acq := acquireForTest(t, s, 1, key, base, "impl/test/fence-before-close")
			draft := writeDraft(t, acq.Path)
			f := &idleReleaseReader{owner: key, fail: true}
			f.set(acq.Path, wsagent.BoundWorktreeChild{Address: "id:idle", State: wsagent.AgentIdle})
			fenced, unfenced := false, false
			caller := &worktreeReleaseCaller{LeadKey: key,
				CheckExecJobs: func(string) error { return nil },
				FenceExec: func(string) (func(), error) {
					if mode == "busy" {
						return nil, fmt.Errorf("active exec job")
					}
					fenced = true
					return func() { unfenced = true }, nil
				},
				CheckChildren: func(ctx context.Context, target string) error {
					if !fenced {
						t.Error("close preceded exec fence")
					}
					return f.CloseIdleWorktreeChildren(ctx, target, key)
				},
			}
			_, _, unlock, err := reserveWorktreeRelease(context.Background(), s.gitRunner(), acq.Path, acq.Pool, caller)
			if unlock != nil {
				unlock()
			}
			if err == nil {
				t.Fatal("expected admission/close failure")
			}
			if mode == "busy" && f.calls != 0 {
				t.Fatal("busy exec mutated children")
			}
			if mode == "cleanup" && (!unfenced || f.calls != 1) {
				t.Fatalf("fence not released after close error: %v calls=%d", unfenced, f.calls)
			}
			if f.ActiveChildrenInWorktree(acq.Path)[0].State != wsagent.AgentIdle {
				t.Fatal("child closed")
			}
			if _, err := os.Stat(draft); err != nil {
				t.Fatal(err)
			}
		})
	}
}
