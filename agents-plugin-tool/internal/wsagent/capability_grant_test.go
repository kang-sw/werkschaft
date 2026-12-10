package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func mustCapabilityGrant(t *testing.T, h *harness, caller AgentCaller, id string, req AgentGrantRequest) AgentGrantResult {
	t.Helper()
	req.Address = AgentAddress(id)
	result, err := h.runner.AgentGrant(caller, req)
	if err != nil {
		t.Fatalf("AgentGrant(%+v): %v", req, err)
	}
	return result
}

func capabilityRevoke(t *testing.T, h *harness, caller AgentCaller, id, grant string) AgentRevokeResult {
	t.Helper()
	result, err := h.runner.AgentRevoke(caller, AgentRevokeRequest{Address: AgentAddress(id), GrantID: grant})
	if err != nil {
		t.Fatalf("AgentRevoke(%s): %v", grant, err)
	}
	return result
}

func TestCapabilityGrantOwnership(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	lead := h.leadCaller()
	a, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "a", Tier: "medium", Authority: "workdir-write"})
	b, _ := h.agentRunning(h.holderOf(a), AgentSpawnRequest{Prompt: "b", Tier: "small", Authority: "workdir-write"})
	sibling, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "sibling", Tier: "small", Authority: "workdir-write"})
	path := GrantPath{Path: h.root, Access: GrantAccessRead}
	// A detached, record-less lead may grant to a deeper descendant.
	result := mustCapabilityGrant(t, h, lead, b, AgentGrantRequest{ExtraPaths: []GrantPath{path}})
	if result.Grant.ID != "g1" || result.Grant.By != AgentAddress(lead.Parent.ReplyID) {
		t.Fatalf("result=%+v", result)
	}
	middle := h.holderOf(a)
	_, err := h.runner.AgentRevoke(middle, AgentRevokeRequest{Address: AgentAddress(b), GrantID: result.Grant.ID})
	agentRefused(t, err, 403, "agent.revoke:", "ancestor of the granter")
	_, err = h.runner.AgentRevoke(h.holderOf(sibling), AgentRevokeRequest{Address: AgentAddress(b), GrantID: result.Grant.ID})
	agentRefused(t, err, 404, "agent.revoke:", "strictly descended")
	capabilityRevoke(t, h, lead, b, result.Grant.ID)
	result = mustCapabilityGrant(t, h, middle, b, AgentGrantRequest{ExtraPaths: []GrantPath{path}})
	// A granter's ancestor may revoke.
	capabilityRevoke(t, h, lead, b, result.Grant.ID)
	result = mustCapabilityGrant(t, h, middle, b, AgentGrantRequest{ExtraPaths: []GrantPath{path}})
	capabilityRevoke(t, h, middle, b, result.Grant.ID)
	for name, target := range map[string]string{"self": a, "peer": sibling, "parent": lead.Parent.ReplyID, "unknown": "missing"} {
		t.Run(name, func(t *testing.T) {
			_, err := h.runner.AgentGrant(middle, AgentGrantRequest{Address: AgentAddress(target), ExtraPaths: []GrantPath{path}})
			agentRefused(t, err, 404, "agent.grant:", "strictly descended")
		})
	}
	// A grandchild cannot grant to its ancestor.
	_, err = h.runner.AgentGrant(h.holderOf(b), AgentGrantRequest{Address: AgentAddress(a), ExtraPaths: []GrantPath{path}})
	agentRefused(t, err, 404, "agent.grant:", "strictly descended")
	if _, err = h.runner.CloseConversation(sibling); err != nil {
		t.Fatal(err)
	}
	_, err = h.runner.AgentGrant(lead, AgentGrantRequest{Address: AgentAddress(sibling), ExtraPaths: []GrantPath{path}})
	agentRefused(t, err, 404, "agent.grant:", "open hosted worker")
}

func TestCapabilityGrantTokenRoutesRefuseReadOnlyCaller(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	a, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "a", Tier: "medium", Authority: "workdir-write"})
	b, _ := h.agentRunning(h.holderOf(a), AgentSpawnRequest{Prompt: "b", Tier: "small", Authority: "read-only"})
	tok := h.token(0)
	code, body := h.tokenCall(tok, "agent.grant", AgentGrantRequest{Address: AgentAddress(b), ExtraCommands: []string{"make"}})
	if code != 200 || !strings.Contains(body, `"id":"g1"`) {
		t.Fatalf("grant route=%d %s", code, body)
	}
	code, body = h.tokenCall(tok, "agent.revoke", AgentRevokeRequest{Address: AgentAddress(b), GrantID: "g1"})
	if code != 200 {
		t.Fatalf("revoke route=%d %s", code, body)
	}
	if _, err := h.runner.SetPermissionLevel(a, PermissionReadOnly); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"agent.grant", "agent.revoke"} {
		var req any = AgentGrantRequest{Address: AgentAddress(b), ExtraCommands: []string{"make"}}
		if op == "agent.revoke" {
			req = AgentRevokeRequest{Address: AgentAddress(b), GrantID: "g1"}
		}
		code, body = h.tokenCall(tok, op, req)
		if code != 403 || !strings.Contains(body, op+": caller must currently") {
			t.Fatalf("read-only %s=%d %s", op, code, body)
		}
	}
}

func TestCapabilityGrantSubset(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	lead := h.leadCaller()
	ro, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "ro", Tier: "small", Authority: "read-only"})
	ww, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "ww", Tier: "medium", Authority: "workdir-write"})
	outside := t.TempDir()
	dangling := filepath.Join(h.root, "dangling")
	if err := os.Symlink(filepath.Join(h.root, "absent"), dangling); err != nil {
		t.Fatal(err)
	}
	creds, err := wscred.DefaultPath("")
	if err != nil {
		t.Fatal(err)
	}
	requests := map[string]AgentGrantRequest{
		"empty":                {},
		"over-level":           {Authority: "full"},
		"not-increase":         {Authority: "read-only"},
		"outside-write":        {Address: AgentAddress(ww), ExtraPaths: []GrantPath{{Path: outside, Access: GrantAccessWrite}}},
		"readonly-write":       {ExtraPaths: []GrantPath{{Path: h.root, Access: GrantAccessWrite}}},
		"state-dir":            {ExtraPaths: []GrantPath{{Path: h.dir, Access: GrantAccessRead}}},
		"state-parent":         {ExtraPaths: []GrantPath{{Path: filepath.Dir(h.dir), Access: GrantAccessWrite}}, Authority: "workdir-write"},
		"credential":           {ExtraPaths: []GrantPath{{Path: creds, Access: GrantAccessRead}}},
		"relative":             {ExtraPaths: []GrantPath{{Path: "relative", Access: GrantAccessRead}}},
		"tilde":                {ExtraPaths: []GrantPath{{Path: filepath.Join(h.root, "~bad"), Access: GrantAccessRead}}},
		"nul":                  {ExtraPaths: []GrantPath{{Path: h.root + "\x00", Access: GrantAccessRead}}},
		"absent":               {ExtraPaths: []GrantPath{{Path: filepath.Join(h.root, "absent"), Access: GrantAccessRead}}},
		"dangling":             {ExtraPaths: []GrantPath{{Path: dangling, Access: GrantAccessRead}}},
		"bad-access":           {ExtraPaths: []GrantPath{{Path: h.root, Access: "execute"}}},
		"non-readonly-command": {Address: AgentAddress(ww), ExtraCommands: []string{"make"}},
		"path-command":         {ExtraCommands: []string{"/bin/make"}},
		"space-command":        {ExtraCommands: []string{"make build"}},
		"meta-command":         {ExtraCommands: []string{"make;echo"}},
		"too-many-paths":       {ExtraPaths: make([]GrantPath, 17)},
		"too-many-commands":    {ExtraCommands: make([]string, 17)},
	}
	for _, name := range strings.Fields("sh bash zsh dash fish ksh csh tcsh env xargs sudo su doas nohup timeout nice exec eval command builtin time watch python python3 node deno bun perl ruby php lua osascript awk gawk tclsh bash.exe") {
		requests["denied-"+name] = AgentGrantRequest{ExtraCommands: []string{name}}
	}
	// Another spelling of an allowlisted program would bypass its checks.
	for _, name := range []string{"git.exe", "Git", "GIT.EXE", "find.com", "Sed"} {
		requests["alias-"+name] = AgentGrantRequest{ExtraCommands: []string{name}}
	}
	for name, req := range requests {
		t.Run(name, func(t *testing.T) {
			if req.Address == "" {
				req.Address = AgentAddress(ro)
			}
			_, err := h.runner.AgentGrant(lead, req)
			if _, ok := err.(*requestError); !ok || !strings.HasPrefix(err.Error(), "agent.grant:") {
				t.Fatalf("err=%v", err)
			}
			if g := h.runner.grantsOf(ro, wsdashboard.SessionDir(h.dir, ro)); len(g.Active) != 0 || g.NextID != 0 {
				t.Fatalf("refused call wrote=%+v", g)
			}
		})
	}
	allowed := mustCapabilityGrant(t, h, lead, ro, AgentGrantRequest{ExtraCommands: []string{"git", "make"}})
	if !slices.Equal(allowed.Grant.Commands, []string{"make"}) || len(allowed.NoOps) != 1 {
		t.Fatalf("allowlist no-op=%+v", allowed)
	}
	// Canonical paths are stored, including through a directory symlink.
	link := filepath.Join(h.root, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	read := mustCapabilityGrant(t, h, lead, ro, AgentGrantRequest{ExtraPaths: []GrantPath{{Path: link, Access: GrantAccessRead}}})
	canonical, err := filepath.EvalSymlinks(outside)
	if err != nil || read.Grant.Paths[0].Path != canonical {
		t.Fatalf("canonical=%+v %v", read, err)
	}
}

func TestCapabilityGrantAuthorityBoundsAndProvenance(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	lead := h.leadCaller()
	a, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "a", Tier: "medium", Authority: "workdir-write"})
	b, _ := h.agentRunning(h.holderOf(a), AgentSpawnRequest{Prompt: "b", Tier: "small", Authority: "read-only"})
	// Fixture gives the hosted grandparent full authority; the middle parent
	// remains workdir-write, so a grandparent full grant must still be refused.
	if err := writePermissionSelection(wsdashboard.SessionDir(h.dir, a), PermissionFull); err != nil {
		t.Fatal(err)
	}
	grand, _ := h.agentRunning(h.holderOf(a), AgentSpawnRequest{Prompt: "middle", Tier: "medium", Authority: "workdir-write"})
	target, _ := h.agentRunning(h.holderOf(grand), AgentSpawnRequest{Prompt: "target", Tier: "small", Authority: "read-only"})
	_, err := h.runner.AgentGrant(h.holderOf(a), AgentGrantRequest{Address: AgentAddress(target), Authority: "full"})
	agentRefused(t, err, 403, "direct parent")
	pending := mustCapabilityGrant(t, h, h.holderOf(a), target, AgentGrantRequest{Authority: "workdir-write", ExtraPaths: []GrantPath{{Path: h.root, Access: GrantAccessWrite}}})
	if pending.Native != GrantNativePending || pending.Grant.Applied {
		t.Fatalf("pending=%+v", pending)
	}
	dir := wsdashboard.SessionDir(h.dir, target)
	if level := h.runner.childLevel(target, dir); level != PermissionReadOnly {
		t.Fatalf("early elevation=%s", level)
	}
	c := h.runner.conv(target)
	c.do(func() {
		if c.dirtyPermission || !c.dirtyGrantLaunch || c.workerPermissionLevel != PermissionReadOnly {
			t.Errorf("pending changed launch state")
		}
	})
	before := h.runner.grantsOf(target, dir)
	capabilityRevoke(t, h, h.holderOf(a), target, pending.Grant.ID)
	after := h.runner.grantsOf(target, dir)
	if len(after.Active) != 0 || len(after.History) != len(before.History)+1 || h.runner.childLevel(target, dir) != PermissionReadOnly {
		t.Fatalf("pending revoke=%+v", after)
	}
	// Granting to a generic explicit worker is allowed, but elevation is not.
	if err := writeGenericPermissionSelection(wsdashboard.SessionDir(h.dir, b), PermissionReadOnly); err != nil {
		t.Fatal(err)
	}
	_, err = h.runner.AgentGrant(lead, AgentGrantRequest{Address: AgentAddress(b), Authority: "workdir-write"})
	agentRefused(t, err, 403, "delegated provenance")
	// A legacy-derived target is not silently given an explicit selection.
	bdir := wsdashboard.SessionDir(h.dir, b)
	if err := os.Remove(filepath.Join(bdir, "permission.json")); err != nil {
		t.Fatal(err)
	}
	permissionSelections.Delete(bdir)
	if _, _, err := refreshPermissionSelection(bdir); err != nil {
		t.Fatal(err)
	}
	_, err = h.runner.AgentGrant(lead, AgentGrantRequest{Address: AgentAddress(b), ExtraCommands: []string{"make"}})
	agentRefused(t, err, 403, "legacy-derived")
}

func TestCapabilityGrantTransitiveWriteReach(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	lead := h.leadCaller()
	childRoot := t.TempDir()
	parent, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write", Cwd: childRoot})
	// Root is the session/mail root, not Cwd. Move its Root in this fixture to
	// model a descendant bound to another acquired checkout.
	c := h.runner.conv(parent)
	c.do(func() {
		if err := c.update(func(rec *Record) { rec.Root = childRoot }); err != nil {
			t.Error(err)
		}
	})
	child, _ := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "workdir-write"})
	extra := filepath.Join(h.root, "shared")
	if err := os.Mkdir(extra, 0o700); err != nil {
		t.Fatal(err)
	}
	req := AgentGrantRequest{Address: AgentAddress(child), ExtraPaths: []GrantPath{{Path: extra, Access: GrantAccessWrite}}}
	_, err := h.runner.AgentGrant(h.holderOf(parent), req)
	agentRefused(t, err, 403, "granter's root")
	mustCapabilityGrant(t, h, lead, parent, AgentGrantRequest{ExtraPaths: req.ExtraPaths})
	mustCapabilityGrant(t, h, h.holderOf(parent), child, req)
}

func TestCapabilityGrantNoticeAndExposure(t *testing.T) {
	t.Parallel()
	audit := &logBuffer{}
	h, _ := agentHarness(t, func(opts *Options) { opts.Log = audit })
	a, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "a", Tier: "medium", Authority: "workdir-write"})
	b, _ := h.agentRunning(h.holderOf(a), AgentSpawnRequest{Prompt: "b", Tier: "small", Authority: "read-only"})
	result := mustCapabilityGrant(t, h, h.leadCaller(), a, AgentGrantRequest{ExtraPaths: []GrantPath{{Path: h.root, Access: GrantAccessRead}}, Note: "inspect the shared directory"})
	deeper := mustCapabilityGrant(t, h, h.holderOf(a), b, AgentGrantRequest{ExtraCommands: []string{"make"}, Note: "continue"})
	// Deliver uses the ordinary inbox seam; the fake harness takes unmarked
	// inbox input on its next turn. Assert the delivered mail while it works.
	var text string
	for _, id := range []string{a, b} {
		wstestutil.Wait(t, "capability notice delivered to target inbox", func() (bool, string) {
			mail, err := wsinbox.Held(h.runner.conv(id).inbox)
			var parts []string
			for _, m := range mail {
				parts = append(parts, m.Entry.Parts...)
			}
			current := strings.Join(parts, " ")
			if id == a {
				text = current
			}
			return err == nil && strings.Contains(current, "Capability grant"), fmt.Sprintf("%s %v", current, err)
		})
	}
	if !strings.Contains(text, result.Grant.ID) || !strings.Contains(text, "inspect the shared directory") || !strings.Contains(text, "ws exec.* / fs.*") {
		t.Fatalf("notice=%s", text)
	}
	capabilityRevoke(t, h, h.holderOf(a), b, deeper.Grant.ID)
	if !strings.Contains(audit.String(), "agent "+b+": capability grant "+deeper.Grant.ID+" by "+a+": removed command make") {
		t.Fatalf("audit=%s", audit.String())
	}
	deeper = mustCapabilityGrant(t, h, h.holderOf(a), b, AgentGrantRequest{ExtraCommands: []string{"make"}})
	children := h.runner.AgentList(h.leadCaller())
	row := findAgent(t, children, a)
	if len(row.Grants) != 1 || row.Grants[0].ID != result.Grant.ID || len(row.SubtreeGrants) != 1 || row.SubtreeGrants[0].Address != AgentAddress(b) || row.SubtreeGrants[0].GrantID != deeper.Grant.ID {
		t.Fatalf("list=%+v", row)
	}
	if state := h.state(b); len(state.CapabilityGrants) != 1 || state.CapabilityGrants[0].ID != deeper.Grant.ID {
		t.Fatalf("state=%+v", state.CapabilityGrants)
	}
}

func TestCapabilityGrantPersistence(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprintf("sqlite=%v", sqlite), func(t *testing.T) {
			dir := t.TempDir()
			opts := Options{Dir: dir}
			r := NewRunner(opts)
			var store *wsmeta.Store
			if sqlite {
				var snap *wsmeta.Snapshot
				store, snap = openCutoverTestMeta(t, dir)
				r.SetMeta(store, snap)
			}
			id := "target"
			sessionDir := wsdashboard.SessionDir(dir, id)
			if err := os.MkdirAll(sessionDir, 0o700); err != nil {
				t.Fatal(err)
			}
			seed := []byte(`{"permission_level":"read-only","delegated_authority":true,"future":{"keep":[1,true,"x"]}}`)
			if sqlite {
				if err := store.PutPermission(context.Background(), id, wsmeta.Permission{State: "valid", Level: "read-only", DelegatedSet: true, Delegated: true, Body: seed}); err != nil {
					t.Fatal(err)
				}
				snap, err := store.Load(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				r.SetMeta(store, snap)
			} else {
				if err := os.WriteFile(filepath.Join(sessionDir, "permission.json"), seed, 0o600); err != nil {
					t.Fatal(err)
				}
				if _, _, err := r.cachedPermissionSelection(id, sessionDir); err != nil {
					t.Fatal(err)
				}
			}
			g := capabilityGrants{NextID: 2, BaseLevel: PermissionReadOnly, Active: []capabilityGrant{{ID: "g1", By: "lead", Commands: []string{"make"}, Paths: []GrantPath{{Path: dir, Access: GrantAccessRead}}, Authority: PermissionWorkdirWrite}}}
			for i := 0; i < 40; i++ {
				g.remember(capabilityGrantEvent{ID: fmt.Sprintf("g%d", i), Op: "revoke"})
			}
			if err := r.writePermissionGrants(id, sessionDir, PermissionReadOnly, g); err != nil {
				t.Fatal(err)
			}
			// Non-grant writers preserve path/command reach and supersede authority.
			if err := r.writePermissionSelection(id, sessionDir, PermissionReadOnly); err != nil {
				t.Fatal(err)
			}
			first := r.grantsOf(id, sessionDir)
			first.Active[0].Commands[0] = "mutated"
			first.Active[0].Paths[0].Path = "mutated"
			if got := r.grantsOf(id, sessionDir); got.Active[0].Commands[0] != "make" || got.Active[0].Paths[0].Path != dir {
				t.Fatal("memory accessor aliases grant slices")
			}
			next := NewRunner(opts)
			var raw []byte
			if sqlite {
				snap, err := store.Load(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				next.SetMeta(store, snap)
				raw = snap.Permissions[id].Body
			} else {
				permissionSelections.Delete(sessionDir)
				if _, _, err := next.cachedPermissionSelection(id, sessionDir); err != nil {
					t.Fatal(err)
				}
				var err error
				raw, err = os.ReadFile(filepath.Join(sessionDir, "permission.json"))
				if err != nil {
					t.Fatal(err)
				}
			}
			var members map[string]json.RawMessage
			if err := json.Unmarshal(raw, &members); err != nil {
				t.Fatal(err)
			}
			if string(members["future"]) != `{"keep":[1,true,"x"]}` { // whitespace differs in legacy pretty JSON
				var value any
				if json.Unmarshal(members["future"], &value) != nil || !reflect.DeepEqual(value, map[string]any{"keep": []any{float64(1), true, "x"}}) {
					t.Fatalf("lost unknown=%s", raw)
				}
			}
			got := next.grantsOf(id, sessionDir)
			if got.NextID != 2 || len(got.Active) != 1 || got.Active[0].Applied || len(got.History) != 32 || got.Active[0].Authority != "" || got.History[0].ID != "g9" || got.History[31].ID != "g1" || got.History[31].Reason != GrantReasonSuperseded {
				t.Fatalf("reopen=%+v", got)
			}
			if delegated, set := next.delegatedPermissionState(id, sessionDir); !delegated || !set {
				t.Fatal("lost delegated provenance")
			}
		})
	}
}

func TestCapabilityGrantLegacyRunnerReopen(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "read-only"})
	result := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{ExtraCommands: []string{"make"}})
	h.runner.Close()
	permissionSelections.Delete(wsdashboard.SessionDir(h.dir, id))
	h.start()
	grants := h.runner.grantsOf(id, wsdashboard.SessionDir(h.dir, id))
	if len(grants.Active) != 1 || grants.Active[0].ID != result.Grant.ID {
		t.Fatalf("runner reopen=%+v", grants)
	}
}

func TestCapabilityGrantLayer1AndNativeState(t *testing.T) {
	r := NewRunner(Options{Dir: t.TempDir()})
	dir := t.TempDir()
	rec := Record{ReplyID: "target", Backend: BackendWerk, Root: dir}
	grants := capabilityGrants{BaseLevel: PermissionReadOnly, Active: []capabilityGrant{
		{ID: "g1", By: "lead", Paths: []GrantPath{{Path: "/read", Access: GrantAccessRead}, {Path: "/write", Access: GrantAccessWrite}}, Commands: []string{"make"}, Authority: PermissionWorkdirWrite},
		{ID: "g2", By: "closed", Paths: []GrantPath{{Path: "/hidden", Access: GrantAccessRead}}, Commands: []string{"hidden"}},
	}}
	if err := r.writePermissionGrants(rec.ReplyID, dir, PermissionReadOnly, grants); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.closed["closed"] = Record{ReplyID: "closed", ClosedAt: "closed"}
	r.mu.Unlock()
	before := wsstate.FileIOCounters()["file_io_total"]
	got := r.liveCapabilityGrants(rec.ReplyID, dir)
	if !slices.Equal(got.ReadRoots, []string{"/read", "/write"}) || len(got.WriteRoots) != 0 || !slices.Equal(got.Programs, []string{"make"}) {
		t.Fatalf("pending live=%+v", got)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("Layer 1 performed %d file operations", delta)
	}
	// The closure on a durable MCP binding uses the same live memory view.
	r.SetEndpoint("http://127.0.0.1:1")
	proc := &recordingMCPProcess{}
	c := &conv{r: r, dir: dir, rec: rec, proc: proc, workerPermissionLevel: PermissionReadOnly}
	session := r.attachMCP(rec.ReplyID, "", nil, dir, 0, rec.Backend)
	c.bindDurableMCP(session, rec, proc, PermissionReadOnly)
	session.Started(nil, 0)
	hello, _, ok := r.ResolveMCPToken(session.Token)
	if !ok || hello.FileWrites == nil || hello.FileWrites.Grants == nil || !reflect.DeepEqual(hello.FileWrites.Grants(), got) {
		t.Fatal("durable binding did not expose memory grants")
	}
	if err := r.writePermissionGrants(rec.ReplyID, dir, PermissionWorkdirWrite, grants); err != nil {
		t.Fatal(err)
	}
	if live := hello.FileWrites.Grants(); !slices.Equal(live.WriteRoots, []string{"/write"}) {
		t.Fatalf("applied live=%+v", live)
	}
	// Lowered launch binding keeps commands pending until it is replaced.
	for _, tc := range []struct {
		backend      string
		g            capabilityGrant
		level, bound PermissionLevel
		want         string
	}{
		{BackendClaude, capabilityGrant{Paths: []GrantPath{{Access: GrantAccessRead}}}, PermissionReadOnly, PermissionReadOnly, grantNativeDaemonOnly(BackendClaude)},
		{BackendWerk, capabilityGrant{Paths: []GrantPath{{Access: GrantAccessRead}}}, PermissionReadOnly, PermissionReadOnly, GrantNativeApplied},
		{BackendWerk, grants.Active[0], PermissionReadOnly, PermissionReadOnly, GrantNativePending},
		{BackendWerk, capabilityGrant{Commands: []string{"make"}}, PermissionReadOnly, PermissionWorkdirWrite, GrantNativePending},
		{BackendClaude, capabilityGrant{Commands: []string{"make"}}, PermissionReadOnly, PermissionReadOnly, grantNativeDaemonOnly(BackendClaude)},
	} {
		if state := grantNativeState(Record{Backend: tc.backend}, tc.g, tc.level, tc.bound, builtinLifecycle(tc.backend)); state != tc.want {
			t.Errorf("native=%s want=%s", state, tc.want)
		}
	}
}

func TestCapabilityGrantCapsAndMonotonicIDs(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "read-only"})
	paths := make([]GrantPath, 16)
	commands := make([]string, 16)
	for i := range paths {
		paths[i] = GrantPath{Path: h.root, Access: GrantAccessRead}
		commands[i] = fmt.Sprintf("tool%d", i)
	}
	for range 2 {
		mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{ExtraPaths: paths, ExtraCommands: commands})
	}
	for _, req := range []AgentGrantRequest{
		{Address: AgentAddress(id), ExtraPaths: []GrantPath{{Path: h.root, Access: GrantAccessRead}}},
		{Address: AgentAddress(id), ExtraCommands: []string{"toolx"}},
	} {
		_, err := h.runner.AgentGrant(h.leadCaller(), req)
		agentRefused(t, err, 403, "32 active")
	}
	result, err := h.runner.AgentRevoke(h.leadCaller(), AgentRevokeRequest{Address: AgentAddress(id), All: true})
	if err != nil || len(result.Revoked) != 2 {
		t.Fatalf("revoke all=%+v %v", result, err)
	}
	next := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{ExtraCommands: []string{"git"}})
	if next.Grant.ID != "g3" || len(next.NoOps) != 1 || len(next.Grant.Commands) != 0 {
		t.Fatalf("monotonic no-op=%+v", next)
	}
	for _, req := range []AgentRevokeRequest{{Address: AgentAddress(id)}, {Address: AgentAddress(id), GrantID: "g3", All: true}} {
		_, err := h.runner.AgentRevoke(h.leadCaller(), req)
		agentRefused(t, err, 400, "exactly one")
	}
}

func TestCapabilityGrantSQLiteRunnerReopen(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	h.runner.Close()
	store, snap := openCutoverTestMeta(t, h.dir)
	start := func(snap *wsmeta.Snapshot) {
		h.runner = NewRunner(h.config)
		h.runner.SetMeta(store, snap)
		h.runner.SetEndpoint(h.endpoint)
		h.runner.Start(nil)
		t.Cleanup(h.runner.Close)
	}
	start(snap)
	id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "read-only"})
	first := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{ExtraCommands: []string{"make"}, Note: "persist across restart"})
	h.runner.Close()
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	start(snap)
	dir := wsdashboard.SessionDir(h.dir, id)
	grants := h.runner.grantsOf(id, dir)
	if len(grants.Active) != 1 || grants.Active[0].ID != first.Grant.ID || grants.Active[0].Note != "persist across restart" {
		t.Fatalf("SQLite runner reopen=%+v", grants)
	}
	next := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{ExtraCommands: []string{"make2"}})
	if next.Grant.ID != "g2" {
		t.Fatalf("restart counter=%s", next.Grant.ID)
	}
}

func TestCapabilityGrantAppliedRevokeNarrowsImmediately(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "workdir-write"})
	dir := wsdashboard.SessionDir(h.dir, id)
	// Model the B2 apply's durable result while the worker is on a turn.
	grants := capabilityGrants{NextID: 2, BaseLevel: PermissionReadOnly, Active: []capabilityGrant{{ID: "g1", By: h.leadCaller().Parent.ReplyID, Authority: PermissionWorkdirWrite, Applied: true}}}
	c := h.runner.conv(id)
	c.do(func() {
		slot := h.runner.permissionSlot(id, dir)
		slot.admission.Lock()
		defer slot.admission.Unlock()
		if err := h.runner.writePermissionGrants(id, dir, PermissionWorkdirWrite, grants); err != nil {
			t.Error(err)
		}
	})
	capabilityRevoke(t, h, h.leadCaller(), id, "g1")
	if level := h.runner.childLevel(id, dir); level != PermissionReadOnly {
		t.Fatalf("revoked effective level=%s", level)
	}
	c.do(func() {
		if !c.dirtyPermission || c.workerPermissionLevel != PermissionReadOnly {
			t.Errorf("revoke failed to narrow worker immediately")
		}
	})
}

func TestCapabilityGrantSubtreeRowCap(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	a, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	b, _ := h.agentRunning(h.holderOf(a), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "read-only"})
	for range maxSubtreeGrantRows + 1 {
		mustCapabilityGrant(t, h, h.leadCaller(), b, AgentGrantRequest{ExtraCommands: []string{"git"}})
	}
	row := findAgent(t, h.runner.AgentList(h.leadCaller()), a)
	if len(row.SubtreeGrants) != maxSubtreeGrantRows || row.SubtreeGrantsMore != 1 || row.SubtreeGrants[0].Address != AgentAddress(b) {
		t.Fatalf("subtree cap=%+v", row)
	}
}
