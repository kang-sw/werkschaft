package wsdashboard

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The shell fixture requires a sibling executable by name. These routes must
// apply the same off-PATH environment as normal launches after slot isolation.
func dashboardBinaryEnvFixture(t *testing.T) (*HarnessBinaryTraits, string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process fixture; Windows PATH merge has native resolver tests")
	}
	dir := t.TempDir()
	capture := filepath.Join(t.TempDir(), "path")
	helper := filepath.Join(dir, "binary-env-helper")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nprintf '%s' \"$PATH\" > "+shellQuote(capture)+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cli")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nbinary-env-helper\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	resolver := wsexec.NewHarnessResolver(wsexec.HarnessResolverConfig{})
	binary := &HarnessBinaryTraits{
		Launch: func() (string, []string, error) { return path, nil, nil },
		Environment: func(env []string) []string {
			return resolver.ChildEnv(env, wsexec.ResolveResult{Path: path, Source: wsexec.BinarySourceExplicit})
		},
	}
	return binary, capture, dir
}

func assertBinaryEnvCapture(t *testing.T, capture, dir string) {
	t.Helper()
	wstestutil.Wait(t, "off-PATH sibling executable to run", func() (bool, string) {
		raw, err := os.ReadFile(capture)
		if err != nil {
			return false, err.Error()
		}
		got := string(raw)
		return strings.HasPrefix(got, dir+string(os.PathListSeparator)), got
	})
}

func TestHarnessBinaryEnvironmentOnEveryAccountSlotLogin(t *testing.T) {
	for _, harness := range []string{"claude", "codex", "agy"} {
		t.Run(harness, func(t *testing.T) {
			binary, capture, dir := dashboardBinaryEnvFixture(t)
			d := authFixture(t)
			d.dir = t.TempDir()
			d.harnesses = HarnessTraitSet{harness: {Binary: binary}}
			d.accountSlots = wscred.NewAccountSlotRegistry(filepath.Join(d.dir, "auth", wscred.AccountSlotsFileName))
			t.Cleanup(d.accountSlots.Close)
			t.Cleanup(d.slotSignIn.stop)
			body := fmt.Sprintf("{\"harness\":%q,\"slot_id\":\"fixture\",\"label\":\"Fixture\",\"copy_only\":true}", harness)
			out := requestAccount(t, d, http.MethodPost, "slots/sign-in/start", body)
			if out.Code != http.StatusAccepted {
				t.Fatalf("slot start=%d %s", out.Code, out.Body)
			}
			assertBinaryEnvCapture(t, capture, dir)
			wstestutil.Wait(t, "slot login process completion", func() (bool, string) {
				d.slotSignIn.mu.Lock()
				defer d.slotSignIn.mu.Unlock()
				return d.slotSignIn.cancel == nil, d.slotSignIn.state.State
			})
		})
	}
}

func TestHarnessBinaryEnvironmentOnSingleAccountAuth(t *testing.T) {
	binary, capture, dir := dashboardBinaryEnvFixture(t)
	d := authFixture(t)
	s := newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.resolveAgy = binary.Launch
	d.planUsage = s
	d.harnesses = HarnessTraitSet{"agy": {Binary: binary}}
	t.Cleanup(func() { s.close(context.Background()) })
	t.Cleanup(d.harnessAuth.stop)
	out := requestAccount(t, d, http.MethodPost, "harness-auth/start", "{\"harness\":\"agy\",\"copy_only\":true}")
	if out.Code != http.StatusAccepted {
		t.Fatalf("auth start=%d %s", out.Code, out.Body)
	}
	assertBinaryEnvCapture(t, capture, dir)
	wstestutil.Wait(t, "single-account login process completion", func() (bool, string) {
		d.harnessAuth.mu.Lock()
		defer d.harnessAuth.mu.Unlock()
		return d.harnessAuth.cancel == nil, d.harnessAuth.state.State
	})
}

func TestHarnessBinaryEnvironmentOnAgyUsageProbe(t *testing.T) {
	binary, capture, dir := dashboardBinaryEnvFixture(t)
	s := newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	t.Cleanup(func() { s.close(context.Background()) })
	s.resolveAgy = binary.Launch
	s.harnesses = HarnessTraitSet{"agy": {Binary: binary}}
	s.refreshAgy()
	s.probes.Wait()
	assertBinaryEnvCapture(t, capture, dir)
}
