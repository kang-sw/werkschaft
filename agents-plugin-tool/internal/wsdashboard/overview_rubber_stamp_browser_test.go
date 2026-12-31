//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestOverviewRubberStampBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("headless browser and isolated board")
	}
	wstestutil.RequirePlaywright(t)
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			server := serveStampBrowser(t, `<wb:topic name="topic-other" label="다른 토픽"><wb:log>진행</wb:log></wb:topic>`)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, "node", "testdata/overview-rubber-stamp.browser.cjs", server.URL, theme).CombinedOutput()
			t.Logf("%s", out)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
