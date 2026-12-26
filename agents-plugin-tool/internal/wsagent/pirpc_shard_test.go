package wsagent

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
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
	argv := []string{f.runtime.BinaryPath, f.runtime.EntryPath, mode}
	if mode == "--mux" {
		role := shardRoleWorker
		if r.Lead {
			role = shardRoleLead
		}
		argv = append(argv, role)
	}
	if !slices.Equal(spawn.Argv, argv) || len(spawn.Input) != 0 || spawn.InputEOF ||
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
	f.checkPrivateValues(nil, records...)
}

func (f *piTestRig) checkPrivateValues(secrets []string, records ...Record) {
	f.t.Helper()
	for _, r := range records {
		secrets = append(secrets, r.MCPToken, r.MCPURL)
	}
	ctx, cancel := wstestutil.WaitContext(f.t)
	defer cancel()
	check := func(label string, v any) {
		data, err := json.Marshal(v)
		if err != nil {
			f.t.Fatal(err)
		}
		for _, secret := range secrets {
			if bytes.Contains(data, []byte(secret)) {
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
	w1 := f.begin("worker")
	c := f.begin("standard-b")
	d := f.begin("custom-b")
	w2 := f.begin("worker")
	if a.HostPID != c.HostPID || w1.HostPID != w2.HostPID || a.HostPID == w1.HostPID {
		t.Fatalf("leads must share one PID and workers another: leads %d/%d, workers %d/%d", a.HostPID, c.HostPID, w1.HostPID, w2.HostPID)
	}
	for _, shared := range []int{a.HostPID, w1.HostPID} {
		if b.HostPID == shared || d.HostPID == shared || b.HostPID == d.HostPID {
			t.Fatal("dedicated leads must keep distinct PIDs")
		}
	}
	seenTokens, seenHolders := map[string]bool{}, map[string]bool{}
	records := []Record{a, b, w1, c, d, w2}
	for _, r := range records {
		if seenTokens[r.MCPToken] || seenHolders[r.HolderID] {
			t.Fatal("Pi conversations shared a bearer or holder")
		}
		seenTokens[r.MCPToken], seenHolders[r.HolderID] = true, true
		mode := "--mux"
		if r.ReplyID == b.ReplyID || r.ReplyID == d.ReplyID {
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
	for _, r := range []Record{w1, w2, b, c, d, fresh} {
		f.checkRoute(r, http.StatusOK)
		f.finish(r)
	}
	f.checkPrivacy(w1, w2, b, c, d, fresh)
}

// isPiCoordinationLock identifies live holder coordination sentinel files
// whose mandatory Windows locks make them unreadable via os.ReadFile.
func isPiCoordinationLock(path string) bool {
	return strings.HasSuffix(path, ".owner.lock") || strings.HasSuffix(path, ".start.lock")
}

// verifyPiCoordinationLockSentinel checks that a coordination lock file is a
// zero-byte regular sentinel; an empty file cannot carry credentials.
func verifyPiCoordinationLockSentinel(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != 0 {
		return fmt.Errorf("coordination lock %s is not a zero-byte regular file (mode=%v size=%d)", path, info.Mode(), info.Size())
	}
	return nil
}

// Check the files after the dashboard has flushed. The private SQLite
// fields are checked separately through Store.Record above.
func (f *piTestRig) checkFiles(records []Record) {
	f.t.Helper()
	db := filepath.Join(f.dir, wsmeta.DBName)
	for _, root := range []string{f.home, f.dir} {
		skipDir := ""
		if root == f.home {
			skipDir = filepath.Join(f.home, "runtimes")
		}
		if err := piTestCheckPrivateFiles(root, skipDir, db, records, runtime.GOOS); err != nil {
			f.t.Fatal(err)
		}
	}
}

// Holder owner and start locks are zero-byte coordination sentinels that the product
// never reads. On Windows LockFileEx byte-range locks are mandatory, so a
// read fails while the owner is alive; skip only that validated sentinel.
func piTestSkipEmptyOwnerLock(goos, path string, size int64) bool {
	return goos == "windows" && size == 0 && isPiCoordinationLock(path)
}

func piTestCheckPrivateFiles(root, skipDir, db string, records []Record, goos string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skipDir != "" && path == skipDir {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() || path == db || path == db+"-shm" || path == db+"-wal" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if piTestSkipEmptyOwnerLock(goos, path, info.Size()) {
			return verifyPiCoordinationLockSentinel(path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, r := range records {
			if bytes.Contains(data, []byte(r.MCPToken)) || bytes.Contains(data, []byte(r.MCPURL)) {
				return fmt.Errorf("private Pi credentials leaked into %s", path)
			}
		}
		return nil
	})
}

func TestPiRPCShardCheckFilesLockPolicy(t *testing.T) {
	for _, tc := range []struct {
		name string
		goos string
		path string
		size int64
		want bool
	}{
		{"windows empty owner lock", "windows", filepath.Join("holders-go", "shards", "core-v1-abc.owner.lock"), 0, true},
		{"windows nonempty owner lock", "windows", filepath.Join("holders-go", "shards", "core-v1-abc.owner.lock"), 1, false},
		{"windows empty start lock", "windows", filepath.Join("holders-go", "shards", "core-v1-abc.start.lock"), 0, true},
		{"windows empty ordinary file", "windows", filepath.Join("holders-go", "shards", "core-v1-abc.json"), 0, false},
		{"posix empty owner lock", "linux", filepath.Join("holders-go", "shards", "core-v1-abc.owner.lock"), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := piTestSkipEmptyOwnerLock(tc.goos, tc.path, tc.size); got != tc.want {
				t.Fatalf("skip(%s, %s, %d) = %t, want %t", tc.goos, tc.path, tc.size, got, tc.want)
			}
		})
	}

	records := []Record{{MCPToken: "private-token", MCPURL: "http://private-url"}}
	for _, tc := range []struct {
		name     string
		goos     string
		file     string
		body     string
		wantLeak bool
	}{
		{"ordinary file scanned", "windows", "ordinary.txt", "prefix private-token suffix", true},
		{"ordinary empty file scanned", "windows", "ordinary-empty.txt", "", false},
		{"nonempty owner lock scanned", "windows", "core-v1-abc.owner.lock", "http://private-url", true},
		{"posix empty owner lock scanned", "linux", "core-v1-abc.owner.lock", "", false},
		{"windows empty start lock skipped", "windows", "core-v1-abc.start.lock", "", false},
		{"nonempty start lock scanned", "windows", "core-v1-abc.start.lock", "private-token", true},
		{"windows empty owner lock skipped", "windows", "core-v1-abc.owner.lock", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, tc.file)
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			err := piTestCheckPrivateFiles(dir, "", filepath.Join(dir, "meta.sqlite"), records, tc.goos)
			if tc.wantLeak {
				if err == nil || !strings.Contains(err.Error(), path) {
					t.Fatalf("scan error = %v, want leak for %s", err, path)
				}
			} else if err != nil {
				t.Fatalf("scan error = %v, want nil", err)
			}
		})
	}
}

func TestPiCoordinationLockSentinelVerification(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"core-v1.owner.lock", "core-v1.start.lock"} {
		if !isPiCoordinationLock(name) {
			t.Fatalf("%s not recognized as a coordination lock", name)
		}
	}
	for _, name := range []string{"metadata.sqlite", "owner.lock", "core-v1.json", "core-v1.owner.lock.bak"} {
		if isPiCoordinationLock(name) {
			t.Fatalf("%s unexpectedly recognized as a coordination lock", name)
		}
	}
	empty := filepath.Join(dir, "core-v1.owner.lock")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyPiCoordinationLockSentinel(empty); err != nil {
		t.Fatalf("empty sentinel rejected: %v", err)
	}
	nonEmpty := filepath.Join(dir, "core-v1.start.lock")
	if err := os.WriteFile(nonEmpty, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyPiCoordinationLockSentinel(nonEmpty); err == nil {
		t.Fatal("non-empty sentinel accepted")
	}
	subdir := filepath.Join(dir, "dir.owner.lock")
	if err := os.Mkdir(subdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := verifyPiCoordinationLockSentinel(subdir); err == nil {
		t.Fatal("directory sentinel accepted")
	}
	if err := verifyPiCoordinationLockSentinel(filepath.Join(dir, "missing.owner.lock")); err == nil {
		t.Fatal("missing sentinel accepted")
	}
}

func (f *piTestRig) disposalRelease(sibling Record) func(string) {
	f.t.Helper()
	t := f.t
	release := sync.OnceFunc(func() {
		if err := f.hub.Input(sibling.HolderID, []byte("{\"type\":\"test_release_disposal\"}\n"), false); err != nil {
			t.Errorf("release Pi disposal via sibling: %v", err)
		}
	})
	t.Cleanup(release)
	return func(holder string) {
		t.Helper()
		release()
		wstestutil.Wait(t, "Pi SDK disposal and holder exit acknowledgement", func() (bool, string) {
			_, out := f.hub.capture(sibling.HolderID)
			return strings.Contains(out, "test_release_disposal") && !inventoryHasHolder(f.hub.Snapshot(), holder), holder
		})
	}
}

func TestPiRPCShardLeadFailedResumePendingDisposal(t *testing.T) {
	testPiRPCShardFailedResume(t, "standard")
}

func TestPiRPCShardWorkerFailedResumePendingDisposal(t *testing.T) {
	testPiRPCShardFailedResume(t, "worker")
}

func testPiRPCShardFailedResume(t *testing.T, role string) {
	f := newPiTestRig(t)
	original := f.begin(role)
	// Only a same-role sibling shares the host.
	siblingRole := "sibling"
	if role == "worker" {
		siblingRole = role
	}
	sibling := f.begin(siblingRole)
	if sibling.HostPID != original.HostPID {
		t.Fatal("same-role sibling did not share the Pi host")
	}
	id := original.ReplyID
	f.finish(original)
	if st, err := f.runner.Stop(id); err != nil || st.Process || f.record(id).HolderID != "" {
		t.Fatalf("stop before cold resume: process=%v err=%v", st.Process, err)
	}

	release := f.disposalRelease(sibling)
	arm := jsonLine(map[string]string{"type": "test_fail_resume", "session": original.SessionID})
	if err := f.hub.Input(sibling.HolderID, []byte(arm+"\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "Pi SDK armed failed resume", func() (bool, string) {
		_, out := f.hub.capture(sibling.HolderID)
		return strings.Contains(out, "test_fail_resume"), sibling.HolderID
	})

	// Snapshot the actual attempt before rollback. Leads publish their
	// recovery tuple only on success, so use the live token for both roles.
	c := f.runner.conv(id)
	var failed Record
	var capability string
	var revoked <-chan struct{}
	f.hub.mu.Lock()
	f.hub.afterStop = func(holder string, err error) {
		failed = c.record()
		var wire *core.Error
		if !errors.As(err, &wire) || wire.Code != "cleanup_pending" || holder != failed.HolderID {
			t.Errorf("failed resume stopped %s, recorded %s: %v", holder, failed.HolderID, err)
		}
		f.runner.mu.Lock()
		failed.MCPToken = f.runner.mcpTokenOf[id]
		f.runner.mu.Unlock()
		failed.MCPURL = f.runner.mcpURL()
		hello, void, ok := f.runner.ResolveMCPToken(failed.MCPToken)
		if !ok || hello.Conversation != id || hello.OwnerPID != sibling.HostPID {
			t.Error("failed resume did not bind its own MCP bearer on the sibling host")
		}
		revoked = void
		if !original.Lead {
			capability = boundCapability(f.runner, id)
			if owner, _, err := f.runner.tokenHolder(capability); err != nil || owner != c {
				t.Error("resuming worker lacked its own capability")
			}
			if failed.Capability == "" || failed.Capability == capability || failed.MCPEnv[EnvPiToken] != failed.Capability {
				t.Error("resuming worker's record does not hold one association nonce in both fields")
			}
		}
	}
	f.hub.mu.Unlock()
	f.send(id, "resume once")
	st := f.state(id)
	if !strings.Contains(st.Error, "get_state") || !strings.Contains(st.Error, "fixture SDK bind failed") {
		t.Fatalf("expected the controlled Pi handshake failure, got %q", st.Error)
	}
	holder := failed.HolderID
	f.hub.mu.Lock()
	first := f.hub.first[holder]
	f.hub.mu.Unlock()
	if holder == "" || holder == original.HolderID || holder == sibling.HolderID || failed.HostPID != sibling.HostPID ||
		first.resume != original.SessionID || first.next != "get_state" || first.auth != piFixtureAuth(failed.MCPURL, failed.MCPToken) || revoked == nil {
		t.Fatal("failed attempt did not privately open the original session on a distinct shared child")
	}
	wstestutil.WaitSignal(t, "failed resume MCP bearer revoked", revoked)
	f.checkRoute(failed, http.StatusUnauthorized)
	if !original.Lead {
		if _, _, err := f.runner.tokenHolder(capability); capability == "" || !errors.Is(err, errBadToken) {
			t.Fatal("failed worker capability still accepted")
		}
	}

	checkPending := func() {
		t.Helper()
		rec := f.record(id)
		st := f.state(id)
		f.hub.mu.Lock()
		launches, spawns := len(f.hub.keys), len(f.hub.spawn)
		f.hub.mu.Unlock()
		if st.Process || st.Held != 1 || launches != 3 || spawns != 3 || rec.HolderID != holder || rec.HostPID != failed.HostPID ||
			rec.SessionID != original.SessionID || !inventoryHasHolder(f.hub.Snapshot(), holder) {
			t.Fatalf("pending %s: recorded=%s process=%v held=%d launches=%d spawns=%d", holder, rec.HolderID, st.Process, st.Held, launches, spawns)
		}
		if worker, mcp := startTokens(f.runner, id); worker || mcp || rec.Capability != "" || rec.MCPToken != "" || rec.MCPURL != "" || rec.MCPEnv != nil || rec.MCPHolder != "" {
			t.Fatal("failed resume retained live or saved credentials")
		}
	}
	checkPending()
	// Retry the one held input through the same conversation loop.
	c.signalInbox()
	f.quiesce(id)
	if err := f.state(id).Error; !strings.Contains(err, holder) || !strings.Contains(err, "cleanup_pending") {
		t.Fatalf("retry did not encounter the original pending stop: %q", err)
	}
	f.finish(sibling)
	checkPending()

	release(holder)
	c.signalInbox()
	f.quiesce(id)
	next := f.record(id)
	f.hub.mu.Lock()
	launches, spawns := len(f.hub.keys), len(f.hub.spawn)
	resume := f.hub.first[next.HolderID].resume
	f.hub.mu.Unlock()
	if launches != 4 || spawns != 4 || next.HolderID == holder || resume != original.SessionID || next.SessionID != original.SessionID || next.MCPToken == failed.MCPToken {
		t.Fatalf("expected one fresh resume of %s, got %d launches and %d spawns", original.SessionID, launches, spawns)
	}
	f.checkLaunch(next, "--mux")
	wstestutil.Wait(t, "resumed Pi prompt", func() (bool, string) {
		_, out := f.hub.capture(next.HolderID)
		return strings.Contains(out, "turn_start"), next.HolderID
	})
	if err := f.hub.Input(next.HolderID, []byte("{\"type\":\"steer\",\"id\":\"finish\"}\n"), false); err != nil {
		t.Fatal(err)
	}
	f.idle(id)
	_, out := f.hub.capture(next.HolderID)
	if strings.Count(out, "turn_start") != 1 || !strings.Contains(out, "agent_settled") || f.state(id).Held != 0 {
		t.Fatal("held input did not complete exactly once after disposal")
	}
}

func TestPiRPCShardArchivePendingDisposal(t *testing.T) {
	f := newPiTestRig(t)
	a := f.begin("standard-a")
	b := f.begin("standard-b")
	if a.HostPID != b.HostPID || a.HolderID == b.HolderID {
		t.Fatal("expected two distinct Pi leads on one host")
	}
	id := a.ReplyID
	release := f.disposalRelease(b)
	if err := f.hub.Input(a.HolderID, []byte("{\"type\":\"test_hold_disposal\"}\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "Pi SDK armed disposal gate", func() (bool, string) {
		_, out := f.hub.capture(a.HolderID)
		return strings.Contains(out, "test_hold_disposal"), a.HolderID
	})

	_, err := f.runner.SetHidden(id, true)
	var wire *core.Error
	if !errors.As(err, &wire) || wire.Code != "cleanup_pending" {
		t.Fatalf("archive with unconfirmed SDK disposal: %v", err)
	}
	if hidden, err := wsdashboard.ReadSessionHidden(f.dir, id); err != nil || hidden || f.state(id).Hidden || f.record(id).HolderID != a.HolderID {
		t.Fatalf("failed archive lost visibility or the original holder (hidden=%v err=%v)", hidden, err)
	}

	// Even a fresh generation must respect the original conversation's
	// holder. Send queues the input, then the loop attempts the actual start.
	f.runner.AccountSignedIn(BackendPiRPC, "")
	if st, err := f.runner.SetHidden(id, false); err != nil || st.Hidden {
		t.Fatalf("restore during cleanup: hidden=%v err=%v", st.Hidden, err)
	}
	f.send(id, "resume once")
	st := f.state(id)
	if st.Process || st.Held != 1 || !strings.Contains(st.Error, a.HolderID) || !strings.Contains(st.Error, "cleanup_pending") {
		t.Fatalf("resend during cleanup: process=%v held=%d err=%q", st.Process, st.Held, st.Error)
	}
	f.finish(b)
	f.hub.mu.Lock()
	attempts := len(f.hub.keys)
	f.hub.mu.Unlock()
	if attempts != 2 || f.record(id).HolderID != a.HolderID || !inventoryHasHolder(f.hub.Snapshot(), a.HolderID) {
		t.Fatalf("pending disposal lost holder %s or allowed a replacement (%d shard launches)", a.HolderID, attempts)
	}

	// The sibling acknowledges release only after the SDK emits the held
	// exit. Wait for the Hub to consume and acknowledge that exact child.
	release(a.HolderID)
	if st, err := f.runner.SetHidden(id, true); err != nil || !st.Hidden || f.record(id).HolderID != "" {
		t.Fatalf("archive retry after disposal: hidden=%v err=%v", st.Hidden, err)
	}
	if _, err := f.runner.SetHidden(id, false); err != nil {
		t.Fatal(err)
	}
	// The one queued resend should now run without another Send.
	holder := f.holder(id)
	wstestutil.Wait(t, "resumed Pi turn", func() (bool, string) {
		_, out := f.hub.capture(holder)
		return strings.Contains(out, "turn_start"), holder
	})
	next := f.record(id)
	if holder == a.HolderID || next.HostPID == a.HostPID || next.SessionID != a.SessionID {
		t.Fatal("expected the same Pi session on a new shard")
	}
	f.checkLaunch(next, "--mux")
	f.finish(next)
	f.hub.mu.Lock()
	defer f.hub.mu.Unlock()
	if len(f.hub.keys) != 3 || f.hub.keys[2].CredGen != 1 || len(f.hub.spawn) != 3 || f.hub.first[holder].resume != a.SessionID {
		t.Fatal("expected exactly one replacement resuming the original Pi session on generation 1")
	}
}

func TestPiRPCShardSlotHTTPSettings(t *testing.T) {
	f := newPiTestRig(t)
	home := filepath.Join(f.home, ".pi", "agent")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "settings.json")
	write := func(settings string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const (
		proxyA    = "http://fixture:proxy-secret-a@proxy-a.invalid"
		proxyB    = "http://fixture:proxy-secret-b@proxy-b.invalid"
		settingsA = `{"httpProxy":"` + proxyA + `","httpIdleTimeoutMs":120000}`
	)
	write(settingsA)
	a := f.begin("standard-a")
	write("\uFEFF" + `{ "theme":"dark", "httpIdleTimeoutMs":120000, "httpProxy":"` + proxyA + `" }`)
	same := f.begin("standard-same")
	write(`{"httpProxy":"` + proxyB + `","httpIdleTimeoutMs":120000}`)
	b := f.begin("standard-b")
	write(`{"httpProxy":"` + proxyB + `","httpIdleTimeoutMs":0}`)
	disabled := f.begin("standard-disabled")
	write(settingsA)
	reverted := f.begin("standard-reverted")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	absent := f.begin("standard-absent")
	write(`{"theme":"light","other":{"httpProxy":"ignored"}}`)
	unrelated := f.begin("standard-unrelated")

	if same.HostPID != a.HostPID || reverted.HostPID != a.HostPID || unrelated.HostPID != absent.HostPID {
		t.Fatal("equivalent slot HTTP settings did not reuse the original host")
	}
	seen := map[int]bool{}
	for _, r := range []Record{a, b, disabled, absent} {
		if seen[r.HostPID] {
			t.Fatal("different slot HTTP settings reused a Pi host")
		}
		seen[r.HostPID] = true
	}
	f.hub.mu.Lock()
	keys := slices.Clone(f.hub.keys)
	f.hub.mu.Unlock()
	records := []Record{same, b, disabled, reverted, absent, unrelated, a}
	if len(keys) != len(records) {
		t.Fatalf("got %d shard admissions for %d leads", len(keys), len(records))
	}
	for _, key := range keys {
		digest, err := hex.DecodeString(key.Profile)
		if err != nil || len(digest) != 32 || key.Slot != wscred.DefaultAccountSlotID || key.CredGen != 0 {
			t.Fatal("expected an opaque profile with the original slot and credential generation")
		}
	}
	// Finish A last. Only its original child can complete the in-flight
	// turn using the private MCP route established before the changes.
	for _, r := range records {
		f.checkLaunch(r, "--mux")
		f.finish(r)
	}
	f.checkPrivateValues([]string{"proxy-secret-", "proxy-a.invalid", "proxy-b.invalid"}, records...)
}

func TestPiRPCShardUnusableSettings(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "settings.json")
	if pirpcSlotHTTPDigest(home) != "" {
		t.Fatal("missing settings changed the default profile")
	}
	checkIsolated := func() {
		t.Helper()
		first := pirpcSlotHTTPDigest(home)
		if first == "" || first == pirpcSlotHTTPDigest(home) {
			t.Fatal("unresolved HTTP settings allowed sharing")
		}
	}
	for _, contents := range []string{
		`{"httpProxy":`,
		`{"httpProxy":"http://fixture.invalid"}` + strings.Repeat(" ", pirpcSettingsLimit),
	} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		checkIsolated()
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	checkIsolated()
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
	if len(keys) != len(want) || old.HostPID == lead.HostPID || lead.HostPID == worker.HostPID || old.HostPID == worker.HostPID {
		t.Fatalf("unexpected Pi admission count (%d) or host reuse across credential generations", len(keys))
	}
	// Admissions 0 and 3 are workers, 1 and 2 are the retried lead.
	if keys[0].Profile == keys[1].Profile {
		t.Fatal("lead and worker shared a Pi profile")
	}
	sameRole := []int{0, 1, 1, 0}
	for i, k := range keys {
		if k.Harness != BackendPiRPC || k.Slot != wscred.DefaultAccountSlotID || k.Profile == "" || k.Profile != keys[sameRole[i]].Profile || k.CredGen != want[i] {
			t.Fatalf("Pi admission %d had an incorrect slot, profile or credential generation (%d)", i, k.CredGen)
		}
	}
	f.finish(old)
	f.finish(lead)
	f.checkRoute(worker, http.StatusOK)
}
