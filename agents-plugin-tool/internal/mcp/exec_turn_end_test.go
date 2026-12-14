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
		for _, want := range []string{"Async completion wakes you", "end your turn without polling"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s missing %q", tool["name"], want)
			}
		}
	}
}
