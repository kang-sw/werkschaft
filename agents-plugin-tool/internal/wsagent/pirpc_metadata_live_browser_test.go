//go:build browser

package wsagent

import (
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// PIRPC_LIVE_CATALOG=1 go test -tags browser ./internal/wsagent -count=1 -v -run '^TestPiRPCMetadataLiveCatalog$'
// Only the public model list is fetched. Both probe and fold route to local fixtures.
func TestPiRPCMetadataLiveCatalog(t *testing.T) {
	if os.Getenv("PIRPC_LIVE_CATALOG") != "1" {
		t.Skip("set PIRPC_LIVE_CATALOG=1 to request the public OpenRouter catalog")
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	home := t.TempDir()
	b := PiRPCBackend{catalog: &openRouterCatalog{}, ResolveHome: func() string { return home }}
	if _, err := b.catalog.load(ctx); err != nil {
		t.Fatal(err)
	}
	m := b.modelMetadata(ctx, home, "", piDeepSeekModel)
	if m == nil || m.Source != "catalog" || m.ID != piDeepSeek || m.ContextWindow < 1_000_000 || m.MaxTokens <= 0 || m.MaxTokens == 235929 || m.Cost == nil {
		t.Fatalf("check current public metadata: %+v", m)
	}
	t.Logf("model=%s source=%s window=%d maxTokens=%d rates/M=%+v", m.ID, m.Source, m.ContextWindow, m.MaxTokens, m.Cost)
	checkPiSinglePass(t, b, piDeepSeek, int(m.ContextWindow))
}
