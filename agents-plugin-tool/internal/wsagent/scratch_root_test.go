package wsagent

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestScratchRootReplyID(t *testing.T) {
	root := Record{ReplyID: "root", Lead: true, WSKey: "parent-secret-never-share"}
	child := Record{ReplyID: "child", Parent: &ParentRef{Kind: ParentLead, ReplyID: "root"}}
	grand := Record{ReplyID: "grand", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "child"}}
	for _, tc := range []struct {
		name    string
		rec     Record
		records []Record
		want    string
	}{
		{"lead", root, nil, "root"},
		{"child", child, []Record{root}, "root"},
		{"sublead-grandchild", grand, []Record{root, child}, "root"},
		{"external", child, nil, "root"},
		{"missing-conversation", grand, nil, ""},
		{"cycle", child, []Record{{ReplyID: "root", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "child"}}}, ""},
		{"invalid-self", Record{ReplyID: "../root"}, nil, ""},
		{"invalid-parent", Record{ReplyID: "child", Parent: &ParentRef{Kind: ParentLead, ReplyID: "../root"}}, nil, ""},
		{"unknown-parent-kind", Record{ReplyID: "child", Parent: &ParentRef{Kind: "invalid", ReplyID: "root"}}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Runner{closed: map[string]Record{}}
			for _, rec := range tc.records {
				r.closed[rec.ReplyID] = rec
			}
			got, ok := r.scratchRootReplyID(tc.rec)
			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("root=%q,%v want %q", got, ok, tc.want)
			}
		})
	}
	t.Run("depth", func(t *testing.T) {
		for _, hops := range []int{16, 17} {
			r := &Runner{closed: map[string]Record{}}
			for i := 0; i <= hops; i++ {
				rec := Record{ReplyID: fmt.Sprintf("r%d", i)}
				if i < hops {
					rec.Parent = &ParentRef{Kind: ParentConversation, ReplyID: fmt.Sprintf("r%d", i+1)}
				}
				r.closed[rec.ReplyID] = rec
			}
			got, ok := r.scratchRootReplyID(r.closed["r0"])
			if ok != (hops == 16) || (ok && got != "r16") {
				t.Fatalf("hops=%d root=%q,%v", hops, got, ok)
			}
		}
	})
	t.Run("memoized-after-cooling", func(t *testing.T) {
		r := &Runner{closed: map[string]Record{"root": root, "child": child}}
		if got, ok := r.scratchRootReplyID(grand); !ok || got != "root" {
			t.Fatal(got, ok)
		}
		delete(r.closed, "child")
		if got, ok := r.scratchRootReplyID(grand); !ok || got != "root" {
			t.Fatal("success not memoized", got, ok)
		}
	})
	t.Run("miss-not-memoized", func(t *testing.T) {
		r := &Runner{closed: map[string]Record{}}
		if _, ok := r.scratchRootReplyID(grand); ok {
			t.Fatal("missing hop resolved")
		}
		r.closed["child"] = child
		if got, ok := r.scratchRootReplyID(grand); !ok || got != "root" {
			t.Fatal(got, ok)
		}
	})
	t.Run("cold-summary", func(t *testing.T) {
		r := &Runner{closedIndex: map[string]closedSummary{"child": {state: State{ID: "child", Parent: child.Parent}}}}
		if got, ok := r.scratchRootReplyID(grand); !ok || got != "root" {
			t.Fatal(got, ok)
		}
	})
}

func TestScratchCodexLeadBinding(t *testing.T) {
	r, c, rec, _, spec := scratchFixture(t)
	rec.Lead, rec.Backend, rec.Parent = true, BackendCodex, nil
	c.rec = rec
	for _, kind := range []string{"preliminary", "external", "durable"} {
		if kind == "durable" {
			c.bindDurableMCP(spec.MCPSession, rec, nil, PermissionWorkdirWrite)
		} else if kind == "external" {
			c.bindExternalLeadMCP(spec.MCPSession, rec)
		} else {
			c.bindMCPFileWrites(spec.MCPSession, rec, PermissionWorkdirWrite)
		}
		b := r.mcpTokens["token"].fileWrites.Scratch
		if b.WriteRoot(wsfs.AuthorityReadOnly) != "" {
			t.Fatal("Codex lead bound read-only scratch writes")
		}
		if b.WriteRoot(wsfs.AuthorityWorkdirWrite) != b.SessionDir() {
			t.Fatal("write-level lead lost scratch")
		}
	}
}

func scratchFixture(t *testing.T) (*Runner, *conv, Record, Profile, *StartSpec) {
	t.Helper()
	rec := Record{ReplyID: "scratchchild", Backend: BackendClaude, Root: wstestutil.CanonicalTempDir(t), Parent: &ParentRef{Kind: ParentLead, ReplyID: "scratchroot"}, WSKey: "own-child-key"}
	r := &Runner{opts: Options{Config: wsconfig.Options{CacheHome: wstestutil.CanonicalTempDir(t)}, Backends: BuiltinBackendRegistrations(), Log: io.Discard}, mcpTokens: map[string]*mcpToken{}}
	c := &conv{r: r, rec: rec}
	p := Profile{WSTools: []string{"fs.read", "fs.write", "fs.edit"}}
	spec := &StartSpec{MCPSession: &MCPSession{Token: "token"}, PermissionLevel: PermissionReadOnly}
	r.mcpTokens["token"] = &mcpToken{id: rec.ReplyID, env: map[string]string{}, fileWrites: &wsfs.FileWriteSession{Authority: wsfs.AuthorityReadOnly, Root: rec.Root, Scratch: wsfs.ScratchBinding{CacheRoot: r.opts.Config.CacheHome, RootReplyID: "scratchroot", ReplyID: rec.ReplyID}}}
	return r, c, rec, p, spec
}

func TestScratchEffectiveSurface(t *testing.T) {
	for _, name := range []string{"enabled", "readonly-codex-lead", "narrow-profile", "narrow-env", "web", "rig", "body", "mini-assistant", "ephemeral", "unbound", "wrong-token", "no-files", "no-scratch", "no-lifecycle", "unresolved-authority", "relative-worktree", "write", "full", "lead"} {
		t.Run(name, func(t *testing.T) {
			r, c, rec, p, spec := scratchFixture(t)
			level := PermissionReadOnly
			files := r.mcpTokens["token"].fileWrites
			want := false
			switch name {
			case "enabled":
				want = true
			case "readonly-codex-lead":
				rec.Lead, rec.Backend = true, BackendCodex
				files.Scratch = r.scratchBinding(rec)
				spec.Lead = &LeadSpec{}
			case "narrow-profile":
				p.WSTools = []string{"fs.read", "fs.edit"}
			case "narrow-env":
				r.mcpTokens["token"].env[EnvAllowedTools] = "fs.read,fs.edit"
			case "web":
				spec.WebResearchOnly = true
			case "rig":
				rec.CompanionRole = companionRoleRigStudio
			case "body":
				rec.CompanionRole = companionRoleBody
			case "mini-assistant":
				rec.CompanionRole = CompanionRoleMiniAssistant
			case "ephemeral":
				spec.Ephemeral = true
			case "unbound":
				spec.MCPSession = nil
			case "wrong-token":
				r.mcpTokens["token"].id = "other"
			case "no-files":
				r.mcpTokens["token"].fileWrites = nil
			case "no-scratch":
				files.Scratch = wsfs.ScratchBinding{}
			case "no-lifecycle":
				reg := r.opts.Backends[rec.Backend]
				reg.Lifecycle.FileWriteTools = false
				r.opts.Backends[rec.Backend] = reg
			case "unresolved-authority":
				files.Authority = ""
			case "relative-worktree":
				level = PermissionWorkdirWrite
				files.Authority = wsfs.AuthorityWorkdirWrite
				files.Root = "relative"
			case "write":
				level = PermissionWorkdirWrite
				files.Authority = wsfs.AuthorityWorkdirWrite
				want = true
			case "full":
				level = PermissionFull
				files.Authority = wsfs.AuthorityFull
				want = true
			case "lead":
				rec.Lead = true
				p.WSTools = nil
				want = true
			}
			c.decideScratchWrites(rec, p, spec, level)
			if spec.ScratchWrites != want || c.scratchWrites != want {
				t.Fatalf("surface=%v/%v want %v", spec.ScratchWrites, c.scratchWrites, want)
			}
			if line := r.scratchGuidance(rec, level, spec.ScratchWrites); (line != "") != want {
				t.Fatalf("guidance=%q", line)
			}
		})
	}
}

func TestScratchBindingExclusions(t *testing.T) {
	for _, name := range []string{"missing-root", "rig", "web", "relative-cache", "relative-env-cache"} {
		t.Run(name, func(t *testing.T) {
			r, _, rec, _, _ := scratchFixture(t)
			switch name {
			case "missing-root":
				rec.Parent.Kind = ParentConversation
			case "rig":
				rec.CompanionRole = companionRoleRigStudio
			case "web":
				rec.WebResearchOnly = true
			case "relative-cache":
				r = &Runner{opts: Options{Config: wsconfig.Options{CacheHome: "relative"}}}
			case "relative-env-cache":
				t.Setenv(wsstate.EnvCacheHome, "relative")
				r = &Runner{}
			}
			if b := r.scratchBinding(rec); b.Enabled() {
				t.Fatalf("unexpected binding %+v", b)
			}
			if line := r.scratchGuidance(rec, PermissionReadOnly, true); line != "" {
				t.Fatal(line)
			}
		})
	}
}

func TestScratchStaticGuidanceAndReplyIDSecurity(t *testing.T) {
	r, _, rec, p, _ := scratchFixture(t)
	r.closed = map[string]Record{"scratchroot": {ReplyID: "scratchroot", WSKey: "parent-secret-never-share", Lead: true}}
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy("scratchroot") })
	for _, kind := range []string{"lead", "write", "full", "read-only"} {
		t.Run(kind, func(t *testing.T) {
			member := rec
			level := PermissionWorkdirWrite
			if kind == "lead" {
				member = r.closed["scratchroot"]
				member.Root = rec.Root
			}
			if kind == "full" {
				level = PermissionFull
			}
			if kind == "read-only" {
				level = PermissionReadOnly
			}
			dir := wstestutil.CanonicalTempDir(t)
			var prior string
			for _, n := range []int64{0, wsstate.ScratchWarnBytes + 1} {
				wsstate.SetScratchOccupancy("scratchroot", n)
				line := r.scratchGuidance(member, level, true)
				if strings.Contains(line, "\n") || !strings.Contains(line, r.scratchBinding(member).SessionDir()) || !strings.Contains(line, "7 days idle") {
					t.Fatalf("bad static line %q", line)
				}
				var path string
				var err error
				if member.Lead {
					path, _, err = composeLeadInstructionsWithBytes(dir, member, "manual", "", false, line, instructionSetup{})
				} else {
					path, _, err = composeInstructionsWithBytes(dir, member, p, level, "system", "", "", line, instructionSetup{})
				}
				if err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				text := string(data)
				if prior != "" && prior != text {
					t.Fatal("occupancy changed static instructions")
				}
				prior = text
				if !member.Lead && strings.Contains(text, "parent-secret-never-share") {
					t.Fatal("parent key leaked")
				}
				if strings.Contains(r.scratchBinding(member).SessionDir(), "parent-secret-never-share") {
					t.Fatal("parent key in path")
				}
				if strings.Count(text, line) != 1 {
					t.Fatal("guidance not exactly once")
				}
				if kind == "read-only" && (!strings.Contains(line, "read-only for you") || !strings.Contains(line, r.scratchBinding(member).ChildDir())) {
					t.Fatal(line)
				}
				if kind == "write" && !strings.Contains(line, "read/write") {
					t.Fatal(line)
				}
			}
		})
	}
	if _, err := os.Stat(filepath.Join(r.scratchCacheRoot, "scratch")); !os.IsNotExist(err) {
		t.Fatalf("guidance touched scratch: %v", err)
	}
}

func TestScratchCompactionWarningMemoryOnly(t *testing.T) {
	r, c, rec, _, _ := scratchFixture(t)
	r.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
		return fmt.Sprintf("<ws-restore cause=%q>\nstate\n</ws-restore>", cause), nil
	}
	c.scratchWrites = true
	t.Cleanup(func() { wsstate.ForgetScratchOccupancy("scratchroot") })
	for _, n := range []int64{0, wsstate.ScratchWarnBytes, wsstate.ScratchWarnBytes + 1} {
		wsstate.SetScratchOccupancy("scratchroot", n)
		for _, marker := range []string{compactionRestoreMarker, restartRestoreMarker} {
			got := c.renderPendingNote(marker)
			want := n > wsstate.ScratchWarnBytes && marker == compactionRestoreMarker
			if strings.Contains(got, "remove files no longer needed") != want {
				t.Fatalf("size=%d marker=%q bundle=%s", n, marker, got)
			}
			if want && (!strings.Contains(got, r.scratchBinding(rec).SessionDir()) || !strings.Contains(got, "1.0 GiB") || strings.Index(got, "Scratchpad") > strings.Index(got, "</ws-restore>")) {
				t.Fatal(got)
			}
		}
	}
	c.scratchWrites = false
	if got := c.renderPendingNote(compactionRestoreMarker); strings.Contains(got, "Scratchpad") {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(r.scratchCacheRoot, "scratch")); !os.IsNotExist(err) {
		t.Fatalf("restore touched scratch: %v", err)
	}
}

// Starting runner conversations must not create the shared directory.
func TestScratchLeadAndSpawnStayLazy(t *testing.T) {
	h := newLeadHarness(t)
	backend := &fakeBackend{}
	reg := h.opts.Backends[BackendClaude]
	reg.Backend = durableStartFixture{fakeBackend: backend}
	reg.ProcessKind = ProcessDurable
	reg.Lifecycle.FileWriteTools = true
	h.opts.Backends[BackendClaude] = reg
	h.opts.Holders = nil
	h.opts.Config.CacheHome = wstestutil.CanonicalTempDir(t)
	h.opts.DaemonMCP = func(string) (MCPCommand, error) { return MCPCommand{Env: map[string]string{}}, nil }
	h.startAt("http://127.0.0.1:1")
	st := h.lead(BackendClaude, LeadOptions{})
	h.send(st.ID, "hello")
	leadSpec := backend.waitProcStart(t, 0)
	if !leadSpec.ScratchWrites {
		t.Fatal("lead scratch surface absent")
	}
	parent := ParentRef{Kind: ParentLead, ReplyID: st.ID}
	child, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), Root: h.root, Prompt: "work", Parent: &parent, PermissionLevel: PermissionReadOnly, delegatedAuthority: true})
	if err != nil {
		t.Fatal(err)
	}
	spec := backend.waitProcStart(t, 1)
	if !spec.ScratchWrites {
		t.Fatal("child scratch surface absent")
	}
	data, err := os.ReadFile(spec.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	rec := h.record(st.ID)
	if strings.Contains(string(data), rec.WSKey) {
		t.Fatal("parent raw key leaked into child")
	}
	childRec, ok := h.runner.memoryRecordOf(child.ID)
	if !ok {
		t.Fatal("spawned record missing")
	}
	scratch := h.runner.scratchBinding(childRec)
	if scratch.RootReplyID != st.ID || !strings.Contains(string(data), scratch.ChildDir()) {
		t.Fatalf("wrong child scratch instructions: %s", data)
	}
	leadData, err := os.ReadFile(leadSpec.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(leadData), scratch.SessionDir()) {
		t.Fatal("lead guidance absent")
	}
	if _, err := os.Stat(filepath.Join(h.opts.Config.CacheHome, "scratch")); !os.IsNotExist(err) {
		t.Fatalf("launch created scratch: %v", err)
	}
	hello, _, ok := h.runner.ResolveMCPToken(spec.MCPSession.Token)
	if !ok || hello.FileWrites == nil || hello.FileWrites.Scratch.ChildDir() != scratch.ChildDir() {
		t.Fatal("installed binding lost scratch")
	}
}

func TestScratchRootCacheBoundAndRederive(t *testing.T) {
	r := &Runner{}
	records := make([]Record, scratchRootCacheCap+1)
	for i := range records {
		records[i] = Record{ReplyID: fmt.Sprintf("child%d", i), Parent: &ParentRef{Kind: ParentLead, ReplyID: "root"}}
		if root, ok := r.scratchRootReplyID(records[i]); !ok || root != "root" {
			t.Fatalf("lineage %d: %q %v", i, root, ok)
		}
		if len(r.scratchRoots) > scratchRootCacheCap {
			t.Fatal("cache exceeded cap")
		}
	}
	for _, rec := range records {
		if _, exists := r.scratchRoots[rec.ReplyID]; exists {
			continue
		}
		if root, ok := r.scratchRootReplyID(rec); !ok || root != "root" {
			t.Fatalf("rederive: %q %v", root, ok)
		}
		if len(r.scratchRoots) != scratchRootCacheCap {
			t.Fatal("rederive exceeded cap")
		}
		return
	}
	t.Fatal("no entry evicted")
}
