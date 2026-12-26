package wsagent

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// workflowSettingsKeys is a lead key store with the daemon's override
// semantics: GetOverride walks the parent chain, OwnOverride reads one
// session's own entries, and every write is recorded.
type workflowSettingsKeys struct {
	*fakeLeadKeys
	mu      sync.Mutex
	own     map[string]map[string]string
	parents map[string]string
	writes  []string
	// failWrite, when set, answers each write; applied reports whether the
	// failed write took effect anyway.
	failWrite func(op, item string) (applied bool, err error)
}

func (k *workflowSettingsKeys) OwnOverride(key, item string) (string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	value, ok := k.own[key][item]
	return value, ok
}

func (k *workflowSettingsKeys) GetOverride(key, item string) (string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for ; key != ""; key = k.parents[key] {
		if value, ok := k.own[key][item]; ok {
			return value, true
		}
	}
	return "", false
}

func (k *workflowSettingsKeys) write(op, item string, apply func()) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.writes = append(k.writes, op+" "+item)
	if k.failWrite != nil {
		if applied, err := k.failWrite(op, item); err != nil {
			if applied {
				apply()
			}
			return err
		}
	}
	apply()
	return nil
}

func (k *workflowSettingsKeys) SetOverride(key, item, value string) error {
	return k.write("set", item, func() { k.put(key, item, value) })
}

func (k *workflowSettingsKeys) DeleteOverride(key, item string) error {
	return k.write("delete", item, func() { delete(k.own[key], item) })
}

func (k *workflowSettingsKeys) put(key, item, value string) {
	if k.own[key] == nil {
		k.own[key] = map[string]string{}
	}
	k.own[key][item] = value
}

// seed stores entries without recording a write.
func (k *workflowSettingsKeys) seed(key string, entries map[string]string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for item, value := range entries {
		k.put(key, item, value)
	}
}

func (k *workflowSettingsKeys) entries(key string) map[string]string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return maps.Clone(k.own[key])
}

func (k *workflowSettingsKeys) writeCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.writes)
}

func (k *workflowSettingsKeys) fail(f func(op, item string) (bool, error)) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.failWrite = f
}

// workflowSettingsHarness is a lead harness, not yet started, whose key store
// holds session overrides. The builtin defaults apply: wsflow and on.
func workflowSettingsHarness(t *testing.T, git bool) (*leadHarness, *workflowSettingsKeys) {
	t.Helper()
	h := permissionHarness(t)
	if git {
		initGitRepo(t, h.root)
	}
	keys := &workflowSettingsKeys{fakeLeadKeys: h.keys, own: map[string]map[string]string{}, parents: map[string]string{}}
	h.opts.LeadKeys = keys
	return h, keys
}

func postWorkflowSettings(h *leadHarness, id string, body any) reply {
	h.t.Helper()
	return h.route(localBrowser, http.MethodPost, "/agents/"+id+"/workflow-settings", body)
}

// changeWorkflowSettingsOK posts body and returns the decoded success answer
// with the members it carried.
func changeWorkflowSettingsOK(h *leadHarness, id string, body any) (workflowSettingsResult, map[string]any) {
	h.t.Helper()
	res := postWorkflowSettings(h, id, body)
	if res.status != http.StatusOK {
		h.t.Fatalf("workflow-settings %v = %d %s, want 200", body, res.status, res.body)
	}
	var out workflowSettingsResult
	var raw map[string]any
	if err := errors.Join(json.Unmarshal([]byte(res.body), &out), json.Unmarshal([]byte(res.body), &raw)); err != nil {
		h.t.Fatal(err)
	}
	if !out.OK {
		h.t.Fatalf("workflow-settings %v answered ok=false: %s", body, res.body)
	}
	return out, raw
}

// workflowControls is the part of GET /agents/<id> that Session Controls
// reads.
type workflowControls struct {
	Effective, Workspace        string
	Stale, Fallback, Plain, Own bool
	Posture, PostureWorkspace   string
	PostureOwn                  bool
}

func getWorkflowControls(h *leadHarness, id string) workflowControls {
	h.t.Helper()
	res := h.route(localBrowser, http.MethodGet, "/agents/"+id, nil)
	if res.status != http.StatusOK {
		h.t.Fatalf("GET = %d %s", res.status, res.body)
	}
	st := decodeState(h.t, res)
	return workflowControls{
		Effective: st.WorkflowModeEffective, Workspace: st.WorkflowModeWorkspace,
		Stale: st.WorkflowModeStale, Fallback: st.WorkflowModeFallback, Plain: st.WorkflowModePlainFolder, Own: st.WorkflowModeSessionOverride,
		Posture: st.WorkflowPreferSubagent, PostureWorkspace: st.WorkflowPreferSubagentWorkspace, PostureOwn: st.WorkflowPreferSubagentSessionOverride,
	}
}

func requireWorkflowControls(h *leadHarness, id, when string, want workflowControls) {
	h.t.Helper()
	if got := getWorkflowControls(h, id); got != want {
		h.t.Fatalf("%s: controls = %+v, want %+v", when, got, want)
	}
}

func setPreferSubagentGlobal(t *testing.T, h *leadHarness, value string) {
	t.Helper()
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemWorkflowPreferSubagent, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
}

// onLoop edits conversation state on its own loop, under the lock its
// off-loop readers take.
func onLoop(t *testing.T, h *leadHarness, id string, edit func(c *conv)) {
	t.Helper()
	c := h.runner.conv(id)
	if c == nil {
		t.Fatal("no resident conversation")
	}
	if !c.do(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		edit(c)
	}) {
		t.Fatal("the conversation loop has ended")
	}
}

// workflowRotationQueued reports whether the lead holds an accepted rotation.
func workflowRotationQueued(t *testing.T, h *leadHarness, id string) bool {
	t.Helper()
	queued := false
	onLoop(t, h, id, func(c *conv) {
		queued = c.rec.PendingWorkflowMode != nil || c.compactPending != nil && c.compactPending.workflowModeTarget != ""
	})
	return queued
}

func TestWorkflowSettingsRejectsInvalidBodies(t *testing.T) {
	t.Parallel()
	h, keys := workflowSettingsHarness(t, true)
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	before := string(mustJSON(t, h.record(id)))
	for _, body := range []any{
		nil,
		map[string]any{},
		[]any{},
		map[string]any{"expected_mode": "vanilla"},
		map[string]any{"workflow_mode": "vanilla", "extra": true},
		map[string]any{"workflow_mode": nil},
		map[string]any{"workflow_mode": 1},
		map[string]any{"workflow_mode": "bogus"},
		map[string]any{"workflow_prefer_subagent": nil},
		map[string]any{"workflow_prefer_subagent": true},
		map[string]any{"workflow_prefer_subagent": "ON"},
		map[string]any{"workflow_prefer_subagent": "default"},
		// One valid field does not carry an invalid one.
		map[string]any{"workflow_mode": "vanilla", "workflow_prefer_subagent": "maybe"},
	} {
		if res := postWorkflowSettings(h, id, body); res.status != http.StatusBadRequest {
			t.Fatalf("%v = %d %s, want 400", body, res.status, res.body)
		}
	}
	if n := keys.writeCount(); n != 0 {
		t.Fatalf("rejected bodies wrote %d overrides", n)
	}
	if after := string(mustJSON(t, h.record(id))); after != before {
		t.Fatalf("rejected bodies changed the record:\n%s\n%s", before, after)
	}
}

func TestWorkflowSettingsTakesTheTrustedGate(t *testing.T) {
	t.Parallel()
	if !leadControl("workflow-settings") {
		t.Fatal("workflow-settings is not a lead control")
	}
	h, keys := workflowSettingsHarness(t, true)
	var local, own bool
	h.opts.Trusted = func(*http.Request) (bool, bool) { return local, own }
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	for _, body := range []map[string]any{{"workflow_mode": "vanilla"}, {"workflow_prefer_subagent": "off"}} {
		for _, tc := range []struct {
			local, own bool
			want       int
		}{{false, true, http.StatusNotFound}, {true, false, http.StatusForbidden}} {
			local, own = tc.local, tc.own
			if res := postWorkflowSettings(h, id, body); res.status != tc.want {
				t.Fatalf("local=%v own=%v %v = %d %s, want %d", tc.local, tc.own, body, res.status, res.body, tc.want)
			}
		}
	}
	if n := keys.writeCount(); n != 0 {
		t.Fatalf("untrusted requests wrote %d overrides", n)
	}
	local, own = true, true
	changeWorkflowSettingsOK(h, id, map[string]any{"workflow_mode": "vanilla"})
}

func TestWorkflowSettingsRefusesAChildSession(t *testing.T) {
	t.Parallel()
	h, keys := workflowSettingsHarness(t, true)
	h.start()
	lead := h.lead(BackendClaude, LeadOptions{}).ID
	child, err := h.runner.Spawn(SpawnSpec{
		Profile: AgentWorkerProfile(BackendClaude), Root: h.root, Prompt: "work",
		Parent:          &ParentRef{Kind: ParentLead, ReplyID: lead},
		PermissionLevel: PermissionReadOnly, delegatedAuthority: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []map[string]any{{"workflow_mode": "vanilla"}, {"workflow_prefer_subagent": "off"}} {
		if res := postWorkflowSettings(h, child.ID, body); res.status != http.StatusForbidden {
			t.Fatalf("child %v = %d %s, want 403", body, res.status, res.body)
		}
	}
	if n := keys.writeCount(); n != 0 {
		t.Fatalf("child requests wrote %d overrides", n)
	}
}

// TestWorkflowSettingsRefusesBeforeWriting covers every guard that answers
// ahead of the first write, and which of them a posture-only change passes.
func TestWorkflowSettingsRefusesBeforeWriting(t *testing.T) {
	t.Parallel()
	mode := map[string]any{"workflow_mode": "vanilla"}
	posture := map[string]any{"workflow_prefer_subagent": "off"}
	both := map[string]any{"workflow_mode": "vanilla", "workflow_prefer_subagent": "off"}
	for _, tc := range []struct {
		name      string
		block     func(c *conv)
		unblock   func(c *conv)
		status    int
		busy      bool
		postureOK bool
	}{
		{name: "not a lead", status: http.StatusBadRequest,
			block: func(c *conv) { c.rec.Lead = false }, unblock: func(c *conv) { c.rec.Lead = true }},
		{name: "closed mirror", status: http.StatusConflict,
			block: func(c *conv) { c.closedMirror.Store(true) }, unblock: func(c *conv) { c.closedMirror.Store(false) }},
		{name: "quitting", status: http.StatusConflict,
			block: func(c *conv) { c.quitting = true }, unblock: func(c *conv) { c.quitting = false }},
		{name: "handed off", status: http.StatusConflict,
			block: func(c *conv) { c.rec.HandedOffAt = "2026-12-27T00:00:00Z" }, unblock: func(c *conv) { c.rec.HandedOffAt = "" }},
		{name: "clone staged", status: http.StatusConflict, busy: true,
			block: func(c *conv) { c.rec.cloneStaged = true }, unblock: func(c *conv) { c.rec.cloneStaged = false }},
		{name: "deferred record write", status: http.StatusConflict, busy: true,
			block: func(c *conv) { c.deferRecordPersist = true }, unblock: func(c *conv) { c.deferRecordPersist = false }},
		{name: "board route", status: http.StatusConflict, busy: true, postureOK: true,
			block: func(c *conv) { c.boardRoute.Store(&boardRoute{}) }, unblock: func(c *conv) { c.boardRoute.Store(nil) }},
		{name: "board replacement", status: http.StatusConflict, busy: true, postureOK: true,
			block:   func(c *conv) { c.boardReplace.Store(&boardReplacement{done: make(chan struct{})}) },
			unblock: func(c *conv) { c.boardReplace.Store(nil) }},
		{name: "no workflow manual", status: http.StatusBadRequest, postureOK: true,
			block: func(c *conv) { c.rec.CompanionRole = "companion-body" }, unblock: func(c *conv) { c.rec.CompanionRole = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, keys := workflowSettingsHarness(t, true)
			h.start()
			id := h.lead(BackendClaude, LeadOptions{}).ID
			key := h.record(id).WSKey
			onLoop(t, h, id, tc.block)
			defer onLoop(t, h, id, tc.unblock)
			refused := []map[string]any{mode, both}
			if !tc.postureOK {
				refused = append(refused, posture)
			}
			for _, body := range refused {
				res := postWorkflowSettings(h, id, body)
				if res.status != tc.status || tc.busy != strings.Contains(res.body, "conversation_busy") {
					t.Fatalf("%v = %d %s, want %d busy=%v", body, res.status, res.body, tc.status, tc.busy)
				}
			}
			if n := keys.writeCount(); n != 0 {
				t.Fatalf("refused requests wrote %d overrides", n)
			}
			if tc.postureOK {
				if out, _ := changeWorkflowSettingsOK(h, id, posture); out.WorkflowPreferSubagent != "off" {
					t.Fatalf("posture answer = %+v", out)
				}
				if got := keys.entries(key); !maps.Equal(got, map[string]string{wsconfig.ItemWorkflowPreferSubagent: "off"}) {
					t.Fatalf("posture change stored %v", got)
				}
			}
		})
	}
}

func TestWorkflowSettingsRefusesAClosedLead(t *testing.T) {
	t.Parallel()
	h, keys := workflowSettingsHarness(t, true)
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	if res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/close", nil); res.status >= 300 {
		t.Fatalf("close = %d %s", res.status, res.body)
	}
	for _, body := range []map[string]any{{"workflow_mode": "vanilla"}, {"workflow_prefer_subagent": "off"}} {
		if res := postWorkflowSettings(h, id, body); res.status != http.StatusConflict {
			t.Fatalf("closed %v = %d %s, want 409", body, res.status, res.body)
		}
	}
	if n := keys.writeCount(); n != 0 {
		t.Fatalf("a closed lead took %d override writes", n)
	}
}

// TestWorkflowSettingsNeverStartedLead: before a first launch the change is
// the override alone, and that launch captures both values fresh.
func TestWorkflowSettingsNeverStartedLead(t *testing.T) {
	t.Parallel()
	h, keys := workflowSettingsHarness(t, true)
	var mu sync.Mutex
	var rendered []wsflowmode.ModeID
	h.opts.LeadManualWithMode = func(_, _, _ string, mode wsflowmode.ModeID) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		rendered = append(rendered, mode)
		return "MANUAL[" + string(mode) + "]", nil
	}
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	key := h.record(id).WSKey

	out, _ := changeWorkflowSettingsOK(h, id, map[string]any{"workflow_mode": "vanilla", "workflow_prefer_subagent": "off"})
	if out.WorkflowMode == nil || *out.WorkflowMode != (workflowSettingsModeResult{Status: "already_applied", Mode: "vanilla"}) || out.WorkflowPreferSubagent != "off" {
		t.Fatalf("answer = %+v mode %+v", out, out.WorkflowMode)
	}
	if got := keys.entries(key); !maps.Equal(got, map[string]string{wsconfig.ItemWorkflowMode: "vanilla", wsconfig.ItemWorkflowPreferSubagent: "off"}) {
		t.Fatalf("stored overrides = %v", got)
	}
	if rec := h.record(id); rec.PendingWorkflowMode != nil || rec.PendingCompaction != nil || h.holders.opCount("launch") != 0 {
		t.Fatalf("a never-started lead queued work: intent %+v compaction %+v ops %v", rec.PendingWorkflowMode, rec.PendingCompaction, h.holders.opList())
	}
	requireWorkflowControls(h, id, "before launch", workflowControls{
		Effective: "vanilla", Workspace: "wsflow", Own: true, Posture: "off", PostureWorkspace: "on", PostureOwn: true})

	// The launch composes under the stored values, so the turn is plain.
	h.send(id, "one")
	holder := h.holder(id)
	eventually(t, "the first turn", func() bool { return slices.Equal(h.userInputs(holder), h.envelopes("one")) })
	eventually(t, "the captured mode", func() bool { return h.record(id).WorkflowModeApplied == "vanilla" })
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(rendered, []wsflowmode.ModeID{wsflowmode.ModeVanilla}) {
		t.Fatalf("manuals rendered for %v, want vanilla once", rendered)
	}
	if h.holders.opCount("launch") != 1 {
		t.Fatalf("holder calls = %v, want one launch", h.holders.opList())
	}
}

// TestWorkflowSettingsStartedLeadQueuesRotation covers the accepted change on
// a running lead and the refusal of a second one while it is in flight, which
// restores the override the first one wrote.
func TestWorkflowSettingsStartedLeadQueuesRotation(t *testing.T) {
	t.Parallel()
	h, keys := workflowSettingsHarness(t, true)
	h.start()
	id, _ := h.runLead("go")
	key := h.record(id).WSKey

	// The mode already installed: the override is stored, nothing rotates.
	out, raw := changeWorkflowSettingsOK(h, id, map[string]any{"workflow_mode": " WSFLOW "})
	if out.WorkflowMode == nil || *out.WorkflowMode != (workflowSettingsModeResult{Status: "already_applied", Mode: "wsflow"}) {
		t.Fatalf("same mode = %+v", out.WorkflowMode)
	}
	if _, present := raw["workflow_prefer_subagent"]; present {
		t.Fatalf("mode-only answer names the posture: %v", raw)
	}
	if workflowRotationQueued(t, h, id) {
		t.Fatal("selecting the installed mode queued a rotation")
	}
	requireWorkflowControls(h, id, "own entry equal to the workspace", workflowControls{
		Effective: "wsflow", Workspace: "wsflow", Own: true, Posture: "on", PostureWorkspace: "on"})

	out, _ = changeWorkflowSettingsOK(h, id, map[string]any{"workflow_mode": "vanilla"})
	if out.WorkflowMode == nil || *out.WorkflowMode != (workflowSettingsModeResult{Status: "queued", FromMode: "wsflow", ToMode: "vanilla"}) {
		t.Fatalf("switch = %+v", out.WorkflowMode)
	}
	rec := h.record(id)
	if intent := workflowModeIntentOf(rec); intent == nil || intent.Target != wsflowmode.ModeVanilla || rec.PendingCompaction == nil {
		t.Fatalf("no durable rotation behind the answer: intent %+v compaction %+v", rec.PendingWorkflowMode, rec.PendingCompaction)
	}
	requireWorkflowControls(h, id, "queued", workflowControls{
		Effective: "vanilla", Workspace: "wsflow", Stale: true, Own: true, Posture: "on", PostureWorkspace: "on"})

	// Back to the default while the accepted rotation is in flight.
	res := postWorkflowSettings(h, id, map[string]any{"workflow_mode": ""})
	if res.status != http.StatusConflict || !strings.Contains(res.body, "conversation_busy") {
		t.Fatalf("reset in flight = %d %s, want 409 conversation_busy", res.status, res.body)
	}
	if got := keys.entries(key); !maps.Equal(got, map[string]string{wsconfig.ItemWorkflowMode: "vanilla"}) {
		t.Fatalf("refused reset left %v", got)
	}
	if intent := workflowModeIntentOf(h.record(id)); intent == nil || intent.Target != wsflowmode.ModeVanilla {
		t.Fatalf("refused reset changed the accepted rotation: %+v", intent)
	}
	// A posture change does not wait for it.
	if out, _ := changeWorkflowSettingsOK(h, id, map[string]any{"workflow_prefer_subagent": "off"}); out.WorkflowPreferSubagent != "off" || out.WorkflowMode != nil {
		t.Fatalf("posture during a rotation = %+v", out)
	}
}

// TestWorkflowSettingsRotationInstallsBothChanges runs the queued rotation to
// its end: the replacement process holds the new mode, and its instructions
// were composed under the new posture.
func TestWorkflowSettingsRotationInstallsBothChanges(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	initGitRepo(t, root)
	keys := &workflowSettingsKeys{fakeLeadKeys: &fakeLeadKeys{}, own: map[string]map[string]string{}, parents: map[string]string{}}
	runner, b, id := newWSCompactTestRunnerWith(t, root, BackendClaude, wsconfig.CompactionModeWS, nil, func(opts *Options) {
		opts.LeadKeys = keys
	}, nil)
	h := &leadHarness{t: t, runner: runner}
	if _, err := runner.Send(id, "hello"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "first turn", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	out, _ := changeWorkflowSettingsOK(h, id, map[string]any{"workflow_mode": "vanilla", "workflow_prefer_subagent": "off"})
	if out.WorkflowMode == nil || out.WorkflowMode.Status != "queued" || out.WorkflowPreferSubagent != "off" {
		t.Fatalf("answer = %+v mode %+v", out, out.WorkflowMode)
	}
	first := b.latest()
	first.events <- Event{SessionID: "sess-1"}
	first.events <- Event{TurnEnd: true}
	c := runner.conv(id)
	waitWSCompact(t, "the rotation to land", func() bool {
		starts, _, _ := b.snapshot()
		rec := c.record()
		return len(starts) == 2 && rec.PendingWorkflowMode == nil && appliedWorkflowMode(rec) == wsflowmode.ModeVanilla
	})
	var posture, stamp string
	onLoop(t, h, id, func(c *conv) { posture, stamp = c.delegationPosture, c.delegationPostureStamp })
	if posture != "off" || stamp != "off" {
		t.Fatalf("after the rotation posture = %q stamp = %q, want off/off", posture, stamp)
	}
	eventually(t, "the settled controls", func() bool {
		return getWorkflowControls(h, id) == workflowControls{
			Effective: "vanilla", Workspace: "wsflow", Own: true, Posture: "off", PostureWorkspace: "on", PostureOwn: true}
	})
}

func TestWorkflowSettingsPostureSetAndReset(t *testing.T) {
	t.Parallel()
	h, keys := workflowSettingsHarness(t, true)
	setPreferSubagentGlobal(t, h, "off")
	h.start()
	id, _ := h.runLead("go")
	key := h.record(id).WSKey
	base := workflowControls{Effective: "wsflow", Workspace: "wsflow", Posture: "off", PostureWorkspace: "off"}
	requireWorkflowControls(h, id, "workspace default", base)

	out, raw := changeWorkflowSettingsOK(h, id, map[string]any{"workflow_prefer_subagent": "on"})
	if _, present := raw["workflow_mode"]; present || out.WorkflowPreferSubagent != "on" {
		t.Fatalf("posture-only answer = %v", raw)
	}
	set := base
	set.Posture, set.PostureOwn = "on", true
	requireWorkflowControls(h, id, "set", set)

	// The answer to a reset is the value the session falls back to.
	if out, _ := changeWorkflowSettingsOK(h, id, map[string]any{"workflow_prefer_subagent": ""}); out.WorkflowPreferSubagent != "off" {
		t.Fatalf("reset answer = %+v, want the workspace off", out)
	}
	requireWorkflowControls(h, id, "reset", base)
	if got := keys.entries(key); len(got) != 0 {
		t.Fatalf("reset left own entries %v", got)
	}
	if workflowRotationQueued(t, h, id) || h.record(id).PendingCompaction != nil {
		t.Fatal("a posture change queued a compaction")
	}
}

func TestWorkflowSettingsModeReset(t *testing.T) {
	t.Parallel()
	h, keys := workflowSettingsHarness(t, true)
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "vanilla")
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	key := h.record(id).WSKey
	keys.seed(key, map[string]string{wsconfig.ItemWorkflowMode: "wsflow"})
	h.send(id, "go")
	holder := h.holder(id)
	eventually(t, "the first turn", func() bool { return len(h.userInputs(holder)) == 1 })
	eventually(t, "the launch mode", func() bool { return h.record(id).WorkflowModeApplied == "wsflow" })

	out, _ := changeWorkflowSettingsOK(h, id, map[string]any{"workflow_mode": ""})
	if out.WorkflowMode == nil || *out.WorkflowMode != (workflowSettingsModeResult{Status: "queued", FromMode: "wsflow", ToMode: "vanilla"}) {
		t.Fatalf("reset = %+v", out.WorkflowMode)
	}
	if got := keys.entries(key); len(got) != 0 {
		t.Fatalf("reset left own entries %v", got)
	}
	requireWorkflowControls(h, id, "reset", workflowControls{
		Effective: "vanilla", Workspace: "vanilla", Stale: true, Posture: "on", PostureWorkspace: "on"})
}

// TestWorkflowSettingsPlainFolder: wsflow is stored but falls back, and the
// folder stays marked while a vanilla override hides that fallback.
func TestWorkflowSettingsPlainFolder(t *testing.T) {
	t.Parallel()
	h, keys := workflowSettingsHarness(t, false)
	h.start()
	id, _ := h.runLead("go")
	key := h.record(id).WSKey
	for _, mode := range []string{"wsflow", "vanilla"} {
		out, _ := changeWorkflowSettingsOK(h, id, map[string]any{"workflow_mode": mode})
		if out.WorkflowMode == nil || *out.WorkflowMode != (workflowSettingsModeResult{Status: "already_applied", Mode: "vanilla"}) {
			t.Fatalf("%s in a plain folder = %+v", mode, out.WorkflowMode)
		}
		if got, ok := keys.OwnOverride(key, wsconfig.ItemWorkflowMode); !ok || got != mode {
			t.Fatalf("stored mode = %q %v, want %s", got, ok, mode)
		}
		requireWorkflowControls(h, id, mode, workflowControls{
			Effective: "vanilla", Workspace: "vanilla", Fallback: mode == "wsflow", Plain: true, Own: true, Posture: "on", PostureWorkspace: "on"})
	}
	if workflowRotationQueued(t, h, id) {
		t.Fatal("a plain folder queued a rotation")
	}
}

// TestWorkflowSettingsRollsBackBothOverrides: any failure after the first
// write leaves the session's own entries exactly as they were, whatever it
// held, and never turns an inherited value into an own one.
func TestWorkflowSettingsRollsBackBothOverrides(t *testing.T) {
	t.Parallel()
	errWrite := errors.New("injected write failure")
	failures := []struct {
		name   string
		status int
		busy   bool
		inject func(t *testing.T, h *leadHarness, keys *workflowSettingsKeys, id string)
	}{
		{"compaction pending", http.StatusConflict, true, func(t *testing.T, h *leadHarness, _ *workflowSettingsKeys, id string) {
			onLoop(t, h, id, func(c *conv) { c.compactPending = &compactRequest{} })
		}},
		{"rotation not persisted", http.StatusInternalServerError, false, func(t *testing.T, h *leadHarness, _ *workflowSettingsKeys, id string) {
			onLoop(t, h, id, func(c *conv) {
				c.onPersistRecord = func(rec Record) error {
					if rec.PendingWorkflowMode != nil {
						return errWrite
					}
					return nil
				}
			})
		}},
		{"second override refused", http.StatusInternalServerError, false, func(_ *testing.T, _ *leadHarness, keys *workflowSettingsKeys, _ string) {
			failed := false
			keys.fail(func(_, item string) (bool, error) {
				if item != wsconfig.ItemWorkflowPreferSubagent || failed {
					return false, nil
				}
				failed = true
				return false, errWrite
			})
		}},
		{"second override applied despite its error", http.StatusInternalServerError, false, func(_ *testing.T, _ *leadHarness, keys *workflowSettingsKeys, _ string) {
			failed := false
			keys.fail(func(_, item string) (bool, error) {
				if item != wsconfig.ItemWorkflowPreferSubagent || failed {
					return false, nil
				}
				failed = true
				return true, errWrite
			})
		}},
	}
	// Each prior state resolves to wsflow and on, so the request changes both.
	held := map[string]string{wsconfig.ItemWorkflowMode: "wsflow", wsconfig.ItemWorkflowPreferSubagent: "on"}
	for _, prior := range []struct {
		name           string
		own, inherited map[string]string
	}{
		{name: "none"},
		{name: "own", own: held},
		{name: "own mode only", own: map[string]string{wsconfig.ItemWorkflowMode: "wsflow"}},
		{name: "inherited", inherited: held},
	} {
		for _, failure := range failures {
			t.Run(failure.name+"/"+prior.name, func(t *testing.T) {
				t.Parallel()
				h, keys := workflowSettingsHarness(t, true)
				if prior.inherited != nil {
					// Only the parent's entries explain the inherited values.
					setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "vanilla")
					setPreferSubagentGlobal(t, h, "off")
				}
				h.start()
				id := h.lead(BackendClaude, LeadOptions{}).ID
				key := h.record(id).WSKey
				keys.seed(key, prior.own)
				if prior.inherited != nil {
					keys.seed("parent-key", prior.inherited)
					keys.mu.Lock()
					keys.parents[key] = "parent-key"
					keys.mu.Unlock()
				}
				h.send(id, "go")
				holder := h.holder(id)
				eventually(t, "the first turn", func() bool { return len(h.userInputs(holder)) == 1 })
				before := getWorkflowControls(h, id)
				if before.Effective != "wsflow" || before.Posture != "on" || before.Stale {
					t.Fatalf("fixture controls = %+v", before)
				}

				failure.inject(t, h, keys, id)
				res := postWorkflowSettings(h, id, map[string]any{"workflow_mode": "vanilla", "workflow_prefer_subagent": "off"})
				if res.status != failure.status || failure.busy != strings.Contains(res.body, "conversation_busy") {
					t.Fatalf("answer = %d %s, want %d busy=%v", res.status, res.body, failure.status, failure.busy)
				}
				if keys.writeCount() < 2 {
					t.Fatal("the request failed before it wrote, so nothing was rolled back")
				}
				if got := keys.entries(key); !maps.Equal(got, prior.own) {
					t.Fatalf("own entries after rollback = %v, want %v", got, prior.own)
				}
				// No stale banner and no withdrawn value stays visible.
				requireWorkflowControls(h, id, "after rollback", before)
				if workflowRotationQueued(t, h, id) {
					t.Fatal("a refused change left a rotation queued")
				}
				var posture string
				onLoop(t, h, id, func(c *conv) {
					posture = c.delegationPosture
					c.compactPending, c.onPersistRecord = nil, nil
				})
				if posture != "on" {
					t.Fatalf("ambient posture after rollback = %q, want on", posture)
				}
			})
		}
	}
}

// TestWorkflowSettingsReportsAFailedRollback: a 409 would claim that nothing
// changed, so a rollback that fails answers a server error instead.
func TestWorkflowSettingsReportsAFailedRollback(t *testing.T) {
	t.Parallel()
	h, keys := workflowSettingsHarness(t, true)
	h.start()
	id, _ := h.runLead("go")
	key := h.record(id).WSKey
	onLoop(t, h, id, func(c *conv) { c.compactPending = &compactRequest{} })
	defer onLoop(t, h, id, func(c *conv) { c.compactPending = nil })
	keys.fail(func(op, _ string) (bool, error) {
		if op == "delete" {
			return false, errors.New("injected rollback failure")
		}
		return false, nil
	})
	if res := postWorkflowSettings(h, id, map[string]any{"workflow_mode": "vanilla"}); res.status != http.StatusInternalServerError {
		t.Fatalf("failed rollback = %d %s, want 500", res.status, res.body)
	}
	// The surviving override stays visible.
	if got := keys.entries(key); got[wsconfig.ItemWorkflowMode] != "vanilla" {
		t.Fatalf("fixture kept %v", got)
	}
	requireWorkflowControls(h, id, "surviving override", workflowControls{
		Effective: "vanilla", Workspace: "wsflow", Stale: true, Own: true, Posture: "on", PostureWorkspace: "on"})
}

// TestWorkflowSettingsInheritedOverrideIsNotOwn: a parent session's entry
// counts for the effective value, not for the own flags or the workspace.
func TestWorkflowSettingsInheritedOverrideIsNotOwn(t *testing.T) {
	t.Parallel()
	h, keys := workflowSettingsHarness(t, true)
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	key := h.record(id).WSKey
	inherited := map[string]string{wsconfig.ItemWorkflowMode: "vanilla", wsconfig.ItemWorkflowPreferSubagent: "off"}
	keys.seed("parent-key", inherited)
	keys.mu.Lock()
	keys.parents[key] = "parent-key"
	keys.mu.Unlock()
	h.runner.RefreshWorkflowModes()
	want := workflowControls{Effective: "vanilla", Workspace: "wsflow", Posture: "off", PostureWorkspace: "on"}
	eventually(t, "the inherited controls", func() bool { return getWorkflowControls(h, id) == want })

	// A reset has no own entry to clear and still reads the parent's value.
	out, _ := changeWorkflowSettingsOK(h, id, map[string]any{"workflow_mode": "", "workflow_prefer_subagent": ""})
	if out.WorkflowMode == nil || out.WorkflowMode.Mode != "vanilla" || out.WorkflowPreferSubagent != "off" {
		t.Fatalf("reset answer = %+v mode %+v", out, out.WorkflowMode)
	}
	requireWorkflowControls(h, id, "after reset", want)

	changeWorkflowSettingsOK(h, id, map[string]any{"workflow_mode": "wsflow", "workflow_prefer_subagent": "on"})
	requireWorkflowControls(h, id, "own entries over the parent's", workflowControls{
		Effective: "wsflow", Workspace: "wsflow", Own: true, Posture: "on", PostureWorkspace: "on", PostureOwn: true})
	if got := keys.entries("parent-key"); !maps.Equal(got, inherited) {
		t.Fatalf("the parent session changed: %v", got)
	}
}

// readOnlyWorkflowKeys reads session overrides but cannot write them.
type readOnlyWorkflowKeys struct {
	*fakeLeadKeys
	store *workflowSettingsKeys
}

func (k readOnlyWorkflowKeys) GetOverride(key, item string) (string, bool) {
	return k.store.GetOverride(key, item)
}

// splitWorkflowKeys is the agent key store that takes the writes in the split
// fixture.
type splitWorkflowKeys struct {
	*fakeKeys
	store *workflowSettingsKeys
}

func (k splitWorkflowKeys) GetOverride(key, item string) (string, bool) {
	return k.store.GetOverride(key, item)
}
func (k splitWorkflowKeys) OwnOverride(key, item string) (string, bool) {
	return k.store.OwnOverride(key, item)
}
func (k splitWorkflowKeys) SetOverride(key, item, value string) error {
	return k.store.SetOverride(key, item, value)
}
func (k splitWorkflowKeys) DeleteOverride(key, item string) error {
	return k.store.DeleteOverride(key, item)
}

// TestWorkflowSettingsNeedsOneStoreWithOwnReads: without a single store that
// reads, writes and tells own entries apart, the route writes nothing and the
// own flags stay false even over a stored override.
func TestWorkflowSettingsNeedsOneStoreWithOwnReads(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		// install wires the stores; seed gives the session a vanilla override
		// and changed reports whether a request touched the store since.
		install func(h *leadHarness) (seed func(key string), changed func(key string) bool)
	}{
		{"no session overrides", func(*leadHarness) (func(string), func(string) bool) {
			return func(string) {}, func(string) bool { return false }
		}},
		{"no own reader", func(h *leadHarness) (func(string), func(string) bool) {
			keys := newWorkflowModeLeadKeys(h.keys)
			h.opts.LeadKeys = keys
			return func(key string) { _ = keys.SetOverride(key, wsconfig.ItemWorkflowMode, "vanilla") },
				func(key string) bool {
					mode, _ := keys.GetOverride(key, wsconfig.ItemWorkflowMode)
					_, posture := keys.GetOverride(key, wsconfig.ItemWorkflowPreferSubagent)
					return mode != "vanilla" || posture || len(keys.overrideDeletes()) != 0
				}
		}},
		{"split reader and writer", func(h *leadHarness) (func(string), func(string) bool) {
			store := &workflowSettingsKeys{own: map[string]map[string]string{}, parents: map[string]string{}}
			h.opts.LeadKeys = readOnlyWorkflowKeys{h.keys, store}
			h.opts.Keys = splitWorkflowKeys{&fakeKeys{}, store}
			return func(key string) { store.seed(key, map[string]string{wsconfig.ItemWorkflowMode: "vanilla"}) },
				func(string) bool { return store.writeCount() != 0 }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := permissionHarness(t)
			initGitRepo(t, h.root)
			seed, changed := tc.install(h)
			h.start()
			id := h.lead(BackendClaude, LeadOptions{}).ID
			key := h.record(id).WSKey
			seed(key)
			for _, body := range []map[string]any{{"workflow_mode": "wsflow"}, {"workflow_prefer_subagent": "off"}, {"workflow_mode": ""}} {
				if res := postWorkflowSettings(h, id, body); res.status != http.StatusInternalServerError {
					t.Fatalf("%v = %d %s, want 500", body, res.status, res.body)
				}
			}
			if changed(key) {
				t.Fatal("a refused request wrote to a store")
			}
			c := h.runner.conv(id)
			c.do(func() { c.refreshWorkflowModeState() })
			if got := getWorkflowControls(h, id); got.Own || got.PostureOwn {
				t.Fatalf("own flags without an own reader: %+v", got)
			}
		})
	}
}

// TestWorkflowSettingsPostureReachesTheNextTurn: the route refreshes the
// ambient itself, with no config-change notification behind it.
func TestWorkflowSettingsPostureReachesTheNextTurn(t *testing.T) {
	t.Parallel()
	h, _ := workflowSettingsHarness(t, true)
	h.start()
	id, holder := h.runLead("one")
	turn := 1
	next := func(want string) {
		t.Helper()
		h.holders.out(holder, turnLines("sess-1", "u-"+string(rune('0'+turn)), "ok")...)
		h.idle(id)
		h.send(id, "again")
		turn++
		eventually(t, "the next turn", func() bool { return len(h.userInputs(holder)) == turn })
		requireAmbientPosture(t, h.userInputs(holder)[turn-1], want)
	}
	changeWorkflowSettingsOK(h, id, map[string]any{"workflow_prefer_subagent": "off"})
	next("off")
	next("off")
	// The reset returns to the composed posture, which the lead is told once.
	changeWorkflowSettingsOK(h, id, map[string]any{"workflow_prefer_subagent": ""})
	next("on")
	next("")
}
