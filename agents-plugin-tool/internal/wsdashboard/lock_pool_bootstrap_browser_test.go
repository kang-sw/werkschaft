//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// Execute the complete assembled script until the first dashboard boot frame.
// The full function body must compile: declarations in a later generated
// fragment can otherwise hoist and shadow window before boot even reaches it.
func TestLockPoolDashboardBootstrapNode(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node unavailable")
	}
	_, err := generatedAssetFrom(nil, "lock-pool-classic.mjs")
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run")
	}
	if err != nil {
		t.Fatal(err)
	}
	built, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatal(err)
	}
	const probe = `
 const vm = require('node:vm'), fs = require('node:fs'), assert = require('node:assert/strict');
 const source = fs.readFileSync(0, 'utf8');
 const sentinel = new Error('dashboard boot frame reached');
 const browserWindow = {};
 const env = vm.createContext({window:browserWindow, document:{documentElement:{}}, requestAnimationFrame(){throw sentinel;}});
 let caught;
 try { vm.runInContext(source, env, {timeout:1000}); } catch (err) { caught=err; }
 assert.equal(caught, sentinel, 'assembled dashboard must reach boot without shadowing the browser window');
 assert.equal(browserWindow.wsDashboardBooting, true);
 `
	for label, source := range map[string]string{"external": string(built.data.Script), "inline": string(built.data.InlineScript)} {
		t.Run(label, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			cmd := exec.CommandContext(ctx, "node", "-e", probe)
			cmd.Stdin = strings.NewReader(source)
			var output bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &output
			if err := cmd.Run(); err != nil {
				t.Fatalf("assembled bootstrap: %v: %s", err, output.String())
			}
		})
	}
}
