package wsagent

import (
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// worker_mcp_recycle_test.go pins the retained-MCP-entry lifecycle at the
// Runner/mcpToken boundary: static-key comparison, staged selection in
// finalizeWorkerMCPSession, admission/credential fail-closed behavior
// while parked, live grants on a reused token, start-time snapshot marks,
// and the shutdown sweep of parked entries (resident and evicted).

type recycleIdentityHolders struct {
	*fakeHolders
	mu  sync.Mutex
	gen string
	ten string
	pid int
	ok  bool
}

func (h *recycleIdentityHolders) ShardHostIdentity(string) (string, string, int, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gen, h.ten, h.pid, h.ok
}

func (h *recycleIdentityHolders) set(gen, ten string, pid int, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gen, h.ten, h.pid, h.ok = gen, ten, pid, ok
}

func newRecycleUnitRunner(t *testing.T) (*Runner, *recycleIdentityHolders, string) {
	t.Helper()
	holders := &recycleIdentityHolders{fakeHolders: newFakeHolders(t)}
	holders.set("gen1", "tenant1", 5001, true)
	dir := t.TempDir()
	r := NewRunner(Options{
		Dir:     dir,
		Holders: holders,
		Backends: map[string]BackendRegistration{
			BackendAgy:   {Lifecycle: builtinLifecycle(BackendAgy)},
			BackendCodex: {Lifecycle: builtinLifecycle(BackendCodex)},
		},
	})
	r.SetEndpoint("http://127.0.0.1:1")
	if r.convs == nil {
		r.convs = map[string]*conv{}
	}
	if r.closed == nil {
		r.closed = map[string]Record{}
	}
	return r, holders, dir
}

func recycleUnitConv(r *Runner, id, backend, dir string, lead, silent bool) *conv {
	parent := &ParentRef{Kind: ParentLead, ReplyID: "lead-1"}
	if lead {
		parent = nil
	}
	c := &conv{
		r: r, id: id, dir: dir, deferRecordPersist: true,
		rec: Record{ReplyID: id, WSKey: id + "-key", Backend: backend, Root: dir, Parent: parent, Lead: lead},
	}
	if silent {
		c.silent = &silentReport{}
	}
	r.convs[id] = c
	return c
}

func recycleEntryOf(r *Runner, token string) *mcpToken {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mcpTokens[token]
}

func recycleTokenOf(r *Runner, id string) *mcpToken {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mcpTokens[r.mcpTokenOf[id]]
}

func recycleClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

type recycleCandidate struct {
	conv    *conv
	session *MCPSession
	entry   *mcpToken
	capTok  string
	env     map[string]string
}

var recycleHarnessEnv = []string{"PATH=/bin", "HOME=/h"}

func recycleBaseEnv() map[string]string {
	return map[string]string{
		EnvAllowedTools:    "tool-a",
		EnvPermissionLevel: string(PermissionWorkdirWrite),
		EnvAgentSessionKey: "w1-key",
		"RECYCLE_FOO":      "1",
	}
}

// recycleMakeCandidate builds one active retained entry the way a launch
// does: capability issued first, attach, file-writes bind, Started,
// resolve (closes connected), then the plain finalize records the tuple.
func recycleMakeCandidate(t *testing.T, r *Runner, c *conv, withCap, bindFW bool) recycleCandidate {
	t.Helper()
	env := recycleBaseEnv()
	capTok := ""
	if withCap {
		capTok, _ = r.issueToken(c.id, "tool-a")
		if capTok == "" {
			t.Fatal("issueToken returned no capability")
		}
		env[EnvPiToken] = capTok
	}
	s := r.attachMCP(c.id, "", env, c.rec.workDir(), 0, c.rec.Backend)
	if s == nil {
		t.Fatal("attachMCP returned nil for the candidate launch")
	}
	if bindFW {
		c.bindMCPFileWrites(s, c.record(), PermissionWorkdirWrite)
	}
	s.Started(recycleHarnessEnv, 5001)
	if _, _, ok := r.ResolveMCPToken(s.Token); !ok {
		t.Fatal("candidate token did not resolve after Started")
	}
	if s.finalizeRecycle == nil {
		t.Fatal("candidate session has no finalizeRecycle (retention launch expected)")
	}
	s.finalizeRecycle("gs-gen1-1", 5001, recycleHarnessEnv)
	entry := recycleEntryOf(r, s.Token)
	if entry == nil {
		t.Fatal("candidate entry missing after attach")
	}
	c.mu.Lock()
	c.rec.MCPToken, c.rec.MCPURL, c.rec.MCPEnv, c.rec.MCPHolder = s.Token, s.URL, env, "gs-gen1-1"
	c.rec.HostPID, c.rec.Capability = 5001, capTok
	c.mu.Unlock()
	return recycleCandidate{conv: c, session: s, entry: entry, capTok: capTok, env: env}
}

// recyclePark parks cand in place and revokes only its capability, the
// clean idle-stop settlement.
func recyclePark(t *testing.T, r *Runner, cand recycleCandidate) {
	t.Helper()
	r.mu.Lock()
	cand.entry.state = mcpAdmitParked
	cand.entry.snapshot = snapshotOf(cand.entry, cand.entry.hello.Env, cand.entry.hello.RouterExplore)
	cand.entry.snapshotOK = true
	r.mu.Unlock()
	if !r.revokeCapabilityForParked(cand.conv.id, cand.entry) {
		t.Fatal("revokeCapabilityForParked refused a clean park")
	}
	if _, _, err := r.tokenHolder(cand.capTok); err == nil && cand.capTok != "" {
		t.Fatal("capability still resolves after the park revoked it")
	}
}

func recycleStageNext(t *testing.T, r *Runner, c *conv, withCap, bindFW bool) (*MCPSession, *mcpToken, string) {
	t.Helper()
	env := recycleBaseEnv()
	env[EnvAgentSessionKey] = c.rec.WSKey
	// Keep the same session key the candidate launch carried.
	env[EnvAgentSessionKey] = "w1-key"
	capTok := ""
	if withCap {
		capTok, _ = r.issueToken(c.id, "tool-a")
		if capTok == "" {
			t.Fatal("issueToken returned no capability for the staged launch")
		}
		env[EnvPiToken] = capTok
	}
	s := r.attachMCP(c.id, "", env, c.rec.workDir(), 0, c.rec.Backend)
	if s == nil {
		t.Fatal("attachMCP returned nil for the staged launch")
	}
	if bindFW {
		c.bindMCPFileWrites(s, c.record(), PermissionWorkdirWrite)
	}
	staged := recycleEntryOf(r, s.Token)
	if staged == nil {
		t.Fatal("staged entry missing after attach")
	}
	return s, staged, capTok
}

func TestWorkerMCPRecycleStaticKeyTable(t *testing.T) {
	t.Parallel()
	baseFW := func() *wsfs.FileWriteSession {
		return &wsfs.FileWriteSession{
			Root: "/root", Cwd: "/w", Authority: wsfs.AuthorityWorkdirWrite,
			Scratch: wsfs.ScratchBinding{CacheRoot: "/cache", RootReplyID: "root", ReplyID: "w1"},
		}
	}
	newBase := func() *mcpToken {
		return &mcpToken{
			url: "http://127.0.0.1:1/mcp/session", harness: BackendAgy, cwd: "/w",
			cutover: "agy-cut", nativeReadsRemoved: true,
			extChatAccess:          []string{"ext-a", "ext-b"},
			convHistoryAccess:      true,
			computerUseAccess:      true,
			dashboardControlAccess: true,
			fileWrites:             baseFW(),
		}
	}
	env1 := map[string]string{"PATH": "/bin", "FOO": "1", EnvPiToken: "cap-1"}
	k1 := snapshotOf(newBase(), env1, true)

	// The rotating capability alone never rotates the static key.
	env2 := map[string]string{"PATH": "/bin", "FOO": "1", EnvPiToken: "cap-2"}
	if !k1.equal(snapshotOf(newBase(), env2, true)) {
		t.Fatal("a changed EnvPiToken rotated the static key")
	}
	// snapshotOf must not mutate the source env maps.
	if env1[EnvPiToken] != "cap-1" || env2[EnvPiToken] != "cap-2" {
		t.Fatal("snapshotOf mutated a source env map")
	}

	rows := []struct {
		name   string
		mutate func(tok *mcpToken)
		env    map[string]string
	}{
		{"url", func(tok *mcpToken) { tok.url = "http://127.0.0.1:2/mcp/session" }, env1},
		{"harness", func(tok *mcpToken) { tok.harness = BackendCodex }, env1},
		{"cwd", func(tok *mcpToken) { tok.cwd = "/other" }, env1},
		{"env value", func(tok *mcpToken) {}, map[string]string{"PATH": "/bin", "FOO": "2", EnvPiToken: "cap-1"}},
		{"env added", func(tok *mcpToken) {}, map[string]string{"PATH": "/bin", "FOO": "1", "NEW": "x", EnvPiToken: "cap-1"}},
		{"env removed", func(tok *mcpToken) {}, map[string]string{"PATH": "/bin", EnvPiToken: "cap-1"}},
		{"cutover", func(tok *mcpToken) { tok.cutover = "" }, env1},
		{"nativeReadsRemoved", func(tok *mcpToken) { tok.nativeReadsRemoved = false }, env1},
		{"extChat content", func(tok *mcpToken) { tok.extChatAccess = []string{"ext-a", "ext-c"} }, env1},
		{"extChat order", func(tok *mcpToken) { tok.extChatAccess = []string{"ext-b", "ext-a"} }, env1},
		{"convHistory", func(tok *mcpToken) { tok.convHistoryAccess = false }, env1},
		{"computerUse", func(tok *mcpToken) { tok.computerUseAccess = false }, env1},
		{"dashboardControl", func(tok *mcpToken) { tok.dashboardControlAccess = false }, env1},
		{"fwRoot", func(tok *mcpToken) { tok.fileWrites.Root = "/other-root" }, env1},
		{"fwCwd", func(tok *mcpToken) { tok.fileWrites.Cwd = "/other-cwd" }, env1},
		{"fwAuthority", func(tok *mcpToken) { tok.fileWrites.Authority = wsfs.Authority("read-only") }, env1},
		{"fwScratch", func(tok *mcpToken) { tok.fileWrites.Scratch.CacheRoot = "/other-cache" }, env1},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			tok := newBase()
			row.mutate(tok)
			if k1.equal(snapshotOf(tok, row.env, true)) {
				t.Fatalf("static key stayed equal after %s changed", row.name)
			}
		})
	}
	// routerExplore is a snapshot input of its own.
	if k1.equal(snapshotOf(newBase(), env1, false)) {
		t.Fatal("static key stayed equal after routerExplore changed")
	}
	// A token with no file writes snapshots the zero file-writes fields.
	bare := newBase()
	bare.fileWrites = nil
	bareKey := snapshotOf(bare, env1, true)
	if bareKey.fwRoot != "" || bareKey.fwAuthority != "" || bareKey.fwScratch.Enabled() {
		t.Fatalf("bare token snapshot carried file-writes fields: %+v", bareKey)
	}
	if k1.equal(bareKey) {
		t.Fatal("static key stayed equal after fileWrites presence changed")
	}

	// EnvPiToken removal and platform key semantics.
	src := map[string]string{EnvPiToken: "cap", "Foo": "1"}
	out := mcpEnvWithoutPiToken(src)
	if _, ok := out[EnvPiToken]; ok || len(src) != 2 {
		t.Fatalf("EnvPiToken drop wrong or source mutated: out=%v src=%v", out, src)
	}
	if runtime.GOOS == "windows" {
		win := mcpEnvWithoutPiToken(map[string]string{"Path": "/p", strings.ToLower(EnvPiToken): "cap", "MiXeD": "v"})
		if win["PATH"] != "/p" || win["MIXED"] != "v" || len(win) != 2 {
			t.Fatalf("windows env fold wrong: %v", win)
		}
	} else {
		plain := mcpEnvWithoutPiToken(map[string]string{"Path": "/p", strings.ToLower(EnvPiToken): "cap"})
		if plain["Path"] != "/p" {
			t.Fatalf("non-windows env keys must stay case-sensitive: %v", plain)
		}
		if _, ok := plain[strings.ToLower(EnvPiToken)]; !ok {
			t.Fatalf("non-windows EnvPiToken drop must be exact-case: %v", plain)
		}
	}
	if got := mcpEnvWithoutPiToken(map[string]string{EnvPiToken: "only"}); got != nil {
		t.Fatalf("env holding only EnvPiToken = %v, want nil", got)
	}
	if got := mcpEnvWithoutPiToken(nil); got != nil {
		t.Fatalf("nil env = %v, want nil", got)
	}
}

func TestWorkerMCPRecycleBackendDefaultsAndBindingGate(t *testing.T) {
	t.Parallel()
	for name, reg := range BuiltinBackendRegistrations() {
		want := name == BackendAgy
		if reg.Lifecycle.RetainIdleShardMCP != want {
			t.Errorf("builtin %s RetainIdleShardMCP = %v, want %v", name, reg.Lifecycle.RetainIdleShardMCP, want)
		}
	}
	if builtinLifecycle(BackendCodex).RetainIdleShardMCP {
		t.Fatal("codex declares idle-shard MCP retention")
	}

	r, _, dir := newRecycleUnitRunner(t)
	cases := []struct {
		name     string
		id       string
		backend  string
		lead     bool
		silent   bool
		wantBind bool
	}{
		{"agy worker", "w-agy", BackendAgy, false, false, true},
		{"agy lead", "l-agy", BackendAgy, true, false, false},
		{"agy silent worker", "s-agy", BackendAgy, false, true, false},
		{"codex worker", "w-codex", BackendCodex, false, false, false},
		{"codex lead", "l-codex", BackendCodex, true, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := recycleUnitConv(r, tc.id, tc.backend, dir, tc.lead, tc.silent)
			env := recycleBaseEnv()
			env[EnvPiToken] = "cap-x"
			s := r.attachMCP(tc.id, "", env, dir, 0, tc.backend)
			if s == nil {
				t.Fatalf("attachMCP(%s) = nil", tc.id)
			}
			entry := recycleEntryOf(r, s.Token)
			if entry == nil {
				t.Fatalf("no entry for %s", tc.id)
			}
			gotBind := entry.binding != nil
			if gotBind != tc.wantBind {
				t.Fatalf("binding = %v, want %v", gotBind, tc.wantBind)
			}
			if tc.wantBind && entry.binding.Credentials == nil {
				t.Fatal("retained worker binding carries no credential provider")
			}
			_ = c
		})
	}
}

func TestWorkerMCPRecycleReuseSameHostSameSnapshot(t *testing.T) {
	t.Parallel()
	r, _, dir := newRecycleUnitRunner(t)
	c := recycleUnitConv(r, "w1", BackendAgy, dir, false, false)
	c.rec.WSKey = "w1-key"

	grantsA := capabilityGrants{BaseLevel: PermissionReadOnly, Active: []capabilityGrant{
		{ID: "g1", By: "lead", Paths: []GrantPath{{Path: "/read-a", Access: GrantAccessRead}}},
	}}
	if err := r.writePermissionGrants(c.id, c.dir, PermissionWorkdirWrite, grantsA); err != nil {
		t.Fatalf("writePermissionGrants: %v", err)
	}
	cand := recycleMakeCandidate(t, r, c, true, true)
	if !cand.entry.tupleOK || cand.entry.tuple != (shardTuple{coreGenID: "gen1", tenantID: "tenant1", pid: 5001}) {
		t.Fatalf("candidate tuple = %+v ok=%v, want the proven launch tuple", cand.entry.tuple, cand.entry.tupleOK)
	}
	connectedBefore := cand.entry.connected
	recyclePark(t, r, cand)
	// The capability is revoked at the park; the bearer entry stays.
	if tok, _, ok := r.ResolveMCPToken(cand.session.Token); !ok {
		t.Fatal("parked token no longer resolves (housekeeping must stay alive)")
	} else if tok.FileWrites == nil || !slices.Contains(tok.FileWrites.Grants().ReadRoots, "/read-a") {
		t.Fatalf("parked hello grants = %+v, want the live /read-a grant", tok.FileWrites)
	}

	stagedSession, staged, cap2 := recycleStageNext(t, r, c, true, true)
	if staged == cand.entry || staged.candidate != cand.entry || cand.entry.staged != staged {
		t.Fatal("second launch did not stage a provisional entry over the parked candidate")
	}
	if recycleEntryOf(r, cand.session.Token) != cand.entry {
		t.Fatal("staging displaced the parked candidate from the token map")
	}
	// While the candidate is parked and staged, neither admission nor
	// forwarding credentials are available through the candidate binding.
	if rel := cand.entry.admit(c.id); rel != nil {
		rel()
		t.Fatal("admit succeeded while the candidate was parked")
	}
	if _, _, ok := cand.entry.credentials(c.id); ok {
		t.Fatal("parked candidate handed out forwarding credentials")
	}

	matched := stagedSession.finalizeRecycle("gs-gen1-1", 5001, recycleHarnessEnv)
	if !matched {
		t.Fatal("finalize refused same-host same-snapshot reuse")
	}
	if stagedSession.Token != cand.session.Token {
		t.Fatalf("reused session token = %q, want the candidate bearer %q", stagedSession.Token, cand.session.Token)
	}
	if stagedSession.Connected != connectedBefore || !recycleClosed(stagedSession.Connected) {
		t.Fatal("reused session did not keep the candidate's already-closed Connected channel")
	}
	if stagedSession.activateRecycle == nil {
		t.Fatal("reused session carries no activation hook")
	}
	if !recycleClosed(staged.void) || recycleEntryOf(r, staged.token) != nil {
		t.Fatal("the staged loser was not voided and removed on reuse")
	}
	if recycleClosed(cand.entry.void) {
		t.Fatal("the reused candidate's void channel closed")
	}
	if recycleTokenOf(r, c.id) != cand.entry {
		t.Fatal("the candidate is not the conversation's current entry after reuse")
	}
	// Started after selection is the staged entry's no-op: the candidate
	// hello is untouched.
	stagedSession.Started([]string{"PATH=/elsewhere"}, 9999)
	hello, _, ok := r.ResolveMCPToken(cand.session.Token)
	if !ok {
		t.Fatal("reused token did not resolve")
	}
	if hello.Env["RECYCLE_FOO"] != "1" {
		t.Fatalf("candidate hello was overwritten by the staged Started: %v", hello.Env)
	}
	// Admission stays closed until activation, which production runs only
	// after a successful open.
	if rel := cand.entry.admit(c.id); rel != nil {
		rel()
		t.Fatal("admit succeeded before activation")
	}
	if !stagedSession.activateRecycle() {
		t.Fatal("activation refused a verified reused candidate")
	}
	rel := cand.entry.admit(c.id)
	if rel == nil {
		t.Fatal("admit refused after activation")
	}
	rel()
	rel() // idempotent
	r.mu.Lock()
	inflight := cand.entry.inflight
	r.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("inflight = %d after double release, want 0", inflight)
	}
	if capGot, endpoint, ok := cand.entry.credentials(c.id); !ok || capGot != cap2 || endpoint == "" {
		t.Fatalf("credentials after reuse = (%q,%q,%v), want the new capability", capGot, endpoint, ok)
	}
	if _, _, err := r.tokenHolder(cand.capTok); err == nil {
		t.Fatal("the pre-park capability resolves again after reuse")
	}

	// Live grants stay effective on the reused token: a revoke+grant
	// written after reuse is what the reused hello serves, immediately.
	grantsB := capabilityGrants{BaseLevel: PermissionReadOnly, Active: []capabilityGrant{
		{ID: "g2", By: "lead", Paths: []GrantPath{{Path: "/read-b", Access: GrantAccessRead}}},
	}}
	if err := r.writePermissionGrants(c.id, c.dir, PermissionWorkdirWrite, grantsB); err != nil {
		t.Fatalf("writePermissionGrants after reuse: %v", err)
	}
	hello, _, ok = r.ResolveMCPToken(cand.session.Token)
	if !ok || hello.FileWrites == nil {
		t.Fatal("reused hello lost its file-writes binding")
	}
	if roots := hello.FileWrites.Grants().ReadRoots; !slices.Equal(roots, []string{"/read-b"}) {
		t.Fatalf("reused token grants = %v, want [/read-b] (live update)", roots)
	}
	if err := r.writePermissionGrants(c.id, c.dir, PermissionWorkdirWrite, capabilityGrants{BaseLevel: PermissionReadOnly}); err != nil {
		t.Fatalf("revoke grants after reuse: %v", err)
	}
	if roots := hello.FileWrites.Grants().ReadRoots; len(roots) != 0 {
		t.Fatalf("revoked grants still served on the reused token: %v", roots)
	}
	// Terminal revocation is final on the reused entry.
	r.revokeToken(c.id)
	if rel := cand.entry.admit(c.id); rel != nil {
		rel()
		t.Fatal("admit succeeded after terminal revocation")
	}
	if _, _, ok := cand.entry.credentials(c.id); ok {
		t.Fatal("credentials handed out after terminal revocation")
	}
	if _, _, ok := r.ResolveMCPToken(cand.session.Token); ok {
		t.Fatal("token resolves after terminal revocation")
	}
}

func TestWorkerMCPRecycleFinalizeMismatchTable(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name        string
		candCap     bool
		candFW      bool
		candExplore bool
		stageCap    bool
		stageFW     bool
		identity    func(h *recycleIdentityHolders)
		finalizePID int
		mutate      func(staged *mcpToken)
	}{
		{name: "startChild pid mismatch", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 9999},
		{name: "identity missing", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			identity: func(h *recycleIdentityHolders) { h.set("", "", 0, false) }},
		{name: "identity empty gen", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			identity: func(h *recycleIdentityHolders) { h.set("", "tenant1", 5001, true) }},
		{name: "host replaced same pid", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			identity: func(h *recycleIdentityHolders) { h.set("gen2", "tenant1", 5001, true) }},
		{name: "tenant replaced", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			identity: func(h *recycleIdentityHolders) { h.set("gen1", "tenant2", 5001, true) }},
		{name: "static url", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.url = "http://127.0.0.1:9/mcp/session" }},
		{name: "static harness", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.harness = BackendCodex }},
		{name: "static cwd", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.cwd = "/other" }},
		{name: "static env value", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.env["RECYCLE_FOO"] = "2" }},
		{name: "static env removed", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { delete(s.env, "RECYCLE_FOO") }},
		{name: "cutover", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.cutover = BackendAgy }},
		{name: "nativeReadsRemoved", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.nativeReadsRemoved = true }},
		{name: "extChat", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.extChatAccess = []string{"ext"} }},
		{name: "convHistory", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.convHistoryAccess = true }},
		{name: "dashboardControl", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.dashboardControlAccess = true }},
		{name: "routerExplore", candCap: true, candFW: true, candExplore: true, stageCap: true, stageFW: true, finalizePID: 5001},
		{name: "fwRoot", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.fileWrites.Root = "/other-root" }},
		{name: "fwCwd", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.fileWrites.Cwd = "/other-cwd" }},
		{name: "fwAuthority", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.fileWrites.Authority = wsfs.Authority("read-only") }},
		{name: "fwScratch", candCap: true, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001,
			mutate: func(s *mcpToken) { s.fileWrites.Scratch.CacheRoot = "/other-cache" }},
		{name: "forwarding lost", candCap: true, candFW: true, stageCap: false, stageFW: true, finalizePID: 5001},
		{name: "forwarding gained", candCap: false, candFW: true, stageCap: true, stageFW: true, finalizePID: 5001},
		{name: "fileWrites gained", candCap: true, candFW: false, stageCap: true, stageFW: true, finalizePID: 5001},
		{name: "fileWrites lost", candCap: true, candFW: true, stageCap: true, stageFW: false, finalizePID: 5001},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			r, holders, dir := newRecycleUnitRunner(t)
			c := recycleUnitConv(r, "w1", BackendAgy, dir, false, false)
			cand := recycleMakeCandidate(t, r, c, row.candCap, row.candFW)
			if row.candExplore {
				r.mu.Lock()
				cand.entry.hello.RouterExplore = true
				r.mu.Unlock()
			}
			recyclePark(t, r, cand)
			session, staged, _ := recycleStageNext(t, r, c, row.stageCap, row.stageFW)
			if row.mutate != nil {
				row.mutate(staged)
			}
			if row.identity != nil {
				row.identity(holders)
			}
			if matched := session.finalizeRecycle("gs-gen1-1", row.finalizePID, recycleHarnessEnv); matched {
				t.Fatalf("finalize reused the parked candidate for row %q", row.name)
			}
			if session.Token != staged.token {
				t.Fatalf("session token = %q, want the fresh staged bearer %q", session.Token, staged.token)
			}
			if session.activateRecycle != nil {
				t.Fatal("fresh selection carried an activation hook")
			}
			if !recycleClosed(cand.entry.void) || recycleEntryOf(r, cand.session.Token) != nil {
				t.Fatal("mismatched candidate was not voided and removed")
			}
			if recycleClosed(staged.void) || recycleEntryOf(r, staged.token) != staged {
				t.Fatal("fresh staged entry was voided or displaced by finalize")
			}
			if recycleTokenOf(r, c.id) != staged {
				t.Fatal("the staged entry is not current after a fresh selection")
			}
			if rel := cand.entry.admit(c.id); rel != nil {
				rel()
				t.Fatal("voided candidate admitted a call")
			}
			// The fresh entry completes the ordinary fresh-start path:
			// Started closes ready, resolve serves it, admit works.
			session.Started(recycleHarnessEnv, 5001)
			if _, _, ok := r.ResolveMCPToken(staged.token); !ok {
				t.Fatal("fresh staged token did not resolve after Started")
			}
			if rel := staged.admit(c.id); rel == nil {
				t.Fatal("fresh staged entry refused admission")
			} else {
				rel()
			}
		})
	}
}

func TestWorkerMCPRecycleAdmissionWhileParked(t *testing.T) {
	t.Parallel()
	r, _, dir := newRecycleUnitRunner(t)
	c := recycleUnitConv(r, "w1", BackendAgy, dir, false, false)
	cand := recycleMakeCandidate(t, r, c, true, true)
	entry := cand.entry

	if rel := entry.admit(""); rel != nil {
		t.Fatal("admit accepted an empty conversation")
	}
	if rel := entry.admit("someone-else"); rel != nil {
		t.Fatal("admit accepted a mismatched conversation")
	}
	held := entry.admit(c.id)
	if held == nil {
		t.Fatal("admit refused an active entry")
	}
	// Park under the held call: new admissions refuse, the held release
	// stays idempotent, and housekeeping resolution keeps working.
	recyclePark(t, r, cand)
	if rel := entry.admit(c.id); rel != nil {
		rel()
		t.Fatal("admit succeeded while parked")
	}
	if _, _, ok := entry.credentials(c.id); ok {
		t.Fatal("credentials handed out while parked")
	}
	if _, _, ok := r.ResolveMCPToken(cand.session.Token); !ok {
		t.Fatal("resolution refused while parked; housekeeping must keep the session alive")
	}
	held()
	held()
	r.mu.Lock()
	inflight := entry.inflight
	r.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("inflight = %d after releases, want 0", inflight)
	}
	if rel := entry.admit(c.id); rel != nil {
		rel()
		t.Fatal("the held call's release reopened admission while parked")
	}
	// Activation is the only reopening, and only from the parked state.
	if !r.activateWorkerMCPSession(entry) {
		t.Fatal("activation refused the parked entry")
	}
	if r.activateWorkerMCPSession(entry) {
		t.Fatal("activation succeeded twice")
	}
	if r.activateWorkerMCPSession(nil) {
		t.Fatal("activation succeeded on a nil candidate")
	}
	if rel := entry.admit(c.id); rel == nil {
		t.Fatal("admit refused after activation")
	} else {
		rel()
	}
	r.revokeToken(c.id)
	if r.activateWorkerMCPSession(entry) {
		t.Fatal("activation succeeded after terminal revocation")
	}
	if rel := entry.admit(c.id); rel != nil {
		rel()
		t.Fatal("admit succeeded after terminal revocation")
	}
}

func TestWorkerMCPRecycleComputerUseMarkTargetsStaged(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T, candMark bool) (*Runner, *conv, recycleCandidate, *MCPSession, *mcpToken) {
		t.Helper()
		r, _, dir := newRecycleUnitRunner(t)
		c := recycleUnitConv(r, "w1", BackendAgy, dir, false, false)
		cand := recycleMakeCandidate(t, r, c, true, true)
		if candMark {
			r.markMCPComputerUseAccess(c.id, true)
			r.mu.Lock()
			if !cand.entry.computerUseAccess {
				r.mu.Unlock()
				t.Fatal("mark before staging did not reach the active entry")
			}
			r.mu.Unlock()
		}
		recyclePark(t, r, cand)
		session, staged, _ := recycleStageNext(t, r, c, true, true)
		return r, c, cand, session, staged
	}

	t.Run("mark routes to the pending launch and forces fresh on change", func(t *testing.T) {
		t.Parallel()
		r, c, cand, session, staged := setup(t, false)
		r.markMCPComputerUseAccess(c.id, true)
		if !staged.computerUseAccess {
			t.Fatal("markMCPComputerUseAccess did not reach the staged entry")
		}
		if cand.entry.computerUseAccess {
			t.Fatal("markMCPComputerUseAccess overwrote the parked candidate's cached mark")
		}
		if matched := session.finalizeRecycle("gs-gen1-1", 5001, recycleHarnessEnv); matched {
			t.Fatal("finalize reused across a computerUseAccess change")
		}
		if session.Token != staged.token {
			t.Fatal("computer-use change did not select the fresh entry")
		}
		session.Started(recycleHarnessEnv, 5001)
		hello, _, ok := r.ResolveMCPToken(staged.token)
		if !ok || !hello.ComputerUseAccess {
			t.Fatalf("fresh hello computerUse = %+v ok=%v, want the staged mark served", hello.ComputerUseAccess, ok)
		}
	})
	t.Run("equal marks reuse", func(t *testing.T) {
		t.Parallel()
		r, c, cand, session, staged := setup(t, true)
		r.markMCPComputerUseAccess(c.id, true)
		if !staged.computerUseAccess || !cand.entry.computerUseAccess {
			t.Fatalf("staged=%v candidate=%v, want both marks set", staged.computerUseAccess, cand.entry.computerUseAccess)
		}
		if matched := session.finalizeRecycle("gs-gen1-1", 5001, recycleHarnessEnv); !matched {
			t.Fatal("finalize refused reuse with equal computerUseAccess marks")
		}
		if !session.activateRecycle() {
			t.Fatal("activation refused the equal-mark reuse")
		}
		hello, _, ok := r.ResolveMCPToken(cand.session.Token)
		if !ok || !hello.ComputerUseAccess {
			t.Fatalf("reused hello computerUse = %+v ok=%v, want true", hello.ComputerUseAccess, ok)
		}
	})
}

func TestWorkerMCPRecycleAttachStagingGates(t *testing.T) {
	t.Parallel()
	t.Run("active candidate is voided by the next attach", func(t *testing.T) {
		t.Parallel()
		r, _, dir := newRecycleUnitRunner(t)
		c := recycleUnitConv(r, "w1", BackendAgy, dir, false, false)
		cand := recycleMakeCandidate(t, r, c, true, true)
		s2, _, _ := recycleStageNext(t, r, c, true, true)
		if s2.Token == cand.session.Token {
			t.Fatal("second attach kept the active candidate's token")
		}
		if !recycleClosed(cand.entry.void) {
			t.Fatal("active candidate was not voided by the second attach")
		}
		if cand.entry.candidate != nil {
			t.Fatal("second attach staged over an active candidate")
		}
	})
	t.Run("recorded token mismatch skips staging", func(t *testing.T) {
		t.Parallel()
		r, _, dir := newRecycleUnitRunner(t)
		c := recycleUnitConv(r, "w1", BackendAgy, dir, false, false)
		cand := recycleMakeCandidate(t, r, c, true, true)
		recyclePark(t, r, cand)
		c.mu.Lock()
		c.rec.MCPToken = "someone-elses-token"
		c.mu.Unlock()
		s2, staged, _ := recycleStageNext(t, r, c, true, true)
		if staged.candidate != nil {
			t.Fatal("staged over a candidate the record no longer names")
		}
		if !recycleClosed(cand.entry.void) {
			t.Fatal("parked candidate survived an attach whose record names another token")
		}
		if s2.Token != staged.token {
			t.Fatal("ordinary attach did not select its fresh entry")
		}
	})
	t.Run("second staging voids candidate and provisional together", func(t *testing.T) {
		t.Parallel()
		r, _, dir := newRecycleUnitRunner(t)
		c := recycleUnitConv(r, "w1", BackendAgy, dir, false, false)
		cand := recycleMakeCandidate(t, r, c, true, true)
		recyclePark(t, r, cand)
		_, staged, _ := recycleStageNext(t, r, c, true, true)
		s3, third, _ := recycleStageNext(t, r, c, true, true)
		if !recycleClosed(cand.entry.void) || !recycleClosed(staged.void) {
			t.Fatal("double staging left the candidate or provisional unvoided")
		}
		if recycleEntryOf(r, cand.session.Token) != nil || recycleEntryOf(r, staged.token) != nil {
			t.Fatal("double staging left a stale entry resolvable")
		}
		if recycleTokenOf(r, c.id) != third || s3.Token != third.token {
			t.Fatal("the third attach did not install its fresh entry")
		}
	})
}

func TestWorkerMCPRecycleSweepParkedResidentAndEvicted(t *testing.T) {
	t.Parallel()
	r, _, dir := newRecycleUnitRunner(t)

	// Resident parked conversation.
	c1 := recycleUnitConv(r, "w-resident", BackendAgy, dir, false, false)
	cand1 := recycleMakeCandidate(t, r, c1, true, true)
	recyclePark(t, r, cand1)

	// Evicted parked conversation: resident removed, record in r.closed.
	c2 := recycleUnitConv(r, "w-evicted", BackendAgy, dir, false, false)
	cand2 := recycleMakeCandidate(t, r, c2, true, true)
	recyclePark(t, r, cand2)
	evicted := c2.record()
	evicted.MCPHolder = "gs-gen1-1"
	if err := r.persistAgentRecord(wsdashboard.SessionDir(dir, c2.id), evicted); err != nil {
		t.Fatalf("persist evicted record: %v", err)
	}
	r.mu.Lock()
	delete(r.convs, c2.id)
	r.closed[c2.id] = evicted
	r.mu.Unlock()

	// An active entry must survive the sweep untouched.
	c3 := recycleUnitConv(r, "w-active", BackendAgy, dir, false, false)
	active := recycleMakeCandidate(t, r, c3, true, true)

	r.sweepParkedMCP()

	for _, cand := range []recycleCandidate{cand1, cand2} {
		if !recycleClosed(cand.entry.void) {
			t.Fatalf("parked entry for %s was not voided by the sweep", cand.conv.id)
		}
		if recycleEntryOf(r, cand.session.Token) != nil {
			t.Fatalf("parked token for %s still resolvable after the sweep", cand.conv.id)
		}
	}
	if got := c1.record(); got.MCPToken != "" || got.Capability != "" {
		t.Fatalf("resident record after sweep = token %q cap %q, want both wiped", got.MCPToken, got.Capability)
	}
	r.mu.Lock()
	closedRec := r.closed[c2.id]
	r.mu.Unlock()
	if closedRec.MCPToken != "" || closedRec.Capability != "" {
		t.Fatalf("evicted closed record after sweep = token %q cap %q, want both wiped", closedRec.MCPToken, closedRec.Capability)
	}
	persisted, err := readRecord(wsdashboard.SessionDir(dir, c2.id))
	if err != nil {
		t.Fatalf("read swept evicted record: %v", err)
	}
	if persisted.MCPToken != "" || persisted.Capability != "" {
		t.Fatalf("persisted evicted record = token %q cap %q, want both wiped", persisted.MCPToken, persisted.Capability)
	}
	if recycleClosed(active.entry.void) || recycleEntryOf(r, active.session.Token) != active.entry {
		t.Fatal("the sweep voided an active entry")
	}
	if _, _, ok := r.ResolveMCPToken(active.session.Token); !ok {
		t.Fatal("active token stopped resolving after the sweep")
	}
}

// --- Dead-host parked MCP sweep (sweepDeadParkedMCP) ---
//
// A clean idle stop parks the retained entry only so the same physical
// shard host can resume it. Once that host PID is gone no launch can ever
// reuse the entry, so the sweep must void it (and forget the record's MCP
// fields) without waking the conversation: a resident loop applies the
// reap through its own reqs queue, a parked-out record is reaped in place
// under its grant rendezvous. Fixtures mirror the post-idle-stop shape a
// retained entry actually lives in: nil proc, cleared HolderID/HostPID/
// Capability, capability already revoked, durable MCP fields still naming
// the parked entry, and (for the evicted shape) r.parked set with the
// record in r.closed and no resident conv.

type recycleAliveStub struct {
	mu    sync.Mutex
	calls map[int]int
	live  map[int]bool
	hook  func(pid int) // first probe only: mutate Runner state mid-sweep
	fired bool
}

func (s *recycleAliveStub) alive(pid int) bool {
	s.mu.Lock()
	if s.calls == nil {
		s.calls = map[int]int{}
	}
	s.calls[pid]++
	hook := s.hook
	if s.fired {
		hook = nil
	}
	s.fired = true
	s.mu.Unlock()
	if hook != nil {
		hook(pid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live[pid]
}

func (s *recycleAliveStub) callsFor(pid int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[pid]
}

// recycleDeadResidentPark builds a parked-retained candidate at the given
// physical PID on a synthetic resident conv (buffered reqs, no loop
// goroutine: tests drain the single queued reap callback directly, as
// the conv loop would run it) in the exact shape a clean idle stop
// leaves behind, persisted durably.
func recycleDeadResidentPark(t *testing.T, r *Runner, dir, id string, pid int) recycleCandidate {
	t.Helper()
	c := recycleUnitConv(r, id, BackendAgy, dir, false, false)
	c.reqs = make(chan func(), 1)
	c.done = make(chan struct{})
	cand := recycleMakeCandidate(t, r, c, true, true)
	if pid != 5001 {
		// The shared candidate helper proves tuple pid 5001; a second
		// synthetic host is spelled by rewriting the proven tuple.
		r.mu.Lock()
		cand.entry.tuple.pid = pid
		r.mu.Unlock()
	}
	recyclePark(t, r, cand) // parks the entry and revokes the capability token
	c.mu.Lock()
	hasProc := c.proc != nil
	c.rec.Capability = ""
	c.rec.HolderID = ""
	c.rec.HostPID = 0
	c.dir = wsdashboard.SessionDir(dir, id)
	c.mu.Unlock()
	if hasProc {
		t.Fatal("fixture conv still has a proc after the idle stop")
	}
	if !cand.entry.tupleOK || cand.entry.tuple.pid != pid {
		t.Fatalf("fixture tuple = %+v ok=%v, want a proven tuple at pid %d", cand.entry.tuple, cand.entry.tupleOK, pid)
	}
	c.deferRecordPersist = false
	if err := c.update(func(rec *Record) {}); err != nil {
		t.Fatalf("persist resident parked record: %v", err)
	}
	persisted, err := readRecord(wsdashboard.SessionDir(dir, id))
	if err != nil {
		t.Fatalf("read persisted parked record: %v", err)
	}
	if persisted.MCPToken != cand.session.Token || persisted.Capability != "" || persisted.HolderID != "" || persisted.HostPID != 0 {
		t.Fatalf("persisted parked record = token %q cap %q holder %q hostpid %d, want the retained idle-stop shape",
			persisted.MCPToken, persisted.Capability, persisted.HolderID, persisted.HostPID)
	}
	return cand
}

// recycleDeadEvictParkedOut moves a parked fixture out of memory the way
// maybePark leaves it: conv removed, record in r.closed, r.parked set,
// durable record naming the parked entry.
func recycleDeadEvictParkedOut(t *testing.T, r *Runner, dir string, cand recycleCandidate) {
	t.Helper()
	rec := cand.conv.record()
	if err := r.persistAgentRecord(wsdashboard.SessionDir(dir, cand.conv.id), rec); err != nil {
		t.Fatalf("persist evicted parked record: %v", err)
	}
	r.mu.Lock()
	delete(r.convs, cand.conv.id)
	if r.parked == nil {
		r.parked = map[string]bool{}
	}
	r.parked[cand.conv.id] = true
	r.closed[cand.conv.id] = rec
	r.mu.Unlock()
}

func recycleDrainReq(t *testing.T, c *conv) func() {
	t.Helper()
	select {
	case fn := <-c.reqs:
		return fn
	default:
		t.Fatalf("conv %s has no queued loop callback", c.id)
	}
	return nil // unreachable: Fatalf above exits the goroutine
}

func recycleAssertNoReqQueued(t *testing.T, c *conv) {
	t.Helper()
	if n := len(c.reqs); n != 0 {
		t.Fatalf("conv %s has %d queued loop callbacks, want none", c.id, n)
	}
}

func recycleDeadAssertReaped(t *testing.T, r *Runner, cand recycleCandidate) {
	t.Helper()
	if !recycleClosed(cand.entry.void) {
		t.Fatalf("dead-host entry for %s was not voided", cand.conv.id)
	}
	if got := recycleEntryOf(r, cand.session.Token); got != nil {
		t.Fatalf("dead-host token for %s still resolvable after the reap", cand.conv.id)
	}
	if got := recycleTokenOf(r, cand.conv.id); got != nil {
		t.Fatalf("conv %s still maps to reaped entry %p", cand.conv.id, got)
	}
	if _, _, ok := r.ResolveMCPToken(cand.session.Token); ok {
		t.Fatalf("reaped token for %s still resolves", cand.conv.id)
	}
}

func recycleDeadAssertRetained(t *testing.T, r *Runner, cand recycleCandidate) {
	t.Helper()
	if recycleClosed(cand.entry.void) {
		t.Fatalf("entry for %s was voided by the dead-host sweep", cand.conv.id)
	}
	if got := recycleEntryOf(r, cand.session.Token); got != cand.entry {
		t.Fatalf("entry for %s = %p, want the retained %p", cand.conv.id, got, cand.entry)
	}
	if _, _, ok := r.ResolveMCPToken(cand.session.Token); !ok {
		t.Fatalf("token for %s stopped resolving", cand.conv.id)
	}
}

func recycleDeadAssertMCPForgotten(t *testing.T, where string, rec Record) {
	t.Helper()
	if rec.MCPToken != "" || rec.MCPURL != "" || rec.MCPEnv != nil || rec.MCPHolder != "" {
		t.Fatalf("%s MCP fields = token %q url %q holder %q env %v, want forgotten",
			where, rec.MCPToken, rec.MCPURL, rec.MCPHolder, rec.MCPEnv)
	}
}

func TestWorkerMCPRecycleDeadHostReapsResidentAndParkedOut(t *testing.T) {
	t.Parallel()
	r, _, dir := newRecycleUnitRunner(t)

	resident := recycleDeadResidentPark(t, r, dir, "w-dead-resident", 5001)
	evicted := recycleDeadResidentPark(t, r, dir, "w-dead-evicted", 5001)
	recycleDeadEvictParkedOut(t, r, dir, evicted)
	live := recycleDeadResidentPark(t, r, dir, "w-live-parked", 6002)
	active := recycleMakeCandidate(t, r, recycleUnitConv(r, "w-active", BackendAgy, dir, false, false), true, true)

	stub := &recycleAliveStub{live: map[int]bool{6002: true}}
	r.opts.Alive = stub.alive
	r.sweepDeadParkedMCP()

	if got := stub.callsFor(5001); got != 1 {
		t.Fatalf("Alive(5001) calls = %d, want 1 deduped across both dead-host entries", got)
	}
	if got := stub.callsFor(6002); got != 1 {
		t.Fatalf("Alive(6002) calls = %d, want 1", got)
	}

	// Parked-out: reaped synchronously in place, never woken.
	recycleDeadAssertReaped(t, r, evicted)
	recycleAssertNoReqQueued(t, evicted.conv)
	r.mu.Lock()
	woke := r.convs[evicted.conv.id] != nil
	stillParked := r.parked[evicted.conv.id]
	closedRec := r.closed[evicted.conv.id]
	r.mu.Unlock()
	if woke {
		t.Fatal("the sweep woke the parked-out conversation")
	}
	if !stillParked {
		t.Fatal("the reap dropped the parked-out marker")
	}
	recycleDeadAssertMCPForgotten(t, "parked-out closed record", closedRec)
	persisted, err := readRecord(wsdashboard.SessionDir(dir, evicted.conv.id))
	if err != nil {
		t.Fatalf("read reaped parked-out record: %v", err)
	}
	recycleDeadAssertMCPForgotten(t, "parked-out durable record", persisted)
	if persisted.ReplyID != evicted.conv.id || persisted.WSKey != evicted.conv.id+"-key" {
		t.Fatalf("parked-out record identity = %q/%q, want the resumable conversation retained", persisted.ReplyID, persisted.WSKey)
	}

	// Resident: exactly one queued reap callback; run it as the loop would.
	recycleDrainReq(t, resident.conv)()
	recycleAssertNoReqQueued(t, resident.conv)
	recycleDeadAssertReaped(t, r, resident)
	r.mu.Lock()
	stillResident := r.convs[resident.conv.id] == resident.conv
	r.mu.Unlock()
	if !stillResident {
		t.Fatal("the reap evicted the resident conversation")
	}
	if resident.conv.proc != nil {
		t.Fatal("the reap started a process")
	}
	got := resident.conv.record()
	recycleDeadAssertMCPForgotten(t, "resident record", got)
	if got.Capability != "" || got.ReplyID != resident.conv.id || got.WSKey != resident.conv.id+"-key" || got.Backend != BackendAgy {
		t.Fatalf("resident record after reap = cap %q id %q wskey %q backend %q, want the resumable identity retained",
			got.Capability, got.ReplyID, got.WSKey, got.Backend)
	}
	persistedRes, err := readRecord(wsdashboard.SessionDir(dir, resident.conv.id))
	if err != nil {
		t.Fatalf("read reaped resident record: %v", err)
	}
	recycleDeadAssertMCPForgotten(t, "resident durable record", persistedRes)

	// Still resumable: the next launch fresh-attaches and resolves.
	// (Started closes the fresh entry's ready barrier, as a launch does;
	// ResolveMCPToken waits on it.)
	s2, fresh, _ := recycleStageNext(t, r, resident.conv, true, true)
	s2.Started(recycleHarnessEnv, 5001)
	if s2.Token == resident.session.Token || fresh == nil || recycleClosed(fresh.void) {
		t.Fatalf("post-reap attach = token %q entry %p, want a fresh live entry", s2.Token, fresh)
	}
	if _, _, ok := r.ResolveMCPToken(s2.Token); !ok {
		t.Fatal("post-reap fresh token does not resolve")
	}

	// Same-sweep live-PID parked entry and the active entry survive.
	recycleDeadAssertRetained(t, r, live)
	recycleAssertNoReqQueued(t, live.conv)
	if got := live.conv.record(); got.MCPToken != live.session.Token {
		t.Fatalf("live-host parked record token = %q, want the retained %q", got.MCPToken, live.session.Token)
	}
	recycleDeadAssertRetained(t, r, active)
}

func TestWorkerMCPRecycleDeadHostLivePIDPreservesParked(t *testing.T) {
	t.Parallel()
	r, _, dir := newRecycleUnitRunner(t)
	cand := recycleDeadResidentPark(t, r, dir, "w-live", 5001)

	stub := &recycleAliveStub{live: map[int]bool{5001: true}}
	r.opts.Alive = stub.alive
	r.sweepDeadParkedMCP()
	if got := stub.callsFor(5001); got != 1 {
		t.Fatalf("Alive(5001) calls = %d, want 1", got)
	}
	recycleDeadAssertRetained(t, r, cand)
	recycleAssertNoReqQueued(t, cand.conv)
	r.mu.Lock()
	state := cand.entry.state
	r.mu.Unlock()
	if state != mcpAdmitParked {
		t.Fatalf("live-host entry state = %v, want still parked", state)
	}
	if got := cand.conv.record(); got.MCPToken != cand.session.Token {
		t.Fatalf("live-host record token = %q, want the retained %q", got.MCPToken, cand.session.Token)
	}
}

func TestWorkerMCPRecycleDeadHostStagedLaunchSkipsStaleCandidate(t *testing.T) {
	t.Parallel()
	r, _, dir := newRecycleUnitRunner(t)
	cand := recycleDeadResidentPark(t, r, dir, "w-staged", 5001)

	// A launch stages its provisional on the parked candidate while the
	// sweep is probing the host: the snapshot the sweep queued its reap
	// against is stale by the time the callback runs.
	var staged *mcpToken
	stub := &recycleAliveStub{hook: func(pid int) {
		if pid != 5001 {
			t.Fatalf("Alive probed pid %d, want 5001", pid)
		}
		_, stagedEntry, _ := recycleStageNext(t, r, cand.conv, true, true)
		staged = stagedEntry
	}}
	r.opts.Alive = stub.alive
	r.sweepDeadParkedMCP()
	if staged == nil {
		t.Fatal("the Alive hook did not stage the launch")
	}

	recycleDrainReq(t, cand.conv)()
	recycleDeadAssertRetained(t, r, cand)
	r.mu.Lock()
	stagedNow := cand.entry.staged
	r.mu.Unlock()
	if stagedNow != staged {
		t.Fatalf("candidate staged = %p, want the launch provisional %p untouched", stagedNow, staged)
	}
	if recycleClosed(staged.void) || recycleEntryOf(r, staged.token) != staged {
		t.Fatal("the stale reap disturbed the staged provisional")
	}
	if got := cand.conv.record(); got.MCPToken != cand.session.Token {
		t.Fatalf("record token = %q after the stale reap, want the parked candidate %q", got.MCPToken, cand.session.Token)
	}
}

func TestWorkerMCPRecycleDeadHostReplacementSkipsStaleCandidate(t *testing.T) {
	t.Parallel()
	r, _, dir := newRecycleUnitRunner(t)
	cand := recycleDeadResidentPark(t, r, dir, "w-replaced", 5001)

	// Mid-probe the parked entry is retired and a fresh entry takes its
	// place (the next launch has already persisted the new token): the
	// reap queued against the old snapshot must leave both untouched.
	var fresh *mcpToken
	var freshTok string
	var freshSession *MCPSession
	stub := &recycleAliveStub{hook: func(pid int) {
		r.mu.Lock()
		r.voidMCPLocked(cand.conv.id)
		r.mu.Unlock()
		s2, freshEntry, _ := recycleStageNext(t, r, cand.conv, true, true)
		fresh, freshTok, freshSession = freshEntry, s2.Token, s2
		cand.conv.mu.Lock()
		cand.conv.rec.MCPToken = freshTok
		cand.conv.mu.Unlock()
	}}
	r.opts.Alive = stub.alive
	r.sweepDeadParkedMCP()
	if fresh == nil {
		t.Fatal("the Alive hook did not install the replacement entry")
	}

	recycleDrainReq(t, cand.conv)()
	if recycleClosed(fresh.void) {
		t.Fatal("the stale reap voided the replacement entry")
	}
	if got := recycleEntryOf(r, freshTok); got != fresh {
		t.Fatalf("replacement entry = %p, want %p untouched", got, fresh)
	}
	if got := recycleTokenOf(r, cand.conv.id); got != fresh {
		t.Fatalf("conv entry = %p, want the replacement %p", got, fresh)
	}
	freshSession.Started(recycleHarnessEnv, 5001) // close ready, as a launch does
	if _, _, ok := r.ResolveMCPToken(freshTok); !ok {
		t.Fatal("replacement token stopped resolving after the stale reap")
	}
	if got := cand.conv.record(); got.MCPToken != freshTok {
		t.Fatalf("record token = %q after the stale reap, want the replacement %q", got.MCPToken, freshTok)
	}
}

func TestWorkerMCPRecycleDeadHostUnparkingSkipsThenRetryReaps(t *testing.T) {
	t.Parallel()
	r, _, dir := newRecycleUnitRunner(t)
	cand := recycleDeadResidentPark(t, r, dir, "w-unparking", 5001)
	recycleDeadEvictParkedOut(t, r, dir, cand)

	// An unpark publishes its marker mid-probe: the parked-out reap
	// rechecks under the grant rendezvous and must skip this round.
	stub := &recycleAliveStub{hook: func(pid int) {
		r.mu.Lock()
		if r.unparking == nil {
			r.unparking = map[string]chan struct{}{}
		}
		r.unparking[cand.conv.id] = make(chan struct{})
		r.mu.Unlock()
	}}
	r.opts.Alive = stub.alive
	r.sweepDeadParkedMCP()

	recycleDeadAssertRetained(t, r, cand)
	r.mu.Lock()
	closedRec := r.closed[cand.conv.id]
	r.mu.Unlock()
	if closedRec.MCPToken != cand.session.Token {
		t.Fatalf("closed record token = %q, want the retained %q while unparking", closedRec.MCPToken, cand.session.Token)
	}
	persisted, err := readRecord(wsdashboard.SessionDir(dir, cand.conv.id))
	if err != nil {
		t.Fatalf("read skipped parked-out record: %v", err)
	}
	if persisted.MCPToken != cand.session.Token {
		t.Fatalf("durable token = %q, want the retained %q while unparking", persisted.MCPToken, cand.session.Token)
	}

	// The unpark attempt ends without rehydrating (marker cleared): the
	// next sweep retries the reap and now takes the entry.
	r.mu.Lock()
	delete(r.unparking, cand.conv.id)
	r.mu.Unlock()
	r.sweepDeadParkedMCP()

	recycleDeadAssertReaped(t, r, cand)
	r.mu.Lock()
	closedRec = r.closed[cand.conv.id]
	stillParked := r.parked[cand.conv.id]
	woke := r.convs[cand.conv.id] != nil
	r.mu.Unlock()
	if woke || !stillParked {
		t.Fatalf("after retry woke=%v parked=%v, want unwoken and still parked-out", woke, stillParked)
	}
	recycleDeadAssertMCPForgotten(t, "parked-out closed record after retry", closedRec)
	persisted, err = readRecord(wsdashboard.SessionDir(dir, cand.conv.id))
	if err != nil {
		t.Fatalf("read retried parked-out record: %v", err)
	}
	recycleDeadAssertMCPForgotten(t, "parked-out durable record after retry", persisted)
}

func TestWorkerMCPRecycleDeadHostBusyLoopDefersThenRetryReaps(t *testing.T) {
	t.Parallel()
	r, _, dir := newRecycleUnitRunner(t)
	cand := recycleDeadResidentPark(t, r, dir, "w-busy", 5001)

	// Occupy the loop's single reqs slot: the nonblocking reap send must
	// defer whole to the next sweep instead of blocking or dropping the
	// conversation into a wake.
	ran := false
	cand.conv.reqs <- func() { ran = true }

	stub := &recycleAliveStub{}
	r.opts.Alive = stub.alive
	r.sweepDeadParkedMCP()
	recycleDeadAssertRetained(t, r, cand)
	if n := len(cand.conv.reqs); n != 1 {
		t.Fatalf("queued callbacks = %d, want only the occupying callback (reap deferred)", n)
	}

	recycleDrainReq(t, cand.conv)()
	if !ran {
		t.Fatal("the occupying callback did not run")
	}
	r.sweepDeadParkedMCP()
	if got := stub.callsFor(5001); got != 2 {
		t.Fatalf("Alive(5001) calls = %d, want one probe per sweep", got)
	}

	recycleDrainReq(t, cand.conv)()
	recycleDeadAssertReaped(t, r, cand)
	recycleDeadAssertMCPForgotten(t, "resident record after retry", cand.conv.record())
}

func TestWorkerMCPRecycleComputerUseRemoteStaticKeyAndMark(t *testing.T) {
	t.Parallel()
	env := map[string]string{"PATH": "/bin"}
	base := func() *mcpToken {
		return &mcpToken{url: "http://127.0.0.1:1/mcp/session", harness: BackendAgy, cwd: "/w", computerUseRemoteAccess: true}
	}
	changed := base()
	changed.computerUseRemoteAccess = false
	if snapshotOf(base(), env, true).equal(snapshotOf(changed, env, true)) {
		t.Fatal("remote Computer Use snapshot change kept the static key")
	}
	if !snapshotOf(base(), env, true).equal(snapshotOf(base(), env, true)) {
		t.Fatal("equal remote snapshots rotated the static key")
	}

	r, _, dir := newRecycleUnitRunner(t)
	c := recycleUnitConv(r, "w1", BackendAgy, dir, false, false)
	cand := recycleMakeCandidate(t, r, c, true, true)
	recyclePark(t, r, cand)
	session, staged, _ := recycleStageNext(t, r, c, true, true)
	r.markMCPComputerUseRemoteAccess(c.id, true)
	if !staged.computerUseRemoteAccess {
		t.Fatal("markMCPComputerUseRemoteAccess did not reach the staged entry")
	}
	if cand.entry.computerUseRemoteAccess {
		t.Fatal("markMCPComputerUseRemoteAccess overwrote the parked candidate's cached mark")
	}
	if matched := session.finalizeRecycle("gs-gen1-1", 5001, recycleHarnessEnv); matched {
		t.Fatal("finalize reused across a remote Computer Use change")
	}
	session.Started(recycleHarnessEnv, 5001)
	hello, _, ok := r.ResolveMCPToken(staged.token)
	if !ok || !hello.ComputerUseRemoteAccess || hello.ComputerUseAccess {
		t.Fatalf("fresh hello = %+v ok=%v, want only the staged remote mark", hello, ok)
	}
}
