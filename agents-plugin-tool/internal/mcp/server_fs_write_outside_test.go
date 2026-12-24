package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestOutsideAdmission(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"allow", "deny", "cancel", "read-only", "revoked", "full", "moved", "denied", "inside"} {
		for _, cached := range []bool{false, true} {
			t.Run(mode+map[bool]string{false: "/refusal", true: "/approved"}[cached], func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				level := wsfs.AuthorityWorkdirWrite
				held, pauses, resumes, prompts, ordinary := 0, 0, 0, 0, 0
				refusal := errors.New("prior refusal")
				state := &doCallState{approved: cached}
				if !cached {
					state.refusal = refusal
				}
				b := &FileWriteSession{PerCallAuthority: func(bool) (wsfs.Authority, func()) { held++; return level, func() { held-- } }}
				b.Approve = func(context.Context, FileWriteCall) error { ordinary++; return nil }
				b.ApproveOutside = func(_ context.Context, c FileWriteCall, target string) error {
					prompts++
					if held != 0 || pauses != 1 || resumes != 0 || target != "/approved" || c.Tool != "fs.write" {
						t.Fatalf("callback hold=%d timer=%d/%d target=%q call=%+v", held, pauses, resumes, target, c)
					}
					switch mode {
					case "deny":
						return errors.New("denied")
					case "cancel":
						cancel()
					case "read-only":
						level = wsfs.AuthorityReadOnly
					case "revoked":
						level = ""
					case "full":
						level = wsfs.AuthorityFull
					}
					return nil
				}
				classify := func(wsfs.Authority) (string, wsfs.WriteTargetClass, error) {
					if mode == "denied" {
						return "", wsfs.WriteTargetDenied, errors.New("protected")
					}
					if mode == "inside" {
						return "/inside", wsfs.WriteTargetInBoundary, nil
					}
					target := "/approved"
					if prompts > 0 && mode == "moved" {
						target = "/other"
					}
					return target, wsfs.WriteTargetOutside, errors.New("outside")
				}
				release, target, err := admitFileWrite(ctx, b, &FileWriteCall{Tool: "fs.write"}, dispatchOptions{doCall: state, inner: &wsdo.CallRequest{PauseTimer: func() { pauses++ }, ResumeTimer: func() { resumes++ }}}, classify)
				wantOK := mode == "allow" || mode == "full" || (mode == "inside" && cached)
				if (err == nil) != wantOK {
					t.Fatalf("target=%q err=%v", target, err)
				}
				if release != nil {
					if held != 1 {
						t.Fatal("missing mutation hold")
					}
					release()
				}
				wantPrompts := 1
				if mode == "inside" || mode == "denied" {
					wantPrompts = 0
				}
				if prompts != wantPrompts || pauses != wantPrompts || resumes != wantPrompts || ordinary != 0 || held != 0 {
					t.Fatalf("prompts=%d timer=%d/%d ordinary=%d held=%d", prompts, pauses, resumes, ordinary, held)
				}
				if state.approved != cached || (!cached && state.refusal != refusal) || (cached && state.refusal != nil) {
					t.Fatal("changed script cache")
				}
				if mode == "allow" && target != "/approved" {
					t.Fatal(target)
				}
				if mode == "full" && target != "" {
					t.Fatal(target)
				}
			})
		}
	}
}

func TestOutsideToolsOneShot(t *testing.T) {
	t.Parallel()

	for _, durable := range []bool{false, true} {
		t.Run(map[bool]string{false: "external", true: "durable"}[durable], func(t *testing.T) {
			root, out := t.TempDir(), t.TempDir()
			canonical, err := filepath.EvalSymlinks(out)
			if err != nil {
				t.Fatal(err)
			}
			held, prompts, ordinary, records := 0, 0, 0, 0
			b := &FileWriteSession{Root: root, Cwd: root}
			hold := func() func() { held++; return func() { held-- } }
			if durable {
				b.HoldAuthority = hold
				b.CurrentAuthority = func() wsfs.Authority { return wsfs.AuthorityWorkdirWrite }
				b.LiveAuthority = true
				b.Approve = func(context.Context, FileWriteCall) error { ordinary++; return nil }
				b.Record = func(context.Context, FileWriteCall) error {
					records++
					if held != 1 {
						t.Fatal("record outside hold")
					}
					return nil
				}
			} else {
				b.PerCallAuthority = func(bool) (wsfs.Authority, func()) { return wsfs.AuthorityWorkdirWrite, hold() }
			}
			expectedTool, expectedTarget := "", ""
			b.ApproveOutside = func(_ context.Context, c FileWriteCall, target string) error {
				prompts++
				if held != 0 || c.Tool != expectedTool || target != expectedTarget {
					t.Fatalf("prompt: held=%d tool=%s target=%s", held, c.Tool, target)
				}
				return nil
			}
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk, FileWrites: b})
			for i, name := range []string{"one", "one", "sibling", "one"} {
				expectedTarget = filepath.Join(canonical, name)
				expectedTool = "fs.write"
				args := map[string]any{"path": filepath.Join(out, name), "content": "old"}
				if i == 3 {
					expectedTool = "fs.edit"
					args = map[string]any{"path": filepath.Join(out, name), "edits": []map[string]string{{"oldText": "old", "newText": "new"}}}
				}
				if text, failed := rawCorrelatedToolCall(t, s, expectedTool, "call", args); failed {
					t.Fatal(text)
				}
				if prompts != i+1 || ordinary != 0 || held != 0 || len(b.CurrentGrants().WriteRoots) != 0 {
					t.Fatalf("prompts=%d ordinary=%d held=%d", prompts, ordinary, held)
				}
			}
			data, err := os.ReadFile(filepath.Join(out, "one"))
			if err != nil || string(data) != "new" {
				t.Fatalf("%q %v", data, err)
			}
			if durable && records != 4 {
				t.Fatal(records)
			}
			for _, path := range []string{filepath.Join(root, "inside"), filepath.Join(out, ".git", "config")} {
				before := prompts
				text, failed := rawCorrelatedToolCall(t, s, "fs.write", "call", map[string]any{"path": path, "content": "x"})
				if prompts != before {
					t.Fatal("unexpected outside prompt")
				}
				if path == filepath.Join(root, "inside") {
					if failed {
						t.Fatal(text)
					}
				} else if !failed {
					t.Fatal("git allowed")
				}
			}
		})
	}
}

func TestOutsideToolsRefusalsAndBoundaries(t *testing.T) {
	for _, mode := range []string{"deny", "cancel", "lowered", "revoked", "no-broker", "git-link", "inside-link", "state", "grant", "scratch"} {
		t.Run(mode, func(t *testing.T) {
			root, out, cache := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
			t.Setenv(wsstate.EnvCacheHome, cache)
			target := filepath.Join(out, "target")
			level := wsfs.AuthorityWorkdirWrite
			prompts, ordinary, held := 0, 0, 0
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			b := &FileWriteSession{Root: root, Cwd: root, PerCallAuthority: func(bool) (wsfs.Authority, func()) { held++; return level, func() { held-- } }}
			b.ApproveOutside = func(context.Context, FileWriteCall, string) error {
				prompts++
				if held != 0 {
					t.Fatal("prompt under hold")
				}
				switch mode {
				case "deny":
					return errors.New("denied")
				case "cancel":
					cancel()
				case "lowered":
					level = wsfs.AuthorityReadOnly
				case "revoked":
					level = ""
				}
				return nil
			}
			switch mode {
			case "no-broker":
				b.ApproveOutside = nil
			case "git-link":
				git := filepath.Join(out, ".git")
				if err := os.Mkdir(git, 0700); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(out, "link")
				if err := os.Symlink(git, link); err != nil {
					t.Skip(err)
				}
				target = filepath.Join(link, "config")
			case "inside-link":
				// A worktree path that leaves only through a link is refused at
				// mutation, never offered for approval.
				link := filepath.Join(root, "escape")
				if err := os.Symlink(out, link); err != nil {
					t.Skip(err)
				}
				target = filepath.Join(link, "target")
			case "state":
				target = filepath.Join(cache, "dashboard", "state")
			case "grant":
				b.Grants = func() wsfs.CapabilityGrants { return wsfs.CapabilityGrants{WriteRoots: []string{out}} }
			case "scratch":
				b.Scratch = wsfs.ScratchBinding{CacheRoot: cache, RootReplyID: "root", ReplyID: "own"}
				target = filepath.Join(b.Scratch.SessionDir(), "target")
			}
			if mode == "git-link" || mode == "state" {
				b.Approve = func(context.Context, FileWriteCall) error { ordinary++; return nil }
			}
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk, FileWrites: b})
			r := s.callFSWrite(ctx, []byte("1"), "fs.write", map[string]any{"path": target, "content": "new"}, nil, dispatchOptions{})
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			failed := toolIsError(t, string(raw))
			wantOK := mode == "grant" || mode == "scratch"
			if failed == wantOK {
				t.Fatal(string(raw))
			}
			data, err := os.ReadFile(target)
			if wantOK {
				if err != nil || string(data) != "new" {
					t.Fatalf("%q %v", data, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("refused write exists: %q %v", data, err)
			}
			wantPrompts := 0
			if mode == "deny" || mode == "cancel" || mode == "lowered" || mode == "revoked" {
				wantPrompts = 1
			}
			if prompts != wantPrompts || ordinary != 0 || held != 0 {
				t.Fatalf("prompts=%d ordinary=%d held=%d", prompts, ordinary, held)
			}
		})
	}
}

// These fixtures exercise authenticated connections, not the key supplied to
// ws/do. All repos, leases and keys are real but live under the test roots.
type leasedFileFixture struct {
	s, owner                         *Server
	root, base, key, lead            string
	b                                *FileWriteSession
	level                            wsfs.Authority
	prompts, ordinary, records, held int
}

func newLeasedFileFixture(t *testing.T, delegate bool) *leasedFileFixture {
	t.Helper()
	owner, root, base, lead := worktreeListServer(t)
	key := lead
	if delegate {
		var err error
		key, err = owner.sessions.mint(root, roleDelegate, lead)
		if err != nil {
			t.Fatal(err)
		}
	}
	f := leasedFileConnection(t, owner, key, !delegate)
	f.root, f.base, f.lead = root, base, lead
	return f
}

func leasedFileConnection(t *testing.T, owner *Server, key string, hosted bool) *leasedFileFixture {
	t.Helper()
	entry, ok := owner.lookupSession(key)
	if !ok {
		t.Fatal("missing connection identity")
	}
	f := &leasedFileFixture{owner: owner, root: entry.root, key: key, level: wsfs.AuthorityWorkdirWrite}
	f.b = &FileWriteSession{Root: entry.root, Cwd: entry.root, LiveAuthority: true}
	f.b.CurrentAuthority = func() wsfs.Authority { return f.level }
	f.b.HoldAuthority = func() func() { f.held++; return func() { f.held-- } }
	f.b.Record = func(_ context.Context, call FileWriteCall) error {
		f.records++
		if f.held != 1 || call.ID == "" {
			t.Fatalf("record outside authority hold: held=%d call=%+v", f.held, call)
		}
		return nil
	}
	if hosted {
		f.b.Approve = func(context.Context, FileWriteCall) error { f.ordinary++; return nil }
		f.b.ApproveOutside = func(context.Context, FileWriteCall, string) error {
			f.prompts++
			return errors.New("fixture refuses outside target")
		}
	}
	env := append(owner.environ(), envHostedSession+"=", envHostedSessionKey+"=",
		wsagent.EnvAgentSessionKey+"="+key, wsagent.EnvPermissionLevel+"=workdir-write")
	if hosted {
		env = append(env, envHostedSession+"=1", envHostedSessionKey+"="+key)
	}
	f.s = NewServerWithOptions(ServerOptions{Root: entry.root, Version: "test", Env: env,
		Conversation: wsmailbox.ReplyID(key), ExecCutover: wsagent.BackendWerk, FileWrites: f.b})
	f.s.sessions = owner.sessions
	// The constructor snapshots the binding; customize the active copy below.
	f.b = f.s.fileWrites
	f.s.descriptor, f.s.descriptorResolved = connectionDescriptor{callFallback: true}, true
	t.Cleanup(f.s.Close)
	if f.s.connectionSessionKey() != key {
		t.Fatal("fixture did not authenticate its connection")
	}
	return f
}

func (f *leasedFileFixture) acquire(t *testing.T, branch string) worktreeAcquireResult {
	t.Helper()
	acq := acquireForTest(t, f.s, 1, f.key, f.base, "impl/test/"+branch)
	t.Cleanup(func() { childWorktreeLeases.forgetIf(acq.Path, acq.WorkerKey) })
	return acq
}

// Remove a still-held lease through the real production removal path with a
// controlled clock. Dispatch intentionally refuses recently-active leases;
// advancing this fixture clock tests removal itself without releasing first.
func (f *leasedFileFixture) remove(t *testing.T, path string) {
	t.Helper()
	lease, err := readWorktreeLease(context.Background(), f.s.gitRunner(), path)
	if err != nil || lease == nil {
		t.Fatalf("read lease before removal: %+v, %v", lease, err)
	}
	acquired, err := time.Parse(time.RFC3339, lease.AcquiredAt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(worktreeTrash.wait)
	res, err := removeWorktree(context.Background(), f.s.gitRunner(), f.s.environ(), path, "",
		24*time.Hour, acquired.Add(365*24*time.Hour), builtinProfileLookup(t))
	if err != nil || !res.Removed {
		t.Fatalf("remove leased checkout: %+v, %v", res, err)
	}
}

func leasedFileArgs(path, tool string) map[string]any {
	if tool == "fs.edit" {
		return map[string]any{"path": path, "edits": []map[string]string{{"oldText": "base", "newText": "edited"}}}
	}
	return map[string]any{"path": path, "content": "written\n"}
}

func leasedFileContent(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("%s = %q, %v; want %q", path, data, err, want)
	}
}

func leasedFileMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused target exists: %s: %v", path, err)
	}
}

func (f *leasedFileFixture) direct(t *testing.T, tool string, args map[string]any, wantOK bool) string {
	t.Helper()
	text, failed := rawCorrelatedToolCall(t, f.s, tool, "leased-direct", args)
	if failed == wantOK || f.held != 0 {
		t.Fatalf("%s: failed=%v held=%d: %s", tool, failed, f.held, text)
	}
	return text
}

func TestFileWriteLeasedDirect(t *testing.T) {
	for _, delegate := range []bool{false, true} {
		t.Run(fmt.Sprintf("delegate=%v", delegate), func(t *testing.T) {
			f := newLeasedFileFixture(t, delegate)
			acq := f.acquire(t, "direct")
			target := filepath.Join(acq.Path, "f.txt")
			f.direct(t, "fs.write", leasedFileArgs(target, "fs.write"), true)
			leasedFileContent(t, target, "written\n")
			f.direct(t, "fs.edit", map[string]any{"path": target,
				"edits": []map[string]string{{"oldText": "written", "newText": "edited"}}}, true)
			leasedFileContent(t, target, "edited\n")
			wantOrdinary := 2
			if delegate {
				wantOrdinary = 0
			}
			if f.prompts != 0 || f.ordinary != wantOrdinary || f.records != 2 {
				t.Fatalf("outside=%d ordinary=%d records=%d", f.prompts, f.ordinary, f.records)
			}
		})
	}
}

func TestFileWriteLeasedRevocation(t *testing.T) {
	for _, delegate := range []bool{false, true} {
		for _, action := range []string{"release", "remove"} {
			t.Run(fmt.Sprintf("delegate=%v/%s", delegate, action), func(t *testing.T) {
				f := newLeasedFileFixture(t, delegate)
				acq := f.acquire(t, "revocation")
				target := filepath.Join(acq.Path, "f.txt")
				// An admitted no-op write leaves a clean checkout for real release.
				f.direct(t, "fs.write", map[string]any{"path": target, "content": "base\n"}, true)
				if action == "remove" {
					f.remove(t, acq.Path)
				} else {
					res := callToolOnce(t, f.s, 2, "worktree.release",
						map[string]any{"session_key": f.key, "path": acq.Path})
					if toolIsError(t, res) {
						t.Fatal(res)
					}
				}
				records, ordinary := f.records, f.ordinary
				for _, tool := range []string{"fs.write", "fs.edit"} {
					text := f.direct(t, tool, leasedFileArgs(target, tool), false)
					if !strings.Contains(text, "outside") {
						t.Fatalf("expected outside refusal: %s", text)
					}
				}
				wantPrompts := 2
				if delegate {
					wantPrompts = 0
				}
				if f.prompts != wantPrompts || f.records != records || f.ordinary != ordinary {
					t.Fatalf("outside=%d records=%d ordinary=%d", f.prompts, f.records, f.ordinary)
				}
				if action == "release" {
					leasedFileContent(t, target, "base\n")
				} else {
					leasedFileMissing(t, acq.Path)
				}
			})
		}
	}
}

func TestFileWriteLeasedRestart(t *testing.T) {
	previous := childWorktreeLeases
	childWorktreeLeases = newWorktreeLeaseRegistry()
	t.Cleanup(func() { childWorktreeLeases = previous })
	for _, delegate := range []bool{false, true} {
		t.Run(fmt.Sprintf("delegate=%v", delegate), func(t *testing.T) {
			f := newLeasedFileFixture(t, delegate)
			acq := f.acquire(t, "restart")
			if len(childWorktreeLeases.owned(f.key)) != 1 {
				t.Fatal("acquire did not publish its registry entry")
			}
			childWorktreeLeases = newWorktreeLeaseRegistry()
			// A fresh connection also loses per-connection caches.
			restarted := leasedFileConnection(t, f.owner, f.key, !delegate)
			target := filepath.Join(acq.Path, "f.txt")
			restarted.direct(t, "fs.write", map[string]any{"path": target, "content": "base\n"}, true)
			leasedFileContent(t, target, "base\n")
			restarted.direct(t, "fs.edit", leasedFileArgs(target, "fs.edit"), true)
			leasedFileContent(t, target, "edited\n")
			if restarted.prompts != 0 || len(childWorktreeLeases.owned(f.key)) != 0 {
				t.Fatal("restart admission relied on the registry")
			}
		})
	}
}

func TestFileWriteLeasedInvalidLease(t *testing.T) {
	for _, delegate := range []bool{false, true} {
		for _, mode := range []string{"removed", "parent", "json", "schema", "empty-worker", "blank-worker", "symlink", "directory"} {
			t.Run(fmt.Sprintf("delegate=%v/%s", delegate, mode), func(t *testing.T) {
				f := newLeasedFileFixture(t, delegate)
				acq := f.acquire(t, "invalid")
				target := filepath.Join(acq.Path, "f.txt")
				f.direct(t, "fs.write", map[string]any{"path": target, "content": "base\n"}, true)
				admin := wsgit.WorktreeAdminDirNoSpawn(acq.Path)
				leasePath := filepath.Join(admin, worktreeLeaseFileName)
				data, err := os.ReadFile(leasePath)
				if err != nil {
					t.Fatal(err)
				}
				var lease worktreeLease
				if err := json.Unmarshal(data, &lease); err != nil {
					t.Fatal(err)
				}
				switch mode {
				case "removed":
					err = os.Remove(leasePath)
				case "symlink":
					mustWrite(t, admin, "lease-copy", string(data))
					if err = os.Remove(leasePath); err != nil {
						t.Fatal(err)
					}
					if err = os.Symlink(filepath.Join(admin, "lease-copy"), leasePath); err != nil {
						t.Skipf("lease symlink unavailable: %v", err)
					}
				case "directory":
					if err = os.Remove(leasePath); err != nil {
						t.Fatal(err)
					}
					err = os.Mkdir(leasePath, 0700)
				default:
					switch mode {
					case "parent":
						lease.ParentKey = acq.WorkerKey
					case "schema":
						lease.SchemaVersion++
					case "empty-worker":
						lease.WorkerKey = ""
					case "blank-worker":
						lease.WorkerKey = " \t"
					}
					data, err = json.Marshal(lease)
					if mode == "json" {
						data = []byte("{")
					}
					if err == nil {
						err = os.WriteFile(leasePath, data, 0600)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				if len(childWorktreeLeases.owned(f.key)) != 1 {
					t.Fatal("missing stale memory entry")
				}
				records, ordinary := f.records, f.ordinary
				for _, tool := range []string{"fs.write", "fs.edit"} {
					if text := f.direct(t, tool, leasedFileArgs(target, tool), false); !strings.Contains(text, "outside") {
						t.Fatal(text)
					}
					leasedFileContent(t, target, "base\n")
				}
				wantPrompts := 2
				if delegate {
					wantPrompts = 0
				}
				if f.prompts != wantPrompts || f.records != records || f.ordinary != ordinary {
					t.Fatalf("outside=%d ordinary=%d records=%d", f.prompts, f.ordinary, f.records)
				}
			})
		}
	}
}

func TestFileWriteLeasedForgedCheckout(t *testing.T) {
	for _, mode := range []string{"external", "fake-admin", "copied-pointer", "backlink", "commondir", "trash", "checkout-alias"} {
		t.Run(mode, func(t *testing.T) {
			f := newLeasedFileFixture(t, false)
			acq := f.acquire(t, "forged")
			pool := filepath.Dir(acq.Path)
			admin := wsgit.WorktreeAdminDirNoSpawn(acq.Path)
			target := filepath.Join(acq.Path, "f.txt")
			switch mode {
			case "external":
				foreign := filepath.Join(t.TempDir(), "foreign")
				runGit(t, f.root, "worktree", "add", "--detach", foreign, f.base)
				if err := writeWorktreeLease(context.Background(), wsgit.ExecRunner{}, foreign,
					worktreeLease{WorkerKey: acq.WorkerKey, ParentKey: f.key}); err != nil {
					t.Fatal(err)
				}
				target = filepath.Join(foreign, "f.txt")
			case "fake-admin", "copied-pointer":
				fake := filepath.Join(pool, "forged")
				if err := os.MkdirAll(fake, 0700); err != nil {
					t.Fatal(err)
				}
				if mode == "fake-admin" {
					crafted := t.TempDir()
					data, err := os.ReadFile(filepath.Join(admin, worktreeLeaseFileName))
					if err != nil {
						t.Fatal(err)
					}
					mustWrite(t, crafted, worktreeLeaseFileName, string(data))
					mustWrite(t, crafted, "gitdir", filepath.Join(fake, ".git")+"\n")
					mustWrite(t, crafted, "commondir", filepath.Join(f.root, ".git")+"\n")
					mustWrite(t, fake, ".git", "gitdir: "+crafted+"\n")
				} else {
					data, err := os.ReadFile(filepath.Join(acq.Path, ".git"))
					if err != nil {
						t.Fatal(err)
					}
					mustWrite(t, fake, ".git", string(data))
				}
				mustWrite(t, fake, "f.txt", "base\n")
				target = filepath.Join(fake, "f.txt")
			case "backlink":
				mustWrite(t, admin, "gitdir", filepath.Join(pool, "other", ".git")+"\n")
			case "commondir":
				mustWrite(t, admin, "commondir", t.TempDir()+"\n")
			case "trash":
				target = filepath.Join(pool, ".trash", "forged", "f.txt")
				mustWrite(t, filepath.Dir(target), "f.txt", "base\n")
				data, err := os.ReadFile(filepath.Join(acq.Path, ".git"))
				if err != nil {
					t.Fatal(err)
				}
				mustWrite(t, filepath.Dir(target), ".git", string(data))
			case "checkout-alias":
				alias := filepath.Join(pool, "alias")
				if err := os.Symlink(acq.Path, alias); err != nil {
					t.Skipf("checkout symlink unavailable: %v", err)
				}
				target = filepath.Join(alias, "f.txt")
			}
			for _, tool := range []string{"fs.write", "fs.edit"} {
				if text := f.direct(t, tool, leasedFileArgs(target, tool), false); !strings.Contains(text, "outside") {
					t.Fatal(text)
				}
				leasedFileContent(t, target, "base\n")
			}
			if f.prompts != 2 || f.ordinary != 0 || f.records != 0 {
				t.Fatalf("outside=%d ordinary=%d records=%d", f.prompts, f.ordinary, f.records)
			}
		})
	}
}

func TestFileWriteLeasedIsolation(t *testing.T) {
	f := newLeasedFileFixture(t, true)
	own := f.acquire(t, "delegate-own")
	target := filepath.Join(own.Path, "f.txt")
	f.direct(t, "fs.edit", leasedFileArgs(target, "fs.edit"), true)
	leasedFileContent(t, target, "edited\n")
	for _, relation := range []string{"sibling", "child", "ancestor", "unrelated-lead", "wrong-conversation", "wrong-root"} {
		t.Run(relation, func(t *testing.T) {
			parent, role, hosted := f.lead, roleDelegate, false
			if relation == "child" {
				parent = f.key
			}
			if relation == "unrelated-lead" {
				parent, role, hosted = "", roleLead, true
			}
			key, err := f.owner.sessions.mint(f.root, role, parent)
			if err != nil {
				t.Fatal(err)
			}
			if relation == "ancestor" {
				key, hosted = f.lead, true
			}
			if relation == "wrong-conversation" || relation == "wrong-root" {
				key = f.key
			}
			other := leasedFileConnection(t, f.owner, key, hosted)
			if relation == "wrong-conversation" {
				other.s.conversation = wsmailbox.ReplyID(f.lead)
			}
			if relation == "wrong-root" {
				other.b.Root, other.b.Cwd = wstestutil.CanonicalTempDir(t), f.root
			}
			for _, tool := range []string{"fs.write", "fs.edit"} {
				other.direct(t, tool, leasedFileArgs(target, tool), false)
				leasedFileContent(t, target, "edited\n")
			}
			wantPrompts := 0
			if hosted {
				wantPrompts = 2
			}
			if other.prompts != wantPrompts || other.records != 0 {
				t.Fatalf("outside=%d records=%d", other.prompts, other.records)
			}
		})
	}
	// Another real lease in the same pool belongs only to its exact acquirer.
	lead := leasedFileConnection(t, f.owner, f.lead, true)
	lead.base = f.base
	other := lead.acquire(t, "lead-own")
	otherTarget := filepath.Join(other.Path, "f.txt")
	f.direct(t, "fs.write", leasedFileArgs(otherTarget, "fs.write"), false)
	leasedFileContent(t, otherTarget, "base\n")
	lead.direct(t, "fs.edit", leasedFileArgs(otherTarget, "fs.edit"), true)
	leasedFileContent(t, otherTarget, "edited\n")
}

func TestFileWriteLeasedSafety(t *testing.T) {
	for _, mode := range []string{"gitfile", "git-metadata", "escape", "escape-owned", "read-only", "daemon-state"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "daemon-state" {
				t.Setenv(wsstate.EnvCacheHome, wstestutil.CanonicalTempDir(t))
			}
			f := newLeasedFileFixture(t, false)
			acq := f.acquire(t, "safety")
			target := filepath.Join(acq.Path, "f.txt")
			want := "base\n"
			switch mode {
			case "gitfile", "git-metadata":
				target = filepath.Join(acq.Path, ".git")
				if mode == "git-metadata" {
					target = filepath.Join(wsgit.WorktreeAdminDirNoSpawn(acq.Path), "config")
					mustWrite(t, filepath.Dir(target), "config", "protected")
				}
				data, err := os.ReadFile(target)
				if err != nil {
					t.Fatal(err)
				}
				want = string(data)
			case "escape", "escape-owned":
				dest := wstestutil.CanonicalTempDir(t)
				if mode == "escape-owned" {
					dest = f.acquire(t, "second-owned").Path
				}
				mustWrite(t, dest, "f.txt", "base\n")
				link := filepath.Join(acq.Path, "escape")
				if err := os.Symlink(dest, link); err != nil {
					t.Skipf("escape symlink unavailable: %v", err)
				}
				target = filepath.Join(link, "f.txt")
			case "read-only":
				f.level = wsfs.AuthorityReadOnly
			case "daemon-state":
				dest := os.Getenv(wsstate.EnvCacheHome)
				f.b.Scratch = wsfs.ScratchBinding{CacheRoot: dest, RootReplyID: "root", ReplyID: "own"}
				target = filepath.Join(dest, "dashboard", "state")
				mustWrite(t, filepath.Dir(target), "state", "protected")
				want = "protected"
			}
			f.direct(t, "fs.write", leasedFileArgs(target, "fs.write"), false)
			leasedFileContent(t, target, want)
			wantOrdinary := 0
			if mode == "git-metadata" {
				// This lexical in-root target reaches the mutation's Git
				// guard after ordinary approval; it never records or writes.
				wantOrdinary = 1
			}
			if f.prompts != 0 || f.ordinary != wantOrdinary || f.records != 0 {
				t.Fatalf("outside=%d ordinary=%d records=%d", f.prompts, f.ordinary, f.records)
			}
		})
	}
}

// Count by source file, never line number: moving a wrapper must not break
// these assertions. Nonparallel tests keep the process-wide deltas causal.
func leasedFileIO(before, after map[string]int64, operation string) int64 {
	var n int64
	for site, count := range after {
		if strings.HasPrefix(site, "file_io_site:mcp/server_fs_write_lease.go:") &&
			(operation == "" || strings.HasSuffix(site, ":"+operation)) {
			n += count - before[site]
		}
	}
	return n
}

func TestFileWriteLeasedFastPathAndGrants(t *testing.T) {
	f := newLeasedFileFixture(t, true)
	grant := wstestutil.CanonicalTempDir(t)
	backing := []string{grant, "unused-one", "unused-two", "unused-three"}
	original := append([]string(nil), backing...)
	f.b.Grants = func() wsfs.CapabilityGrants { return wsfs.CapabilityGrants{WriteRoots: backing[:1]} }
	cache := wstestutil.CanonicalTempDir(t)
	f.b.Scratch = wsfs.ScratchBinding{CacheRoot: cache, RootReplyID: "root", ReplyID: "own"}
	acq := f.acquire(t, "counts")
	checkGrants := func() {
		t.Helper()
		if !reflect.DeepEqual(backing, original) || !reflect.DeepEqual(f.b.CurrentGrants().WriteRoots, original[:1]) {
			t.Fatalf("lease changed grants or spare backing capacity: %v", backing)
		}
	}
	checkGrants()
	for _, dir := range []string{f.root, grant, f.b.Scratch.SessionDir()} {
		for _, tool := range []string{"fs.write", "fs.edit"} {
			target := filepath.Join(dir, "fast.txt")
			mustWrite(t, dir, "fast.txt", "base\n")
			before := wsstate.FileIOCounters()
			f.direct(t, tool, leasedFileArgs(target, tool), true)
			after := wsstate.FileIOCounters()
			if n := leasedFileIO(before, after, ""); n != 0 {
				t.Fatalf("ordinary %s under %s added %d lease operations", tool, dir, n)
			}
			want := "written\n"
			if tool == "fs.edit" {
				want = "edited\n"
			}
			leasedFileContent(t, target, want)
			checkGrants()
		}
	}
	// The control uses another real checkout in this pool. Its presence must
	// neither increase candidate reads nor leave a reusable root grant.
	var baseline int64
	candidate := acq.Path
	for i := 0; i < 2; i++ {
		if i == 1 {
			candidate = f.acquire(t, "second-checkout-control").Path
		}
		target := filepath.Join(candidate, fmt.Sprintf("count-%d.txt", i))
		before := wsstate.FileIOCounters()
		f.direct(t, "fs.write", leasedFileArgs(target, "fs.write"), true)
		after := wsstate.FileIOCounters()
		opens := leasedFileIO(before, after, "open")
		var sites []int64
		for site, count := range after {
			if strings.HasPrefix(site, "file_io_site:mcp/server_fs_write_lease.go:") && strings.HasSuffix(site, ":open") && count > before[site] {
				sites = append(sites, count-before[site])
			}
		}
		sort.Slice(sites, func(i, j int) bool { return sites[i] < sites[j] })
		// Two pinned roots, three Git pointer reads, one lease read. The
		// helper has a distinct lease-open site so its count is exactly one.
		var poolScans int64
		for site, count := range after {
			if strings.HasSuffix(site, ":read_dir") &&
				(strings.HasPrefix(site, "file_io_site:mcp/worktree_") ||
					strings.HasPrefix(site, "file_io_site:mcp/server_fs_write_lease.go:") ||
					strings.HasPrefix(site, "file_io_site:wsgit/worktree_")) {
				poolScans += count - before[site]
			}
		}
		if opens != 6 || !reflect.DeepEqual(sites, []int64{1, 1, 1, 3}) || poolScans != 0 {
			t.Fatalf("candidate I/O: opens=%d sites=%v pool-scans=%d", opens, sites, poolScans)
		}
		all := leasedFileIO(before, after, "")
		t.Logf("control=%d lease-operations=%d opens=%d open-sites=%v pool-scans=%d", i, all, opens, sites, poolScans)
		if i == 0 {
			baseline = all
		} else if all != baseline {
			t.Fatalf("another checkout grew candidate I/O from %d to %d", baseline, all)
		}
		leasedFileContent(t, target, "written\n")
		checkGrants()
	}
}

func TestFileWriteLeasedLinkedRoot(t *testing.T) {
	f := newLeasedFileFixture(t, false)
	linked := filepath.Join(t.TempDir(), "linked")
	runGit(t, f.root, "worktree", "add", "--detach", linked, f.base)
	key, err := f.owner.sessions.mint(canonicalRootForTest(t, linked), roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	connection := leasedFileConnection(t, f.owner, key, true)
	connection.base = f.base
	acq := connection.acquire(t, "from-linked-root")
	target := filepath.Join(acq.Path, "f.txt")
	connection.direct(t, "fs.edit", leasedFileArgs(target, "fs.edit"), true)
	leasedFileContent(t, target, "edited\n")
	if connection.prompts != 0 || connection.ordinary != 1 || connection.records != 1 {
		t.Fatalf("outside=%d ordinary=%d records=%d", connection.prompts, connection.ordinary, connection.records)
	}
}
