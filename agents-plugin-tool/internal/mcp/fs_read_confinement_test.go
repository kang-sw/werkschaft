package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fsReadConfinementFixture models the worker connection, rather than a hosted
// lead: hostedSessionKey is empty, while conversation, record and live file
// binding identify the child. All keys and stores belong to temporary roots.
// Other confinement leaves can reuse call/do, setMode/setProjectMode and the
// synchronized setAuthority/setGrants without changing process environment.
type fsReadConfinementFixture struct {
	s                                     *Server
	leadEnv                               []string
	root, external, leadRoot, siblingRoot string
	key, leadKey, siblingKey              string
	reader                                *testRecordReader
	binding                               *FileWriteSession
	mu                                    sync.RWMutex
	authority                             wsfs.Authority
	grants                                wsfs.CapabilityGrants
}

func newFSReadConfinementFixture(t *testing.T) *fsReadConfinementFixture {
	t.Helper()
	base := wstestutil.CanonicalTempDir(t)
	f := &fsReadConfinementFixture{
		root: filepath.Join(base, "child"), external: filepath.Join(base, "external"),
		leadRoot: filepath.Join(base, "lead"), siblingRoot: filepath.Join(base, "sibling"),
		authority: wsfs.AuthorityReadOnly,
	}
	for name, root := range map[string]string{"child": f.root, "lead": f.leadRoot, "sibling": f.siblingRoot, "external": f.external} {
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		if name != "external" {
			initGit(t, root)
		}
		mustWrite(t, root, "sample.txt", name+" needle\n")
	}
	env := parallelTestEnv(t,
		"WS_CACHE_HOME="+filepath.Join(base, "cache"),
		"WS_CONFIG_HOME="+filepath.Join(base, "config"),
		"HOME="+filepath.Join(base, "home"), "USERPROFILE="+filepath.Join(base, "home"),
		envHostedSession+"=", envHostedSessionKey+"=", envAllowedTools+"=",
		wsagent.EnvPiToken+"=", wsagent.EnvPiEndpoint+"=",
		wsagent.EnvAgentSessionKey+"=", wsharnessenv.WorkerMarker+"=")
	// A worker environ() adds shell-only sentinels; keep the original isolated
	// environment for separate lead connections sharing these temporary stores.
	f.leadEnv = slices.Clone(env)
	f.s = newCallTestServerWithEnv(f.root, env)
	t.Cleanup(f.s.Close)
	mint := func(root string, role toolRole, parent string) string {
		t.Helper()
		key, err := f.s.sessions.mintWithPolicyParent(root, role, "", parent)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	f.leadKey = mint(f.leadRoot, roleLead, "")
	f.key = mint(f.root, roleDelegate, f.leadKey)
	f.siblingKey = mint(f.siblingRoot, roleDelegate, f.leadKey)
	parent := &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: wsmailbox.ReplyID(f.leadKey)}
	f.reader = newTestRecordReader(
		wsagent.Record{ReplyID: wsmailbox.ReplyID(f.key), WSKey: f.key, Root: f.root, Parent: parent},
		wsagent.Record{ReplyID: wsmailbox.ReplyID(f.siblingKey), WSKey: f.siblingKey, Root: f.siblingRoot, Parent: parent},
		wsagent.Record{ReplyID: wsmailbox.ReplyID(f.leadKey), WSKey: f.leadKey, Root: f.leadRoot, Lead: true},
	)
	f.s.recordReader = f.reader
	f.s.conversation = wsmailbox.ReplyID(f.key)
	f.s.env = newProcEnv(append(f.s.environ(), wsagent.EnvAgentSessionKey+"="+f.key))
	f.s.nativeReadsRemoved = true
	f.binding = &FileWriteSession{
		Root: f.root, Cwd: f.root, Authority: wsfs.AuthorityReadOnly, LiveAuthority: true,
		CurrentAuthority: func() wsfs.Authority {
			f.mu.RLock()
			defer f.mu.RUnlock()
			return f.authority
		},
		Grants: func() wsfs.CapabilityGrants {
			f.mu.RLock()
			defer f.mu.RUnlock()
			return wsfs.CapabilityGrants{
				ReadRoots: slices.Clone(f.grants.ReadRoots), WriteRoots: slices.Clone(f.grants.WriteRoots),
				Programs: slices.Clone(f.grants.Programs),
			}
		},
	}
	f.s.fileWrites = f.binding
	if f.s.hostedSessionKey() != "" {
		t.Fatal("fixture must model a worker with no hosted lead session entry")
	}
	return f
}

func (f *fsReadConfinementFixture) call(t *testing.T, name string, args map[string]any) response {
	t.Helper()
	return f.s.callTool(context.Background(), doRequest(json.RawMessage("1"), name, maps.Clone(args), nil))
}

func (f *fsReadConfinementFixture) do(t *testing.T, key, code string) response {
	t.Helper()
	args := map[string]any{"code": code, "trace": false}
	if key != "" {
		args["session_key"] = key
	}
	return f.call(t, "do", args)
}

func (f *fsReadConfinementFixture) setMode(t *testing.T, key, mode string) {
	t.Helper()
	if err := f.s.sessions.setOverride(key, wsconfig.ItemFSReadConfinement, mode); err != nil {
		t.Fatal(err)
	}
}

func (f *fsReadConfinementFixture) setProjectMode(t *testing.T, root, mode string) {
	t.Helper()
	opts := f.s.configOptions()
	opts.RepoRoot = root
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	if err := resolver.Set(wsconfig.ItemFSReadConfinement, mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
		t.Fatal(err)
	}
}

func (f *fsReadConfinementFixture) setAuthority(level wsfs.Authority) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.authority = level
}

func (f *fsReadConfinementFixture) setGrants(roots ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.grants.ReadRoots = slices.Clone(roots)
}

type fsReadConfinementAction struct {
	name, tool string
	json       bool
	directory  bool
}

func fsReadConfinementActions() []fsReadConfinementAction {
	return []fsReadConfinementAction{
		{name: "read-text", tool: "fs.read"},
		{name: "read-json", tool: "fs.read", json: true},
		{name: "list", tool: "fs.list", json: true, directory: true},
		{name: "grep", tool: "fs.grep", json: true, directory: true},
		{name: "glob", tool: "fs.glob", json: true, directory: true},
	}
}

func (a fsReadConfinementAction) args(root, key string) map[string]any {
	path := root
	if !a.directory {
		path = filepath.Join(root, "sample.txt")
	}
	args := map[string]any{"path": path}
	if key != "" {
		args["session_key"] = key
	}
	if a.json {
		args["format"] = "json"
	}
	if a.tool == "fs.grep" {
		args["pattern"] = "needle"
	}
	if a.tool == "fs.glob" {
		args["pattern"] = "*.txt"
	}
	return args
}

// Read the independent keyed block, not joined text that could hide a corrupt
// JSON handler value or a diagnostic accidentally appended to that value.
func fsReadConfinementBlocks(t *testing.T, resp response) ([]contentBlock, string) {
	t.Helper()
	result, ok := resp.Result.(map[string]any)
	if !ok {
		t.Fatalf("missing tool result: %+v", resp)
	}
	var payload []contentBlock
	diagnostic := ""
	for _, block := range doContentBlocks(result["content"]) {
		var keys map[string]json.RawMessage
		if block.Type == "text" && json.Unmarshal([]byte(block.Text), &keys) == nil && keys["fs_read_confinement"] != nil {
			if diagnostic != "" || len(keys) != 1 {
				t.Fatalf("diagnostic must be one independent keyed block: %+v", block)
			}
			diagnostic = block.Text
		} else {
			payload = append(payload, block)
		}
	}
	return payload, diagnostic
}

func assertFSReadConfinementIssue(t *testing.T, resp response, mode, root, path, reason string) {
	t.Helper()
	_, diagnostic := fsReadConfinementBlocks(t, resp)
	if diagnostic == "" {
		t.Fatalf("missing confinement diagnostic: %s", doResponseText(resp))
	}
	issues, overflow, worktree, guidance := decodeFSReadDiagnostic(t, diagnostic)
	if overflow || worktree != root {
		t.Fatalf("diagnostic = %s", diagnostic)
	}
	requested := 0
	for _, issue := range issues {
		if issue.Mode != mode || issue.Reason != reason {
			t.Fatalf("diagnostic = %s", diagnostic)
		}
		if issue.Path == path {
			requested++
		}
	}
	if requested != 1 {
		t.Fatalf("requested path must appear once: %s", diagnostic)
	}
	if !strings.Contains(guidance, "agent.grant extra_paths") {
		t.Fatalf("missing parent grant API guidance: %s", diagnostic)
	}
}

func TestFSReadConfinementDispatchIdentity(t *testing.T) {
	for _, authority := range []wsfs.Authority{wsfs.AuthorityReadOnly, wsfs.AuthorityWorkdirWrite} {
		for _, mode := range []string{"warn", "enforce"} {
			t.Run(string(authority)+"/"+mode, func(t *testing.T) {
				f := newFSReadConfinementFixture(t)
				f.setAuthority(authority)
				f.setMode(t, f.leadKey, "off")
				f.setMode(t, f.siblingKey, "off")
				f.setMode(t, f.key, mode)
				// Three competing roots: only the live binding may select reach.
				f.s.root = f.leadRoot
				rec, _ := f.reader.RecordByReplyID(f.s.conversation)
				rec.Root = f.siblingRoot
				f.reader.Set(rec)
				for label, key := range map[string]string{"omitted": "", "own": f.key, "sibling": f.siblingKey, "lead": f.leadKey} {
					for _, action := range fsReadConfinementActions() {
						t.Run(label+"/"+action.name, func(t *testing.T) {
							args := action.args(".", key)
							inside := f.call(t, action.tool, args)
							if responseIsError(inside) || !strings.Contains(doResponseText(inside), "sample.txt") && action.directory ||
								!action.directory && !strings.Contains(doResponseText(inside), "child needle") {
								t.Fatalf("bound relative root lost: %s", doResponseText(inside))
							}
							if _, diagnostic := fsReadConfinementBlocks(t, inside); diagnostic != "" {
								t.Fatalf("inside read warned: %s", diagnostic)
							}
							for _, outside := range []string{f.external, f.siblingRoot, f.leadRoot} {
								args := action.args(outside, key)
								resp := f.call(t, action.tool, args)
								if responseIsError(resp) != (mode == "enforce") {
									t.Fatalf("external read admission: %s", doResponseText(resp))
								}
								assertFSReadConfinementIssue(t, resp, mode, f.root, args["path"].(string), "outside_reach")
								payload, _ := fsReadConfinementBlocks(t, resp)
								if mode == "warn" && action.json && (len(payload) != 1 || !json.Valid([]byte(payload[0].Text))) {
									t.Fatalf("warning corrupted JSON payload: %+v", payload)
								}
							}
						})
					}
				}
			})
		}
	}
}

func TestFSReadConfinementDispatchExemptions(t *testing.T) {
	for _, topLevel := range []bool{false, true} {
		t.Run(fmt.Sprintf("top-level=%v", topLevel), func(t *testing.T) {
			f := newFSReadConfinementFixture(t)
			f.setMode(t, f.key, "enforce")
			if topLevel {
				rec, _ := f.reader.RecordByReplyID(f.s.conversation)
				rec.Lead, rec.Parent = true, nil
				f.reader.Set(rec)
			} else {
				f.setAuthority(wsfs.AuthorityFull)
			}
			for _, action := range fsReadConfinementActions() {
				args := action.args(f.external, f.key)
				resp := f.call(t, action.tool, args)
				if responseIsError(resp) {
					t.Fatal(doResponseText(resp))
				}
				if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
					t.Fatalf("exempt caller warned: %s", diagnostic)
				}
				inner := f.do(t, f.key, "return "+fsReadConfinementJS(t, action, args)+";")
				if responseIsError(inner) {
					t.Fatal(doResponseText(inner))
				}
				if _, diagnostic := fsReadConfinementBlocks(t, inner); diagnostic != "" {
					t.Fatalf("exempt inner caller warned: %s", diagnostic)
				}
			}
		})
	}
}

func TestFSReadConfinementDispatchDefaultOffParity(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	for _, action := range fsReadConfinementActions() {
		for _, key := range []string{"", f.key, f.siblingKey, f.leadKey} {
			t.Run(action.name+"/"+key, func(t *testing.T) {
				args := action.args(f.external, key)
				absent := f.call(t, action.tool, args)
				f.setMode(t, f.key, "off")
				off := f.call(t, action.tool, args)
				f.setAuthority("")
				legacy := f.call(t, action.tool, args)
				f.setAuthority(wsfs.AuthorityReadOnly)
				if responseIsError(absent) != (key == "") || responseIsError(off) != responseIsError(absent) ||
					responseIsError(legacy) != responseIsError(absent) || !reflect.DeepEqual(absent.Result, off.Result) || !reflect.DeepEqual(off.Result, legacy.Result) {
					t.Fatalf("default/off changed legacy payload: absent=%+v off=%+v invalid-authority=%+v", absent, off, legacy)
				}
				if err := f.s.sessions.deleteOverride(f.key, wsconfig.ItemFSReadConfinement); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestFSReadConfinementDispatchFailures(t *testing.T) {
	for _, failure := range []string{"invalid-mode", "resolution-error", "invalid-authority", "empty-authority", "missing-binding", "missing-record"} {
		t.Run(failure, func(t *testing.T) {
			f := newFSReadConfinementFixture(t)
			mode, reason := "enforce", "invalid_authority"
			switch failure {
			case "invalid-mode":
				f.setMode(t, f.key, "private-invalid-mode")
				mode, reason = "unknown", "config_error"
			case "resolution-error":
				mustWrite(t, f.root, ".ws-workflow/config.json", "private-malformed-config")
				mode, reason = "unknown", "config_error"
			default:
				f.setMode(t, f.key, "enforce")
				switch failure {
				case "invalid-authority":
					f.setAuthority("private-invalid-authority")
				case "empty-authority":
					f.setAuthority("")
				case "missing-binding":
					f.s.fileWrites = nil
				case "missing-record":
					f.reader.Delete(f.s.conversation)
					reason = "identity_error"
				}
			}
			for _, action := range fsReadConfinementActions() {
				args := action.args(f.root, f.leadKey)
				resp := f.call(t, action.tool, args)
				if !responseIsError(resp) {
					t.Fatalf("%s failed open: %s", failure, doResponseText(resp))
				}
				assertFSReadConfinementIssue(t, resp, mode, f.root, args["path"].(string), reason)
				if strings.Contains(doResponseText(resp), "private-") {
					t.Fatalf("diagnostic leaked invalid input: %s", doResponseText(resp))
				}
			}
		})
	}
}

func TestFSReadConfinementLiveConfig(t *testing.T) {
	for _, scope := range []string{"session", "project", "inherited-session"} {
		t.Run(scope, func(t *testing.T) {
			f := newFSReadConfinementFixture(t)
			for _, mode := range []string{"off", "warn", "enforce", "warn", "off"} {
				switch scope {
				case "session":
					f.setMode(t, f.key, mode)
				case "project":
					f.setProjectMode(t, f.root, mode)
				case "inherited-session":
					f.setMode(t, f.leadKey, mode)
				}
				for _, action := range fsReadConfinementActions() {
					resp := f.call(t, action.tool, action.args(f.external, f.siblingKey))
					if responseIsError(resp) != (mode == "enforce") {
						t.Fatalf("%s live %s: %s", scope, mode, doResponseText(resp))
					}
					_, diagnostic := fsReadConfinementBlocks(t, resp)
					if (diagnostic == "") != (mode == "off") {
						t.Fatalf("%s live %s diagnostics: %s", scope, mode, diagnostic)
					}
				}
			}
		})
	}
}

// An invocation snapshots mode, authority and grants before filesystem I/O.
// Pause at the grant callback to publish changes while a public call is in
// flight, then prove that only the next call observes the new admission state.
func TestFSReadConfinementLiveChangesConcurrent(t *testing.T) {
	for _, change := range []string{"authority", "config", "grants"} {
		for _, inner := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/inner=%v", change, inner), func(t *testing.T) {
				f := newFSReadConfinementFixture(t)
				f.setMode(t, f.key, "enforce")
				if change == "grants" {
					f.setGrants(f.external)
				}
				entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
				results := make(chan response, 1)
				var first, unblock sync.Once
				ctx, cancel := wstestutil.WaitContext(t)
				t.Cleanup(func() {
					unblock.Do(func() { close(release) })
					cancel()
					wstestutil.WaitSignal(t, "in-flight filesystem call joined", finished)
				})
				original := f.binding.Grants
				f.binding.Grants = func() wsfs.CapabilityGrants {
					snapshot := original()
					first.Do(func() {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
						}
					})
					return snapshot
				}
				action := fsReadConfinementActions()[1]
				args := action.args(f.external, f.leadKey)
				call := func() response {
					if inner {
						return f.do(t, f.siblingKey, "return "+fsReadConfinementJS(t, action, args)+";")
					}
					return f.call(t, action.tool, args)
				}
				go func() {
					defer close(finished)
					results <- call()
				}()
				wstestutil.WaitSignal(t, "read admission took its live snapshot", entered)
				switch change {
				case "authority":
					f.setAuthority(wsfs.AuthorityFull)
				case "config":
					f.setMode(t, f.key, "off")
				case "grants":
					f.setGrants()
				}
				unblock.Do(func() { close(release) })
				wstestutil.WaitSignal(t, "in-flight call completed", finished)
				resp := <-results
				if responseIsError(resp) != (change != "grants") {
					t.Fatalf("in-flight snapshot changed: %s", doResponseText(resp))
				}
				next := call()
				if responseIsError(next) != (change == "grants") {
					t.Fatalf("next call missed live change: %s", doResponseText(next))
				}
			})
		}
	}
}
