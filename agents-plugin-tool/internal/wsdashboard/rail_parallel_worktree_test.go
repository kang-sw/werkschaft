package wsdashboard

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

type ambientProbeAgentHost struct {
	calls atomic.Int32
}

func (a *ambientProbeAgentHost) Handler() http.Handler               { return http.NotFoundHandler() }
func (a *ambientProbeAgentHost) Start(func(replyID, project string)) {}
func (a *ambientProbeAgentHost) InboxChanged(string)                 {}
func (a *ambientProbeAgentHost) Close()                              {}
func (a *ambientProbeAgentHost) RefreshAmbient()                     { a.calls.Add(1) }

func TestWorktreeParallelModeRouteAndRailRendering(t *testing.T) {
	wsstate.ClearParallelWorktreeModeCache()
	base, root := worktreeRepo(t)
	linked := filepath.Join(base, "repo-linked")
	gitRun(t, root, "worktree", "add", "-q", "-b", "topic/parallel", linked)
	plain := mkDir(t, filepath.Join(base, "plain-folder"))

	probe := &ambientProbeAgentHost{}
	f := startPageFixture(t,
		withWorkspaces(t),
		func(o *DaemonOptions) {
			o.Worktrees = gitWorktreeSource{}
			o.Agents = probe
		},
	)

	// Method / Origin / body checks.
	if code, _ := get(t, f.base+worktreeParallelModeRoute); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET %s = %d, want 405", worktreeParallelModeRoute, code)
	}
	toggleBody := func(path string, enabled bool) string {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"path": path, "enabled": enabled})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, origin := range []string{"", "null", "http://evil.example"} {
		if code, hdr, _ := postJSON(t, f.base+worktreeParallelModeRoute, origin, toggleBody(root, true)); code != http.StatusForbidden {
			t.Fatalf("Origin %q = %d, want 403", origin, code)
		} else {
			assertNoCORS(t, hdr)
		}
	}
	if code, _, _ := postJSON(t, f.base+worktreeParallelModeRoute, f.base, toggleBody("relative", true)); code != http.StatusBadRequest {
		t.Fatalf("relative path = %d, want 400", code)
	}
	if code, _, _ := postJSON(t, f.base+worktreeParallelModeRoute, f.base, toggleBody(filepath.Join(base, "unlisted"), true)); code != http.StatusNotFound {
		t.Fatalf("unknown worktree = %d, want 404", code)
	}

	// Open SSE stream so adding workspaces triggers async worktree listing and renders.
	live := openStream(t, f.base+"/s/livesession/events")

	// Register both Git repo and plain folder workspaces.
	if code, _, body := postJSON(t, f.base+workspaceAddRoute, f.base, pathBody(t, "path", root)); code != http.StatusOK {
		t.Fatalf("add repo = %d %s", code, body)
	}
	waitRegionHolding(t, live, regionRail, `class="rpwt" data-path="`+root+`" aria-pressed="false"`)

	if code, _, body := postJSON(t, f.base+workspaceAddRoute, f.base, pathBody(t, "path", plain)); code != http.StatusOK {
		t.Fatalf("add plain = %d %s", code, body)
	}
	if code, _, body := postJSON(t, f.base+worktreeParallelModeRoute, f.base, toggleBody(plain, true)); code != http.StatusBadRequest {
		t.Fatalf("plain folder toggle = %d %s, want 400", code, body)
	}

	// Verify initial RailView & rendered .wthd HTML (OFF state).
	initialView := f.d.railView(f.d.pages())
	var sawRoot, sawPlain bool
	for _, ws := range initialView.Workspaces {
		if samePath(ws.Path, plain) {
			sawPlain = true
			if len(ws.Worktrees) != 0 {
				t.Fatalf("plain workspace has Worktrees: %+v", ws.Worktrees)
			}
		}
		if samePath(ws.Path, root) {
			sawRoot = true
			for _, wt := range ws.AdmittedWorktrees() {
				if wt.ParallelWorktreeMode {
					t.Fatalf("initial ParallelWorktreeMode = true for %s", wt.Path)
				}
			}
		}
	}
	if !sawRoot || !sawPlain {
		t.Fatalf("workspaces missing: sawRoot=%v sawPlain=%v", sawRoot, sawPlain)
	}
	offHTML := renderNamed(t, "r-rail", initialView)
	if !strings.Contains(offHTML, `class="rpwt" data-path="`+root+`" aria-pressed="false"`) {
		t.Fatalf("rendered OFF .wthd button missing expected attributes: %s", offHTML)
	}

	// Toggle root ON.
	wakeBefore := brokerWakeCount(f.d)
	code, _, raw := postJSON(t, f.base+worktreeParallelModeRoute, f.base, `{"path":"`+root+`","enabled":true}`)
	if code != http.StatusOK {
		t.Fatalf("toggle ON = %d %s", code, raw)
	}
	var resp worktreeParallelModeResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil || !resp.OK || !resp.Enabled {
		t.Fatalf("unexpected toggle ON JSON %q (err=%v)", raw, err)
	}
	if probe.calls.Load() != 1 {
		t.Fatalf("RefreshAmbient calls = %d, want 1", probe.calls.Load())
	}
	if wakeAfter := brokerWakeCount(f.d); wakeAfter <= wakeBefore {
		t.Fatalf("broker did not wake %s on toggle: before=%d after=%d", railListRepoKey, wakeBefore, wakeAfter)
	}
	waitRegionHolding(t, live, regionRail, `class="rpwt on" data-path="`+root+`" aria-pressed="true"`)

	// Per-worktree scope: linked worktree must stay OFF while root is ON.
	onView := f.d.railView(f.d.pages())
	var checkedRoot, checkedLinked bool
	for _, ws := range onView.Workspaces {
		if !samePath(ws.Path, root) {
			continue
		}
		for _, wt := range ws.Worktrees {
			if samePath(wt.Path, root) {
				checkedRoot = true
				if !wt.ParallelWorktreeMode {
					t.Fatalf("root worktree ParallelWorktreeMode = false, want true")
				}
			}
			if samePath(wt.Path, linked) {
				checkedLinked = true
				if wt.ParallelWorktreeMode {
					t.Fatalf("linked worktree ParallelWorktreeMode = true, want false")
				}
			}
		}
	}
	if !checkedRoot || !checkedLinked {
		t.Fatalf("expected both worktrees in ws.Worktrees: checkedRoot=%v checkedLinked=%v", checkedRoot, checkedLinked)
	}

	// Repeated rail renders must not re-read worktree.json from disk.
	beforeReads := wsstate.FileIOCounters()["file_io_read_file"]
	_ = f.d.railView(f.d.pages())
	_ = f.d.railView(f.d.pages())
	if afterReads := wsstate.FileIOCounters()["file_io_read_file"]; afterReads != beforeReads {
		t.Fatalf("repeated railView calls performed %d worktree metadata reads, want 0", afterReads-beforeReads)
	}

	// Toggle root OFF and confirm RefreshAmbient & SSE update.
	code, _, raw = postJSON(t, f.base+worktreeParallelModeRoute, f.base, `{"path":"`+root+`","enabled":false}`)
	if code != http.StatusOK {
		t.Fatalf("toggle OFF = %d %s", code, raw)
	}
	if err := json.Unmarshal([]byte(raw), &resp); err != nil || !resp.OK || resp.Enabled {
		t.Fatalf("unexpected toggle OFF JSON %q (err=%v)", raw, err)
	}
	if probe.calls.Load() != 2 {
		t.Fatalf("RefreshAmbient calls after OFF = %d, want 2", probe.calls.Load())
	}
	waitRegionHolding(t, live, regionRail, `class="rpwt" data-path="`+root+`" aria-pressed="false"`)
}

func brokerWakeCount(d *Daemon) uint64 {
	d.broker.mu.Lock()
	defer d.broker.mu.Unlock()
	return d.broker.changed[railListRepoKey]
}
