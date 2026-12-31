package mcp

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestPrepareListingExternalExplicitKeyStable(t *testing.T) {
	s, key := doTestServer(t)
	bindPrepareTestCapabilities(t, s, key)
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	if s.connectionSessionKey() != "" {
		t.Fatal("fixture requires an external connection without a bound identity")
	}
	entry, found := s.lookupSession(key)
	before, narrowed := s.prepareListingFor(key, entry, found)
	if !narrowed || !before.directNames[prepareTool] {
		t.Fatal("explicit lead did not latch prepare")
	}
	block, hash, surface := s.codeModeCatalog(key, entry, found)
	wire := callToolsList(t, s)
	for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		setPrepareMode(t, s, key, mode, wsconfig.ScopeGlobal)
		after, narrowed := s.prepareListingFor(key, entry, found)
		if !narrowed || !reflect.DeepEqual(after, before) {
			t.Errorf("%s changed auxiliary static projection", mode)
		}
		got, gotHash, gotSurface := s.codeModeCatalog(key, entry, found)
		if got != block || gotHash != hash || gotSurface != surface {
			t.Errorf("%s changed auxiliary catalog/hash/surface", mode)
		}
		if callToolsList(t, s) != wire {
			t.Errorf("%s changed keyless tools/list", mode)
		}
		visible := discoveryToolNames(s.callDiscoveryTools(key, entry, found))
		if visible[prepareTool] != (mode != PrepareModeOff) {
			t.Errorf("%s froze live discovery", mode)
		}
	}
}

func TestPrepareListingWorkerInnerReadsOnly(t *testing.T) {
	s, key, records := matrixRole(t, "WriteWorker", wsflowmode.ModeWSFlow, PrepareModeEnforce, false)
	s.nativeReadsRemoved = false
	entry, found := s.lookupSession(key)
	if s.fsReadDirectForRole(entry) || !s.fsReadInnerForRole(entry) || s.hostedSessionKey() != key || entry.isTopLevelLead() {
		t.Fatal("fixture requires a hosted worker with inner-only reads")
	}
	mustWrite(t, s.root, "inner-only.txt", "inner read succeeded")
	direct := prepareGateCall(s, key, "fs.read", map[string]any{"path": "inner-only.txt"})
	if !responseIsError(direct) || !strings.Contains(doResponseText(direct), errNoFSReadTools.Error()) {
		t.Fatalf("direct read did not refuse: %+v", direct)
	}
	inner := runDo(t, s, key, `return ws.fs.read({path: "inner-only.txt"})`)
	if responseIsError(inner) || !strings.Contains(doResponseText(inner), "inner read succeeded") {
		t.Fatalf("baseline inner read failed: %s", doResponseText(inner))
	}
	projection, narrowed := s.prepareListingFor(key, entry, found)
	if !narrowed {
		t.Fatal("worker did not latch enforce")
	}
	wire := prepareWireNames(t, s)
	catalog := discoveryToolNames(projection.catalog)
	for _, name := range fsReadToolNames {
		if projection.directNames[name] || wire[name] {
			t.Errorf("inner-only %s advertised direct", name)
		}
		if !catalog[name] {
			t.Errorf("inner baseline lost %s", name)
		}
	}
	block, _, _ := s.codeModeCatalog(key, entry, found)
	if !strings.Contains(block, "function read(") {
		t.Fatal("worker catalog lost inner read declaration")
	}
	backend, err := RenderWorkerToolProjection(s.environ(), s.root, HostedRender{
		Harness: wsagent.BackendClaude, Conversation: s.conversation,
		ExecCutover: s.execCutover, FileWrites: s.fileWrites, Records: records,
	}, key, nil)
	if err != nil || !backend.Narrowed {
		t.Fatalf("worker backend projection=%+v err=%v", backend, err)
	}
	for _, name := range fsReadToolNames {
		if slices.Contains(backend.DirectTools, name) || strings.Contains(block, name+" [direct]") {
			t.Errorf("inner-only %s advertised as a backend/direct route", name)
		}
	}
}

func TestPrepareListingAuxiliaryReadAuthorityShapes(t *testing.T) {
	s, lead := doTestServer(t)
	bindPrepareTestCapabilities(t, s, lead)
	enableCatalogMode(t, s, lead)
	setPrepareMode(t, s, lead, PrepareModeEnforce, wsconfig.ScopeGlobal)
	key, err := s.sessions.mint(s.root, roleLeaf, "")
	if err != nil {
		t.Fatal(err)
	}
	entry, found := s.lookupSession(key)
	s.conversation, s.nativeReadsRemoved = "worker", false
	innerOnly, _ := s.prepareListingFor(key, entry, found)
	innerBlock, innerHash, _ := s.codeModeCatalog(key, entry, found)
	s.conversation = ""
	unavailable, narrowed := s.prepareListingFor(key, entry, found)
	if narrowed || unavailable.directNames[prepareTool] {
		t.Fatal("unavailable reads retained prepare projection")
	}
	if !discoveryToolNames(innerOnly.catalog)["fs.read"] || discoveryToolNames(unavailable.catalog)["fs.read"] {
		t.Fatal("auxiliary cache coalesced distinct inner read authority")
	}
	if ck, sk := s.codeModeCapabilityKeys(key, entry, found); ck.PrepareEnabled || sk.PrepareEnabled ||
		discoveryToolNames(s.codeModeVisibleTools(key, entry, found, ck, sk))["fs.read"] {
		t.Fatal("unavailable read retained preparation or inner read eligibility")
	}
	s.conversation, s.nativeReadsRemoved = "worker", true
	direct, _ := s.prepareListingFor(key, entry, found)
	if !direct.directNames["fs.read"] || !discoveryToolNames(direct.catalog)["fs.read"] {
		t.Fatal("direct read authority was not projected")
	}
	if direct.ck == innerOnly.ck {
		t.Fatal("catalog cache key coalesced distinct direct read authority")
	}
	s.nativeReadsRemoved = false
	if block, hash, _ := s.codeModeCatalog(key, entry, found); block != innerBlock || hash != innerHash {
		t.Fatal("restored inner authority did not reuse its catalog")
	}
	if len(s.prepareListing.projections) != 2 {
		t.Fatalf("retained auxiliary shapes=%d want=2", len(s.prepareListing.projections))
	}
}

func TestPrepareListingEnforceStable(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	bindPrepareTestCapabilities(t, s, f.hosted)
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeSession)
	entry, found := s.lookupSession(f.hosted)
	before := prepareWireNames(t, s)
	want := map[string]bool{"do": true, prepareTool: true}
	if !reflect.DeepEqual(before, want) {
		t.Fatalf("lead listing=%v want=%v", before, want)
	}
	block, hash, _ := s.codeModeCatalog(f.hosted, entry, found)
	if strings.Contains(block, "git.") || strings.Contains(block, "compact(") {
		t.Fatalf("non-baseline tool leaked into static catalog: %s", block)
	}
	for _, mode := range []string{PrepareModeWarn, PrepareModeShadow, PrepareModeOff} {
		setPrepareMode(t, s, f.hosted, mode, wsconfig.ScopeSession)
		setPrepareConfig(t, s, f.hosted, wsconfig.ItemMCPCodeMode+".all", "off")
		if after := prepareWireNames(t, s); !reflect.DeepEqual(after, before) {
			t.Fatalf("%s listing changed: %v -> %v", mode, before, after)
		}
		after, afterHash, _ := s.codeModeCatalog(f.hosted, entry, found)
		if after != block || afterHash != hash {
			t.Fatalf("%s changed static catalog", mode)
		}
		visible := discoveryToolNames(s.callDiscoveryTools(f.hosted, entry, found))
		if visible[prepareTool] != (mode != PrepareModeOff) {
			t.Fatalf("%s froze live prepare presence", mode)
		}
	}
}

func TestPrepareListingWorkerBaselineAndReporting(t *testing.T) {
	s, lead := doTestServer(t)
	bindPrepareTestCapabilities(t, s, lead)
	enableCatalogMode(t, s, lead)
	setPrepareMode(t, s, lead, PrepareModeEnforce, wsconfig.ScopeGlobal)
	s.conversation = "test"
	s.execCutover = wsagent.BackendClaude
	s.nativeReadsRemoved = true
	s.fileWrites = &wsfs.FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite}
	bindPrepareTestScratch(t, s, lead)
	entry, found := s.lookupSession(lead)
	if _, enforce := s.prepareListingFor(lead, entry, found); !enforce {
		t.Fatal("lead did not latch enforce")
	}
	for _, parented := range []bool{false, true} {
		parent := ""
		if parented {
			parent = lead
		}
		key, err := s.sessions.mint(s.root, roleLeaf, parent)
		if err != nil {
			t.Fatal(err)
		}
		entry, found := s.lookupSession(key)
		projection, enforce := s.prepareListingFor(key, entry, found)
		if !enforce {
			t.Fatal("worker lost listing latch")
		}
		for _, name := range []string{"fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols", "fs.write", "fs.edit"} {
			if !projection.directNames[name] {
				t.Errorf("worker baseline missing %s", name)
			}
		}
		if projection.directNames["mailbox.send"] {
			t.Fatal("reporting tool became direct")
		}
		catalog := discoveryToolNames(projection.catalog)
		if catalog["mailbox.send"] != parented {
			t.Fatalf("parented=%v reporting catalog=%v", parented, catalog["mailbox.send"])
		}
		snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
		if s.prepareReportingExempt(snapshot) != parented || prepareBaseline("mailbox.send", false, false) {
			t.Fatal("reporting exemption changed baseline membership or lineage")
		}
		// The same server previously projected a lead: do not reuse its role.
		block, _, _ := s.codeModeCatalog(key, entry, found)
		if !strings.Contains(block, "fs") {
			t.Fatal("worker inherited lead catalog")
		}
	}
}

func TestPrepareListingNativeAutoDirect(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	bindPrepareTestCapabilities(t, s, f.hosted)
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeSession)
	s.execCutover = wsagent.BackendClaude
	s.exec = func() *execjob.Hosted { return &execjob.Hosted{} }
	s.fileWrites = &wsfs.FileWriteSession{Root: f.root, Cwd: f.root, Authority: wsfs.AuthorityWorkdirWrite}
	bindPrepareTestScratch(t, s, f.hosted)
	s.approvalStrategy = func() string { return string(wsagent.ApprovalStrategyNativeAuto) }
	entry, found := s.lookupSession(f.hosted)
	projection, enforce := s.prepareListingFor(f.hosted, entry, found)
	if !enforce {
		t.Fatal("no enforce listing")
	}
	block, _, _ := s.codeModeCatalog(f.hosted, entry, found)
	for _, name := range []string{"exec.run", "exec.shell", "exec.locked", "exec.write"} {
		if !projection.directNames[name] || !s.isDirectTool(s.connectionDescriptor(), name) ||
			!strings.Contains(block, name+" [direct]") {
			t.Errorf("missing direct route for %s: %s", name, block)
		}
		if strings.Contains(block, "function "+strings.TrimPrefix(name, "exec.")+"(") {
			t.Errorf("direct-only %s has an inner declaration", name)
		}
	}
	if projection.directNames["exec.list"] {
		t.Fatal("non-D exec tool entered lead baseline")
	}
	inner := discoveryToolNames(s.codeModeDiscoveryTools(f.hosted, entry, found))
	call := discoveryToolNames(s.callDiscoveryTools(f.hosted, entry, found))
	if inner["exec.run"] || !call["exec.run"] || !inner["git.status"] {
		t.Fatal("static narrowing changed unconstrained discovery")
	}
}

func TestPrepareListingBoundedIdentityCache(t *testing.T) {
	s, key := doTestServer(t)
	bindPrepareTestCapabilities(t, s, key)
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	s.env = newProcEnv(append(s.environ(), wsagent.EnvAgentSessionKey+"="+key))
	before := prepareWireNames(t, s)
	for i := 0; i < 66; i++ {
		child, err := s.sessions.mint(s.root, roleLeaf, key)
		if err != nil {
			t.Fatal(err)
		}
		entry, found := s.lookupSession(child)
		s.prepareListingFor(child, entry, found)
	}
	if len(s.prepareListing.projections) != 1 || len(s.prepareListing.order) != 1 {
		t.Fatal("identical auxiliary authority shapes retained distinct identities")
	}
	setPrepareMode(t, s, key, PrepareModeOff, wsconfig.ScopeGlobal)
	if s.prepareListing.connection == nil || !reflect.DeepEqual(prepareWireNames(t, s), before) {
		t.Fatal("auxiliary renders evicted the connection's static listing")
	}
}

func TestPrepareDocLockedSchemasAndLiveMode(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	bindPrepareTestCapabilities(t, s, f.hosted)
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeSession)
	if _, err := s.sessions.updatePrepareLedger(f.hosted, func(l *PrepareLedger) error {
		l.EnforceConfirmed = true
		l.UnlockedTools = []string{"doc"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var detail map[string]any
	docJSON(t, s, f.hosted, map[string]any{"tool": "git.status"}, &detail)
	if detail["locked"] != true || !strings.Contains(detail["brief"].(string), prepareDocLockMarker) {
		t.Fatalf("locked detail=%v", detail)
	}
	for _, field := range []string{"input_schema", "signature", "parameters", "returns"} {
		if _, exists := detail[field]; exists {
			t.Errorf("locked tool leaked %s", field)
		}
	}
	entry, found := s.lookupSession(f.hosted)
	text := doResponseText(s.handleDoc(nil, map[string]any{"tool": "git.status"}, f.hosted, entry, found))
	if !strings.Contains(text, prepareDocLockMarker) || strings.Contains(text, "session_key") {
		t.Fatalf("locked text=%q", text)
	}
	overview := docList(t, s, f.hosted, nil)
	if !slices.ContainsFunc(overview.Tools, func(e docEntry) bool { return e.CanonicalName == "git.status" && e.Locked }) {
		t.Fatal("overview omitted eligible locked tool")
	}
	if _, err := s.sessions.updatePrepareLedger(f.hosted, func(l *PrepareLedger) error {
		l.UnlockedTools = []string{"doc", "git.status"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	detail = nil
	docJSON(t, s, f.hosted, map[string]any{"tool": "git.status"}, &detail)
	if detail["locked"] != nil || detail["input_schema"] == nil {
		t.Fatalf("unlocked detail=%v", detail)
	}
	for _, mode := range []string{PrepareModeOff, PrepareModeWarn, PrepareModeShadow} {
		setPrepareMode(t, s, f.hosted, mode, wsconfig.ScopeSession)
		detail = nil
		docJSON(t, s, f.hosted, map[string]any{"tool": "git.diff"}, &detail)
		if detail["locked"] != nil || detail["input_schema"] == nil {
			t.Fatalf("%s changed legacy docs=%v", mode, detail)
		}
	}
}

func TestPrepareRoleTier0ReadOnly(t *testing.T) {
	s, lead := doTestServer(t)
	bindPrepareTestCapabilities(t, s, lead)
	enableCatalogMode(t, s, lead)
	setPrepareMode(t, s, lead, PrepareModeEnforce, wsconfig.ScopeGlobal)
	key, err := s.sessions.mint(s.root, roleLeaf, lead)
	if err != nil {
		t.Fatal(err)
	}
	s.env = newProcEnv(append(s.environ(), wsagent.EnvAgentSessionKey+"="+key, wsagent.EnvPermissionLevel+"=read-only"))
	s.conversation, s.execCutover, s.nativeReadsRemoved = "test", wsagent.BackendClaude, true
	s.fileWrites = &wsfs.FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityReadOnly}
	bindPrepareTestScratch(t, s, lead)
	want := map[string]bool{
		"do": true, prepareTool: true, "fs.read": true, "fs.grep": true,
		"fs.list": true, "fs.glob": true, "code.symbols": true,
	}
	if listed := prepareWireNames(t, s); !reflect.DeepEqual(listed, want) {
		t.Fatalf("read-only baseline=%v want=%v", listed, want)
	}
}

func TestPrepareDocDirectOnly(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	bindPrepareTestCapabilities(t, s, f.hosted)
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeSession)
	s.execCutover = wsagent.BackendClaude
	s.exec = func() *execjob.Hosted { return &execjob.Hosted{} }
	s.approvalStrategy = func() string { return string(wsagent.ApprovalStrategyNativeAuto) }
	if _, err := s.sessions.updatePrepareLedger(f.hosted, func(l *PrepareLedger) error {
		l.EnforceConfirmed = true
		l.UnlockedTools = []string{"doc"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var detail map[string]any
	docJSON(t, s, f.hosted, map[string]any{"tool": "exec.run"}, &detail)
	if detail["locked"] != true || detail["input_schema"] != nil {
		t.Fatalf("direct-only locked detail=%v", detail)
	}
	if _, err := s.sessions.updatePrepareLedger(f.hosted, func(l *PrepareLedger) error {
		l.UnlockedTools = []string{"doc", "exec.run"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	detail = nil
	docJSON(t, s, f.hosted, map[string]any{"tool": "exec.run"}, &detail)
	if detail["locked"] != nil || detail["input_schema"] == nil || detail["tier"] != float64(ToolTierDirect) {
		t.Fatalf("direct-only unlocked detail=%v", detail)
	}
}
