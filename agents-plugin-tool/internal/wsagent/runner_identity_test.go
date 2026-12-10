package wsagent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestAgentRecordIdentityAuthorityPrecedence(t *testing.T) {
	for _, sqlite := range []bool{false, true} {
		name := "sidecar"
		if sqlite {
			name = "sqlite"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			rec := Record{ReplyID: "worker", Backend: BackendClaude, Playbook: "explore", Role: "reviewer", PermissionMode: "plan", MCPEnv: map[string]string{EnvPermissionLevel: "workdir-write"}}
			r := &Runner{opts: Options{Dir: dir, Backends: map[string]BackendRegistration{BackendClaude: {Permission: claudePermissionPolicy()}}}}
			c := &conv{r: r, rec: rec, workerPermissionLevel: PermissionFull}
			r.convs = map[string]*conv{rec.ReplyID: c}
			if sqlite {
				r.meta = &wsmeta.Store{} // Projection must never use the database handle.
			}
			sessionDir := wsdashboard.SessionDir(dir, rec.ReplyID)
			if err := os.MkdirAll(sessionDir, 0700); err != nil {
				t.Fatal(err)
			}
			// A real sidecar disagrees with RAM. It must never be loaded.
			if err := os.WriteFile(filepath.Join(sessionDir, "permission.json"), []byte(`{"level":"read-only"}`), 0600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { permissionSelections.Delete(sessionDir) })
			assert := func(want string) {
				t.Helper()
				before := wsstate.FileIOCounters()["file_io_total"]
				snap, ok := r.AgentRecord(rec.ReplyID)
				if !ok || snap.Authority != want || snap.Playbook != "explore" || snap.Role != "reviewer" {
					t.Fatalf("AgentRecord = %+v, found=%v; want authority %q and mirrored identity", snap, ok, want)
				}
				if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
					t.Fatalf("projection performed %d file operations", delta)
				}
			}
			assert("full") // Resident State before MCPEnv and native mode.
			if _, ok := r.perms.Load(rec.ReplyID); ok {
				t.Fatal("projection created a SQLite permission slot")
			}
			if _, ok := permissionSelections.Load(sessionDir); ok {
				t.Fatal("projection created a sidecar permission slot")
			}
			slot := &permissionSelection{level: PermissionReadOnly}
			if sqlite {
				r.perms.Store(rec.ReplyID, slot)
			} else {
				permissionSelections.Store(sessionDir, slot)
			}
			assert("full")
			if slot.loaded {
				t.Fatal("projection loaded an unloaded slot")
			}
			c.workerPermissionLevel = ""
			assert("workdir-write")
			c.rec.MCPEnv[EnvPermissionLevel] = "invalid"
			assert("read-only")
			c.rec.PermissionMode = "unknown"
			assert("")
			c.workerPermissionLevel = "invalid"
			assert("")
			c.workerPermissionLevel = PermissionFull
			slot.loaded = true
			assert("read-only")
			slot.grants = capabilityGrants{BaseLevel: PermissionReadOnly, Active: []capabilityGrant{{Authority: PermissionWorkdirWrite}}}
			assert("read-only") // Pending authority does not elevate.
			slot.grants.Active[0].Applied = true
			assert("workdir-write")
			slot.level = PermissionWorkdirWrite
			slot.grants.Active = nil
			assert("read-only") // Revocation returns to BaseLevel, not stale launch authority.
			slot.grants = capabilityGrants{}
			slot.level = PermissionFull
			assert("full") // No grants: the loaded selection owns the level.
			slot.level = "invalid"
			assert("full") // Invalid RAM values do not become chips.
			slot.level, slot.err = PermissionReadOnly, errors.New("invalid selection")
			assert("full")

			// A permission writer holds slot.mu across sidecar/SQLite
			// persistence. Projection must not wait on it: it serves the last
			// uncontended observation, or the resident fallbacks when that
			// observation was unusable. A blocking read deadlocks here.
			slot.err = nil
			assert("read-only")
			slot.mu.Lock()
			slot.level = PermissionWorkdirWrite // in-flight write, not yet committed
			assert("read-only")
			slot.mu.Unlock()
			assert("workdir-write")
			slot.err = errors.New("invalid selection")
			assert("full")
			slot.mu.Lock()
			assert("full")
			slot.mu.Unlock()
		})
	}
}

func TestAgentRecordIdentityResidentClosedState(t *testing.T) {
	t.Parallel()
	r := &Runner{opts: Options{Dir: t.TempDir()}, closed: map[string]Record{"parked": {ReplyID: "parked"}}, closedRows: map[string]State{"parked": {PermissionLevel: PermissionWorkdirWrite}}}
	if snap, ok := r.AgentRecord("parked"); !ok || snap.Authority != "workdir-write" {
		t.Fatalf("resident closed state = %+v, found=%v", snap, ok)
	}
}

func TestAgentRecordIdentityNativeModePolicy(t *testing.T) {
	t.Parallel()
	for backend, policy := range map[string]PermissionPolicy{BackendClaude: claudePermissionPolicy(), BackendCodex: codexPermissionPolicy()} {
		for mode, level := range policy.LegacyModes {
			r := &Runner{opts: Options{Dir: t.TempDir(), Backends: map[string]BackendRegistration{backend: {Permission: policy}}}, closed: map[string]Record{"worker": {ReplyID: "worker", Backend: backend, PermissionMode: mode}}}
			if snap, _ := r.AgentRecord("worker"); snap.Authority != string(level) {
				t.Errorf("%s mode %q: got %q, want %q", backend, mode, snap.Authority, level)
			}
		}
	}
}
