package wsagent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestFSCutoverProbeFixtures(t *testing.T) {
	t.Parallel()
	regs := BuiltinBackendRegistrations()
	claude := regs[BackendClaude].FSCutover
	pi := regs[BackendPiRPC].FSCutover
	if claude == nil || claude.Since != "2.1.337" || !slices.Equal(claude.Tools, []string{"Read", "Write", "Edit", "Grep", "Glob", "MultiEdit"}) {
		t.Fatalf("Claude support: %+v", claude)
	}
	if pi == nil || pi.Since != "1.5.2" || !slices.Equal(pi.Tools, []string{"read", "edit", "write", "grep", "find", "ls"}) {
		t.Fatalf("Pi support: %+v", pi)
	}
	inits := claudeFixtureInits(t, "claude-2.1.337-native-fs-tools.jsonl")
	if len(inits) != 4 {
		t.Fatalf("Claude probe rows=%d", len(inits))
	}
	for _, pair := range [][2]int{{0, 1}, {2, 3}} {
		before, after := inits[pair[0]], inits[pair[1]]
		if before.Version != claude.Since || after.Version != claude.Since {
			t.Fatal("fixture version differs from registration")
		}
		for _, name := range []string{"Read", "Edit", "Write"} {
			if !slices.Contains(before.Tools, name) {
				t.Fatalf("baseline missing %s", name)
			}
		}
		for _, name := range claude.Tools {
			if slices.Contains(after.Tools, name) {
				t.Fatalf("Claude still lists %s", name)
			}
		}
		for _, name := range before.Tools {
			if !slices.Contains(claude.Tools, name) && !slices.Contains(after.Tools, name) {
				t.Fatalf("Claude lost unrelated %s", name)
			}
		}
	}
	for _, name := range []string{"Glob", "Grep"} {
		if !slices.Contains(inits[2].Tools, name) {
			t.Fatalf("exec-only probe misses %s", name)
		}
	}
	f, err := os.Open(filepath.Join("testdata", "pi-1.5.2-native-fs-tools.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows []struct {
		Tools   []string
		Version string `json:"pi_version"`
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "#") || sc.Text() == "" {
			continue
		}
		var row struct {
			Tools   []string
			Version string `json:"pi_version"`
		}
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if row.Version != pi.Since {
			t.Fatalf("Pi version %s", row.Version)
		}
		rows = append(rows, row)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 6 {
		t.Fatalf("Pi probe rows=%d", len(rows))
	}
	for _, pair := range [][2]int{{0, 1}, {2, 3}, {4, 5}} {
		before, after := rows[pair[0]].Tools, rows[pair[1]].Tools
		for _, name := range pi.Tools {
			if slices.Contains(after, name) {
				t.Fatalf("Pi still lists %s", name)
			}
		}
		for _, name := range before {
			if !slices.Contains(pi.Tools, name) && !slices.Contains(after, name) {
				t.Fatalf("Pi lost unrelated %s", name)
			}
		}
	}
	for _, name := range pi.Tools {
		if !slices.Contains(rows[4].Tools, name) {
			t.Fatalf("explicit-all Pi probe misses %s", name)
		}
	}
}

func TestFSCutoverAdapterFlagsAndWorkerInit(t *testing.T) {
	t.Parallel()
	for _, fs := range []bool{false, true} {
		for _, exec := range []bool{false, true} {
			for _, lead := range []bool{false, true} {
				spec := StartSpec{Root: t.TempDir(), FSCutover: fs, ExecCutover: exec, PermissionLevel: PermissionWorkdirWrite,
					Profile: Profile{Tools: []string{"Read", "Read(src/*)", "Edit", "Write", "Grep", "Glob", "MultiEdit", "Bash", "WebSearch"},
						WSTools: fsCutoverReplacement(PermissionWorkdirWrite)},
					WSMCP: &MCPCommand{Command: "/unused/ws-mcp"}}
				if lead {
					spec.Lead = &LeadSpec{}
				}
				args, err := claudeArgs(spec)
				if err != nil {
					t.Fatal(err)
				}
				removed, _ := flagValue(args, "--disallowedTools")
				for _, name := range claudeNativeFSTools {
					if slices.Contains(strings.Split(removed, ","), name) != fs {
						t.Fatalf("lead=%v fs=%v exec=%v removed=%s", lead, fs, exec, removed)
					}
				}
				if !lead {
					bases, _ := flagValue(args, "--tools")
					for _, name := range claudeNativeFSTools {
						if slices.Contains(strings.Split(bases, ","), name) == fs {
							t.Fatalf("--tools re-adds removed %s: %s", name, bases)
						}
					}
					rules := claudeAllowedRules(spec)
					for _, rule := range rules {
						if fs && slices.Contains(claudeNativeFSTools, ToolBase(rule)) {
							t.Fatalf("rule re-adds %s", rule)
						}
					}
					init := fsWorkerInit(t)
					for _, name := range []string{"Read", "Edit", "Write", "Grep", "Glob", "MultiEdit", "Bash", "WebSearch"} {
						if !slices.Contains(claudeRemovedTools(spec), name) {
							init.Tools = append(init.Tools, name)
						}
					}
					for _, name := range spec.Profile.WSTools {
						init.Tools = append(init.Tools, claudeMCPToolName(ReservedMCPServer, name))
					}
					if err := checkClaudeInit(init, spec); err != nil {
						t.Fatal(err)
					}
					if slices.Contains(claudeInitShape(init, spec), ItemToolRemoval) {
						t.Fatalf("capability mismatch fs=%v exec=%v", fs, exec)
					}
					if fs {
						init.Tools = append(init.Tools, "Read")
						if err := checkClaudeInit(init, spec); err == nil {
							t.Fatal("retained native Read admitted")
						}
						if !slices.Contains(claudeInitShape(init, spec), ItemToolRemoval) {
							t.Fatal("retained native Read not demoted")
						}
					}
				}
				// Exercise the flags delivered to both SDK modes through private stdin.
				spec.AccountConfigDir = t.TempDir()
				spec.MCPSession = &MCPSession{URL: "http://127.0.0.1:1/mcp", Token: "fixture-token"}
				piFlags := func() []string {
					t.Helper()
					raw, err := pirpcOpenLine(spec, spec.Root)
					var open piFixtureOpen
					if err != nil || json.Unmarshal(raw, &open) != nil || !open.valid(spec.AccountConfigDir) || open.MCP == nil {
						t.Fatal("invalid private Pi launch")
					}
					return open.Args
				}
				piArgs := piFlags()
				excluded, _ := flagValue(piArgs, "--exclude-tools")
				names := strings.Split(excluded, ",")
				for _, name := range pirpcNativeFSTools {
					if slices.Contains(names, name) != fs {
						t.Fatalf("Pi lead=%v fs=%v exec=%v excludes=%s", lead, fs, exec, excluded)
					}
				}
				if slices.Contains(names, "bash") != exec {
					t.Fatalf("Pi lost exec decision: %s", excluded)
				}
				spec.PermissionLevel = PermissionReadOnly
				ro := piFlags()
				if !slices.Contains(ro, "-nbt") || slices.Contains(ro, "--exclude-tools") {
					t.Fatal("read-only Pi launch changed")
				}
			}
		}
	}
	spec := StartSpec{Lead: &LeadSpec{RigStudio: true}, FSCutover: true, WSMCP: &MCPCommand{Command: "/unused/ws-mcp"}}
	args, err := claudeArgs(spec)
	if err != nil {
		t.Fatal(err)
	}
	if tools, _ := flagValue(args, "--tools"); tools != "Read,Grep,Glob,Edit,Write,MultiEdit" {
		t.Fatal(tools)
	}
	for _, name := range claudeNativeFSTools {
		if slices.Contains(claudeRemovedTools(spec), name) {
			t.Fatalf("Rig Studio removed %s", name)
		}
	}
}

func fsDecisionFixture(t *testing.T, backend string) (*conv, Record, Profile, fsCutoverInputs) {
	t.Helper()
	cfg := testConfig(t)
	reg := BuiltinBackendRegistrations()[backend]
	r := NewRunner(Options{Backends: map[string]BackendRegistration{backend: reg}, Config: cfg, Log: io.Discard})
	t.Cleanup(r.Close)
	rec := Record{ReplyID: "fs-probe", Root: t.TempDir(), Backend: backend, Lead: true}
	c := &conv{r: r, rec: rec}
	binary := harnessBinaryOf(BackendRegistration{}) // no executable; avoids a host dependency in decision tests
	since := "1.0.0"
	if reg.FSCutover != nil {
		since = reg.FSCutover.Since
	}
	r.noteHarnessVersion(backend, since, binary)
	in := fsCutoverInputs{binding: true, binary: binary, level: PermissionWorkdirWrite,
		files: &wsfs.FileWriteSession{Root: rec.Root, Authority: wsfs.AuthorityWorkdirWrite}}
	return c, rec, Profile{WSTools: fsCutoverReplacement(in.level)}, in
}

func TestFSCutoverSwitchAndSafetyGates(t *testing.T) {
	t.Parallel()
	prefix := wsconfig.ItemFSNativeToolRemoval
	for _, backend := range []string{BackendClaude, BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			for _, tc := range []struct {
				name   string
				values map[string]string
				want   bool
			}{
				{"default", nil, true},
				{"bare", map[string]string{prefix: "true"}, true},
				{"all", map[string]string{prefix + ".all": "ON"}, true},
				{"bucket", map[string]string{prefix + "." + backend: "true"}, true},
				{"bucket overrides all", map[string]string{prefix + "." + backend: "off", prefix + ".all": "true"}, false},
				{"all overrides bare", map[string]string{prefix + ".all": "false", prefix: "true"}, false},
				{"bucket overrides all off", map[string]string{prefix + "." + backend: "yes", prefix + ".all": "off"}, true},
				{"other bucket", map[string]string{prefix + ".pi": "true"}, true},
				{"invalid", map[string]string{prefix + "." + backend: "maybe", prefix + ".all": "true"}, true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					c, rec, def, in := fsDecisionFixture(t, backend)
					writeOverrides(t, filepath.Join(c.r.opts.Config.ConfigHome, "config.json"), tc.values)
					got, why := c.fsCutoverFor(rec, def, in)
					if got != tc.want || why != "" {
						t.Fatalf("cutover=%v reason=%s want=%v", got, why, tc.want)
					}
				})
			}
			for _, tc := range []struct {
				name, want string
				mutate     func(*conv, *Record, *Profile, *fsCutoverInputs)
			}{
				{"unknown version", "reported its version", func(c *conv, r *Record, _ *Profile, _ *fsCutoverInputs) { c.r.versions = nil }},
				{"old version", "older than", func(c *conv, r *Record, _ *Profile, in *fsCutoverInputs) {
					c.r.noteHarnessVersion(r.Backend, "0.0.1", in.binary)
				}},
				{"changed binary", "binary changed", func(_ *conv, _ *Record, _ *Profile, in *fsCutoverInputs) { in.binary = "different" }},
				{"unresolved binary", "does not resolve", func(_ *conv, _ *Record, _ *Profile, in *fsCutoverInputs) { in.binary = harnessUnresolved + "missing" }},
				{"stdio or bridge", "no trusted", func(_ *conv, _ *Record, _ *Profile, in *fsCutoverInputs) { in.binding = false }},
				{"Rig Studio", "Rig Studio", func(_ *conv, r *Record, _ *Profile, _ *fsCutoverInputs) { r.CompanionRole = companionRoleRigStudio }},
				{"worker lacks glob", "no fs.glob", func(_ *conv, r *Record, p *Profile, _ *fsCutoverInputs) {
					r.Lead = false
					p.WSTools = slices.DeleteFunc(p.WSTools, func(s string) bool { return s == "fs.glob" })
				}},
				{"writer lacks edit", "no fs.edit", func(_ *conv, r *Record, p *Profile, _ *fsCutoverInputs) {
					r.Lead = false
					p.WSTools = slices.DeleteFunc(p.WSTools, func(s string) bool { return s == "fs.edit" })
				}},
				{"writer lacks write", "no fs.write", func(_ *conv, r *Record, p *Profile, _ *fsCutoverInputs) {
					r.Lead = false
					p.WSTools = slices.DeleteFunc(p.WSTools, func(s string) bool { return s == "fs.write" })
				}},
				{"no lifecycle write path", "not bound", func(c *conv, r *Record, _ *Profile, _ *fsCutoverInputs) {
					reg := c.r.opts.Backends[r.Backend]
					reg.Lifecycle.FileWriteTools = false
					c.r.opts.Backends[r.Backend] = reg
				}},
				{"no binding", "not bound", func(_ *conv, _ *Record, _ *Profile, in *fsCutoverInputs) { in.files = nil }},
				{"unresolved authority", "no write level", func(_ *conv, _ *Record, _ *Profile, in *fsCutoverInputs) { in.files.Authority = "" }},
				{"read-only authority", "no write level", func(_ *conv, _ *Record, _ *Profile, in *fsCutoverInputs) {
					in.files.PerCallAuthority = func(bool) (wsfs.Authority, func()) { return wsfs.AuthorityReadOnly, func() {} }
				}},
				{"relative root", "no write level", func(_ *conv, _ *Record, _ *Profile, in *fsCutoverInputs) { in.files.Root = "relative" }},
				{"unresolved launch level", "unresolved", func(_ *conv, _ *Record, _ *Profile, in *fsCutoverInputs) { in.level = "" }},
			} {
				t.Run(tc.name, func(t *testing.T) {
					c, rec, def, in := fsDecisionFixture(t, backend)
					writeOverrides(t, filepath.Join(c.r.opts.Config.ConfigHome, "config.json"), nil)
					tc.mutate(c, &rec, &def, &in)
					if got, why := c.fsCutoverFor(rec, def, in); got || !strings.Contains(why, tc.want) {
						t.Fatalf("cutover=%v reason=%q want=%q", got, why, tc.want)
					}
				})
			}
			c, rec, def, in := fsDecisionFixture(t, backend)
			writeOverrides(t, filepath.Join(c.r.opts.Config.ConfigHome, "config.json"), nil)
			rec.Lead = false
			if on, why := c.fsCutoverFor(rec, def, in); !on {
				t.Fatal(why)
			}
			in.level, in.files = PermissionReadOnly, nil
			def.WSTools = fsCutoverReplacement(in.level)
			if on, why := c.fsCutoverFor(rec, def, in); !on {
				t.Fatal(why)
			}
			if err := os.WriteFile(filepath.Join(c.r.opts.Config.ConfigHome, "config.json"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			wsconfig.InvalidatePath(filepath.Join(c.r.opts.Config.ConfigHome, "config.json"))
			if on, why := c.fsCutoverFor(rec, def, in); !on || why != "" {
				t.Fatalf("unreadable config cutover=%v why=%s", on, why)
			}
		})
	}
	for _, backend := range []string{BackendCodex, BackendAgy, BackendWerk, BackendPi} {
		t.Run(backend, func(t *testing.T) {
			c, rec, def, in := fsDecisionFixture(t, backend)
			if c.r.opts.Backends[backend].FSCutover != nil {
				t.Fatal("unexpected FS cutover registration")
			}
			writeOverrides(t, filepath.Join(c.r.opts.Config.ConfigHome, "config.json"), nil)
			if on, _ := c.fsCutoverFor(rec, def, in); on {
				t.Fatal("unregistered backend affected")
			}
		})
	}
}

func fsLeadHarness(t *testing.T, enabled bool) *leadHarness {
	t.Helper()
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.FSCutover = BuiltinBackendRegistrations()[BackendClaude].FSCutover
	h.opts.Backends[BackendClaude] = reg
	seedHarnessVersions(t, h, map[string]string{BackendClaude: reg.FSCutover.Since})
	writeClaudeCutoverConfig(t, h, map[string]string{wsconfig.ItemFSNativeToolRemoval: map[bool]string{false: "false", true: "true"}[enabled]})
	h.endpoint = "http://127.0.0.1:1"
	return h.start()
}

func TestFSCutoverLeadLaunchFactAndRejoin(t *testing.T) {
	t.Parallel()
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "off", true: "on"}[enabled], func(t *testing.T) {
			h := fsLeadHarness(t, enabled)
			st := h.lead(BackendClaude, LeadOptions{PermissionMode: "acceptEdits"})
			args, rec := leadLaunch(t, h, st.ID)
			removed, _ := flagValue(args, "--disallowedTools")
			if slices.Contains(strings.Split(removed, ","), "Read") != enabled || nativeReadsRemovedForRecord(rec) != enabled {
				t.Fatalf("removed=%s holder fact=%q enabled=%v log=%s", removed, rec.NativeReadsRemovedHolder, enabled, h.log.String())
			}
			hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
			if !ok || hello.NativeReadsRemoved != enabled {
				t.Fatal("launch fact missing from trusted token")
			}
			writeClaudeCutoverConfig(t, h, map[string]string{wsconfig.ItemFSNativeToolRemoval: "false"})
			h.restart()
			h.quiesce(st.ID)
			hello, _, ok = h.runner.ResolveMCPToken(rec.MCPToken)
			if !ok || hello.NativeReadsRemoved != enabled {
				t.Fatal("rejoin recomputed the launch fact")
			}
			c := h.runner.resident(st.ID)
			if c.rejoinFSCutover(rec) != enabled {
				t.Fatal("mapper rejoin lost FS removal")
			}
			rec.HolderID = "other-holder"
			if c.rejoinFSCutover(rec) {
				t.Fatal("stale holder restored FS removal")
			}
		})
	}
}

func TestFSCutoverWorkerLaunchUsesBoundReplacement(t *testing.T) {
	t.Parallel()
	if suiteBackend != BackendClaude {
		t.Skip("Claude init surface")
	}
	for _, tc := range []struct {
		name        string
		level       PermissionLevel
		replacement bool
	}{
		{"incomplete", PermissionWorkdirWrite, false},
		{"complete", PermissionWorkdirWrite, true},
		{"unresolved", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := tc.replacement && tc.level != ""
			tools := fsCutoverReplacement(PermissionWorkdirWrite)
			if !tc.replacement {
				tools = slices.DeleteFunc(tools, func(s string) bool { return s == "fs.glob" })
			}
			raw, _ := json.Marshal(Profile{Backend: BackendClaude, Tools: []string{"Read", "Edit", "Write", "Glob", "Grep"}, WSTools: tools})
			h := newHarness(t, map[string]string{"files": string(raw)})
			h.runner.Close()
			h.backend.exe = filepath.Join(t.TempDir(), "fake-claude.exe")
			if err := os.WriteFile(h.backend.exe, []byte("fake"), 0o700); err != nil {
				t.Fatal(err)
			}
			reg := h.config.Backends[BackendClaude]
			reg.FSCutover = BuiltinBackendRegistrations()[BackendClaude].FSCutover
			h.config.Backends[BackendClaude] = reg
			h.endpoint = "http://127.0.0.1:1"
			log := &logBuffer{}
			h.config.Log = log
			writeOverrides(t, filepath.Join(h.config.Config.ConfigHome, "config.json"), map[string]string{wsconfig.ItemFSNativeToolRemoval: "true"})
			h.start()
			h.runner.noteHarnessVersion(BackendClaude, reg.FSCutover.Since, harnessBinaryOf(reg))
			st := h.create("files")
			if tc.level != "" {
				// Production spawns establish the same explicit selection before Send.
				if err := h.runner.writeGenericPermissionSelection(st.ID, wsdashboard.SessionDir(h.dir, st.ID), tc.level); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := h.runner.Send(st.ID, "hi"); err != nil {
				t.Fatal(err)
			}
			spec := h.backend.waitProcStart(t, 0)
			if spec.FSCutover != want {
				t.Fatalf("worker cutover=%v want=%v level=%s tools=%v log=%s", spec.FSCutover, want, spec.PermissionLevel, spec.Profile.WSTools, log.String())
			}
			spec.MCPSession.Started(nil, 777)
			hello, _, ok := h.runner.ResolveMCPToken(spec.MCPSession.Token)
			if !ok || hello.NativeReadsRemoved != want {
				t.Fatal("worker token lost launch fact")
			}
			if tc.level == "" && (spec.PermissionLevel != "" || hello.FileWrites == nil || hello.FileWrites.AuthorityForCall() != "") {
				t.Fatal("unresolved worker acquired write authority")
			}
			init := fsWorkerInit(t)
			for _, entry := range spec.Profile.Tools {
				if name := ToolBase(entry); !slices.Contains(claudeRemovedTools(spec), name) {
					init.Tools = append(init.Tools, name)
				}
			}
			for _, name := range spec.Profile.WSTools {
				init.Tools = append(init.Tools, claudeMCPToolName(ReservedMCPServer, name))
			}
			if err := checkClaudeInit(init, spec); err != nil {
				t.Fatal(err)
			}
			if slices.Contains(claudeInitShape(init, spec), ItemToolRemoval) {
				t.Fatal("worker capability mismatch")
			}
		})
	}
}

func fsWorkerInit(t *testing.T) claudeInit {
	t.Helper()
	var init claudeInit
	if err := json.Unmarshal([]byte(`{"permissionMode":"dontAsk","model":"test","mcp_servers":[{"name":"ws"}]}`), &init); err != nil {
		t.Fatal(err)
	}
	return init
}

type fsRolloutKeys struct {
	*fakeKeys
	values map[string]string
}

func (k fsRolloutKeys) GetOverride(_, key string) (string, bool) {
	v, ok := k.values[key]
	return v, ok
}
func (k fsRolloutKeys) ListOverrideKeys(string) []string {
	var keys []string
	for key := range k.values {
		keys = append(keys, key)
	}
	return keys
}

func TestFSRolloutDefaultAndScopedOptOut(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendPiRPC} {
		for _, lead := range []bool{true, false} {
			for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject, wsconfig.ScopeSession} {
				for _, suffix := range []string{"", ".all", "." + backend} {
					t.Run(fmt.Sprintf("%s/lead=%v/%s/%s", backend, lead, scope, suffix), func(t *testing.T) {
						c, rec, def, in := fsDecisionFixture(t, backend)
						rec.Lead, rec.WSKey = lead, "fs-session"
						if on, why := c.fsCutoverFor(rec, def, in); !on {
							t.Fatalf("default: %s", why)
						}
						key := wsconfig.ItemFSNativeToolRemoval + suffix
						if scope == wsconfig.ScopeSession {
							c.r.opts.Keys = fsRolloutKeys{fakeKeys: &fakeKeys{}, values: map[string]string{key: "off"}}
						} else {
							cfg := c.r.opts.Config
							cfg.RepoRoot = rec.Root
							resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
							if err := resolver.Set(key, "off", wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
								t.Fatal(err)
							}
						}
						if on, why := c.fsCutoverFor(rec, def, in); on || why != "" {
							t.Fatalf("opt out: on=%v reason=%s", on, why)
						}
					})
				}
			}
			t.Run(fmt.Sprintf("%s/lead=%v/corrupt", backend, lead), func(t *testing.T) {
				c, rec, def, in := fsDecisionFixture(t, backend)
				rec.Lead = lead
				path := filepath.Join(c.r.opts.Config.ConfigHome, "config.json")
				if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
				wsconfig.InvalidatePath(path)
				if on, why := c.fsCutoverFor(rec, def, in); !on {
					t.Fatalf("corrupt: %s", why)
				}
			})
		}
	}
}

func TestFSCutoverDefaultRetainsVersionAndCoverageGuards(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendPiRPC} {
		for _, lead := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/lead=%v", backend, lead), func(t *testing.T) {
				c, rec, def, in := fsDecisionFixture(t, backend)
				rec.Lead = lead
				c.r.noteHarnessVersion(backend, "0.0.1", in.binary)
				if on, why := c.fsCutoverFor(rec, def, in); on || !strings.Contains(why, "older than") {
					t.Fatalf("old version: on=%v reason=%s", on, why)
				}
				c.r.noteHarnessVersion(backend, c.r.opts.Backends[backend].FSCutover.Since, in.binary)
				def.WSTools = nil
				on, why := c.fsCutoverFor(rec, def, in)
				if on != lead {
					t.Fatalf("coverage: on=%v reason=%s", on, why)
				}
			})
		}
	}
}
