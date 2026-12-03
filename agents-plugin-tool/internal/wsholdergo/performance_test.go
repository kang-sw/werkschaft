package wsholdergo

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func coreColdOperations() map[string]int {
	// bootstrap service branch: launcher owns startup, service opens owner.
	// canonicalize is emitted under state but shown separately in reports.
	return map[string]int{
		"state/mkdir": 1, "state/canonicalize": 1, "state/open_lock": 1,
		"state/read_record": 1, "state/read_dir": 1, "state/temp_create": 1,
		"state/write": 1, "state/close": 1, "state/rename": 1,
		"acl/restrict_directory": 1, "acl/restrict_record": 1, "identity/query_self": 1,
	}
}
func stateOperations(counts map[string]int) map[string]int {
	r := map[string]int{}
	for k, v := range counts {
		if len(k) > 6 && k[:6] == "state/" {
			r[k] = v
		}
	}
	return r
}

type actionRecorder func(string, func())

// Same child image/argv/stdin/output work is used in correctness and timing
// lanes. Admissions may outlive their children; waiting is event/status based.
func coreWorkload(t *testing.T, c *Client, record actionRecorder) []string {
	t.Helper()
	ctx := integrationContext(t)
	log := collect(t, c)
	var echo Status
	var allIDs []string
	record("warm_spawn", func() { echo = fixtureSpawn(t, c, "exec", "echo"); allIDs = append(allIDs, echo.ChildID) })
	payload := []byte("fixture-input\n")
	record("stdin_output_status", func() {
		if _, err := c.Stdin(ctx, echo.ChildID, echo.AttachmentEpoch, payload, true); err != nil {
			t.Fatal(err)
		}
		s := waitCoreExit(t, c, echo.ChildID)
		if s.Exit == nil || s.Exit.Code != 0 || s.Totals.Stdout != uint64(len(payload)) {
			t.Fatalf("echo=%+v", s)
		}
		log.waitExit(t, echo.ChildID)
	})
	record("replay", func() {
		if _, err := c.Replay(ctx, echo.ChildID, echo.AttachmentEpoch, 0); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "replay delivers terminal record again", func() (bool, string) {
			n := 0
			for _, e := range log.snapshot(echo.ChildID) {
				if e.Op == "exit" {
					n++
				}
			}
			return n == 2, fmt.Sprint(n)
		})
	})
	record("ack", func() {
		if err := c.Ack(ctx, echo.ChildID); err != nil {
			t.Fatal(err)
		}
	})
	var target Status
	record("spawn_signal_target", func() { target = fixtureSpawn(t, c, "worker", "wait"); allIDs = append(allIDs, target.ChildID) })
	record("signal_child_exit", func() {
		if err := c.Signal(ctx, target.ChildID, target.AttachmentEpoch, "KILL"); err != nil {
			t.Fatal(err)
		}
		waitCoreExit(t, c, target.ChildID)
		log.waitExit(t, target.ChildID)
		if err := c.Ack(ctx, target.ChildID); err != nil {
			t.Fatal(err)
		}
	})
	record("exec_burst_64", func() {
		ids := make([]string, 64)
		childIDs := map[string]bool{}
		for i := range ids {
			s := fixtureSpawn(t, c, "exec", "emit")
			ids[i] = s.ChildID
			allIDs = append(allIDs, s.ChildID)
			// Windows can reuse a PID as soon as an earlier emit exits.
			// Distinct child IDs plus each child's output/exit below prove
			// distinct executions without assuming overlapping lifetimes.
			if s.PID <= 0 || s.ChildID == "" || childIDs[s.ChildID] {
				t.Fatalf("requested child PID=%d ID=%q invalid or duplicated", s.PID, s.ChildID)
			}
			childIDs[s.ChildID] = true
		}
		for _, id := range ids {
			s := waitCoreExit(t, c, id)
			log.waitExit(t, id)
			if s.Exit == nil || s.Exit.Code != 0 || s.Totals.Combined != 7 {
				t.Fatalf("emit=%+v", s)
			}
			if err := c.Ack(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
		v, err := c.List(ctx, ListOptions{Limit: 128})
		if err != nil || len(v.Children) != 66 {
			t.Fatalf("inventory=%d err=%v", len(v.Children), err)
		}
	})
	return allIDs
}

func TestAcceptanceScopedFileOperations(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hashCounts := new(operationCounts)
	identity, err := HashExecutable(exe, hashCounts.observe)
	if err != nil {
		t.Fatal(err)
	}
	wantOperations(t, hashCounts.snapshot(), map[string]int{"executable/open_hash": 1, "executable/read_hash": 1, "executable/close_hash": 1})
	root := t.TempDir()
	serviceCounts := new(operationCounts)
	r, ended := observedCore(t, root, identity, serviceCounts, nil, Hooks{})
	cold := serviceCounts.snapshot()
	wantOperations(t, stateOperations(cold), stateOperations(coreColdOperations()))
	launcherCounts := new(operationCounts)
	m := fixtureManager(t, root, identity, launcherCounts)
	wantOperations(t, launcherCounts.snapshot(), map[string]int{})
	c := fixtureEnsure(t, m)
	t.Logf("in-process bootstrap service cold wrappers=%v; independent cold manager wrappers=%v; executable capture=%v", cold, launcherCounts.snapshot(), hashCounts.snapshot())
	// Check the full namespace, including absence of per-child directories,
	// descriptor/log/exit copies and staged helper images.
	beforeFiles := namespaceFiles(t, filepath.Join(root, "holders-go"))
	if len(beforeFiles) != 3 {
		t.Fatalf("generation files=%v", beforeFiles)
	}
	beforeService := serviceCounts.snapshot()
	beforeLauncher := launcherCounts.snapshot()
	record := func(name string, fn func()) {
		t.Helper()
		s, l := serviceCounts.snapshot(), launcherCounts.snapshot()
		fn()
		wantOperations(t, operationDelta(s, serviceCounts.snapshot()), map[string]int{})
		wantOperations(t, operationDelta(l, launcherCounts.snapshot()), map[string]int{})
		t.Logf("%s: holder-state wrappers=0 (all observed categories=0)", name)
	}
	record("warm_connected_ensure", func() {
		if fixtureEnsure(t, m) != c {
			t.Fatal("connected client replaced")
		}
	})
	coreWorkload(t, c, record)
	record("disconnect", func() { c.Close() })
	record("cached_ensure_redial", func() { c = fixtureEnsure(t, m) })
	record("cached_explicit_recover", func() {
		if _, err := m.Recover(integrationContext(t)); err != nil {
			t.Fatal(err)
		}
	})
	if files := namespaceFiles(t, filepath.Join(root, "holders-go")); !reflect.DeepEqual(files, beforeFiles) {
		t.Fatalf("per-child footprint grew: %v -> %v", beforeFiles, files)
	}
	wantOperations(t, operationDelta(beforeService, serviceCounts.snapshot()), map[string]int{})
	wantOperations(t, operationDelta(beforeLauncher, launcherCounts.snapshot()), map[string]int{})

	// One live child also survives a manager disconnect and redial, with stdin
	// still open. All warm wrappers remain zero.
	live := fixtureSpawn(t, c, "lead", "echo")
	c.Close()
	c = fixtureEnsure(t, m)
	f, err := c.Attach(integrationContext(t), live.ChildID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if f.Status.PID != live.PID || f.Status.InputClosed {
		t.Fatalf("disconnect lost child: %+v", f.Status)
	}
	if _, err = c.Stdin(integrationContext(t), live.ChildID, f.AttachmentEpoch, []byte("resumed\n"), true); err != nil {
		t.Fatal(err)
	}
	waitCoreExit(t, c, live.ChildID)
	if err = c.Ack(integrationContext(t), live.ChildID); err != nil {
		t.Fatal(err)
	}
	wantOperations(t, operationDelta(beforeService, serviceCounts.snapshot()), map[string]int{})
	wantOperations(t, operationDelta(beforeLauncher, launcherCounts.snapshot()), map[string]int{})

	cleanupBefore := serviceCounts.snapshot()
	fixtureShutdown(t, c)
	wstestutil.WaitSignal(t, "observed wrapper shutdown joined", ended)
	cleanup := operationDelta(cleanupBefore, serviceCounts.snapshot())
	wantOperations(t, stateOperations(cleanup), map[string]int{"state/open_lock": 1, "state/read_record": 1, "state/unlink": 1})
	t.Logf("service cleanup wrappers=%v; after 67 requested children files=%v", cleanup, namespaceFiles(t, filepath.Join(root, "holders-go")))
	// Lost endpoint recovery performs one explicit census, including future
	// records, at most one read per JSON entry; another explicit Recover is
	// another action, never a socket retry or periodic file poll.
	fixtures := map[string][]byte{
		"core-v99-future.json":   []byte("{\"schema\":99}\n"),
		"malformed.json":         []byte("{future-broken"),
		r.Generation() + ".json": mustJSON(t, r),
	}
	for name, b := range fixtures {
		if err = os.WriteFile(filepath.Join(root, "holders-go", name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	recoveryBefore := launcherCounts.snapshot()
	entries, err := m.Recover(integrationContext(t))
	if err != nil || len(entries) != len(fixtures) {
		t.Fatalf("recovery entries=%d err=%v", len(entries), err)
	}
	supported := 0
	for _, entry := range entries {
		if entry.Authenticated {
			t.Fatal("dead endpoint authenticated")
		}
		if entry.Supported {
			supported++
		}
	}
	if supported != 1 {
		t.Fatalf("supported entries=%d", supported)
	}
	recovery := operationDelta(recoveryBefore, launcherCounts.snapshot())
	wantOperations(t, recovery, map[string]int{"state/read_dir": 1, "state/read_record": len(fixtures), "identity/query_process": 1})
	for name, want := range fixtures {
		got, err := os.ReadFile(filepath.Join(root, "holders-go", name))
		if err != nil || string(got) != string(want) {
			t.Fatalf("recovery mutated %s: %v", name, err)
		}
	}
	t.Logf("lost endpoint explicit recovery wrappers=%v (3 JSON entries: dead supported, future unsupported, malformed)", recovery)
	if files := namespaceFiles(t, filepath.Join(root, "holders-go")); len(files) != 2+len(fixtures) {
		t.Fatalf("lock files removed or unexpected cleanup: %v", files)
	}
	t.Log("scope: wrappers are NOT complete syscalls. canonicalize is path resolution; coordination is kernel lock/watch setup; ACL and process-identity categories are separate. OS image/cwd validation, library/runtime I/O, child program I/O, listener/handle syscalls are untraced. Native starter source owns exactly one requested process/tree per spawn (process_unix.go/process_windows.go), no helper/listener creation; footprint asserts no child files.")
}

func TestAcceptanceActualLauncherOperationBoundary(t *testing.T) {
	identity := holderBinary(t)
	root := t.TempDir()
	t.Cleanup(func() { cleanupCore(t, root) })
	obs := new(operationCounts)
	captured, err := HashExecutable(identity.Path, obs.observe)
	if err != nil {
		t.Fatal(err)
	}
	m := fixtureManager(t, root, captured, obs)
	c := fixtureEnsure(t, m)
	cold := obs.snapshot()
	wantOperations(t, stateOperations(cold), map[string]int{"state/mkdir": 1, "state/canonicalize": 1, "state/open_lock": 2, "state/read_record": 2, "state/read_dir": 1})
	if cold["process/start_service"] != 1 || cold["executable/read_hash"] != 1 {
		t.Fatalf("cold launcher=%v", cold)
	}
	before := obs.snapshot()
	if fixtureEnsure(t, m) != c {
		t.Fatal("warm endpoint changed")
	}
	c.Close()
	c = fixtureEnsure(t, m)
	wantOperations(t, operationDelta(before, obs.snapshot()), map[string]int{})
	t.Logf("actual CLI cold launcher-only wrappers=%v; warm Ensure and cached redial=0. This observer cannot see service-process hashing/publication/cleanup; TestAcceptanceScopedFileOperations isolates those wrappers in process.", cold)
	fixtureShutdown(t, c)
	waitCoreOwner(t, root, captured.Generation())
}
