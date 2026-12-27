package wsagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// owner_grant_test.go covers Owner-approved directory grants end to end on a
// real hosted lead and its agent.spawn workers: the approval card, the
// committed lead and child grants and the reach they confer on the live
// MCP file and exec bindings.

// ownerGrantFixture is a hosted, explicitly workdir-write Claude lead with
// one workdir-write worker it spawned, over the legacy permission store or
// SQLite (store non-nil).
type ownerGrantFixture struct {
	t      *testing.T
	h      *leadHarness
	store  *wsmeta.Store
	lead   string
	caller AgentCaller
	child  string
	// ids are every conversation the fixture created.
	ids []string
}

// ownerGrantHarness mirrors agentLeadHarness with explicit lead permission
// levels, without starting a runner.
func ownerGrantHarness(t *testing.T) *leadHarness {
	t.Helper()
	h := newLeadHarness(t)
	got := &reports{}
	h.opts.ChildMail = h.recordChildMail(got)
	h.opts.WakeRefused = (&wakeRefusals{}).add
	claude := h.opts.Backends[BackendClaude]
	claude.PermissionLevels = LeadPermissionLevels()
	h.opts.Backends[BackendClaude] = claude
	for tier, model := range map[string]string{"small": "prov/small", "medium": "prov/medium"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, tier, "", model, BackendClaude, "low"); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

// ownerGrantStart starts a runner over h, on store when non-nil.
func ownerGrantStart(h *leadHarness, store *wsmeta.Store) {
	h.t.Helper()
	h.runner = NewRunner(h.opts)
	if store != nil {
		snap, err := store.Load(context.Background())
		if err != nil {
			h.t.Fatal(err)
		}
		h.runner.SetMeta(store, snap)
	}
	h.runner.SetEndpoint("http://127.0.0.1:1")
	h.runner.Start(func(string, string) { h.notes.Add(1) })
	h.t.Cleanup(h.runner.Close)
	h.t.Cleanup(h.holders.drain)
}

func newOwnerGrantFixture(t *testing.T, sqlite bool) *ownerGrantFixture {
	t.Helper()
	f := &ownerGrantFixture{t: t, h: ownerGrantHarness(t)}
	if sqlite {
		f.store, _ = openCutoverTestMeta(t, f.h.dir)
	}
	ownerGrantStart(f.h, f.store)
	f.lead, f.caller = f.newLead(LeadOptions{PermissionLevel: PermissionWorkdirWrite})
	f.child = f.spawn(f.caller, "workdir-write")
	return f
}

// newLead creates another hosted Claude lead and returns its caller.
func (f *ownerGrantFixture) newLead(opts LeadOptions) (string, AgentCaller) {
	f.t.Helper()
	id := f.h.lead(BackendClaude, opts).ID
	f.ids = append(f.ids, id)
	return id, LeadCaller(id, f.h.root, BackendClaude, f.h.opts.Config)
}

// spawn starts a worker of caller and waits for its process.
func (f *ownerGrantFixture) spawn(caller AgentCaller, authority string) string {
	f.t.Helper()
	res, err := f.h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: "claude.small", Authority: authority})
	if err != nil {
		f.t.Fatal(err)
	}
	id := agentID(res.Address)
	f.ids = append(f.ids, id)
	f.h.holder(id)
	return id
}

// holderOf is the agent.* caller of worker id.
func (f *ownerGrantFixture) holderOf(id string) AgentCaller {
	f.t.Helper()
	c := f.h.runner.conv(id)
	if c == nil {
		f.t.Fatalf("%s has no loop", id)
	}
	return f.h.runner.holderCaller(c.record())
}

// restart ends the daemon and starts the next one over the same store, as
// a daemon reload does; legacy permission caches are dropped so recovery
// reads the persisted bodies.
func (f *ownerGrantFixture) restart() {
	f.t.Helper()
	f.h.runner.Close()
	f.h.holders.restart()
	if f.store == nil {
		for _, id := range f.ids {
			permissionSelections.Delete(wsdashboard.SessionDir(f.h.dir, id))
		}
	}
	ownerGrantStart(f.h, f.store)
}

func (f *ownerGrantFixture) grants(id string) capabilityGrants {
	return f.h.runner.grantsOf(id, wsdashboard.SessionDir(f.h.dir, id))
}

// ownerGrantOutcome is one finished AgentGrant call.
type ownerGrantOutcome struct {
	res AgentGrantResult
	err error
}

// ask runs AgentGrant off the test goroutine. Cleanup cancels the call and
// joins it, so no waiter outlives the test.
func (f *ownerGrantFixture) ask(ctx context.Context, caller AgentCaller, req AgentGrantRequest) (context.CancelFunc, <-chan ownerGrantOutcome) {
	f.t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	done, result := make(chan struct{}), make(chan ownerGrantOutcome, 1)
	go func() {
		defer close(done)
		res, err := f.h.runner.AgentGrant(ctx, caller, req)
		result <- ownerGrantOutcome{res, err}
	}()
	f.t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(f.t, "agent.grant waiter ended", done)
	})
	return cancel, result
}

// ownerGrantResult receives one finished call.
func ownerGrantResult(t *testing.T, result <-chan ownerGrantOutcome) ownerGrantOutcome {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case out := <-result:
		return out
	case <-timer.C:
		t.Fatal("agent.grant did not return")
		return ownerGrantOutcome{}
	}
}

// ownerGrantCards waits until lead shows exactly n Owner grant cards and
// returns them.
func ownerGrantCards(t *testing.T, h *leadHarness, lead string, n int) []ApprovalRequest {
	t.Helper()
	var cards []ApprovalRequest
	wstestutil.Wait(t, "owner grant cards", func() (bool, string) {
		cards = nil
		for _, a := range h.state(lead).Approvals {
			if strings.HasPrefix(a.ID, "grant-") {
				cards = append(cards, a)
			}
		}
		return len(cards) == n, "cards shown: " + strings.Join(approvalIDs(cards), ",")
	})
	return cards
}

func approvalIDs(list []ApprovalRequest) []string {
	var ids []string
	for _, a := range list {
		ids = append(ids, a.ID)
	}
	return ids
}

// ownerOutsideDir is an existing canonical directory outside every root.
func ownerOutsideDir(t *testing.T) string {
	t.Helper()
	return wstestutil.CanonicalTempDir(t)
}

func writeGrant(paths ...string) []GrantPath {
	var out []GrantPath
	for _, p := range paths {
		out = append(out, GrantPath{Path: p, Access: GrantAccessWrite})
	}
	return out
}

// mcpFiles is the live MCP file binding of id's current process token.
func (f *ownerGrantFixture) mcpFiles(id string) *wsfs.FileWriteSession {
	f.t.Helper()
	rec := f.h.record(id)
	hello, _, ok := f.h.runner.ResolveMCPToken(rec.MCPToken)
	if !ok || hello.FileWrites == nil {
		f.t.Fatalf("%s has no live MCP file binding", id)
	}
	return hello.FileWrites
}

// startLead starts the lead's process so it has a live MCP token.
func (f *ownerGrantFixture) startLead() {
	f.t.Helper()
	f.h.send(f.lead, "start")
	f.h.holder(f.lead)
}

// bindingFiles builds the ws/fs.write and ws/fs.edit Files for one call the
// way the MCP server does (server_fs_write.go).
func bindingFiles(files *wsfs.FileWriteSession) *wsfs.Files {
	return &wsfs.Files{
		Protection: func() wsfs.FileProtection { return wsdashboard.NewModelFileWriteProtection() },
		Root:       files.Root, Cwd: files.Cwd, Authority: files.AuthorityForCall(),
		ExtraWriteRoots: files.CurrentGrants().WriteRoots,
	}
}

func bindingWrite(files *wsfs.FileWriteSession, path, content string) error {
	raw, _ := json.Marshal(map[string]any{"path": path, "content": content})
	_, err := bindingFiles(files).Write(context.Background(), raw)
	return err
}

func bindingEdit(files *wsfs.FileWriteSession, path, old, new string) error {
	raw, _ := json.Marshal(map[string]any{"path": path, "edits": []map[string]any{{"oldText": old, "newText": new}}})
	_, err := bindingFiles(files).Edit(context.Background(), raw)
	return err
}

// bindingCwd admits dir as a local exec cwd as the hosted exec tools do
// (server_exec_hosted.go).
func bindingCwd(files *wsfs.FileWriteSession, dir string) (string, error) {
	return execjob.ResolveWorkingDirRoots(files.Root, files.CurrentGrants().ReadRoots, dir)
}

// ownerGrantPaths reports each active grant's path list.
func ownerGrantPaths(g capabilityGrants) [][]string {
	var out [][]string
	for _, grant := range g.Active {
		var paths []string
		for _, p := range grant.Paths {
			paths = append(paths, p.Path)
		}
		out = append(out, paths)
	}
	return out
}

// TestOwnerGrantAllowCommitsLeadAndChildReach: one card covers every
// out-of-reach write path of the call; Allow writes one Owner grant on the
// lead and the child grant, both reaching the live ws/fs.write, ws/fs.edit
// and exec cwd bindings, while an in-root path asks nothing.
func TestOwnerGrantAllowCommitsLeadAndChildReach(t *testing.T) {
	t.Parallel()
	f := newOwnerGrantFixture(t, false)
	f.startLead()
	a, b := ownerOutsideDir(t), ownerOutsideDir(t)
	sub := filepath.Join(a, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	leadFiles, childFiles := f.mcpFiles(f.lead), f.mcpFiles(f.child)
	for _, files := range []*wsfs.FileWriteSession{leadFiles, childFiles} {
		if err := bindingWrite(files, filepath.Join(a, "before.txt"), "x"); err == nil {
			t.Fatal("an outside write was admitted before any grant")
		}
		if _, err := bindingCwd(files, a); err == nil {
			t.Fatal("an outside cwd was admitted before any grant")
		}
	}

	_, result := f.ask(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: append(writeGrant(a, b, sub), GrantPath{Path: f.h.root, Access: GrantAccessWrite}), Note: "sandbox"})
	card := ownerGrantCards(t, f.h, f.lead, 1)[0]
	var input struct {
		Child       string   `json:"child"`
		Directories []string `json:"directories"`
	}
	if err := json.Unmarshal(card.Input, &input); err != nil {
		t.Fatal(err)
	}
	if card.Tool != ownerGrantTool || input.Child != AgentAddress(f.child) || !slices.Equal(input.Directories, []string{a, b, sub}) ||
		!strings.Contains(card.Description, a) || !strings.Contains(card.Description, AgentAddress(f.child)) {
		t.Fatalf("card = %+v input %s", card, card.Input)
	}
	if g := f.grants(f.lead); len(g.Active)+len(g.History) != 0 {
		t.Fatalf("a waiting card mutated the lead: %+v", g)
	}
	if g := f.grants(f.child); len(g.Active) != 0 {
		t.Fatalf("a waiting card mutated the child: %+v", g)
	}
	if _, err := f.h.runner.AnswerApproval(f.lead, card.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	out := ownerGrantResult(t, result)
	if out.err != nil {
		t.Fatal(out.err)
	}
	root, _ := filepath.EvalSymlinks(f.h.root)
	if out.res.Address != AgentAddress(f.child) || !slices.Equal(out.res.Grant.Paths, append(writeGrant(a, b, sub), GrantPath{Path: root, Access: GrantAccessWrite})) {
		t.Fatalf("result = %+v", out.res)
	}
	lead := f.grants(f.lead)
	if len(lead.Active) != 1 || lead.Active[0].By != ownerGrantBy || !ownerGrantShape(lead.Active[0]) || lead.Active[0].OpenGen != f.h.record(f.lead).OpenGen ||
		!slices.Equal(ownerGrantPaths(lead)[0], []string{a, b, sub}) {
		t.Fatalf("lead grants = %+v", lead)
	}
	if child := f.grants(f.child); len(child.Active) != 1 || child.Active[0].By != f.lead || child.Active[0].Note != "sandbox" {
		t.Fatalf("child grants = %+v", child)
	}
	if len(f.h.state(f.lead).Approvals) != 0 {
		t.Fatal("the answered card remained")
	}

	for name, files := range map[string]*wsfs.FileWriteSession{"lead": leadFiles, "child": childFiles} {
		target := filepath.Join(sub, name+".txt")
		if err := bindingWrite(files, target, "hello "+name); err != nil {
			t.Fatalf("%s write: %v", name, err)
		}
		if err := bindingEdit(files, target, "hello", "bye"); err != nil {
			t.Fatalf("%s edit: %v", name, err)
		}
		if data, err := os.ReadFile(target); err != nil || string(data) != "bye "+name {
			t.Fatalf("%s file = %q, %v", name, data, err)
		}
		if cwd, err := bindingCwd(files, b); err != nil || cwd != b {
			t.Fatalf("%s cwd = %q, %v", name, cwd, err)
		}
		// A sibling of the approved directories stays outside.
		if err := bindingWrite(files, filepath.Join(filepath.Dir(a), name+"-sibling.txt"), "x"); err == nil {
			t.Fatalf("%s wrote beside the approved directories", name)
		}
	}
}

// approve asks for req on lead's card, allows it and returns the call's
// result.
func (f *ownerGrantFixture) approve(lead string, caller AgentCaller, req AgentGrantRequest) AgentGrantResult {
	f.t.Helper()
	_, result := f.ask(context.Background(), caller, req)
	card := ownerGrantCards(f.t, f.h, lead, 1)[0]
	if _, err := f.h.runner.AnswerApproval(lead, card.ID, true, ""); err != nil {
		f.t.Fatal(err)
	}
	out := ownerGrantResult(f.t, result)
	if out.err != nil {
		f.t.Fatalf("approved agent.grant: %v", out.err)
	}
	return out.res
}

// untouched fails unless none of ids holds an active grant or grant
// history, so a refused or abandoned call left no mutation behind.
func (f *ownerGrantFixture) untouched(what string, ids ...string) {
	f.t.Helper()
	for _, id := range ids {
		if g := f.grants(id); len(g.Active)+len(g.History) != 0 || g.NextID > 1 {
			f.t.Fatalf("%s mutated %s: %+v", what, id, g)
		}
	}
}

// TestOwnerGrantDelegatesWithinApprovedScope: once approved, the lead
// delegates inside the directory to another child, and a child delegates to
// its own child, with no further card; a path beyond it asks again, and an
// independent lead's scope gains nothing from it.
func TestOwnerGrantDelegatesWithinApprovedScope(t *testing.T) {
	t.Parallel()
	f := newOwnerGrantFixture(t, false)
	a, beyond := ownerOutsideDir(t), ownerOutsideDir(t)
	sub := filepath.Join(a, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	f.approve(f.lead, f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(a)})

	second := f.spawn(f.caller, "workdir-write")
	if _, err := f.h.runner.AgentGrant(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(second), ExtraPaths: writeGrant(sub)}); err != nil {
		t.Fatalf("delegation inside the approved directory: %v", err)
	}
	grandchild := f.spawn(f.holderOf(f.child), "workdir-write")
	if _, err := f.h.runner.AgentGrant(context.Background(), f.holderOf(f.child), AgentGrantRequest{Address: AgentAddress(grandchild), ExtraPaths: writeGrant(sub)}); err != nil {
		t.Fatalf("child delegation inside its grant: %v", err)
	}
	if n := len(f.h.state(f.lead).Approvals); n != 0 {
		t.Fatalf("delegation inside the approved scope showed %d cards", n)
	}
	if g := f.grants(f.lead); len(g.Active) != 1 {
		t.Fatalf("delegation added lead grants: %+v", g)
	}
	// A child still cannot reach beyond its grant, and asks no one.
	_, err := f.h.runner.AgentGrant(context.Background(), f.holderOf(f.child), AgentGrantRequest{Address: AgentAddress(grandchild), ExtraPaths: writeGrant(beyond)})
	agentRefused(t, err, 403, "write paths must be inside")
	if live := f.h.runner.liveCapabilityGrants(grandchild, wsdashboard.SessionDir(f.h.dir, grandchild)); !slices.Equal(live.WriteRoots, []string{sub}) {
		t.Fatalf("grandchild reach = %+v", live)
	}

	// The lead asks afresh beyond the approved directory.
	cancel, result := f.ask(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(second), ExtraPaths: writeGrant(beyond)})
	ownerGrantCards(t, f.h, f.lead, 1)
	cancel()
	if out := ownerGrantResult(t, result); out.err == nil {
		t.Fatal("cancelled call succeeded")
	}

	// An independent lead's child gains nothing from the first lead's
	// grant: its lead must be asked on its own card.
	other, otherCaller := f.newLead(LeadOptions{PermissionLevel: PermissionWorkdirWrite})
	otherChild := f.spawn(otherCaller, "workdir-write")
	_, result = f.ask(context.Background(), otherCaller, AgentGrantRequest{Address: AgentAddress(otherChild), ExtraPaths: writeGrant(sub)})
	card := ownerGrantCards(t, f.h, other, 1)[0]
	if n := len(f.h.state(f.lead).Approvals); n != 0 {
		t.Fatalf("another lead's call showed %d cards on the first lead", n)
	}
	if _, err := f.h.runner.AnswerApproval(other, card.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	if out := ownerGrantResult(t, result); requestStatus(out.err) != 403 {
		t.Fatalf("denied independent call = %v", out.err)
	}
	f.untouched("the independent lead's denied call", other, otherChild)
}

// TestOwnerGrantElevatesWithOwnerAuthorization: a read-only child may be
// elevated to workdir-write in the same approved call that grants it the
// outside directory, through a symlinked spelling of that directory.
func TestOwnerGrantElevatesWithOwnerAuthorization(t *testing.T) {
	t.Parallel()
	f := newOwnerGrantFixture(t, false)
	ro := f.spawn(f.caller, "read-only")
	a := ownerOutsideDir(t)
	link := filepath.Join(ownerOutsideDir(t), "link")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	res := f.approve(f.lead, f.caller, AgentGrantRequest{Address: AgentAddress(ro), Authority: "workdir-write", ExtraPaths: writeGrant(link)})
	if res.Grant.Authority != string(PermissionWorkdirWrite) || !slices.Equal(res.Grant.Paths, writeGrant(a)) {
		t.Fatalf("result = %+v", res)
	}
	if g := f.grants(f.lead); len(g.Active) != 1 || !slices.Equal(ownerGrantPaths(g)[0], []string{a}) {
		t.Fatalf("lead grants = %+v", g)
	}
	if g := f.grants(ro); len(g.Active) != 1 || g.Active[0].Authority != PermissionWorkdirWrite {
		t.Fatalf("child grants = %+v", g)
	}
}

// ownerJSONPath is path as a quoted JSON string, the form card.Input carries
// (Windows separators are escaped there).
func ownerJSONPath(t *testing.T, path string) string {
	t.Helper()
	data, err := json.Marshal(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestOwnerGrantRefusesASymlinkRetargetedAfterTheCard: the card names the
// canonical directory; a link retargeted before Allow (elsewhere, or even
// into existing reach) refuses the call with nothing written.
func TestOwnerGrantRefusesASymlinkRetargetedAfterTheCard(t *testing.T) {
	t.Parallel()
	for _, into := range []string{"elsewhere", "root"} {
		t.Run(into, func(t *testing.T) {
			f := newOwnerGrantFixture(t, false)
			a, b := ownerOutsideDir(t), ownerOutsideDir(t)
			if into == "root" {
				b = f.h.root
			}
			link := filepath.Join(ownerOutsideDir(t), "link")
			if err := os.Symlink(a, link); err != nil {
				t.Fatal(err)
			}
			_, result := f.ask(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(link)})
			card := ownerGrantCards(t, f.h, f.lead, 1)[0]
			if !strings.Contains(string(card.Input), ownerJSONPath(t, a)) {
				t.Fatalf("card input %s lacks the canonical directory", card.Input)
			}
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(b, link); err != nil {
				t.Fatal(err)
			}
			if _, err := f.h.runner.AnswerApproval(f.lead, card.ID, true, ""); err != nil {
				t.Fatal(err)
			}
			agentRefused(t, ownerGrantResult(t, result).err, 403, "changed after the user approved")
			f.untouched("a retargeted approval", f.lead, f.child)
		})
	}
}

// TestOwnerGrantConcurrentApprovalsWriteNoDuplicate: two calls may wait on
// cards at once; the second commit finds the first Owner grant covering the
// shared directory and writes a lead grant for the rest only.
func TestOwnerGrantConcurrentApprovalsWriteNoDuplicate(t *testing.T) {
	t.Parallel()
	f := newOwnerGrantFixture(t, false)
	second := f.spawn(f.caller, "workdir-write")
	a, b := ownerOutsideDir(t), ownerOutsideDir(t)
	_, first := f.ask(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(a)})
	ownerGrantCards(t, f.h, f.lead, 1)
	_, both := f.ask(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(second), ExtraPaths: writeGrant(a, b)})
	cards := ownerGrantCards(t, f.h, f.lead, 2)
	byDirs := map[string]string{}
	for _, c := range cards {
		byDirs[string(c.Input)] = c.ID
	}
	if len(byDirs) != 2 {
		t.Fatalf("cards = %+v", cards)
	}
	for _, c := range cards {
		if strings.Contains(string(c.Input), ownerJSONPath(t, b)) {
			continue
		}
		if _, err := f.h.runner.AnswerApproval(f.lead, c.ID, true, ""); err != nil {
			t.Fatal(err)
		}
	}
	if out := ownerGrantResult(t, first); out.err != nil {
		t.Fatal(out.err)
	}
	for _, c := range cards {
		if strings.Contains(string(c.Input), ownerJSONPath(t, b)) {
			if _, err := f.h.runner.AnswerApproval(f.lead, c.ID, true, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if out := ownerGrantResult(t, both); out.err != nil {
		t.Fatal(out.err)
	}
	lead := f.grants(f.lead)
	if got := ownerGrantPaths(lead); len(got) != 2 || !slices.Equal(got[0], []string{a}) || !slices.Equal(got[1], []string{b}) {
		t.Fatalf("lead grants = %v", got)
	}
	if g := f.grants(second); len(g.Active) != 1 || !slices.Equal(g.Active[0].Paths, writeGrant(a, b)) {
		t.Fatalf("second child grants = %+v", g)
	}
}
