package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The removed toggle stays in older records as an unknown member: rewrites
// keep it for an older binary, and nothing reads it.
func TestCurlAccessLegacyRecordMemberSurvivesRewrite(t *testing.T) {
	t.Parallel()
	x := curlSlotTestID(1)
	for _, old := range []string{"true", "false"} {
		t.Run(old, func(t *testing.T) {
			var rec Record
			if err := json.Unmarshal([]byte(`{"id":"old","lead":true,"curl_access":`+old+`,"future":{"a":1}}`), &rec); err != nil {
				t.Fatal(err)
			}
			rec.forgetMCP()
			rec.Label = "renamed"
			raw, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			var members map[string]json.RawMessage
			if err := json.Unmarshal(raw, &members); err != nil {
				t.Fatal(err)
			}
			if string(members["curl_access"]) != old || string(members["future"]) != `{"a":1}` {
				t.Fatalf("round trip: %s", raw)
			}
			// The same through a runner's own rewrite of a stored row.
			store, r, fake := curlSlotMetaRunner(t, x)
			putCurlSlotArchiveRecord(t, store, "legacy", []string{x}, map[string]json.RawMessage{"curl_access": json.RawMessage(old)})
			if err := r.AdoptArchived("legacy"); err != nil {
				t.Fatal(err)
			}
			if err := fake.Delete(x, nil, nil); err != nil {
				t.Fatal(err)
			}
			_, grants, stored := storedCurlSlotRecord(t, store, "legacy")
			if grants != nil || string(stored["curl_access"]) != old {
				t.Fatalf("stored rewrite: grants=%v curl_access=%s", grants, stored["curl_access"])
			}
		})
	}
}

// Older pages still send the removed toggle in every create and settings body.
func TestCurlAccessLegacyRequestFieldHasNoEffect(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t).start()
	assertLevel := func(label string, res reply, status int, level PermissionLevel) State {
		t.Helper()
		if res.status != status {
			t.Fatalf("%s: %d %s", label, res.status, res.body)
		}
		if strings.Contains(string(res.body), `"curl_access"`) {
			t.Fatalf("%s: the state still carries the toggle", label)
		}
		st := decodeState(t, res)
		if st.PermissionLevel != level || st.CurlSlotGrants != nil {
			t.Fatalf("%s: level=%s grants=%v", label, st.PermissionLevel, st.CurlSlotGrants)
		}
		if refused := h.runner.CurlAccessRefusal(st.ID) != ""; refused != (level == PermissionReadOnly) {
			t.Fatalf("%s: refused=%v under %s", label, refused, level)
		}
		return st
	}
	plain := decodeState(t, h.route(localBrowser, http.MethodPost, "/agents/leads", map[string]any{"root": h.root, "harness": BackendClaude}))
	for _, value := range []bool{false, true} {
		t.Run(fmt.Sprint(value), func(t *testing.T) {
			assertLevel("create", h.route(localBrowser, http.MethodPost, "/agents/leads",
				map[string]any{"root": h.root, "harness": BackendClaude, "curl_access": value}), http.StatusCreated, plain.PermissionLevel)
			st := assertLevel("strict create", h.route(localBrowser, http.MethodPost, "/agents/leads/permission",
				map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "read-only", "curl_access": value}), http.StatusCreated, PermissionReadOnly)
			path := "/agents/" + st.ID + "/settings"
			assertLevel("settings alone", h.route(localBrowser, http.MethodPost, path, map[string]any{"curl_access": value}), http.StatusOK, PermissionReadOnly)
			assertLevel("strict settings", h.route(localBrowser, http.MethodPost, path+"/permission",
				map[string]any{"permission_level": "read-only", "curl_access": value}), http.StatusOK, PermissionReadOnly)
			assertLevel("widening", h.route(localBrowser, http.MethodPost, path+"/permission",
				map[string]any{"permission_level": "workdir-write", "curl_access": value}), http.StatusOK, PermissionWorkdirWrite)
			assertLevel("writable settings alone", h.route(localBrowser, http.MethodPost, path, map[string]any{"curl_access": value}), http.StatusOK, PermissionWorkdirWrite)
			rec, err := h.readRecord(st.ID)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(rec)
			if err != nil || strings.Contains(string(raw), `"curl_access"`) {
				t.Fatalf("a request stored the toggle: %v %s", err, raw)
			}
			for _, suffix := range []string{"settings", "settings/permission"} {
				env := newSwitchTestEnv(t, nil)
				companion := env.createLead(BackendClaude, LeadOptions{CompanionRole: companionRoleWork, Model: "sonnet"})
				body := fmt.Sprintf(`{"curl_access":%v}`, value)
				if suffix == "settings/permission" {
					body = fmt.Sprintf(`{"curl_access":%v,"permission_level":"workdir-write"}`, value)
				}
				if w := choicePost(t, env, companion.ID, suffix, body); w.Code != http.StatusOK {
					t.Fatalf("companion %s: %d %s", suffix, w.Code, w.Body.String())
				}
				if env.runner.CurlAccessRefusal(companion.ID) == "" {
					t.Fatal("the toggle admitted a companion")
				}
			}
		})
	}
	for _, bad := range []any{nil, "yes", 1} {
		res := h.route(localBrowser, http.MethodPost, "/agents/leads/permission", map[string]any{"root": h.root, "harness": BackendClaude, "permission_level": "read-only", "curl_access": bad})
		if res.status != http.StatusBadRequest {
			t.Fatalf("malformed toggle %v: %d %s", bad, res.status, res.body)
		}
	}
}

// curlTestRunner is an unstarted runner whose "fixture" backend supports every
// permission level and starts leads at workdir-write.
func curlTestRunner(t *testing.T) *Runner {
	t.Helper()
	return NewRunner(Options{Dir: t.TempDir(), Config: testConfig(t), Backends: map[string]BackendRegistration{
		"fixture": {Backend: &fakeBackend{}, LeadProfile: "fixture-lead", PermissionLevels: LeadPermissionLevels(), Permission: PermissionPolicy{LegacyDefault: PermissionWorkdirWrite}},
	}})
}

// curlTestConv makes rec resident without a loop or a process.
func curlTestConv(t *testing.T, r *Runner, rec Record, level PermissionLevel) *conv {
	t.Helper()
	rec.Backend = "fixture"
	if rec.Root == "" {
		rec.Root = t.TempDir()
	}
	c := &conv{r: r, dir: wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec: rec, workerPermissionLevel: level}
	r.mu.Lock()
	r.convs[rec.ReplyID] = c
	r.mu.Unlock()
	return c
}

func (c *conv) curlTestEdit(edit func(*Record)) {
	c.setStatus(func() { edit(&c.rec) })
}

func TestCurlAccessRefusalFollowsIdentityAndPermission(t *testing.T) {
	t.Parallel()
	parent := &ParentRef{Kind: ParentConversation, ReplyID: "lead"}
	for name, tc := range map[string]struct {
		rec    Record
		level  PermissionLevel
		setup  func(*Runner, *conv)
		admits bool
	}{
		"lead":                  {rec: Record{Lead: true}, admits: true},
		"writable child":        {rec: Record{Parent: parent}, level: PermissionWorkdirWrite, admits: true},
		"full child":            {rec: Record{Parent: parent}, level: PermissionFull, admits: true},
		"nested lead":           {rec: Record{Lead: true, Parent: parent}, admits: true},
		"read-only child":       {rec: Record{Parent: parent}, level: PermissionReadOnly},
		"child without a level": {rec: Record{Parent: parent}},
		"closed":                {rec: Record{Lead: true, ClosedAt: "closed"}},
		"closing loop":          {rec: Record{Lead: true}, setup: func(_ *Runner, c *conv) { c.closed = true }},
		"parked":                {rec: Record{Lead: true}, setup: func(_ *Runner, c *conv) { c.parkedOut = true }},
		"handed off":            {rec: Record{Lead: true, HandedOffAt: "handoff"}},
		"research":              {rec: Record{Parent: parent, WebResearchOnly: true}, level: PermissionWorkdirWrite},
		"companion":             {rec: Record{Lead: true, CompanionRole: companionRoleWork}},
		"companion body":        {rec: Record{Lead: true, CompanionRole: companionRoleBody}},
		"rig studio":            {rec: Record{Lead: true, CompanionRole: companionRoleRigStudio}},
		"mini assistant":        {rec: Record{Lead: true, CompanionRole: CompanionRoleMiniAssistant}},
		"daemon closing":        {rec: Record{Lead: true}, setup: func(r *Runner, _ *conv) { r.mu.Lock(); r.closing = true; r.mu.Unlock() }},
		"lead narrowed": {rec: Record{Lead: true}, setup: func(r *Runner, c *conv) {
			if err := r.writePermissionSelection(c.rec.ReplyID, c.dir, PermissionReadOnly); err != nil {
				t.Error(err)
			}
		}},
		// Stored before the loop publishes the new level.
		"child narrowed": {rec: Record{Parent: parent}, level: PermissionFull, setup: func(r *Runner, c *conv) {
			if err := r.writePermissionSelection(c.rec.ReplyID, c.dir, PermissionReadOnly); err != nil {
				t.Error(err)
			}
		}},
		// A stored selection never raises a worker above its live level.
		"child selection above its level": {rec: Record{Parent: parent}, level: PermissionReadOnly, setup: func(r *Runner, c *conv) {
			if err := r.writePermissionSelection(c.rec.ReplyID, c.dir, PermissionFull); err != nil {
				t.Error(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := curlTestRunner(t)
			tc.rec.ReplyID = "target"
			c := curlTestConv(t, r, tc.rec, tc.level)
			if tc.setup != nil {
				tc.setup(r, c)
			}
			if why := r.CurlAccessRefusal("target"); (why == "") != tc.admits {
				t.Fatalf("refusal = %q, admits %v", why, tc.admits)
			}
			if _, err := r.curlJobSession("target", 0); (err == nil) != tc.admits {
				t.Fatalf("job session = %v, admits %v", err, tc.admits)
			}
			if r.CurlAccessRefusal("unknown") == "" {
				t.Fatal("unknown conversation admitted")
			}
		})
	}
}

func TestCurlAccessSpawnedChildUsesItsOwnLevel(t *testing.T) {
	t.Parallel()
	h, _ := agentLeadHarness(t)
	parent := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"})
	for _, level := range []PermissionLevel{PermissionReadOnly, PermissionWorkdirWrite} {
		spawned, err := h.runner.AgentSpawn(h.caller(parent), AgentSpawnRequest{Prompt: "child", Tier: "claude.small", Authority: string(level)})
		if err != nil {
			t.Fatal(err)
		}
		id := agentID(spawned.Address)
		h.holder(id)
		if why := h.runner.CurlAccessRefusal(id); (why == "") != (level == PermissionWorkdirWrite) {
			t.Fatalf("%s child: %q", level, why)
		}
		// Workers have no plain settings; their permission route ignores the
		// removed toggle.
		if res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/settings", map[string]any{"curl_access": true}); res.status != http.StatusForbidden {
			t.Fatalf("%s child settings: %d %s", level, res.status, res.body)
		}
		for _, value := range []bool{false, true} {
			res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/settings/permission", map[string]any{"permission_level": string(level), "curl_access": value})
			if res.status != http.StatusOK || decodeState(t, res).PermissionLevel != level {
				t.Fatalf("%s child permission: %d %s", level, res.status, res.body)
			}
			if why := h.runner.CurlAccessRefusal(id); (why == "") != (level == PermissionWorkdirWrite) {
				t.Fatalf("the toggle changed the %s child: %q", level, why)
			}
		}
	}
}

func TestCurlJobSessionRevalidatesTheLiveOwner(t *testing.T) {
	t.Parallel()
	r := curlTestRunner(t)
	slot := curlSlotTestID(1)
	root, cwd := t.TempDir(), t.TempDir()
	lead := curlTestConv(t, r, Record{ReplyID: "lead", Lead: true, Root: root, OpenGen: 3, CurlSlotGrants: []string{slot}}, "")
	child := curlTestConv(t, r, Record{ReplyID: "child", Root: root, Cwd: cwd, OpenGen: 5, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "lead"}, CurlSlotGrants: []string{slot}}, PermissionWorkdirWrite)
	if _, err := r.curlJobSession("lead", 2); err == nil {
		t.Fatal("a stale generation was admitted")
	}
	if _, err := r.curlJobSession("missing", 0); err == nil {
		t.Fatal("an unknown owner was admitted")
	}
	leadSession, err := r.curlJobSession("lead", 3)
	if err != nil {
		t.Fatal(err)
	}
	childSession, err := r.curlJobSession("child", 5)
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.curlJobSession("child", 5)
	if err != nil || again.Files == childSession.Files {
		t.Fatalf("requests share one file session: %v", err)
	}
	files := childSession.Files
	if files.Root != root || files.Cwd != cwd || files.Scratch != r.scratchBinding(child.record()) || !files.Scratch.Enabled() || files.CurrentAuthority() != wsfs.AuthorityWorkdirWrite {
		t.Fatalf("child files: %+v", files)
	}
	if leadSession.Files.Cwd != root || leadSession.Files.Scratch.ReplyID != "lead" {
		t.Fatalf("lead files: %+v", leadSession.Files)
	}
	check := func(label string, s wsdashboard.CurlSession, admitted, managed bool) {
		t.Helper()
		if err := s.Authorize(); (err == nil) != admitted {
			t.Fatalf("%s: authorize = %v, want admitted %v", label, err, admitted)
		}
		if authority := s.Files.CurrentAuthority(); (authority != "") != admitted {
			t.Fatalf("%s: file authority = %q, want admitted %v", label, authority, admitted)
		}
		if s.ManagedAllowed() != managed || s.Granted(slot) != managed || s.Granted("") || s.Granted(curlSlotTestID(2)) {
			t.Fatalf("%s: managed=%v granted=%v, want %v", label, s.ManagedAllowed(), s.Granted(slot), managed)
		}
	}
	check("lead", leadSession, true, true)
	check("child", childSession, true, false) // even with a malformed stored grant

	// Permission transitions apply live, and a restored level re-admits.
	child.setStatus(func() { child.workerPermissionLevel = PermissionReadOnly })
	check("read-only child", childSession, false, false)
	child.setStatus(func() { child.workerPermissionLevel = PermissionFull })
	check("widened child", childSession, true, false)
	if childSession.Files.CurrentAuthority() != wsfs.AuthorityFull {
		t.Fatal("the file session pinned the old level")
	}
	for _, level := range []PermissionLevel{PermissionReadOnly, PermissionWorkdirWrite} {
		if err := r.writePermissionSelection("lead", lead.dir, level); err != nil {
			t.Fatal(err)
		}
		check("lead at "+string(level), leadSession, level != PermissionReadOnly, level != PermissionReadOnly)
	}

	// Grants are read live and never cached.
	lead.curlTestEdit(func(rec *Record) { rec.CurlSlotGrants = nil })
	if !leadSession.ManagedAllowed() || leadSession.Granted(slot) {
		t.Fatal("a revoked slot grant survived")
	}
	lead.curlTestEdit(func(rec *Record) { rec.CurlSlotGrants = []string{slot} })
	check("restored grant", leadSession, true, true)
	lead.curlTestEdit(func(rec *Record) { rec.Parent = &ParentRef{ReplyID: "other"} })
	if leadSession.ManagedAllowed() || leadSession.Granted(slot) {
		t.Fatal("a nested lead kept stored slots")
	}
	lead.curlTestEdit(func(rec *Record) { rec.Parent = nil })

	// Any binding change ends the session until the original one is back.
	for name, edit := range map[string]func(*Record){
		"generation": func(rec *Record) { rec.OpenGen++ },
		"root":       func(rec *Record) { rec.Root = filepath.Join(root, "moved") },
		"cwd":        func(rec *Record) { rec.Cwd = filepath.Join(cwd, "moved") },
		"scratchpad": func(rec *Record) { rec.Parent = &ParentRef{Kind: ParentConversation, ReplyID: "child-root"} },
		"companion":  func(rec *Record) { rec.CompanionRole = companionRoleWork },
		"closed":     func(rec *Record) { rec.ClosedAt = "closed" },
		"handed off": func(rec *Record) { rec.HandedOffAt = "handoff" },
	} {
		if name == "scratchpad" {
			curlTestConv(t, r, Record{ReplyID: "child-root", Lead: true, Root: root}, "")
		}
		// A conversation's scratch root is cached; drop it so that the edited
		// lineage is what the session compares.
		forget := func() { r.mu.Lock(); delete(r.scratchRoots, "child"); r.mu.Unlock() }
		before := child.record()
		child.curlTestEdit(edit)
		forget()
		check(name, childSession, false, false)
		child.curlTestEdit(func(rec *Record) { *rec = before })
		forget()
		check(name+" restored", childSession, true, false)
	}
}

func TestCurlJobSessionHoldsAdmissionAndReadsLiveReach(t *testing.T) {
	r := curlTestRunner(t)
	c := curlTestConv(t, r, Record{ReplyID: "child", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "lead"}}, PermissionWorkdirWrite)
	session, err := r.curlJobSession("child", 0)
	if err != nil {
		t.Fatal(err)
	}
	admission := &r.permissionSlot("child", c.dir).admission
	release := session.Files.HoldAuthority()
	if admission.TryLock() {
		admission.Unlock()
		t.Fatal("a permission change could pass a held write")
	}
	release()
	if !admission.TryLock() {
		t.Fatal("the hold was not released")
	}
	admission.Unlock()

	if reach := session.Files.Grants(); len(reach.WriteRoots) != 0 || len(reach.ReadRoots) != 0 {
		t.Fatalf("reach without grants: %+v", reach)
	}
	grants := capabilityGrants{BaseLevel: PermissionWorkdirWrite, Active: []capabilityGrant{{ID: "g1", By: "lead", Paths: []GrantPath{{Path: "/write", Access: GrantAccessWrite}}}}}
	if err := r.writePermissionGrants("child", c.dir, PermissionWorkdirWrite, grants); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	if reach := session.Files.Grants(); !slices.Equal(reach.WriteRoots, []string{"/write"}) {
		t.Fatalf("live reach: %+v", reach)
	}
	if err := session.Authorize(); err != nil {
		t.Fatal(err)
	}
	c.workerAllowedTools = []string{curlWSTool}
	if c.curlAccessAmbient() == "" {
		t.Fatal("writable child got no ambient")
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("live checks performed %d file operations", delta)
	}
	c.setStatus(func() { c.workerPermissionLevel = PermissionReadOnly })
	if reach := session.Files.Grants(); len(reach.WriteRoots) != 0 || len(reach.ReadRoots) != 0 {
		t.Fatalf("a refused session kept its reach: %+v", reach)
	}
}

// The session belongs to the runner: the token, the process and the turn that
// asked for the request may all end before the transfer does.
func TestCurlJobSessionOutlivesTheProcess(t *testing.T) {
	t.Parallel()
	h, _ := agentLeadHarness(t)
	lead := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"})
	_, rec := leadLaunch(t, h, lead.ID)
	eventually(t, "the hint in the delivered turn", func() bool {
		return strings.Count(strings.Join(h.holders.rawInputs(rec.HolderID, "user"), "\n"), "ws/curl") == 1
	})
	session, err := h.runner.curlJobSession(lead.ID, rec.OpenGen)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := h.runner.ResolveMCPToken(rec.MCPToken); !ok {
		t.Fatal("the launch has no live token")
	}
	if _, err := h.runner.Stop(lead.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the process to end", func() bool {
		got, err := h.readRecord(lead.ID)
		return err == nil && got.HolderID == ""
	})
	h.runner.revokeToken(lead.ID)
	if _, _, ok := h.runner.ResolveMCPToken(rec.MCPToken); ok {
		t.Fatal("the token is still live")
	}
	if err := session.Authorize(); err != nil || !session.ManagedAllowed() {
		t.Fatalf("the session ended with its process: %v", err)
	}
	if _, err := h.runner.CloseConversation(lead.ID); err != nil {
		t.Fatal(err)
	}
	if session.Authorize() == nil || session.ManagedAllowed() {
		t.Fatal("a closed owner kept its session")
	}
	if _, err := h.runner.Reopen(lead.ID); err != nil {
		t.Fatal(err)
	}
	h.quiesce(lead.ID)
	if why := h.runner.CurlAccessRefusal(lead.ID); why != "" {
		t.Fatalf("the reopened lead: %s", why)
	}
	if session.Authorize() == nil {
		t.Fatal("an earlier generation's session was admitted again")
	}
}

func TestCurlAccessAmbientFollowsLiveAuthority(t *testing.T) {
	t.Parallel()
	const tool = "ws/curl"
	r := curlTestRunner(t)
	lead := curlTestConv(t, r, Record{ReplyID: "lead", Lead: true}, "")
	child := curlTestConv(t, r, Record{ReplyID: "child", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "lead"}}, PermissionWorkdirWrite)
	if strings.Contains(child.appendAmbient("turn", false), tool) {
		t.Fatal("a child without the tool was told about it")
	}
	child.workerAllowedTools = []string{curlWSTool}
	for name, c := range map[string]*conv{"lead": lead, "child": child} {
		if strings.Count(c.appendAmbient("turn", false), tool) != 1 {
			t.Fatalf("%s turn input has no hint", name)
		}
		if got := c.steerWithDirective("steer"); got != "steer" {
			t.Fatalf("%s steering: %s", name, got)
		}
	}
	if lead.curlAccessAmbient() == child.curlAccessAmbient() {
		t.Fatal("a child was told it may use stored slots")
	}
	child.setStatus(func() { child.workerPermissionLevel = PermissionReadOnly })
	if err := r.writePermissionSelection("lead", lead.dir, PermissionReadOnly); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*conv{"lead": lead, "child": child} {
		if strings.Contains(c.appendAmbient("turn", false), tool) {
			t.Fatalf("read-only %s still has the hint", name)
		}
	}
}

func TestCurlSlotSupportFollowsLeadSupport(t *testing.T) {
	t.Parallel()
	sh := newSupportHarness(t)
	sh.config.Backends["custom-lead"] = BackendRegistration{Backend: &fakeBackend{exe: "custom-lead"}, LeadProfile: "custom-lead-profile", PermissionModes: LeadPermissionModes}
	sh.restart()
	leads := 0
	for _, h := range sh.support.Choices(context.Background()).Harnesses {
		raw, err := json.Marshal(h)
		if err != nil {
			t.Fatal(err)
		}
		if h.Lead {
			leads++
		}
		if h.CurlSlots != h.Lead || strings.Contains(string(raw), `"curl_slots":true`) != h.Lead || strings.Contains(string(raw), `"curl_access"`) {
			t.Fatalf("support: %s", raw)
		}
	}
	if leads == 0 {
		t.Fatal("no lead harness was checked")
	}
}
