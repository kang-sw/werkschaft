package mcp

import (
	"crypto/sha256"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

type installedSectionReader struct {
	*testRecordReader
	key      string
	sections map[string][32]byte
}

func (r *installedSectionReader) InstalledLeadSection(key, name, body string) bool {
	want, ok := r.sections[name]
	return key == r.key && ok && want == sha256.Sum256([]byte(strings.TrimSpace(body)))
}

func TestCorePlaybookReadRequiresInstalledSection(t *testing.T) {
	for _, mode := range []string{"off", "on"} {
		t.Run(mode, func(t *testing.T) { corePlaybookInstalledSection(t, mode) })
	}
}

func corePlaybookInstalledSection(t *testing.T, mode string) {
	regs := descriptorRegistrations()
	reg := regs[wsagent.BackendClaude]
	reg.PlaybookCommands = true
	regs[wsagent.BackendClaude] = reg
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, regs)
	if resp := callToolWithKey(t, s, 1, f.hosted, "config.tune", map[string]any{"key": "workflow.whiteboard_enabled", "value": mode}); isToolError(resp) {
		t.Fatal(resp)
	}
	t.Cleanup(func() { drainMCPBackground(t) })
	manual, err := RenderLeadManual(os.Environ(), f.root, HostedRender{Harness: "claude", PlaybookCommands: true}, f.hosted)
	if err != nil {
		t.Fatal(err)
	}
	if standaloneQueue := strings.Contains(manual, "\n# Open Decision Queue\n"); standaloneQueue != (mode == "off") {
		t.Fatalf("whiteboard %s: standalone queue present = %v", mode, standaloneQueue)
	}
	if boardSync := strings.Contains(manual, "omit standalone chat ODQ response block"); boardSync != (mode == "on") {
		t.Fatalf("whiteboard %s: board sync present = %v", mode, boardSync)
	}
	reader := &installedSectionReader{testRecordReader: f.records, key: f.hosted, sections: wsrsrc.LeadSectionHashes(manual)}
	if len(reader.sections) != 4 {
		t.Fatalf("installed sections = %v", reader.sections)
	}
	s.recordReader = reader
	for _, name := range []string{"lead-ticket", "lead-delegate", "lead-run", "lead-review"} {
		t.Run(name, func(t *testing.T) {
			got, err := s.readPlaybook(name, f.hosted, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := wsrsrc.LeadSectionPointer(name, "/"+name) + "\n\nIf the workflow manual is not in your context, load it with workflow_manual first."
			if got != want {
				t.Fatalf("read = %q, want %q", got, want)
			}
			// The dashboard renderer returns a body for the runner's own
			// installed-section check, never an untyped pointer sentinel.
			t.Cleanup(func() { drainMCPBackground(t) })
			full, err := RenderLeadPlaybook(os.Environ(), f.root, HostedRender{Harness: "claude", PlaybookCommands: true, Records: reader}, f.hosted, name)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(full, "## ") || strings.Contains(full, "If the workflow manual") {
				t.Fatalf("command body = %q", full)
			}
			for _, key := range []string{"", f.leadChild} {
				body, err := s.readPlaybook(name, key, nil)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(body, "## ") {
					t.Fatalf("keyless/child read redirected: %q", body)
				}
			}
			old := reader.sections[name]
			reader.sections[name] = sha256.Sum256([]byte("custom override"))
			body, err := s.readPlaybook(name, f.hosted, nil)
			if err != nil {
				t.Fatal(err)
			}
			if body != full {
				t.Fatal("changed override must preserve full-body expansion")
			}
			delete(reader.sections, name)
			body, err = s.readPlaybook(name, f.hosted, nil)
			if err != nil || body != full {
				t.Fatalf("unconfirmed manual: %q, %v", body, err)
			}
			reader.sections[name] = old
		})
	}
	// Even a reader that knows a hosted snapshot cannot redirect a standalone
	// or old-plugin connection carrying that same key.
	t.Setenv(envHostedSession, "")
	standalone := NewServer(f.root, "test")
	t.Cleanup(standalone.Close)
	standalone.recordReader = reader
	for _, name := range []string{"lead-ticket", "lead-delegate", "lead-run", "lead-review"} {
		body, err := standalone.readPlaybook(name, f.hosted, nil)
		if err != nil || !strings.HasPrefix(body, "## ") {
			t.Fatalf("standalone %s: %q, %v", name, body, err)
		}
	}
}

func TestCoreWrappersRenderCleanly(t *testing.T) {
	t.Parallel()
	env := parallelMailboxEnv(t)
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Env: env})
	t.Cleanup(s.Close)
	for _, name := range []string{"lead-ticket", "lead-delegate", "lead-run", "lead-review"} {
		body, err := s.readPlaybook(name, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(body, "## ") || strings.Contains(body, "{{.") {
			t.Fatalf("unclean wrapper %s: %q", name, body)
		}
		if name == "lead-run" && !strings.Contains(body, "### Risk Rubric\n") {
			t.Fatal("run wrapper lost its risk rubric")
		}
	}
}
