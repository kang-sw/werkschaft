package wsagent

import (
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestHostedCoreCommandInstalledSections(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"installed", "missing section", "render failed", "no renderer", "custom override"} {
		t.Run(state, func(t *testing.T) {
			h := newLeadHarness(t)
			setNativeLeadCompaction(t, h)
			reg := h.opts.Backends[BackendClaude]
			reg.PlaybookCommands = true
			h.opts.Backends[BackendClaude] = reg
			bodies := map[string]string{
				"lead-ticket":   "## Ticket (/lead-ticket)\n\nTicket rules.",
				"lead-delegate": "## Delegate (/lead-delegate)\n\nDelegate rules.",
				"lead-run":      "## Run (/lead-run)\n\nRun rules.\n\n### Risk Rubric\n\nAll axes.",
				"lead-review":   "## Review (/lead-review)\n\nReview rules.",
			}
			var commands []wslive.SlashCommand
			manual := "# Manual"
			for _, name := range []string{"lead-ticket", "lead-delegate", "lead-run", "lead-review"} {
				commands = append(commands, wslive.SlashCommand{Name: name})
				manual += "\n\n" + bodies[name]
			}
			if state == "missing section" {
				manual = "# Manual\nNo core flows."
			}
			h.opts.PlaybookCommands = func() ([]wslive.SlashCommand, error) { return commands, nil }
			h.opts.LeadManual = func(string, string, string) (string, error) {
				if state == "render failed" {
					return manual, errors.New("manual failed")
				}
				return manual, nil
			}
			if state == "no renderer" {
				h.opts.LeadManual = nil
			}
			h.opts.ExpandCommand = func(_, _, _, name string) (string, error) {
				body := bodies[name]
				if state == "custom override" {
					body += "\nCustom override."
				}
				return body, nil
			}
			h.start()
			id, _ := h.runLead("start")
			c := h.runner.conv(id)
			for _, name := range []string{"lead-ticket", "lead-delegate", "lead-run", "lead-review"} {
				var got string
				var ok bool
				c.do(func() { got, ok = c.playbookTurn(wsinbox.Command{Name: name, Args: "ticket-x --flag"}) })
				if !ok || !strings.Contains(got, "ticket-x --flag") {
					t.Fatalf("arguments lost: %q", got)
				}
				if state == "installed" {
					heading, _, _ := strings.Cut(bodies[name], "\n")
					want := "The user ran the `/" + name + "` command with these arguments:\n\nticket-x --flag\n\nApply `" + heading + "` in your workflow manual to this request."
					if got != want {
						t.Fatalf("command = %q, want %q", got, want)
					}
				} else if !strings.Contains(got, "<playbook name=\""+name+"\">") {
					t.Fatalf("unconfirmed or changed manual needs the body: %q", got)
				}
			}
			// An attach after daemon restart has no installed snapshot.
			c.do(func() { c.setStatus(func() { c.installedLeadSections = nil }) })
			if h.runner.InstalledLeadSection(h.record(id).WSKey, "lead-run", bodies["lead-run"]) {
				t.Fatal("a rejoined process was assumed to have the new manual")
			}
		})
	}
}
