package wstestutil

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const playwrightModule = "WS_PLAYWRIGHT_MODULE"

// RequirePlaywright returns the absolute Playwright module path from
// WS_PLAYWRIGHT_MODULE or NODE_PATH, exporting it for Node before fixture setup.
// Do not call under t.Parallel: resolution may call t.Setenv.
func RequirePlaywright(t testing.TB) string {
	t.Helper()
	return RequirePlaywrightEnv(t)
}

// RequirePlaywrightEnv checks envNames in order before WS_PLAYWRIGHT_MODULE
// and NODE_PATH. It also fills the first named variable when empty.
// Do not call under t.Parallel: resolution may call t.Setenv.
func RequirePlaywrightEnv(t testing.TB, envNames ...string) string {
	t.Helper()
	if path, ok := lookupPlaywright(t, envNames); ok {
		return path
	}
	const hint = "set WS_PLAYWRIGHT_MODULE or include playwright in NODE_PATH"
	if strings.TrimSpace(os.Getenv("WS_ALLOW_PLAYWRIGHT_SKIP")) == "1" {
		t.Skip("Playwright unavailable (WS_ALLOW_PLAYWRIGHT_SKIP=1): " + hint)
	}
	t.Fatalf("Playwright unavailable: %s (Node-only CI shards can set WS_ALLOW_PLAYWRIGHT_SKIP=1)", hint)
	return ""
}

// LookupPlaywright resolves and exports Playwright for mixed Node suites.
// Absence returns ("", false), but an invalid explicit path still fails.
// Do not call under t.Parallel: resolution may call t.Setenv.
func LookupPlaywright(t testing.TB) (string, bool) {
	t.Helper()
	return lookupPlaywright(t, nil)
}

func lookupPlaywright(t testing.TB, envNames []string) (string, bool) {
	t.Helper()
	// Never replace an existing override, including a fixture's cookie wrapper.
	export := func(path string) (string, bool) {
		if os.Getenv(playwrightModule) == "" {
			t.Setenv(playwrightModule, path)
		}
		if len(envNames) > 0 && os.Getenv(envNames[0]) == "" {
			t.Setenv(envNames[0], path)
		}
		return path, true
	}
	for _, name := range slices.Concat(envNames, []string{playwrightModule}) {
		raw := os.Getenv(name)
		if raw == "" {
			continue
		}
		path, err := filepath.Abs(raw)
		if err != nil {
			t.Fatalf("%s=%q: %v", name, raw, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("%s=%q: %v", name, raw, err)
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			t.Fatalf("%s=%q: expected a package directory or wrapper file", name, raw)
		}
		return export(path)
	}
	for _, dir := range filepath.SplitList(os.Getenv("NODE_PATH")) {
		if dir == "" {
			continue
		}
		path, err := filepath.Abs(filepath.Join(dir, "playwright"))
		if err != nil {
			continue
		}
		for _, marker := range []string{"package.json", "index.js"} {
			if info, err := os.Stat(filepath.Join(path, marker)); err == nil && info.Mode().IsRegular() {
				return export(path)
			}
		}
	}
	return "", false
}
