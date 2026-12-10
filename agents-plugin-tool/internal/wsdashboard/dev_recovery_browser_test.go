//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestDevRecoveryNativeFormBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium native form acceptance")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	f := startPageFixture(t)
	dash, _ := devSource(t)
	if err := os.WriteFile(dash("dashboard.tmpl"), []byte("{{if}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	cookie := localhostTestCookie(t, f.d)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/dev-recovery.browser.cjs", f.base, cookie.Name, cookie.Value).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium EMS native form: %v", err)
	}
	if wsdevassets.Current().Root != nil {
		t.Fatal("native form did not revert the source")
	}
}
