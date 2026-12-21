package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
)

func TestExecAsyncTurnEndContract(t *testing.T) {
	t.Parallel()

	for _, outcome := range []execjob.HostedOutcome{execjob.OutcomeAsync, execjob.OutcomeConverted} {
		text := launchHeader(execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ID: "job"}, Outcome: outcome})
		for _, want := range []string{"exec id job", "Do not call sleep or poll", "end your turn immediately", "daemon", "completion message"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%q missing %q", text, want)
			}
		}
	}
	for _, tool := range execFSWebTools() {
		if tool["name"] != "exec.shell" && tool["name"] != "exec.run" {
			continue
		}
		text := tool["description"].(string)
		// exec.shell carries the compact async wording; exec.run retains
		// the long form. Both must tell the caller completion wakes it
		// and not to poll.
		wants := map[string][]string{
			"exec.shell": {"Async wakes you", "do not poll"},
			"exec.run":   {"Async completion wakes you", "end your turn without polling"},
		}[tool["name"].(string)]
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%s missing %q", tool["name"], want)
			}
		}
	}
}
