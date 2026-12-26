package wsagent

import (
	"os"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
)

// TestWorkerExecComposerLeadUnchanged: a user's `!` command runs under the
// lead connection's own environment, or the daemon's before one exists, and
// gains no worker identity.
func TestWorkerExecComposerLeadUnchanged(t *testing.T) {
	for _, name := range workerIdentityNames {
		t.Setenv(name, "")
	}
	ready := make(chan struct{})
	r := &Runner{mcpTokenOf: map[string]string{"lead": "synthetic"}, mcpTokens: map[string]*mcpToken{"synthetic": {
		hello: wsdashboard.ProxyHello{Env: map[string]string{"PATH": "/lead/bin", "KEEP": "1"}}, ready: ready,
	}}}
	for id, want := range map[string][]string{"lead": os.Environ(), "unconnected": os.Environ()} {
		if !slices.Equal(r.composerEnviron(id), want) {
			t.Errorf("%s: not the daemon's environment before the connection is ready", id)
		}
	}
	close(ready)
	got := r.composerEnviron("lead")
	if !slices.Equal(got, []string{"KEEP=1", "PATH=/lead/bin"}) {
		t.Error("not the lead connection's environment")
	}
	if wsharnessenv.IsWorker(got) {
		t.Error("the lead gained a worker identity")
	}
}
