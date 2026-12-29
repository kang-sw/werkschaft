package wsagent

import (
	"os"
	"strings"
	"testing"
)

func TestPrepareWorkerTriggerTemplate(t *testing.T) {
	for _, authority := range []PermissionLevel{PermissionReadOnly, PermissionWorkdirWrite, PermissionFull} {
		for _, reporting := range []bool{false, true} {
			for _, ceiling := range []bool{false, true} {
				body := RenderWorkerPrepare(WorkerPrepareContext{Authority: authority, McpNamespace: "custom", Reporting: reporting, AuthorityCeiling: ceiling})
				if strings.Contains(body, "{{") || strings.Contains(body, "<!--") || strings.Contains(body, "ws/") {
					t.Fatalf("unexpanded namespace or authoring text: %s", body)
				}
				if !strings.Contains(body, "custom/prepare") || !strings.Contains(body, string(authority)) || !strings.Contains(body, "custom/do") {
					t.Fatal("namespace/authority substitution missing")
				}
				if strings.Contains(body, "ws.mailbox_send") != reporting || strings.Contains(body, "pre-unlocked") != reporting {
					t.Fatal("reporting variant disagrees with proven reporting")
				}
				if strings.Contains(body, "ceiling") != ceiling || !strings.Contains(body, "direct top-level") || !strings.Contains(body, "force_redeliver") {
					t.Fatal("authority or direct-call variant missing")
				}
				if n := len(strings.Fields(body)); n < 200 || n > 330 {
					t.Fatalf("bounded worker variant contains %d words", n)
				}
			}
		}
	}
}

func TestPrepareWorkerTriggerComposition(t *testing.T) {
	rec := Record{Root: t.TempDir(), WSKey: "worker", Parent: &ParentRef{Kind: ParentLead, ReplyID: "parent"}}
	p := Profile{WSTools: []string{"do", "prepare", "mailbox.send"}}
	const system = "Intact worker body."
	read := func(mode string) string {
		t.Helper()
		path, _, err := composeInstructionsWithPrepare(t.TempDir(), rec, p, PermissionReadOnly, false, system, "", hostedSpawnSteer, "", "", WorkerToolProjection{PrepareMode: mode, PrepareReporting: true})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	legacy := read("")
	for _, mode := range []string{"off", "shadow", "warn"} {
		if body := read(mode); body != legacy {
			t.Fatalf("%s changed legacy instruction bytes", mode)
		}
	}
	body := read("enforce")
	contract := RenderWorkerPrepare(WorkerPrepareContext{Authority: PermissionReadOnly, McpNamespace: ReservedMCPServer, Reporting: true})
	if strings.Count(body, contract) != 1 || !strings.Contains(body, system) || !strings.Contains(body, "id:parent") {
		t.Fatalf("shared contract, intact playbook or delivered address missing: %s", body)
	}
}

func TestPrepareWorkerTriggerReporting(t *testing.T) {
	for _, mode := range []string{"off", "shadow", "warn", "enforce"} {
		for _, tc := range []struct {
			name, address                   string
			noParent, noMailbox, ineligible bool
		}{
			{name: "available", address: "parent"},
			{name: "absent-parent", noParent: true},
			{name: "absent-address"},
			{name: "whitespace-address", address: "  "},
			{name: "invalid-address", address: "bad/address"},
			{name: "mailbox-false", address: "parent", noMailbox: true},
			{name: "ineligible", address: "parent", ineligible: true},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				rec := Record{Root: t.TempDir(), WSKey: "worker"}
				if !tc.noParent {
					rec.Parent = &ParentRef{Kind: ParentLead, ReplyID: tc.address}
				}
				p := Profile{WSTools: []string{"do", "prepare", "mailbox.send", AgentSpawnPlaybookTool}}
				system := "Previous playbook mentions id:untrusted."
				if tc.noMailbox {
					system = PlaybookNoMailboxMarker + "\n" + system
				}
				if tc.ineligible {
					p.WSTools = []string{"do", "prepare", AgentSpawnPlaybookTool}
				}
				projection := WorkerToolProjection{PrepareMode: mode, PrepareReporting: !tc.ineligible}
				path, _, err := composeInstructionsWithPrepare(t.TempDir(), rec, p, PermissionWorkdirWrite, false, system, "", hostedSpawnSteer, "", "", projection)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				body := string(raw)
				reporting := tc.name == "available"
				if strings.Contains(body, hostedMailboxCodeModeHint) != reporting || strings.Contains(body, "id:parent") != reporting {
					t.Fatalf("legacy steering disagrees with reporting=%v: %s", reporting, body)
				}
				if mode == "enforce" && (strings.Contains(body, "pre-unlocked") != reporting || strings.Contains(body, "ws.mailbox_send") != reporting) {
					t.Fatalf("skeleton reporting disagrees with reporting=%v: %s", reporting, body)
				}
			})
		}
	}
}

func TestPrepareWorkerTriggerExempt(t *testing.T) {
	for _, tc := range []struct {
		name              string
		lead              bool
		profile, playbook string
	}{
		{name: "lead", lead: true},
		{name: "selector", profile: "prepare-selector"},
		{name: "sidecar", playbook: "whiteboard-executor"},
		{name: "explorer", playbook: "whiteboard-explore"},
		{name: "companion", profile: "companion-work"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := Record{Lead: tc.lead, Profile: tc.profile, Playbook: tc.playbook, Root: t.TempDir(), WSKey: "worker"}
			path, _, err := composeInstructionsWithPrepare(t.TempDir(), rec, Profile{WSTools: []string{"do"}}, PermissionReadOnly, false, "Body", "", "", "", "", WorkerToolProjection{PrepareMode: "enforce"})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "/prepare") {
				t.Fatal("exempt helper received worker skeleton")
			}
		})
	}
}

func TestPrepareWorkerTriggerLaunch(t *testing.T) {
	backend := &fakeBackend{}
	h, _, child, _, _ := rootFoldHarness(t, backend)
	h.runner.opts.WorkerToolProjection = func(string, string, string, []string, PermissionLevel, bool, WorkerToolExposure) (WorkerToolProjection, error) {
		return WorkerToolProjection{DirectTools: []string{"do", "prepare"}, PrepareMode: "enforce", Narrowed: true, PrepareReporting: true}, nil
	}
	def := Profile{Backend: BackendClaude, WSTools: []string{"do", "prepare", "mailbox.send"}}
	if err := h.runner.writePermissionSelection(child.id, child.dir, PermissionWorkdirWrite); err != nil {
		t.Fatal(err)
	}
	var err error
	child.do(func() { child.stopProcess(""); err = child.startWorker(child.record(), def, false) })
	if err != nil {
		t.Fatal(err)
	}
	spec := backend.start(0)
	raw, err := os.ReadFile(spec.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	want := RenderWorkerPrepare(WorkerPrepareContext{Authority: PermissionWorkdirWrite, Reporting: true})
	if spec.prepareMode != "enforce" || !strings.Contains(string(raw), want) {
		t.Fatalf("real worker launch did not carry projection reporting: %s", raw)
	}
}
