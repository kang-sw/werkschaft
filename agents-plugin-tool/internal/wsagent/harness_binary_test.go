package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsexec"
)

func binaryFixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	name := "codex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf 'fixture-version\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(wsconfig.EnvConfigHome, t.TempDir())
	InvalidateHarnessBinaries()
	t.Cleanup(InvalidateHarnessBinaries)
	return path, builtinRegistration(BackendCodex).Binary.ConfigKey
}

func TestHarnessBinaryGlobalSelectionAndStrictStoredOverride(t *testing.T) {
	path, key := binaryFixture(t)
	resolver := wsconfig.NewResolver(wsconfig.Options{RepoRoot: t.TempDir()}, nil, nil, nil)
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeRepo, wsconfig.ScopeProject, wsconfig.ScopeSession} {
		if err := resolver.Set(key, path, wsconfig.SetOptions{ExplicitScope: scope, SessionKey: "fixture"}); err == nil {
			t.Fatalf("%s accepted a global-only executable", scope)
		}
	}
	for _, invalid := range []string{"relative/codex", filepath.Join(t.TempDir(), "missing")} {
		if err := resolver.Set(key, invalid, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err == nil {
			t.Fatalf("saved invalid path %q", invalid)
		}
	}
	generation := binaryGeneration.Load()
	if err := resolver.Set(key, path, wsconfig.SetOptions{}); err != nil {
		t.Fatal(err)
	}
	if binaryGeneration.Load() == generation {
		t.Fatal("global write did not invalidate choices/discovery generation")
	}
	prog, _, res, err := registeredHarnessCommand("", BackendCodex)
	if err != nil || prog != path || res.Source != wsexec.BinarySourceExplicit {
		t.Fatalf("launch=%q %+v %v", prog, res, err)
	}
	if why := choiceExecutableError(CodexBackend{}); why != "" {
		t.Fatal(why)
	}
	if got := harnessBinaryOf(builtinRegistration(BackendCodex)); strings.HasPrefix(got, harnessUnresolved) || !strings.Contains(got, "|") {
		t.Fatalf("identity=%s", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set(key, path, wsconfig.SetOptions{}); err == nil {
		t.Fatal("same-value save accepted a binary that has disappeared")
	}
	InvalidateHarnessBinaries()
	if _, _, res, err := registeredHarnessCommand("", BackendCodex); !errors.Is(err, wsexec.ErrMissingOverride) || res.Source != wsexec.BinarySourceMissingOverride {
		t.Fatalf("missing override fell back: %+v %v", res, err)
	}
	// Hand edits bypass writers; a relative path must never resolve via cwd.
	cfgPath, _ := wsconfig.GlobalPath(wsconfig.Options{})
	raw, _ := json.Marshal(map[string]any{"schema_version": 1, "overrides": map[string]string{key: "relative"}})
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	InvalidateHarnessBinaries()
	if _, _, res, err := registeredHarnessCommand("", BackendCodex); !errors.Is(err, wsexec.ErrMissingOverride) || res.Source != wsexec.BinarySourceMissingOverride {
		t.Fatalf("relative stored override fell back: %+v %v", res, err)
	}
	if err := resolver.Set(key, "", wsconfig.SetOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := configuredHarnessBinary(wsconfig.Options{}, key); got != "" {
		t.Fatalf("Auto retains %q", got)
	}
}

func TestHarnessBinaryShimValidationAllowsMissingNodeButRejectsStructure(t *testing.T) {
	_, key := binaryFixture(t)
	setHostWindows(t, true)
	setLookPath(t, func(path string) (string, error) {
		if filepath.IsAbs(path) {
			return path, nil
		}
		return "", exec.ErrNotFound
	})
	old := harnessBinaryResolver
	var selectedShim string
	harnessBinaryResolver = wsexec.NewHarnessResolver(wsexec.HarnessResolverConfig{
		GOOS: runtime.GOOS, Lookup: func(string, []string) (string, error) { return "", exec.ErrNotFound },
		Stat: func(path string) (os.FileInfo, error) {
			if path == selectedShim || filepath.Base(path) == "bad.cmd" {
				return os.Stat(path)
			}
			return nil, os.ErrNotExist
		},
		ReadRegistryPath: func() ([]string, error) { return nil, nil },
	})
	t.Cleanup(func() { harnessBinaryResolver = old })
	dir := t.TempDir()
	path := filepath.Join(dir, "codex.cmd")
	selectedShim = path
	// Windows executable checks do not require Unix mode bits.
	if err := os.WriteFile(path, []byte(readPiShim(t)), 0o755); err != nil {
		t.Fatal(err)
	}
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	if err := resolver.Set(key, path, wsconfig.SetOptions{}); err != nil {
		t.Fatalf("missing interpreter refused save: %v", err)
	}
	status := dashboardBinaryTraits(BackendCodex, builtinRegistration(BackendCodex), wsconfig.Options{}, nil).Status()
	if status.BinaryPath != path || status.BinaryError == "" {
		t.Fatalf("missing Node was not reported by availability: %+v", status)
	}
	if why := choiceExecutableError(CodexBackend{}); why == "" {
		t.Fatal("choices reported a shim without Node as available")
	}
	bad := filepath.Join(dir, "bad.cmd")
	if err := os.WriteFile(bad, []byte("@echo off\nother.exe %*\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set(key, bad, wsconfig.SetOptions{}); !errors.Is(err, errShimRefused) {
		t.Fatalf("bad shim saved: %v", err)
	}
}

func TestHarnessBinaryVersionStatusDoesNotProbeAndRescanReusesIdentity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX version fixture; Windows resolver coverage uses native fixture files")
	}
	path, key := binaryFixture(t)
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	if err := resolver.Set(key, path, wsconfig.SetOptions{}); err != nil {
		t.Fatal(err)
	}
	reg := builtinRegistration(BackendCodex)
	traits := dashboardBinaryTraits(BackendCodex, reg, wsconfig.Options{}, nil)
	// An explicit binary need not be among the Auto candidates.
	if status := traits.Status(); status.Version != "" || status.BinaryPath != path {
		t.Fatalf("cold status=%+v", status)
	}
	traits.Rescan(context.Background())
	// Rescan probes discovered candidates and the configured winner too.
	status := traits.Status()
	if status.Version != "fixture-version" {
		t.Fatalf("rescanned status=%+v", status)
	}
	// A launched report supersedes a probe only when the live fingerprint matches.
	store := loadHarnessVersions("", os.Stderr)
	store.note(BackendCodex, "reported", candidateBinaryIdentity(BackendCodex, path))
	status = dashboardBinaryTraits(BackendCodex, reg, wsconfig.Options{}, store).Status()
	if status.Version != "reported" {
		t.Fatalf("reported status=%+v", status)
	}
}

func TestHarnessBinaryProjectionClonesMetadata(t *testing.T) {
	t.Parallel()
	regs := BuiltinBackendRegistrations()
	reg := regs[BackendCodex]
	reg.Binary.Directories = append(reg.Binary.Directories, "/fixture")
	if len(reg.Binary.Directories) == len(builtinRegistration(BackendCodex).Binary.Directories) {
		t.Fatal("binary directory slice aliases registration floor")
	}
	traits := BuiltinDashboardHarnesses()
	for name, trait := range traits {
		if name == BackendWerk || name == BackendPiRPC {
			if trait.Binary != nil {
				t.Fatalf("managed/HTTP runtime gained CLI discovery: %s", name)
			}
		} else if trait.Binary == nil || trait.Binary.ConfigKey == "" || trait.Binary.Launch == nil || trait.Binary.Environment == nil {
			t.Fatalf("incomplete binary projection %s: %+v", name, trait.Binary)
		}
	}
}

func TestHarnessBinarySelectionClearsAgySessionChoices(t *testing.T) {
	a, _ := binaryFixture(t)
	b, _ := binaryFixture(t)
	key := builtinRegistration(BackendAgy).Binary.ConfigKey
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	if err := resolver.Set(key, a, wsconfig.SetOptions{}); err != nil {
		t.Fatal(err)
	}
	agyChoices.mu.Lock()
	agyChoices.models = []ModelChoice{{ID: "a-only"}}
	agyChoices.efforts = []string{"a-effort"}
	agyChoices.mu.Unlock()
	if models, _ := (AgyBackend{}).sessionChoices(); len(models) != 1 {
		t.Fatal("A report missing")
	}
	if err := resolver.Set(key, b, wsconfig.SetOptions{}); err != nil {
		t.Fatal(err)
	}
	if models, efforts := (AgyBackend{}).sessionChoices(); len(models) != 0 || strings.Contains(strings.Join(efforts, ","), "a-effort") {
		t.Fatalf("stale A report: %v %v", models, efforts)
	}
	old := runListing
	runListing = func(context.Context, string, []string, []string) ([]byte, error) {
		return []byte("b-only\tB model\n"), nil
	}
	defer func() { runListing = old }()
	models, _, err := (AgyBackend{}).hostedChoices(context.Background())
	if err != nil || len(models) != 1 || models[0].ID != "b-only" {
		t.Fatalf("B choices: %v %v", models, err)
	}
}
