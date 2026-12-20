//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// companionSMMemoryTestScript encodes every memory observation as a distinct
// expression so the browser scenario can pin refresh/first-update/expiry
// behaviour without reaching into the sandboxed Worker:
//
// State markers persist for a bounded tick window so the browser poller
// cannot miss a single-tick observation at low frame rates; "startled" is
// held only when tick 1 itself carried the snapshot, keeping the
// first-update proof strict.
//
//   - annoyed:  first tick of a (re)loaded Worker saw no ctx.memory (it then
//     writes the custom-TTL snapshot);
//   - happy:    a later tick read the snapshot back from host RAM/bootstrap;
//   - startled: the very first tick after a reload already had ctx.memory
//     (bootstrap seeded the host before loadConductor);
//   - cry:      the custom snapshot expired at its original deadline and a
//     short-lived replacement was written;
//   - wink:     the replacement is visible in host RAM;
//   - focused:  the replacement expired while its mirror was still delayed;
//   - merong:   a snapshot with unexpected content arrived (never expected).
const companionSMMemoryTestScript = `let ticks = 0;
let stage = 0;
let wrote = false;
let seenPresent = false;
let holdLeft = 0;
let holdExpression = "";
function state(expression, seq) {
  return { base: { clip: "idle", loop: true, seq }, expression };
}
function held(expression, seq, count = 40) {
  holdExpression = expression;
  holdLeft = count;
  return state(expression, seq);
}
export function update(dtMs, events, ctx) {
  ticks++;
  const m = ctx.memory;
  if (stage === 0) {
    if (!m) {
      if (seenPresent) {
        stage = 1;
        ctx.setMemory?.({ schema: 1, value: { phase: "delayed", n: 2 }, ttlMs: 20000 });
        // Short hold: the wink read-back must be observable within a few
        // ticks while this generation's mirror is held in flight at the
        // route gate, without waiting out a long tick window.
        return held("cry", 101, 10);
      }
      if (!wrote) {
        wrote = true;
        ctx.setMemory?.({ schema: 1, value: { phase: "custom", n: 1 }, ttlMs: 600000 });
        return held("annoyed", 100);
      }
      return state("annoyed", 100);
    }
    if (m.value?.phase !== "custom" || m.value?.n !== 1) return state("merong", 102);
    seenPresent = true;
    if (ticks === 1) return held("startled", 103);
    if (holdLeft > 0 && (holdExpression === "annoyed" || holdExpression === "startled")) { holdLeft--; return state(holdExpression, holdExpression === "annoyed" ? 100 : 103); }
    return state("happy", 103);
  }
  if (stage === 1) {
    if (!m) { stage = 2; return state("focused", 104); }
    if (m.value?.phase !== "delayed" || m.value?.n !== 2) return state("merong", 102);
    if (holdLeft > 0 && holdExpression === "cry") { holdLeft--; return state("cry", 101); }
    return state("wink", 105);
  }
  return state(m ? "merong" : "focused", 104);
}
`

// TestCompanionStateMachineMemoryBrowser drives the live stage through the
// ephemeral-memory lifecycle against the real generated bridge, dashboard
// bundle and daemon RAM route: host-RAM read-back, mirror round-trip with the
// original custom deadline, near-expiry refresh with a synchronous
// first-update read, expiry at the original deadline, a delayed mirror that
// must not revive expired data, a simulated older daemon (route 404) running
// host-RAM-only, and Rig Studio simulator isolation for a guarded setter.
// Sandbox probe/CSP assertions stay with the separate sandbox browser tests.
func TestCompanionStateMachineMemoryBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	wstestutil.RequirePlaywright(t)
	wsdevassets.Revert()
	if name, _ := companionStateMachineAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing companion state-machine memory")
		}
		t.Skip("frontend build has not run")
	}
	if name, _ := companionRigStudioAuthorAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the Rig Studio simulator")
		}
		t.Skip("frontend build has not run")
	}
	fx := startCompanionVrmBrowserFixture(t, "sm-memory", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "sm-memory-vrm1"
		c.Preset = ""
	})
	// Align the daemon's memory clock with the browser clock BEFORE any
	// browser request: the daemon route rejects future savedAtMs and expired
	// writes against smMemoryNow, so it must read the same fake epoch the
	// page is frozen at. The Node scenario advances both clocks together
	// through the loopback control server below (advanceClock).
	var smNow atomic.Int64
	smNow.Store(time.Now().UnixMilli())
	fx.d.smMemoryNow = func() time.Time { return time.UnixMilli(smNow.Load()) }
	clockCtl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/advance" {
			http.NotFound(w, r)
			return
		}
		add, err := strconv.ParseInt(r.URL.Query().Get("addMs"), 10, 64)
		if err != nil || add <= 0 {
			http.Error(w, "invalid addMs", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int64{"nowMs": smNow.Add(add)})
	}))
	t.Cleanup(clockCtl.Close)
	fx.d.SetCompanionStudioSession(func(id, root string) (CompanionStudioSession, error) {
		return CompanionStudioSession{ReplyID: companionSMStudioReplyID, SessionKey: "browser-sm-memory-" + id}, nil
	})
	dir := filepath.Join(fx.packs, fx.vrm1ID)
	if err := os.WriteFile(filepath.Join(dir, companionStateMachineFile), []byte(companionSMMemoryTestScript), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{
		"schema": "ws-companion-vrm/v1", "id": fx.vrm1ID, "name": "Memory Fixture", "model": "model.vrm",
		"stateMachine": companionStateMachineFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/companion-state-machine-memory.browser.cjs", fx.base, fx.vrm1ID, clockCtl.URL, strconv.FormatInt(smNow.Load(), 10))
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("companion state-machine memory browser verification: %v", err)
	}
}
