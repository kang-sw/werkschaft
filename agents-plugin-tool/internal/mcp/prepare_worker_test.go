package mcp

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestPrepareWorkerTriggerNativeRender(t *testing.T) {
	for _, tc := range []struct {
		name                                                     string
		parent, address, closed, invalid, mailboxOff, ineligible bool
	}{
		{name: "delivered-address", parent: true, address: true},
		{name: "parent-without-address", parent: true},
		{name: "absent-parent"},
		{name: "closed-parent", parent: true, address: true, closed: true},
		{name: "invalid-parent-address", parent: true, address: true, invalid: true},
		{name: "mailbox-false", parent: true, address: true, mailboxOff: true},
		{name: "ineligible-mailbox", parent: true, address: true, ineligible: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, key := doTestServer(t)
			bindPrepareTestCapabilities(t, s, key)
			enableCatalogMode(t, s, key)
			setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
			s.env = newProcEnv(append(s.environ(), envNamespace+"=custom", wsagent.EnvPermissionLevel+"=workdir-write"))
			parent := wsagent.Record{WSKey: key, ReplyID: wsmailbox.ReplyID(key), Root: s.root, Lead: true}
			if !tc.address {
				parent.ReplyID = ""
			}
			if tc.invalid {
				parent.ReplyID = "bad/address"
			}
			if tc.closed {
				parent.ClosedAt = "2026-12-29T00:00:00Z"
			}
			records := newTestRecordReader()
			// Store under the authoritative lookup key, including malformed snapshots.
			records.mu.Lock()
			records.records = map[string]wsagent.Record{wsmailbox.ReplyID(key): parent}
			records.mu.Unlock()
			s.recordReader = records
			if tc.ineligible {
				s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,prepare,fs.read,fs.grep"))
			}
			root, err := s.resolveRsrcRoot("")
			if err != nil {
				t.Fatal(err)
			}
			if tc.mailboxOff || tc.name == "delivered-address" {
				data := []byte(fmt.Sprintf("---\nkind: render\nrole: leaf\ntier: small\nmailbox: %t\n---\nInspect only.\n", !tc.mailboxOff))
				root = fstest.MapFS{
					"manifest.json":            &fstest.MapFile{Data: []byte(fmt.Sprintf(`{"schema_version":1,"files":{"ops-runner/ops-runner.md":"%x"}}`, sha256.Sum256(data)))},
					"ops-runner/ops-runner.md": &fstest.MapFile{Data: data},
				}
			}
			parentKey := ""
			if tc.parent {
				parentKey = key
			}
			body, _, err := renderPlaybookBodyGrouped(s, key, "", root, "ops-runner", "", nil, s.configOptions(), s.root, parentKey, "", nil, "", false)
			if err != nil {
				t.Fatal(err)
			}
			reporting := tc.name == "delivered-address"
			contract := wsagent.RenderWorkerPrepare(wsagent.WorkerPrepareContext{Authority: wsagent.PermissionWorkdirWrite, McpNamespace: "custom", Reporting: reporting, AuthorityCeiling: true})
			if strings.Count(body, contract) != 1 || strings.Contains(contract, "{{") {
				t.Fatalf("native shared contract not expanded: %s", body)
			}
			if strings.Contains(body, "pre-unlocked") != reporting || strings.Contains(body, "ws.mailbox_send") != reporting {
				t.Fatalf("native reporting disagrees with proven delivered address: %s", body)
			}
			if reporting && !strings.Contains(body, "id:"+parent.ReplyID) {
				t.Fatal("reporting address not delivered")
			}
			child := extractSplicedKey(t, body)
			entry, found := s.lookupSession(child)
			snapshot := s.livePrepareEligibilitySnapshot(child, entry, found)
			if !found || entry.parent != parentKey || snapshot.ck.ReadOnly {
				t.Fatal("non-hosted worker inferred read-only authority instead of connection ceiling")
			}
			if strings.Index(body, child) > strings.Index(body, contract) {
				t.Fatal("worker key must precede the contract")
			}
		})
	}
}

func TestPrepareWorkerTriggerNativeLegacyAndBodies(t *testing.T) {
	s, key := doTestServer(t)
	s.fileWrites = &wsfs.FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityFull}
	bindPrepareTestCapabilities(t, s, key)
	enableCatalogMode(t, s, key)
	s.recordReader = newTestRecordReader()
	root, err := s.resolveRsrcRoot("")
	if err != nil {
		t.Fatal(err)
	}
	render := func(mode string, resources fs.FS, name string, self bool) string {
		t.Helper()
		setPrepareMode(t, s, key, mode, wsconfig.ScopeGlobal)
		body, _, err := renderPlaybookBodyGrouped(s, key, "", resources, name, "", nil, s.configOptions(), "", "", "", nil, "", self)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	legacy := render(PrepareModeOff, root, "ops-runner", false)
	for _, mode := range []string{PrepareModeShadow, PrepareModeWarn} {
		if body := render(mode, root, "ops-runner", false); body != legacy {
			t.Fatalf("%s changed legacy bytes", mode)
		}
	}
	active := render(PrepareModeEnforce, root, "ops-runner", false)
	contract := wsagent.RenderWorkerPrepare(wsagent.WorkerPrepareContext{Authority: wsagent.PermissionFull, McpNamespace: s.runtimeNamespace(), AuthorityCeiling: true})
	if strings.Count(active, contract) != 1 || strings.Replace(active, contract+"\n", "", 1) != legacy {
		t.Fatal("enforce modified the intact worker playbook body")
	}
	selfLegacy := render(PrepareModeOff, root, "ops-runner", true)
	if got := render(PrepareModeEnforce, root, "ops-runner", true); got != selfLegacy {
		t.Fatal("self render received worker contract")
	}
	for _, name := range []string{"whiteboard-executor", "whiteboard-explore"} {
		before := render(PrepareModeOff, root, name, false)
		if after := render(PrepareModeEnforce, root, name, false); after != before {
			t.Fatalf("%s lost exemption", name)
		}
	}
	exploreLegacy := render(PrepareModeOff, root, "explore", false)
	exploreActive := render(PrepareModeEnforce, root, "explore", false)
	if strings.Count(exploreActive, contract) != 1 || strings.Replace(exploreActive, contract+"\n", "", 1) != exploreLegacy {
		t.Fatal("role-less explore did not retain its body and connection ceiling")
	}
	if strings.Contains(exploreActive, "session_key:") || strings.Contains(exploreActive, "pre-unlocked") {
		t.Fatal("role-less explore acquired a credential or reporting claim")
	}
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", "off", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if got := render(PrepareModeEnforce, root, "ops-runner", false); got != legacy {
		t.Fatal("degraded enforce changed legacy bytes")
	}
}

func TestPrepareWorkerTriggerHostedProjection(t *testing.T) {
	for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		for _, reporting := range []bool{false, true} {
			t.Run(mode+map[bool]string{false: "/no-report", true: "/report"}[reporting], func(t *testing.T) {
				s, key, records := matrixRole(t, "WriteWorker", wsflowmode.ModeWSFlow, mode, false)
				entry, _ := s.lookupSession(key)
				rec, _ := records.RecordByReplyID(s.conversation)
				rec.Parent = &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: wsmailbox.ReplyID(entry.parent)}
				rec.ResolvedDefinition = &wsagent.Profile{WSTools: append([]string(nil), wsagent.AgentWSTools...)}
				if !reporting {
					rec.Parent.ReplyID = ""
				}
				records.Set(rec)
				render := HostedRender{Harness: wsagent.BackendClaude, Conversation: s.conversation, Records: records, ExecCutover: s.execCutover, FileWrites: s.fileWrites, NativeReadsRemoved: true}
				projection, err := RenderWorkerToolProjection(s.environ(), s.root, render, key, wsagent.AgentWSTools)
				if err != nil {
					t.Fatal(err)
				}
				if projection.PrepareReporting != (mode == PrepareModeEnforce && reporting) {
					t.Fatalf("projection reporting=%v mode=%s reporting=%v", projection.PrepareReporting, mode, reporting)
				}
			})
		}
	}
}

func TestPrepareWorkerTriggerHostedRenderNoInjection(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, wsagent.BuiltinBackendRegistrations())
	enableCatalogMode(t, s, f.hosted)
	setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeGlobal)
	if !s.agentListed() || !s.toolAllowed("agent.spawn") || !s.connectionDescriptor().playbookCommands {
		t.Fatal("fixture must be a daemon-delegating hosted connection")
	}
	root, err := s.resolveRsrcRoot("")
	if err != nil {
		t.Fatal(err)
	}
	body, _, err := renderPlaybookBodyGrouped(s, f.hosted, "", root, "ops-runner", "", nil, s.configOptions(), s.root, f.hosted, "", nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(body) == "" || !strings.Contains(body, wsagent.PlaybookMetaMarker("ops-runner", "delegate")) {
		t.Fatal("fixture must deliver a nonempty worker playbook render")
	}
	if strings.Contains(body, "## Worker Contract & ") {
		t.Fatal("daemon-agent playbook render injected a duplicate worker contract")
	}
	// Inspecting the canonical resource remains independent of the new block.
	if _, err := wsrsrc.LoadPartsFS(root, "ops-runner", "", "", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareWorkerTriggerAuthorityCeiling(t *testing.T) {
	for _, tc := range []struct {
		name, permission string
		files            *wsfs.FileWriteSession
		want             wsagent.PermissionLevel
	}{
		{name: "implicit-full", want: wsagent.PermissionFull},
		{name: "unknown", permission: "future-mode", want: wsagent.PermissionReadOnly},
		{name: "read-only", permission: "read-only", want: wsagent.PermissionReadOnly},
		{name: "static-files-read-only", permission: "full", files: &wsfs.FileWriteSession{Authority: wsfs.AuthorityReadOnly}, want: wsagent.PermissionReadOnly},
		{name: "static-files-write", files: &wsfs.FileWriteSession{Authority: wsfs.AuthorityWorkdirWrite}, want: wsagent.PermissionWorkdirWrite},
		{name: "static-files-unknown", permission: "full", files: &wsfs.FileWriteSession{}, want: wsagent.PermissionReadOnly},
		{name: "live-files-read-only", permission: "full", files: &wsfs.FileWriteSession{CurrentAuthority: func() wsfs.Authority { return wsfs.AuthorityReadOnly }}, want: wsagent.PermissionReadOnly},
		{name: "immutable", permission: "full", files: &wsfs.FileWriteSession{Authority: wsfs.AuthorityReadOnly}, want: wsagent.PermissionReadOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, key := doTestServer(t)
			s.env = newProcEnv(append(s.environ(), wsagent.EnvPermissionLevel+"="+tc.permission))
			s.fileWrites = tc.files
			if tc.name == "immutable" && !s.immutableReadOnlyWorker() {
				t.Fatal("fixture is not immutable read-only")
			}
			if got := s.prepareWorkerAuthority(); got != tc.want {
				t.Fatalf("authority=%s want=%s key=%s", got, tc.want, key)
			}
		})
	}
}
