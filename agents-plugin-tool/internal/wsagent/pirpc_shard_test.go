package wsagent

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func (f *piTestRig) checkRoute(r Record, want int) {
	f.t.Helper()
	ctx, cancel := wstestutil.WaitContext(f.t)
	defer cancel()
	code, reply := piTestMCP(ctx, r.MCPURL, r.MCPToken)
	if code != want || want == http.StatusOK && reply != r.ReplyID {
		f.t.Fatalf("Pi MCP for %s returned HTTP %d (bound=%t), want HTTP %d", r.ReplyID, code, reply == r.ReplyID, want)
	}
}

func (f *piTestRig) checkLaunch(r Record, mode string) {
	f.t.Helper()
	spawn, _ := f.hub.capture(r.HolderID)
	f.hub.mu.Lock()
	first := f.hub.first[r.HolderID]
	f.hub.mu.Unlock()
	if !slices.Equal(spawn.Argv, []string{f.runtime.BinaryPath, f.runtime.EntryPath, mode}) || len(spawn.Input) != 0 || spawn.InputEOF ||
		spawn.Env["PI_CODING_AGENT_DIR"] != filepath.Join(f.home, ".pi", "agent") ||
		spawn.Env["PI_SKIP_VERSION_CHECK"] != "1" || spawn.Env["PI_TELEMETRY"] != "0" ||
		!filepath.IsAbs(spawn.Cwd) || (mode == "--stdio") != (spawn.Cwd == r.workDir()) {
		f.t.Fatalf("invalid %s host launch for %s", mode, r.ReplyID)
	}
	if first.next != "get_state" || first.cwd != r.workDir() ||
		first.dir != filepath.Join(wsdashboard.SessionDir(f.dir, r.ReplyID), "pi-sessions") ||
		first.auth != piFixtureAuth(r.MCPURL, r.MCPToken) || r.MCPHolder != r.HolderID || r.MCPURL == "" || r.MCPEnv["WS_MCP_PROJECT_ROOT"] != r.Root {
		f.t.Fatalf("Pi open, get_state or private recovery binding mismatch for %s", r.ReplyID)
	}
	f.checkRoute(r, http.StatusOK)
}

func (f *piTestRig) checkPrivacy(records ...Record) {
	f.t.Helper()
	ctx, cancel := wstestutil.WaitContext(f.t)
	defer cancel()
	check := func(label string, v any) {
		data, err := json.Marshal(v)
		if err != nil {
			f.t.Fatal(err)
		}
		for _, r := range records {
			if bytes.Contains(data, []byte(r.MCPToken)) || bytes.Contains(data, []byte(r.MCPURL)) {
				f.t.Fatalf("private Pi credentials leaked into %s", label)
			}
		}
	}
	check("daemon log", f.log.String())
	check("holder listing", f.hub.List())
	for _, r := range records {
		spawn, out := f.hub.capture(r.HolderID)
		check("launch", spawn)
		check("holder output", out)
		check("dashboard state", f.state(r.ReplyID))
		rec, ok, err := f.runner.meta.Record(ctx, r.ReplyID)
		if err != nil || !ok {
			f.t.Fatalf("missing SQLite recovery record for %s: %v", r.ReplyID, err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(rec.JSON, &fields); err != nil {
			f.t.Fatal(err)
		}
		delete(fields, "mcp_token_secret")
		delete(fields, "mcp_url")
		check("other recovery fields", fields)
		wstestutil.Wait(f.t, "Pi audit for "+r.ReplyID, func() (bool, string) {
			page, err := f.daemon.AuditStore().ReadPage(ctx, r.ReplyID, wsauditstore.EventReadQuery{})
			if err != nil {
				f.t.Fatal(err)
			}
			check("audit", page.Events)
			return len(page.Events) > 0, "no events"
		})
	}
}

func TestPiRPCShardSharedAndDedicatedIsolation(t *testing.T) {
	f := newPiTestRig(t)
	a := f.begin("standard-a")
	b := f.begin("custom-a")
	w := f.begin("worker")
	c := f.begin("standard-b")
	d := f.begin("custom-b")
	if a.HostPID != w.HostPID || a.HostPID != c.HostPID || b.HostPID == a.HostPID || d.HostPID == a.HostPID || b.HostPID == d.HostPID {
		t.Fatal("two standard leads and worker must share one PID alongside two dedicated PIDs")
	}
	seenTokens, seenHolders := map[string]bool{}, map[string]bool{}
	records := []Record{a, b, w, c, d}
	for _, r := range records {
		if seenTokens[r.MCPToken] || seenHolders[r.HolderID] {
			t.Fatal("Pi conversations shared a bearer or holder")
		}
		seenTokens[r.MCPToken], seenHolders[r.HolderID] = true, true
		mode := "--mux"
		if r.HostPID != a.HostPID {
			mode = "--stdio"
		}
		f.checkLaunch(r, mode)
	}
	f.checkPrivacy(records...)
	port := f.detach()
	f.checkFiles(records)
	f.boot(port, records...)
	for _, r := range records {
		f.replay(r)
		f.checkRoute(r, http.StatusOK)
	}
	// New admissions cannot join a foreign generation, even if all of
	// its virtual children reattached successfully.
	fresh := f.begin("new-lead")
	if fresh.HostPID == a.HostPID {
		t.Fatal("replacement reused a foreign Pi shard")
	}
	f.finish(a)
	f.revoke(a)
	for _, r := range []Record{w, b, c, d, fresh} {
		f.checkRoute(r, http.StatusOK)
		f.finish(r)
	}
	f.checkPrivacy(w, b, c, d, fresh)
}

// Check the files after the dashboard has flushed. The private SQLite
// fields are checked separately through Store.Record above.
func (f *piTestRig) checkFiles(records []Record) {
	f.t.Helper()
	db := filepath.Join(f.dir, wsmeta.DBName)
	for _, root := range []string{f.home, f.dir} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if path == filepath.Join(f.home, "runtimes") {
				return filepath.SkipDir
			}
			if !d.Type().IsRegular() || path == db || path == db+"-shm" || path == db+"-wal" {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, r := range records {
				if bytes.Contains(data, []byte(r.MCPToken)) || bytes.Contains(data, []byte(r.MCPURL)) {
					f.t.Fatalf("private Pi credentials leaked into %s", path)
				}
			}
			return nil
		})
		if err != nil {
			f.t.Fatal(err)
		}
	}
}

func TestPiRPCShardGenerationRetryWithoutAgy(t *testing.T) {
	f := newPiTestRig(t)
	resolver := wsconfig.NewResolver(f.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyACPMultiplexer, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	old := f.begin("worker")
	// Inject sign-in between sampling the key and reservation. Only the
	// first pre-admission rejection is synthetic. Drain, retry and spawn
	// use the real runner and holder hub.
	f.hub.mu.Lock()
	f.hub.signIn = func() { f.runner.AccountSignedIn(BackendPiRPC, "") }
	f.hub.mu.Unlock()
	lead := f.begin("standard")
	worker := f.begin("worker")
	f.hub.mu.Lock()
	keys := slices.Clone(f.hub.keys)
	f.hub.mu.Unlock()
	want := []uint64{0, 0, 1, 1}
	if len(keys) != len(want) || old.HostPID == lead.HostPID || lead.HostPID != worker.HostPID {
		t.Fatalf("unexpected Pi admission count (%d) or host reuse across credential generations", len(keys))
	}
	for i, k := range keys {
		if k.Harness != BackendPiRPC || k.Slot != wscred.DefaultAccountSlotID || k.Profile == "" || k.Profile != keys[0].Profile || k.CredGen != want[i] {
			t.Fatalf("Pi admission %d had an incorrect slot, profile or credential generation (%d)", i, k.CredGen)
		}
	}
	f.finish(old)
	f.finish(lead)
	f.checkRoute(worker, http.StatusOK)
}
