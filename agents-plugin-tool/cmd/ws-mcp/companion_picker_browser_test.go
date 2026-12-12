//go:build browser

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestMain scrubs hosted WS_* values. Capture only this opt-in test hint
// before TestMain and restore it only for the Node fixture, after sanitization.
var pickerPlaywrightModule = os.Getenv("WS_PLAYWRIGHT_MODULE")

func runPickerMounted(t *testing.T, p *pickerLifecycleFixture, id, mode string, before, want wsconfig.CompanionModelChoice) {
	t.Helper()
	if pickerPlaywrightModule == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	args := struct {
		Base, ID, CookieName, CookieValue, Mode string
		Before, Want                            wsconfig.CompanionModelChoice
	}{p.base(), id, p.authCookie.Name, p.authCookie.Value, mode, before, want}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "browser.json")
	if err := os.WriteFile(input, raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 2*time.Minute))
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/companion-picker.browser.cjs", input)
	cmd.Env = append(os.Environ(), "WS_PLAYWRIGHT_MODULE="+pickerPlaywrightModule)
	out, err := cmd.CombinedOutput()
	log := strings.NewReplacer(id, "<brain>", p.authCookie.Value, "<cookie>", p.base(), "<loopback>").Replace(string(out))
	t.Log(log)
	if err != nil {
		t.Fatalf("mounted picker %s: %v", mode, err)
	}
}

func TestCompanionPickerMountedSelection(t *testing.T) {
	if testing.Short() {
		t.Skip("real loopback Chromium fixture")
	}
	p := newPickerLifecycleFixture(t)
	before := wsconfig.CompanionModelChoice{Harness: "claude", Model: "initial", Effort: "low"}
	if err := wsconfig.SaveCompanionWorkChoice(p.opts, "", &before); err != nil {
		t.Fatal(err)
	}
	id := p.ensure(before)
	p.profile("claude", "profile-concrete", "high")
	want := wsconfig.CompanionModelChoice{Harness: "claude", Model: "selected", Effort: "high"}
	runPickerMounted(t, p, id, "pick", before, want)
	p.assertChoice(id, want)
	if p.ensure(want) != id {
		t.Fatal("mounted picker choice was handed off")
	}
	if _, err := p.agents.Stop(id); err != nil {
		t.Fatal(err)
	}
	p.settleLaunch(id, want)
	p.close()
	p.open()
	restarted := p.ensure(want)
	if restarted != id {
		t.Fatal("unchanged choice handed off after fresh runner/runtime")
	}
	runPickerMounted(t, p, id, "views", want, want)
	p.settleLaunch(id, want)
	if p.ensure(want) != id {
		t.Fatal("UI readback caused redundant launch")
	}
}

// Each distinct legacy/direct outcome is shown by all three real mounted
// views. The staged cases submit through the actual card's /harness route.
func TestCompanionPickerMountedAcceptedOutcomes(t *testing.T) {
	if testing.Short() {
		t.Skip("real loopback Chromium fixture")
	}
	for _, tc := range pickerLegacyCases() {
		t.Run(tc.name, func(t *testing.T) {
			p := newPickerLifecycleFixture(t)
			var id string
			want := wsconfig.CompanionModelChoice{Harness: tc.harness, Model: tc.targetModel, Effort: tc.effort}
			before := want
			mode := "views"
			if tc.route == "harness" {
				before = wsconfig.CompanionModelChoice{Harness: "claude", Model: tc.initialModel, Effort: "low"}
				if err := wsconfig.SaveCompanionWorkChoice(p.opts, "", &before); err != nil {
					t.Fatal(err)
				}
				id = p.ensure(before)
				p.profile(tc.harness, tc.targetProfileModel, "high")
				mode = "staged"
			} else {
				id, want = p.accept(tc)
			}
			runPickerMounted(t, p, id, mode, before, want)
			p.assertChoice(id, want)
			if p.ensure(want) != id {
				t.Fatal("mounted accepted outcome caused handoff")
			}
		})
	}
}
