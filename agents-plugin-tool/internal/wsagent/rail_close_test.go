package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type railReply struct {
	status int
	header http.Header
	body   string
}

func railDo(r *Runner, v viewer, method, path string, body any, header http.Header) railReply {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, "http://"+v.host+path, rd)
	req.RemoteAddr, req.Host = v.remote, v.host
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	if v.origin != "" {
		req.Header.Set("Origin", v.origin)
	}
	for key, values := range header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, req)
	return railReply{status: rec.Code, header: rec.Header(), body: rec.Body.String()}
}

func railPlanHeader(token string) http.Header {
	return http.Header{"X-WS-Close-Plan": []string{token}}
}

func railPreviewReq(r *Runner, v viewer, id string, header http.Header) railReply {
	return railDo(r, v, http.MethodPost, RoutePrefix+"/"+id+"/close-preview", map[string]any{}, header)
}

func railCloseReq(r *Runner, v viewer, id string, header http.Header) railReply {
	return railDo(r, v, http.MethodPost, RoutePrefix+"/"+id+"/close", map[string]any{}, header)
}

func railOutcomeReq(r *Runner, v viewer, id string, header http.Header) railReply {
	return railDo(r, v, http.MethodPost, RoutePrefix+"/"+id+"/close-outcome", map[string]any{}, header)
}

func railAssertJSONNoStore(t *testing.T, resp railReply, what string) {
	t.Helper()
	if resp.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%s Cache-Control = %q, body=%s", what, resp.header.Get("Cache-Control"), resp.body)
	}
	if resp.header.Get("Content-Type") != "application/json" {
		t.Fatalf("%s Content-Type = %q, body=%s", what, resp.header.Get("Content-Type"), resp.body)
	}
}

func railDecodePreview(t *testing.T, resp railReply, what string) railClosePreview {
	t.Helper()
	if resp.status != http.StatusOK {
		t.Fatalf("%s status = %d, want 200: %s", what, resp.status, resp.body)
	}
	railAssertJSONNoStore(t, resp, what)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resp.body), &raw); err != nil {
		t.Fatalf("%s decode raw: %v: %s", what, err, resp.body)
	}
	for _, key := range []string{"complete", "token", "target", "affected", "excluded"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("%s missing %q: %s", what, key, resp.body)
		}
	}
	if len(raw) != 5 {
		t.Fatalf("%s has extra fields: %s", what, resp.body)
	}
	for _, key := range []string{"affected", "excluded"} {
		if strings.TrimSpace(string(raw[key])) == "null" {
			t.Fatalf("%s has null %s: %s", what, key, resp.body)
		}
	}
	var p railClosePreview
	if err := json.Unmarshal([]byte(resp.body), &p); err != nil {
		t.Fatalf("%s decode: %v: %s", what, err, resp.body)
	}
	if p.Affected == nil {
		t.Fatalf("%s returned nil affected: %s", what, resp.body)
	}
	if p.Excluded == nil {
		t.Fatalf("%s returned nil excluded: %s", what, resp.body)
	}
	if p.Target.ID == "" || p.Target.Label == "" || p.Target.State == "" {
		t.Fatalf("%s target = %+v, want id/label/state", what, p.Target)
	}
	for _, n := range append(append([]railCloseNode{}, p.Affected...), p.Excluded...) {
		if n.ID == "" || n.Label == "" || n.State == "" {
			t.Fatalf("%s node = %+v, want id/label/state", what, n)
		}
	}
	return p
}

func railDecodeOutcome(t *testing.T, resp railReply, what string) railCloseOutcome {
	t.Helper()
	if resp.status != http.StatusOK {
		t.Fatalf("%s status = %d, want 200: %s", what, resp.status, resp.body)
	}
	railAssertJSONNoStore(t, resp, what)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resp.body), &raw); err != nil {
		t.Fatalf("%s decode raw: %v: %s", what, err, resp.body)
	}
	for _, key := range []string{"closed", "failed", "unattempted", "pre_cascade_failure", "stale"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("%s missing %q: %s", what, key, resp.body)
		}
	}
	if len(raw) != 5 {
		t.Fatalf("%s has extra fields: %s", what, resp.body)
	}
	for _, key := range []string{"closed", "failed", "unattempted"} {
		if strings.TrimSpace(string(raw[key])) == "null" {
			t.Fatalf("%s has null %s: %s", what, key, resp.body)
		}
	}
	var o railCloseOutcome
	if err := json.Unmarshal([]byte(resp.body), &o); err != nil {
		t.Fatalf("%s decode: %v: %s", what, err, resp.body)
	}
	if o.Closed == nil || o.Failed == nil || o.Unattempted == nil {
		t.Fatalf("%s returned nil arrays: %s", what, resp.body)
	}
	return o
}

func railPreviewOK(t *testing.T, r *Runner, id string) railClosePreview {
	t.Helper()
	p := railDecodePreview(t, railPreviewReq(r, localBrowser, id, nil), "preview "+id)
	if !p.Complete || p.Token == "" {
		t.Fatalf("preview %s incomplete: %+v", id, p)
	}
	return p
}

func railIDs(nodes []railCloseNode) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.ID)
	}
	return out
}

func railNodeByID(nodes []railCloseNode, id string) (railCloseNode, bool) {
	for _, n := range nodes {
		if n.ID == id {
			return n, true
		}
	}
	return railCloseNode{}, false
}

// newRailCascadeHarness starts the standard fake-holder harness with a slow
// heartbeat so preview/outcome tests never race background expiry.
func newRailCascadeHarness(t *testing.T, mutate func(*Options)) (*leadHarness, *reports) {
	t.Helper()
	h, got := configureHeldWorkerHarness(t)
	h.opts.heartbeat = time.Hour
	if mutate != nil {
		mutate(&h.opts)
	}
	h.start()
	return h, got
}

func railSpawnRoot(t *testing.T, h *leadHarness) State {
	t.Helper()
	st, _ := spawnRecoveryWorker(t, h)
	return st
}

func railSpawnChild(t *testing.T, h *leadHarness, parentID, label string) State {
	t.Helper()
	st, err := h.runner.Spawn(SpawnSpec{
		Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite,
		delegatedAuthority: true, Root: h.root, Prompt: "work", Label: label, Tier: "small",
		Parent: &ParentRef{Kind: ParentConversation, ReplyID: parentID},
	})
	if err != nil {
		t.Fatalf("spawn child %s: %v", label, err)
	}
	h.holder(st.ID)
	return st
}

func railParkedRec(h *leadHarness, id string, parent *ParentRef, label string) Record {
	now := time.Now().UTC().Format(time.RFC3339)
	return Record{
		ReplyID: id, Label: label, Profile: AgentWorkerProfile(BackendClaude), Backend: BackendClaude,
		Root: h.root, Cwd: h.root, WSKey: "key-" + id, Parent: parent,
		CreatedAt: now, LastActiveAt: now,
	}
}

func railClosedRec(h *leadHarness, id string, parent *ParentRef, label string, at time.Time) Record {
	return Record{
		ReplyID: id, Label: label, Profile: AgentWorkerProfile(BackendClaude), Backend: BackendClaude,
		Root: h.root, Cwd: h.root, WSKey: "key-" + id, Parent: parent,
		CreatedAt: at.Add(-time.Hour).UTC().Format(time.RFC3339),
		ClosedAt:  at.UTC().Format(time.RFC3339),
	}
}

func railWaitClose(t *testing.T, r *Runner, id string) State {
	t.Helper()
	st, err := r.CloseConversation(id)
	if err != nil {
		t.Fatalf("legacy close %s: %v", id, err)
	}
	return st
}

func railState(t *testing.T, r *Runner, id string) State {
	t.Helper()
	st, err := r.Get(id)
	if err != nil {
		t.Fatalf("Get(%s): %v", id, err)
	}
	return st
}

func TestRailCascadePreviewAndOutcomeContract(t *testing.T) {
	h, _ := newRailCascadeHarness(t, nil)
	root := railSpawnRoot(t, h)
	child := railSpawnChild(t, h, root.ID, "child-label")
	grand := railSpawnChild(t, h, child.ID, "grand-label")

	old := time.Now().Add(-72 * time.Hour)
	h.runner.loadClosed(railClosedRec(h, "closed-child", &ParentRef{Kind: ParentConversation, ReplyID: root.ID}, "closed-label", old))
	nonDesc := railParkedRec(h, "not-descendant", &ParentRef{Kind: ParentLead, ReplyID: root.ID}, "not-descendant-label")
	nonDesc.Profile = "chat"
	h.runner.loadParked(nonDesc)

	p := railPreviewOK(t, h.runner, root.ID)
	if p.Target.ID != root.ID || p.Target.Label == "" || p.Target.State == "" {
		t.Fatalf("target = %+v, want root %s", p.Target, root.ID)
	}
	if slices.Contains(railIDs(p.Affected), root.ID) || slices.Contains(railIDs(p.Excluded), root.ID) {
		t.Fatalf("target must stay separate: %+v", p)
	}
	wantAffected := []string{grand.ID, child.ID}
	if got := railIDs(p.Affected); !slices.Equal(got, wantAffected) {
		t.Fatalf("affected = %v, want deepest-first %v", got, wantAffected)
	}
	closedNode, ok := railNodeByID(p.Excluded, "closed-child")
	if !ok || closedNode.State != StatusClosed {
		t.Fatalf("excluded closed node = %+v ok=%v", closedNode, ok)
	}
	excludedNode, ok := railNodeByID(p.Excluded, "not-descendant")
	if !ok || excludedNode.State == "" {
		t.Fatalf("excluded non-descendant = %+v ok=%v", excludedNode, ok)
	}
	if slices.Contains(railIDs(p.Affected), "closed-child") || slices.Contains(railIDs(p.Affected), "not-descendant") {
		t.Fatalf("excluded nodes leaked into affected: %+v", p)
	}

	// Preview is read-only: the parked non-descendant stays parked.
	if h.runner.resident("not-descendant") != nil || !h.runner.isParked("not-descendant") {
		t.Fatal("preview unparked a node")
	}

	closeResp := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token))
	if closeResp.status != http.StatusOK {
		t.Fatalf("plan close = %d %s", closeResp.status, closeResp.body)
	}
	railAssertJSONNoStore(t, closeResp, "plan close success")
	if st := decodeState(t, reply{closeResp.status, closeResp.body}); st.ID != root.ID || st.Status != StatusClosed {
		t.Fatalf("plan close state = %+v", st)
	}

	o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "outcome")
	unit := append(slices.Clone(wantAffected), root.ID)
	if !slices.Equal(o.Closed, unit) || len(o.Failed) != 0 || len(o.Unattempted) != 0 || o.PreCascadeFailure || o.Stale {
		t.Fatalf("outcome = %+v, want closed %v", o, unit)
	}
	partition := slices.Clone(o.Closed)
	partition = append(partition, o.Failed...)
	partition = append(partition, o.Unattempted...)
	slices.Sort(partition)
	wantPartition := slices.Clone(unit)
	slices.Sort(wantPartition)
	if !slices.Equal(partition, wantPartition) {
		t.Fatalf("outcome partition = %v, want %v", partition, wantPartition)
	}
}

func TestRailCascadePreviewLiveStates(t *testing.T) {
	h, _ := newRailCascadeHarness(t, nil)
	root := railSpawnRoot(t, h)
	child := railSpawnChild(t, h, root.ID, "child")
	c := h.runner.conv(child.ID)
	cases := []struct {
		name   string
		mutate func(*conv)
		want   string
	}{
		{"holding", func(c *conv) { c.holding = true }, "holding"},
		{"holding shell", func(c *conv) { c.holdingShell = true }, "holding"},
		{"approval", func(c *conv) {
			c.approvals = []ApprovalRequest{{ID: "approval-1", Tool: "exec_shell"}}
		}, "permission"},
		{"folded approval", func(c *conv) {
			c.foldedApprovals = map[string]ApprovalRequest{"approval-2": {ID: "approval-2", Tool: "exec_shell"}}
		}, "permission"},
		{"action needed", func(c *conv) { c.actionNeeded = actionNeededText }, "permission"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !c.do(func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				c.turn = false
				c.cmpActive = false
				c.hidden = false
				c.holding = false
				c.holdingShell = false
				c.approvals = nil
				c.foldedApprovals = nil
				c.actionNeeded = ""
				tc.mutate(c)
			}) {
				t.Fatal("child conversation loop ended")
			}
			p := railPreviewOK(t, h.runner, root.ID)
			node, ok := railNodeByID(p.Affected, child.ID)
			if !ok || node.State != tc.want {
				t.Fatalf("preview node = %+v ok=%v, want state %q", node, ok, tc.want)
			}
		})
	}
}

func TestRailCascadePreviewLiveLabelPrecedence(t *testing.T) {
	newHarness := func(t *testing.T, cached map[string]string) (*leadHarness, *atomic.Int32) {
		t.Helper()
		var lookups atomic.Int32
		h, _ := newRailCascadeHarness(t, func(o *Options) {
			o.CachedSessionLabel = func(id string) string { return cached[id] }
			o.SessionAddressContext = func(_, root, _ string) (string, string, string) {
				lookups.Add(1)
				return "sentinel-repo", "sentinel-branch", "sentinel-label:" + root
			}
		})
		return h, &lookups
	}
	assertNoSessionLookup := func(t *testing.T, lookups *atomic.Int32, before int32, what string) {
		t.Helper()
		if delta := lookups.Load() - before; delta != 0 {
			t.Fatalf("%s invoked SessionAddressContext %d times, want 0", what, delta)
		}
	}

	t.Run("target", func(t *testing.T) {
		cached := map[string]string{}
		h, lookups := newHarness(t, cached)
		lead := h.lead(BackendClaude, LeadOptions{Label: "root-label"})
		if err := h.runner.conv(lead.ID).update(func(rec *Record) { rec.Label = "root-label" }); err != nil {
			t.Fatalf("set lead Record.Label: %v", err)
		}
		cached[lead.ID] = "cached-root-label"
		before := lookups.Load()
		p := railPreviewOK(t, h.runner, lead.ID)
		if p.Target.Label != "cached-root-label" {
			t.Fatalf("target label = %q, want cached full label over Record.Label %q", p.Target.Label, "root-label")
		}
		assertNoSessionLookup(t, lookups, before, "target preview")
	})

	t.Run("affected child", func(t *testing.T) {
		cached := map[string]string{}
		h, lookups := newHarness(t, cached)
		root := railSpawnRoot(t, h)
		child := railSpawnChild(t, h, root.ID, "child-label")
		cached[child.ID] = "cached-child-label"
		before := lookups.Load()
		p := railPreviewOK(t, h.runner, root.ID)
		childNode, ok := railNodeByID(p.Affected, child.ID)
		if !ok || childNode.Label != "cached-child-label" {
			t.Fatalf("child node = %+v ok=%v, want cached full label over Record.Label %q", childNode, ok, "child-label")
		}
		assertNoSessionLookup(t, lookups, before, "affected preview")
	})

	t.Run("parked child", func(t *testing.T) {
		cached := map[string]string{}
		h, lookups := newHarness(t, cached)
		root := railSpawnRoot(t, h)
		const parkedID = "parked-label-child"
		h.runner.loadParked(railParkedRec(h, parkedID, &ParentRef{Kind: ParentConversation, ReplyID: root.ID}, "parked-record-label"))
		cached[parkedID] = "cached-parked-label"
		before := lookups.Load()
		p := railPreviewOK(t, h.runner, root.ID)
		node, ok := railNodeByID(p.Affected, parkedID)
		if !ok || node.Label != "cached-parked-label" {
			t.Fatalf("parked node = %+v ok=%v, want cached full label over Record.Label %q", node, ok, "parked-record-label")
		}
		assertNoSessionLookup(t, lookups, before, "parked preview")
	})

	t.Run("excluded nodes", func(t *testing.T) {
		cached := map[string]string{}
		h, lookups := newHarness(t, cached)
		root := railSpawnRoot(t, h)
		excluded := railParkedRec(h, "excluded-parked", &ParentRef{Kind: ParentLead, ReplyID: root.ID}, "excluded-record-label")
		excluded.Profile = "chat"
		h.runner.loadParked(excluded)
		closed := railClosedRec(h, "excluded-closed", &ParentRef{Kind: ParentConversation, ReplyID: root.ID}, "closed-record-label", time.Now().Add(-time.Hour))
		h.runner.loadClosed(closed)
		cached["excluded-parked"] = "cached-excluded-parked"
		cached["excluded-closed"] = "cached-excluded-closed"
		before := lookups.Load()
		p := railPreviewOK(t, h.runner, root.ID)
		parkedNode, ok := railNodeByID(p.Excluded, "excluded-parked")
		if !ok || parkedNode.Label != "cached-excluded-parked" {
			t.Fatalf("excluded parked node = %+v ok=%v, want cached label", parkedNode, ok)
		}
		closedNode, ok := railNodeByID(p.Excluded, "excluded-closed")
		if !ok || closedNode.Label != "cached-excluded-closed" {
			t.Fatalf("excluded closed node = %+v ok=%v, want cached label", closedNode, ok)
		}
		assertNoSessionLookup(t, lookups, before, "excluded preview")
	})

	t.Run("nil cached label falls back", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, func(o *Options) {
			o.CachedSessionLabel = nil
			o.SessionAddressContext = func(_, root, label string) (string, string, string) {
				return "sentinel-repo", "sentinel-branch", "sentinel-label:" + label
			}
		})
		lead := h.lead(BackendClaude, LeadOptions{Label: "record-lead"})
		if err := h.runner.conv(lead.ID).update(func(rec *Record) { rec.Label = "record-lead" }); err != nil {
			t.Fatalf("set lead Record.Label: %v", err)
		}
		p := railPreviewOK(t, h.runner, lead.ID)
		if p.Target.Label != "record-lead" {
			t.Fatalf("target label = %q, want legacy Record.Label fallback", p.Target.Label)
		}
		if err := h.runner.conv(lead.ID).update(func(rec *Record) { rec.Label = "" }); err != nil {
			t.Fatalf("clear lead Record.Label: %v", err)
		}
		h.runner.leadLabelMu.Lock()
		created := h.runner.createdLeadLabels[lead.ID]
		h.runner.leadLabelMu.Unlock()
		p = railPreviewOK(t, h.runner, lead.ID)
		if created == "" || p.Target.Label != created {
			t.Fatalf("target label = %q, want created label %q", p.Target.Label, created)
		}
		h.runner.leadLabelMu.Lock()
		delete(h.runner.createdLeadLabels, lead.ID)
		h.runner.leadLabelMu.Unlock()
		p = railPreviewOK(t, h.runner, lead.ID)
		if p.Target.Label != lead.ID {
			t.Fatalf("target label = %q, want reply-ID fallback %q", p.Target.Label, lead.ID)
		}
	})
}

func TestRailCascadePreviewDescendantEligibility(t *testing.T) {
	cases := []struct {
		name       string
		namespace  string
		parentKind string
		backend    string
		profile    string
		descendant bool
	}{
		{"conversation parent", "conv-child", ParentConversation, BackendCodex, "chat", true},
		{"lead parent pi backend", "pi-child", ParentLead, BackendPi, "chat", true},
		{"lead parent worker profile", "worker-child", ParentLead, BackendClaude, AgentWorkerProfile(BackendClaude), true},
		{"lead parent plain claude", "plain-child", ParentLead, BackendClaude, "chat", false},
		{"lead parent plain codex", "codex-child", ParentLead, BackendCodex, "chat", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newRailCascadeHarness(t, nil)
			root := railSpawnRoot(t, h)
			rec := railParkedRec(h, tc.namespace, &ParentRef{Kind: tc.parentKind, ReplyID: root.ID}, tc.namespace)
			rec.Backend = tc.backend
			rec.Profile = tc.profile
			h.runner.loadParked(rec)
			p := railPreviewOK(t, h.runner, root.ID)
			_, inAffected := railNodeByID(p.Affected, tc.namespace)
			_, inExcluded := railNodeByID(p.Excluded, tc.namespace)
			if tc.descendant != inAffected || tc.descendant == inExcluded {
				t.Fatalf("affected=%v excluded=%v, want descendant=%v (affected=%+v excluded=%+v)", inAffected, inExcluded, tc.descendant, p.Affected, p.Excluded)
			}
		})
	}
	if descendsFrom(&ParentRef{Kind: "other", ReplyID: "parent"}, BackendPi, AgentWorkerProfile(BackendPi)) {
		t.Fatal("unknown parent kind must not descend")
	}
}

func TestRailCascadeIncompletePreviewNeverIssuesToken(t *testing.T) {
	t.Run("closed target", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		railWaitClose(t, h.runner, root.ID)
		p := railDecodePreview(t, railPreviewReq(h.runner, localBrowser, root.ID, nil), "closed preview")
		if p.Complete || p.Token != "" {
			t.Fatalf("closed target preview = %+v, want complete=false and no token", p)
		}
		if p.Affected == nil || p.Excluded == nil {
			t.Fatal("incomplete preview returned nil arrays")
		}
	})
	t.Run("missing ownership detail", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		h.runner.mu.Lock()
		h.runner.indexChildEdgeLocked(&ParentRef{Kind: ParentConversation, ReplyID: root.ID}, "ghost-node")
		h.runner.mu.Unlock()
		p := railDecodePreview(t, railPreviewReq(h.runner, localBrowser, root.ID, nil), "missing detail preview")
		if p.Complete || p.Token != "" {
			t.Fatalf("missing detail preview issued a token: %+v", p)
		}
		ghost, ok := railNodeByID(p.Excluded, "ghost-node")
		if !ok || ghost.State != "unknown" {
			t.Fatalf("missing detail excluded = %+v ok=%v", ghost, ok)
		}
		h.runner.closePlans.mu.Lock()
		entries := len(h.runner.closePlans.entries)
		h.runner.closePlans.mu.Unlock()
		if entries != 0 {
			t.Fatalf("incomplete preview stored %d plans", entries)
		}
	})
}

func TestRailCascadeAuthTrustAndCallerIsolation(t *testing.T) {
	var local, own bool
	h, _ := newRailCascadeHarness(t, func(o *Options) {
		o.Trusted = func(*http.Request) (bool, bool) { return local, own }
	})
	lead := h.lead(BackendClaude, LeadOptions{}).ID

	local, own = false, true
	if r := railPreviewReq(h.runner, localBrowser, lead, nil); r.status != http.StatusNotFound {
		t.Fatalf("remote preview = %d %s, want 404", r.status, r.body)
	}
	if r := railOutcomeReq(h.runner, localBrowser, lead, railPlanHeader("token")); r.status != http.StatusNotFound {
		t.Fatalf("remote outcome = %d %s, want 404", r.status, r.body)
	}
	if r := railCloseReq(h.runner, localBrowser, lead, railPlanHeader("token")); r.status != http.StatusNotFound {
		t.Fatalf("remote plan close = %d %s, want 404", r.status, r.body)
	}
	local, own = true, false
	if r := railPreviewReq(h.runner, localBrowser, lead, nil); r.status != http.StatusForbidden {
		t.Fatalf("untrusted-origin preview = %d %s, want 403", r.status, r.body)
	}
	if r := railOutcomeReq(h.runner, localBrowser, lead, railPlanHeader("token")); r.status != http.StatusForbidden {
		t.Fatalf("untrusted-origin outcome = %d %s, want 403", r.status, r.body)
	}
	if r := railCloseReq(h.runner, localBrowser, lead, railPlanHeader("token")); r.status != http.StatusForbidden {
		t.Fatalf("untrusted-origin plan close = %d %s, want 403", r.status, r.body)
	}
	if h.runner.conv(lead) == nil || railState(t, h.runner, lead).Status == StatusClosed {
		t.Fatal("refused requests changed the lead")
	}

	// The plan is bound to the authenticated caller identity components.
	local, own = true, true
	callerHeader := http.Header{"Cookie": []string{"rail=one"}, "Authorization": []string{"Bearer caller-one"}}
	p := railDecodePreview(t, railDo(h.runner, localBrowser, http.MethodPost, RoutePrefix+"/"+lead+"/close-preview?caller=q1", map[string]any{}, callerHeader), "bound preview")
	if !p.Complete || p.Token == "" {
		t.Fatalf("bound preview = %+v", p)
	}
	for name, hdr := range map[string]http.Header{
		"cookie":  {"Cookie": []string{"rail=two"}, "Authorization": []string{"Bearer caller-one"}},
		"auth":    {"Cookie": []string{"rail=one"}, "Authorization": []string{"Bearer caller-two"}},
		"no-auth": {"Cookie": []string{"rail=one"}},
	} {
		merged := http.Header{"X-WS-Close-Plan": []string{p.Token}}
		for k, vals := range hdr {
			merged[k] = vals
		}
		if r := railOutcomeReq(h.runner, localBrowser, lead, merged); r.status != http.StatusForbidden {
			t.Fatalf("%s outcome = %d %s, want 403", name, r.status, r.body)
		}
		mergedClose := http.Header{"X-WS-Close-Plan": []string{p.Token}}
		for k, vals := range hdr {
			mergedClose[k] = vals
		}
		if r := railCloseReq(h.runner, localBrowser, lead, mergedClose); r.status != http.StatusForbidden {
			t.Fatalf("%s close = %d %s, want 403", name, r.status, r.body)
		}
	}
	// Query changes are caller changes too.
	queryMismatch := http.Header{"Cookie": []string{"rail=one"}, "Authorization": []string{"Bearer caller-one"}}
	queryMismatch.Set("X-WS-Close-Plan", p.Token)
	if r := railDo(h.runner, localBrowser, http.MethodPost, RoutePrefix+"/"+lead+"/close?caller=q2", map[string]any{}, queryMismatch); r.status != http.StatusForbidden {
		t.Fatalf("query-mismatch close = %d %s, want 403", r.status, r.body)
	}
	if railState(t, h.runner, lead).Status == StatusClosed {
		t.Fatal("wrong-caller attempts closed the lead")
	}

	// Malformed plan headers are rejected before lookup.
	for name, hdr := range map[string]http.Header{
		"duplicate": {"X-WS-Close-Plan": []string{p.Token, p.Token}},
		"comma":     {"X-WS-Close-Plan": []string{p.Token + "," + p.Token}},
		"blank":     {"X-WS-Close-Plan": []string{"  "}},
	} {
		if r := railCloseReq(h.runner, localBrowser, lead, hdr); r.status != http.StatusBadRequest {
			t.Fatalf("%s close header = %d %s, want 400", name, r.status, r.body)
		}
		if r := railOutcomeReq(h.runner, localBrowser, lead, hdr); r.status != http.StatusBadRequest {
			t.Fatalf("%s outcome header = %d %s, want 400", name, r.status, r.body)
		}
	}
	if r := railOutcomeReq(h.runner, localBrowser, lead, nil); r.status != http.StatusBadRequest {
		t.Fatalf("outcome without header = %d %s, want 400", r.status, r.body)
	}

	// Original caller still owns the unconsumed token and can close.
	okHeader := http.Header{"X-WS-Close-Plan": []string{p.Token}, "Cookie": []string{"rail=one"}, "Authorization": []string{"Bearer caller-one"}}
	if r := railDo(h.runner, localBrowser, http.MethodPost, RoutePrefix+"/"+lead+"/close?caller=q1", map[string]any{}, okHeader); r.status != http.StatusOK {
		t.Fatalf("original caller close = %d %s, want 200", r.status, r.body)
	}
}

func TestRailCascadeSingleUseStaleAndNoWrites(t *testing.T) {
	t.Run("single use", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		p := railPreviewOK(t, h.runner, root.ID)
		if r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status != http.StatusOK {
			t.Fatalf("first close = %d %s", r.status, r.body)
		}
		if r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status != http.StatusConflict {
			t.Fatalf("second close = %d %s, want 409", r.status, r.body)
		}
		o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "single-use outcome")
		if !slices.Equal(o.Closed, []string{root.ID}) || len(o.Failed) != 0 || len(o.Unattempted) != 0 || o.PreCascadeFailure || o.Stale {
			t.Fatalf("single-use outcome = %+v", o)
		}
	})

	t.Run("changed eligibility", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		child := railSpawnChild(t, h, root.ID, "child")
		p := railPreviewOK(t, h.runner, root.ID)
		railWaitClose(t, h.runner, child.ID)
		if r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status != http.StatusConflict {
			t.Fatalf("stale close = %d %s, want 409", r.status, r.body)
		}
		if railState(t, h.runner, root.ID).Status == StatusClosed {
			t.Fatal("stale close closed the target")
		}
		o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "changed eligibility outcome")
		if !o.Stale || o.PreCascadeFailure || len(o.Closed) != 0 || len(o.Failed) != 0 {
			t.Fatalf("stale outcome = %+v", o)
		}
		if !slices.Equal(o.Unattempted, []string{child.ID, root.ID}) {
			t.Fatalf("stale unattempted = %v", o.Unattempted)
		}
	})

	t.Run("ParentLead edge changed in place", func(t *testing.T) {
		t.Run("live profile", func(t *testing.T) {
			h, _ := newRailCascadeHarness(t, nil)
			root := railSpawnRoot(t, h)
			child, err := h.runner.Spawn(SpawnSpec{
				Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite,
				delegatedAuthority: true, Root: h.root, Prompt: "work", Label: "live-edge-child", Tier: "small",
				Parent: &ParentRef{Kind: ParentLead, ReplyID: root.ID},
			})
			if err != nil {
				t.Fatalf("spawn ParentLead child: %v", err)
			}
			h.holder(child.ID)
			p := railPreviewOK(t, h.runner, root.ID)
			if !slices.Contains(railIDs(p.Affected), child.ID) {
				t.Fatalf("live ParentLead worker edge missing from affected: %v", railIDs(p.Affected))
			}
			c := h.runner.conv(child.ID)
			if c == nil || !c.do(func() {
				c.mu.Lock()
				c.rec.Profile = "chat"
				c.mu.Unlock()
			}) {
				t.Fatal("could not change live edge profile in place")
			}
			if r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status != http.StatusConflict {
				t.Fatalf("changed live edge close = %d %s, want 409", r.status, r.body)
			}
			if railState(t, h.runner, root.ID).Status == StatusClosed || railState(t, h.runner, child.ID).Status == StatusClosed {
				t.Fatal("stale live edge close wrote to the tree")
			}
			o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "live edge outcome")
			if !o.Stale || o.PreCascadeFailure || len(o.Closed) != 0 || len(o.Failed) != 0 {
				t.Fatalf("live edge stale outcome = %+v", o)
			}
			if !slices.Equal(o.Unattempted, []string{child.ID, root.ID}) {
				t.Fatalf("live edge unattempted = %v", o.Unattempted)
			}
		})

		t.Run("parked backend", func(t *testing.T) {
			h, _ := newRailCascadeHarness(t, nil)
			root := railSpawnRoot(t, h)
			childID := "parked-edge-child"
			h.runner.loadParked(railParkedRec(h, childID, &ParentRef{Kind: ParentLead, ReplyID: root.ID}, "parked-edge-child"))
			p := railPreviewOK(t, h.runner, root.ID)
			if !slices.Contains(railIDs(p.Affected), childID) {
				t.Fatalf("parked ParentLead worker edge missing from affected: %v", railIDs(p.Affected))
			}
			h.runner.mu.Lock()
			rec, ok := h.runner.closed[childID]
			if !ok {
				h.runner.mu.Unlock()
				t.Fatalf("parked edge record %s missing", childID)
			}
			rec.Backend = BackendCodex
			h.runner.closed[childID] = rec
			h.runner.mu.Unlock()
			if r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status != http.StatusConflict {
				t.Fatalf("changed parked edge close = %d %s, want 409", r.status, r.body)
			}
			if railState(t, h.runner, root.ID).Status == StatusClosed {
				t.Fatal("stale parked edge close closed the target")
			}
			if state := railState(t, h.runner, childID); state.Status == StatusClosed || state.ClosedAt != "" {
				t.Fatalf("stale parked edge close wrote to child: %+v", state)
			}
			if h.runner.resident(childID) != nil || !h.runner.isParked(childID) {
				t.Fatal("stale parked edge close unparked the child")
			}
			o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "parked edge outcome")
			if !o.Stale || o.PreCascadeFailure || len(o.Closed) != 0 || len(o.Failed) != 0 {
				t.Fatalf("parked edge stale outcome = %+v", o)
			}
			if !slices.Equal(o.Unattempted, []string{childID, root.ID}) {
				t.Fatalf("parked edge unattempted = %v", o.Unattempted)
			}
		})
	})

	t.Run("added node", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		child := railSpawnChild(t, h, root.ID, "child")
		p := railPreviewOK(t, h.runner, root.ID)
		h.runner.loadParked(railParkedRec(h, "added-node", &ParentRef{Kind: ParentConversation, ReplyID: root.ID}, "added"))
		if r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status != http.StatusConflict {
			t.Fatalf("added-node close = %d %s, want 409", r.status, r.body)
		}
		if railState(t, h.runner, root.ID).Status == StatusClosed || railState(t, h.runner, child.ID).Status == StatusClosed {
			t.Fatal("stale close wrote to the existing tree")
		}
		if h.runner.resident("added-node") != nil || !h.runner.isParked("added-node") {
			t.Fatal("stale close unparked the added node")
		}
		o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "added node outcome")
		if !o.Stale {
			t.Fatalf("added-node outcome = %+v", o)
		}
	})

	t.Run("changed incarnation", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		p := railPreviewOK(t, h.runner, root.ID)
		h.runner.mu.Lock()
		h.runner.convGen[root.ID]++
		h.runner.mu.Unlock()
		if r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status != http.StatusConflict {
			t.Fatalf("changed incarnation close = %d %s, want 409", r.status, r.body)
		}
		if railState(t, h.runner, root.ID).Status == StatusClosed {
			t.Fatal("stale close closed the target")
		}
		o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "changed incarnation outcome")
		if !o.Stale || o.PreCascadeFailure {
			t.Fatalf("changed incarnation outcome = %+v", o)
		}
	})
}

func TestRailCascadeParkedColdClosedOwnership(t *testing.T) {
	h, _ := newRailCascadeHarness(t, func(o *Options) {
		o.closedColdCap = 1
		o.closedWarmWindow = time.Hour
	})
	var snapshotReads int
	h.runner.opts.closedSnapshotRead = func(string) { snapshotReads++ }

	root := railSpawnRoot(t, h)
	liveChild := railSpawnChild(t, h, root.ID, "live-child")
	liveGrand := railSpawnChild(t, h, liveChild.ID, "live-grand")

	parent := &ParentRef{Kind: ParentConversation, ReplyID: root.ID}
	h.runner.loadParked(railParkedRec(h, "b-parked", parent, "parked-child"))
	old := time.Now().Add(-72 * time.Hour)
	coldRec := railClosedRec(h, "c-closed", parent, "closed-child", old)
	h.runner.mu.Lock()
	h.runner.storeClosedLocked(coldRec, closedState(coldRec))
	h.runner.indexChildLocked(coldRec)
	filler := railClosedRec(h, "filler-cold", nil, "filler", old)
	h.runner.storeClosedLocked(filler, closedState(filler))
	h.runner.mu.Unlock()
	h.runner.mu.Lock()
	_, stillResident := h.runner.closed["c-closed"]
	_, stillIndexed := h.runner.closedIndex["c-closed"]
	h.runner.mu.Unlock()
	if stillResident || !stillIndexed {
		t.Fatalf("c-closed resident=%v indexed=%v, want cold evicted summary retained", stillResident, stillIndexed)
	}
	h.runner.loadParked(railParkedRec(h, "c-open-below", &ParentRef{Kind: ParentConversation, ReplyID: "c-closed"}, "open-under-closed"))
	dExcluded := railParkedRec(h, "d-excluded", &ParentRef{Kind: ParentLead, ReplyID: root.ID}, "excluded")
	dExcluded.Profile = "chat"
	h.runner.loadParked(dExcluded)

	readsBefore := snapshotReads
	p := railPreviewOK(t, h.runner, root.ID)
	if snapshotReads != readsBefore {
		t.Fatalf("preview read %d cold snapshots, want 0", snapshotReads-readsBefore)
	}
	affected := railIDs(p.Affected)
	if !slices.Contains(affected, liveGrand.ID) || !slices.Contains(affected, liveChild.ID) || !slices.Contains(affected, "b-parked") {
		t.Fatalf("affected = %v, want live tree and parked child", affected)
	}
	if slices.Contains(affected, "c-closed") || slices.Contains(affected, "c-open-below") || slices.Contains(affected, "d-excluded") {
		t.Fatalf("excluded nodes leaked into affected: %v", affected)
	}
	if slices.Index(affected, liveGrand.ID) > slices.Index(affected, liveChild.ID) {
		t.Fatalf("affected not deepest-first: %v", affected)
	}
	coldNode, ok := railNodeByID(p.Excluded, "c-closed")
	if !ok || coldNode.State != StatusClosed {
		t.Fatalf("cold closed excluded = %+v ok=%v", coldNode, ok)
	}
	openBelow, ok := railNodeByID(p.Excluded, "c-open-below")
	if !ok || openBelow.State == "" || slices.Contains(affected, "c-open-below") {
		t.Fatalf("open node under excluded ancestor = %+v ok=%v affected=%v", openBelow, ok, affected)
	}
	if _, ok := railNodeByID(p.Excluded, "d-excluded"); !ok {
		t.Fatalf("non-descendant excluded missing: %+v", p.Excluded)
	}
	if h.runner.resident("b-parked") != nil || !h.runner.isParked("b-parked") {
		t.Fatal("preview unparked b-parked")
	}
	if h.runner.resident("c-open-below") != nil || !h.runner.isParked("c-open-below") {
		t.Fatal("preview unparked excluded open node")
	}

	r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token))
	if r.status != http.StatusOK {
		t.Fatalf("plan close = %d %s", r.status, r.body)
	}
	o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "owned outcome")
	if len(o.Failed) != 0 || len(o.Unattempted) != 0 || o.PreCascadeFailure || o.Stale {
		t.Fatalf("outcome = %+v", o)
	}
	wantClosed := append(slices.Clone(affected), root.ID)
	if !slices.Equal(o.Closed, wantClosed) {
		t.Fatalf("closed = %v, want %v", o.Closed, wantClosed)
	}
	if railState(t, h.runner, root.ID).Status != StatusClosed || railState(t, h.runner, liveChild.ID).Status != StatusClosed || railState(t, h.runner, "b-parked").Status != StatusClosed {
		t.Fatal("affected nodes remained open")
	}
	// Excluded nodes are not closed by the target's plan. finishClose
	// asynchronously cascades grant revalidation across the subtree, which may
	// rehydrate parked descendants, so assert lifecycle state rather than
	// transient parked residency.
	for _, excludedID := range []string{"c-open-below", "d-excluded"} {
		if st := railState(t, h.runner, excludedID); st.Status == StatusClosed || st.ClosedAt != "" {
			t.Fatalf("plan close closed excluded node %s: %+v", excludedID, st)
		}
	}
}

func TestRailCascadeOwnedMini(t *testing.T) {
	f := newMiniFixture(t)
	f.r.SetMiniManager(f.manager)
	lead := f.lead(t, BackendClaude)
	mini := f.ensure(t, lead)

	p := railPreviewOK(t, f.r, lead)
	if p.Target.ID != lead || slices.Contains(railIDs(p.Affected), lead) {
		t.Fatalf("mini preview target = %+v affected=%v", p.Target, railIDs(p.Affected))
	}
	if len(p.Affected) != 1 || p.Affected[0].ID != mini.MiniReplyID {
		t.Fatalf("mini preview affected = %+v, want owned mini %s", p.Affected, mini.MiniReplyID)
	}
	if miniRecord(t, f.r, lead).ClosedAt != "" || miniRecord(t, f.r, mini.MiniReplyID).ClosedAt != "" {
		t.Fatal("preview closed a mini or owner")
	}
	if _, err := f.manager.Ensure(context.Background(), lead); err != nil {
		t.Fatalf("preview disturbed mini admission: %v", err)
	}

	if r := railCloseReq(f.r, localBrowser, lead, railPlanHeader(p.Token)); r.status != http.StatusOK {
		t.Fatalf("mini plan close = %d %s", r.status, r.body)
	}
	o := railDecodeOutcome(t, railOutcomeReq(f.r, localBrowser, lead, railPlanHeader(p.Token)), "mini outcome")
	want := []string{mini.MiniReplyID, lead}
	if !slices.Equal(o.Closed, want) || len(o.Failed) != 0 || len(o.Unattempted) != 0 || o.PreCascadeFailure || o.Stale {
		t.Fatalf("mini outcome = %+v, want closed %v", o, want)
	}
	if miniRecord(t, f.r, lead).ClosedAt == "" || miniRecord(t, f.r, mini.MiniReplyID).ClosedAt == "" {
		t.Fatal("mini or owner remained open")
	}
	snap, err := f.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.MiniAssistants[lead]; ok {
		t.Fatal("close retained the mini mapping")
	}
}

func TestRailCascadeOwnedMiniStaleNoWrites(t *testing.T) {
	f := newMiniFixture(t)
	f.r.SetMiniManager(f.manager)
	lead := f.lead(t, BackendClaude)
	mini := f.ensure(t, lead)
	p := railPreviewOK(t, f.r, lead)
	if len(p.Affected) != 1 || p.Affected[0].ID != mini.MiniReplyID {
		t.Fatalf("mini preview affected = %+v, want %s", p.Affected, mini.MiniReplyID)
	}
	railWaitClose(t, f.r, mini.MiniReplyID)
	closedMini := miniRecord(t, f.r, mini.MiniReplyID).ClosedAt
	if closedMini == "" {
		t.Fatal("mini closed outside the plan stayed open")
	}
	if r := railCloseReq(f.r, localBrowser, lead, railPlanHeader(p.Token)); r.status != http.StatusConflict {
		t.Fatalf("stale mini close = %d %s, want 409", r.status, r.body)
	}
	if st := miniRecord(t, f.r, lead); st.ClosedAt != "" {
		t.Fatalf("stale mini close wrote to owner: %+v", st)
	}
	if st := miniRecord(t, f.r, mini.MiniReplyID); st.ClosedAt != closedMini {
		t.Fatalf("stale mini close changed closed mini: %+v", st)
	}
	snap, err := f.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	mapping, ok := snap.MiniAssistants[lead]
	if !ok || mapping.MiniReplyID != mini.MiniReplyID {
		t.Fatalf("stale mini close changed mapping: %+v ok=%v", mapping, ok)
	}
	e := f.manager.entry(lead)
	e.mu.Lock()
	closing := e.closing
	e.mu.Unlock()
	if closing != 0 {
		t.Fatalf("stale mini close left %d ownership fences", closing)
	}
	o := railDecodeOutcome(t, railOutcomeReq(f.r, localBrowser, lead, railPlanHeader(p.Token)), "stale mini outcome")
	if !o.Stale || o.PreCascadeFailure || len(o.Closed) != 0 || len(o.Failed) != 0 {
		t.Fatalf("stale mini outcome = %+v", o)
	}
	if !slices.Equal(o.Unattempted, []string{mini.MiniReplyID, lead}) {
		t.Fatalf("stale mini unattempted = %v", o.Unattempted)
	}
}

func TestRailCascadeOutcomeAttribution(t *testing.T) {
	t.Run("fatal exec stop", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		child := railSpawnChild(t, h, root.ID, "child")
		jobs := newFakeExecJobs()
		jobs.stopErr = map[string]error{child.ID: errors.New("job did not go")}
		h.runner.BindExecJobs(jobs)
		jobs.set(child.ID, 1)
		h.runner.ExecJobsChanged()
		p := railPreviewOK(t, h.runner, root.ID)
		r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token))
		if r.status < 400 || !strings.HasPrefix(r.header.Get("Content-Type"), "text/plain") || !strings.Contains(r.body, "did not stop") {
			t.Fatalf("fatal exec close = %d %q %q", r.status, r.header.Get("Content-Type"), r.body)
		}
		o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "fatal exec outcome")
		if !slices.Equal(o.Failed, []string{child.ID}) || len(o.Closed) != 0 || !slices.Equal(o.Unattempted, []string{root.ID}) || o.PreCascadeFailure || o.Stale {
			t.Fatalf("fatal exec outcome = %+v", o)
		}
		if railState(t, h.runner, root.ID).Status == StatusClosed || railState(t, h.runner, child.ID).Status == StatusClosed {
			t.Fatal("fatal exec failure closed a node")
		}
		if got := jobs.log(); !slices.Contains(got, "stop "+child.ID) || slices.Contains(got, "stop "+root.ID) {
			t.Fatalf("exec stops = %v, want only child stop", got)
		}
	})

	t.Run("fatal holder stop", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		child := railSpawnChild(t, h, root.ID, "child")
		c := h.runner.conv(child.ID)
		c.do(func() {
			c.proc = nil
			c.workerRetiring = true
			c.lastErr = "holder busy"
		})
		p := railPreviewOK(t, h.runner, root.ID)
		r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token))
		if r.status < 400 || !strings.HasPrefix(r.header.Get("Content-Type"), "text/plain") {
			t.Fatalf("fatal holder close = %d %q %s", r.status, r.header.Get("Content-Type"), r.body)
		}
		o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "fatal holder outcome")
		if !slices.Equal(o.Failed, []string{child.ID}) || len(o.Closed) != 0 || !slices.Equal(o.Unattempted, []string{root.ID}) || o.PreCascadeFailure || o.Stale {
			t.Fatalf("fatal holder outcome = %+v", o)
		}
		if railState(t, h.runner, root.ID).Status == StatusClosed || railState(t, h.runner, child.ID).Status == StatusClosed {
			t.Fatal("fatal holder failure closed a node")
		}
	})

	t.Run("nonfatal descendant failure continues", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		child := railSpawnChild(t, h, root.ID, "child")
		h.runner.conv(child.ID).boardRoute.Store(&boardRoute{})
		t.Cleanup(func() {
			if c := h.runner.conv(child.ID); c != nil {
				c.boardRoute.Store(nil)
			}
		})
		p := railPreviewOK(t, h.runner, root.ID)
		r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token))
		if r.status != http.StatusOK {
			t.Fatalf("nonfatal close = %d %s", r.status, r.body)
		}
		o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "nonfatal outcome")
		if !slices.Equal(o.Closed, []string{root.ID}) || !slices.Equal(o.Failed, []string{child.ID}) || len(o.Unattempted) != 0 || o.PreCascadeFailure || o.Stale {
			t.Fatalf("nonfatal outcome = %+v", o)
		}
		if railState(t, h.runner, root.ID).Status != StatusClosed || railState(t, h.runner, child.ID).Status == StatusClosed {
			t.Fatalf("nonfatal states: root=%s child=%s", railState(t, h.runner, root.ID).Status, railState(t, h.runner, child.ID).Status)
		}
	})

	t.Run("pre-cascade failure", func(t *testing.T) {
		f := newMiniFixture(t)
		f.r.SetMiniManager(f.manager)
		lead := f.lead(t, BackendClaude)
		mini := f.ensure(t, lead)
		p := railPreviewOK(t, f.r, lead)
		f.manager.mu.Lock()
		saved := f.manager.store
		f.manager.store = nil
		f.manager.mu.Unlock()
		t.Cleanup(func() {
			f.manager.mu.Lock()
			f.manager.store = saved
			f.manager.mu.Unlock()
		})
		r := railCloseReq(f.r, localBrowser, lead, railPlanHeader(p.Token))
		if r.status < 400 || !strings.HasPrefix(r.header.Get("Content-Type"), "text/plain") {
			t.Fatalf("pre-cascade close = %d %q %s", r.status, r.header.Get("Content-Type"), r.body)
		}
		if st := miniRecord(t, f.r, lead); st.ClosedAt != "" {
			t.Fatalf("pre-cascade failure closed the target: %+v", st)
		}
		if st := miniRecord(t, f.r, mini.MiniReplyID); st.ClosedAt != "" {
			t.Fatalf("pre-cascade failure closed the mini: %+v", st)
		}
		wantUnattempted := []string{mini.MiniReplyID, lead}
		o := railDecodeOutcome(t, railOutcomeReq(f.r, localBrowser, lead, railPlanHeader(p.Token)), "pre-cascade outcome")
		if !o.PreCascadeFailure || o.Stale || len(o.Closed) != 0 || len(o.Failed) != 0 || !slices.Equal(o.Unattempted, wantUnattempted) {
			t.Fatalf("pre-cascade outcome = %+v, want unattempted %v", o, wantUnattempted)
		}
		snap, err := saved.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		mapping, ok := snap.MiniAssistants[lead]
		if !ok || mapping.MiniReplyID != mini.MiniReplyID {
			t.Fatalf("pre-cascade failure changed mapping: %+v ok=%v", mapping, ok)
		}
	})
}

func TestRailCascadeOutcomeUnavailableBeforeAndDuringClose(t *testing.T) {
	t.Run("before submission", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		p := railPreviewOK(t, h.runner, root.ID)
		if r := railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status == http.StatusOK {
			t.Fatalf("outcome before submission = %d %s, want non-200", r.status, r.body)
		}
	})

	t.Run("during in-flight close", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		p := railPreviewOK(t, h.runner, root.ID)
		entered, release := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
		var enterOnce sync.Once
		h.runner.opts.beforeOwnerCloseCascade = func(id string) {
			if id == root.ID {
				enterOnce.Do(func() { close(entered) })
				<-release
			}
		}
		var done railReply
		closed := make(chan struct{})
		go func() {
			done = railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token))
			close(closed)
		}()
		var joinOnce sync.Once
		join := func() {
			joinOnce.Do(func() {
				wstestutil.WaitSignal(t, "in-flight close complete", closed)
			})
		}
		t.Cleanup(func() {
			releaseFn()
			join()
		})
		wstestutil.WaitSignal(t, "close paused before cascade", entered)
		if r := railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status == http.StatusOK {
			t.Fatalf("outcome during in-flight close = %d %s, want non-200", r.status, r.body)
		}
		releaseFn()
		join()
		if done.status != http.StatusOK {
			t.Fatalf("in-flight close = %d %s", done.status, done.body)
		}
		o := railDecodeOutcome(t, railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)), "post-flight outcome")
		if !slices.Equal(o.Closed, []string{root.ID}) || o.Stale || o.PreCascadeFailure {
			t.Fatalf("post-flight outcome = %+v", o)
		}
	})
}

func TestRailCascadePlanExpiryEvictionTeardown(t *testing.T) {
	t.Run("expiry", func(t *testing.T) {
		clk := newTestClock()
		h, _ := newRailCascadeHarness(t, func(o *Options) { o.Now = clk.Now })
		root := railSpawnRoot(t, h)
		p := railPreviewOK(t, h.runner, root.ID)
		clk.advance(railClosePlanTTL + time.Second)
		if r := railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status < 400 {
			t.Fatalf("expired outcome = %d %s, want non-2xx", r.status, r.body)
		}
		if r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status != http.StatusConflict {
			t.Fatalf("expired close = %d %s, want 409", r.status, r.body)
		}
		if railState(t, h.runner, root.ID).Status == StatusClosed {
			t.Fatal("expired plan closed the target")
		}
		fresh := railPreviewOK(t, h.runner, root.ID)
		if fresh.Token == p.Token {
			t.Fatal("fresh preview reused the expired token")
		}
	})

	t.Run("entry eviction", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		first := railPreviewOK(t, h.runner, root.ID)
		for i := 1; i <= railClosePlanMaxEntries; i++ {
			railPreviewOK(t, h.runner, root.ID)
		}
		if r := railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(first.Token)); r.status < 400 {
			t.Fatalf("evicted outcome = %d %s, want non-2xx", r.status, r.body)
		}
		if r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(first.Token)); r.status != http.StatusConflict {
			t.Fatalf("evicted close = %d %s, want 409", r.status, r.body)
		}
		if railState(t, h.runner, root.ID).Status == StatusClosed {
			t.Fatal("evicted plan closed the target")
		}
	})

	t.Run("unknown outcome is missing detail", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		if r := railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(strings.Repeat("0", 64))); r.status < 400 {
			t.Fatalf("unknown outcome = %d %s, want non-2xx", r.status, r.body)
		}
	})

	t.Run("teardown clears plans", func(t *testing.T) {
		h, _ := newRailCascadeHarness(t, nil)
		root := railSpawnRoot(t, h)
		p := railPreviewOK(t, h.runner, root.ID)
		h.runner.Close()
		if r := railOutcomeReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status < 400 {
			t.Fatalf("post-teardown outcome = %d %s, want non-2xx", r.status, r.body)
		}
		if r := railCloseReq(h.runner, localBrowser, root.ID, railPlanHeader(p.Token)); r.status != http.StatusConflict {
			t.Fatalf("post-teardown close = %d %s, want 409", r.status, r.body)
		}
	})
}

func TestRailCascadeLegacyCloseContract(t *testing.T) {
	h, _ := newRailCascadeHarness(t, nil)
	root := railSpawnRoot(t, h)
	r := railDo(h.runner, localBrowser, http.MethodPost, RoutePrefix+"/"+root.ID+"/close", map[string]any{}, nil)
	if r.status != http.StatusOK {
		t.Fatalf("legacy close = %d %s", r.status, r.body)
	}
	railAssertJSONNoStore(t, r, "legacy close success")
	if st := decodeState(t, reply{r.status, r.body}); st.ID != root.ID || st.Status != StatusClosed {
		t.Fatalf("legacy close state = %+v", st)
	}
	h.runner.closePlans.mu.Lock()
	entries := len(h.runner.closePlans.entries)
	h.runner.closePlans.mu.Unlock()
	if entries != 0 {
		t.Fatalf("legacy close stored %d plans", entries)
	}

	missing := railDo(h.runner, localBrowser, http.MethodPost, RoutePrefix+"/missing-legacy/close", map[string]any{}, nil)
	if missing.status != http.StatusNotFound || !strings.HasPrefix(missing.header.Get("Content-Type"), "text/plain") || missing.body != "unknown agent conversation\n" {
		t.Fatalf("legacy unknown failure = %d %q %q", missing.status, missing.header.Get("Content-Type"), missing.body)
	}
}
