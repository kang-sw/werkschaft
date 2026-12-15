package wstestutil

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Embedding TB keeps real cleanup/Setenv behavior while capturing terminal calls.
type playwrightTB struct{ testing.TB }
type playwrightStop struct{ kind, message string }

func (t playwrightTB) Fatalf(format string, args ...any) {
	panic(playwrightStop{"fatal", fmt.Sprintf(format, args...)})
}

func (t playwrightTB) Skip(args ...any) { panic(playwrightStop{"skip", fmt.Sprint(args...)}) }

func isolatePlaywright(t *testing.T) {
	t.Helper()
	for _, name := range []string{playwrightModule, "NODE_PATH", "WS_ALLOW_PLAYWRIGHT_SKIP", "CODE_BLOCK_PLAYWRIGHT_MODULE", "WS_VIEWED_PERF_PLAYWRIGHT"} {
		t.Setenv(name, "")
	}
}

func fakePlaywrightFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPlaywrightResolution(t *testing.T) {
	for _, source := range []string{"explicit-directory", "explicit-wrapper", "relative-wrapper", "custom", "secondary-custom", "primary-export", "lookup", "package.json", "index.js"} {
		t.Run(source, func(t *testing.T) {
			isolatePlaywright(t)
			root := t.TempDir()
			wrapper := fakePlaywrightFile(t, filepath.Join(root, "wrapper.cjs"))
			want := wrapper
			var got string
			switch source {
			case "explicit-directory":
				want = root
				t.Setenv(playwrightModule, root)
				got = RequirePlaywright(t)
			case "explicit-wrapper":
				t.Setenv(playwrightModule, wrapper)
				fakePlaywrightFile(t, filepath.Join(root, "playwright", "package.json"))
				t.Setenv("NODE_PATH", root)
				got = RequirePlaywright(t)
			case "relative-wrapper":
				rel := "playwright_test.go"
				var err error
				want, err = filepath.Abs(rel)
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv(playwrightModule, rel)
				got = RequirePlaywright(t)
				if os.Getenv(playwrightModule) != rel {
					t.Fatal("overwrote explicit relative value")
				}
			case "custom":
				t.Setenv("CODE_BLOCK_PLAYWRIGHT_MODULE", wrapper)
				t.Setenv(playwrightModule, root)
				got = RequirePlaywrightEnv(t, "CODE_BLOCK_PLAYWRIGHT_MODULE")
				if os.Getenv(playwrightModule) != root {
					t.Fatal("overwrote existing module")
				}
			case "secondary-custom":
				t.Setenv("WS_VIEWED_PERF_PLAYWRIGHT", wrapper)
				got = RequirePlaywrightEnv(t, "CODE_BLOCK_PLAYWRIGHT_MODULE", "WS_VIEWED_PERF_PLAYWRIGHT")
			case "primary-export":
				t.Setenv(playwrightModule, wrapper)
				got = RequirePlaywrightEnv(t, "CODE_BLOCK_PLAYWRIGHT_MODULE")
			default:
				marker := source
				if source == "lookup" {
					marker = "package.json"
				}
				want = filepath.Join(root, "modules", "playwright")
				fakePlaywrightFile(t, filepath.Join(want, marker))
				// A directory with a marker directory is invalid; empty entries are ignored.
				invalid := filepath.Join(root, "invalid")
				if err := os.MkdirAll(filepath.Join(invalid, "playwright", "package.json"), 0700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("NODE_PATH", strings.Join([]string{"", filepath.Join(root, "missing"), invalid, filepath.Join(root, "modules"), ""}, string(os.PathListSeparator)))
				if source == "lookup" {
					var ok bool
					got, ok = LookupPlaywright(t)
					if !ok {
						t.Fatal("lookup missed fixture")
					}
				} else {
					got = RequirePlaywrightEnv(t, "CODE_BLOCK_PLAYWRIGHT_MODULE")
				}
			}
			if got != want || !filepath.IsAbs(got) {
				t.Fatalf("got %q, want absolute %q", got, want)
			}
			if source != "custom" && source != "relative-wrapper" && os.Getenv(playwrightModule) != want {
				t.Fatal("module export missing")
			}
			if source == "primary-export" || source == "secondary-custom" || source == "package.json" || source == "index.js" {
				if os.Getenv("CODE_BLOCK_PLAYWRIGHT_MODULE") != want {
					t.Fatal("primary export missing")
				}
			}
		})
	}
}

func TestPlaywrightLookupMiss(t *testing.T) {
	isolatePlaywright(t)
	for _, skip := range []string{"", "1"} {
		t.Setenv("WS_ALLOW_PLAYWRIGHT_SKIP", skip)
		path, ok := LookupPlaywright(t)
		if path != "" || ok {
			t.Fatalf("unexpected lookup %q %v", path, ok)
		}
	}
}

func TestPlaywrightTerminalPolicy(t *testing.T) {
	for _, mode := range []string{"missing", "skip", "not-opted-in", "bad-explicit", "bad-custom", "bad-lookup"} {
		t.Run(mode, func(t *testing.T) {
			isolatePlaywright(t)
			if mode == "skip" {
				t.Setenv("WS_ALLOW_PLAYWRIGHT_SKIP", " 1 ")
			}
			if mode == "not-opted-in" {
				t.Setenv("WS_ALLOW_PLAYWRIGHT_SKIP", "true")
			}
			if strings.HasPrefix(mode, "bad-") {
				t.Setenv("WS_ALLOW_PLAYWRIGHT_SKIP", "1")
				root := t.TempDir()
				fakePlaywrightFile(t, filepath.Join(root, "playwright", "package.json"))
				t.Setenv("NODE_PATH", root)
				name := playwrightModule
				if mode == "bad-custom" {
					name = "CODE_BLOCK_PLAYWRIGHT_MODULE"
				}
				t.Setenv(name, filepath.Join(root, "missing"))
			}
			defer func() {
				stopped, ok := recover().(playwrightStop)
				if !ok {
					t.Fatal("expected terminal helper call")
				}
				kind := "fatal"
				if mode == "skip" {
					kind = "skip"
				}
				if stopped.kind != kind {
					t.Fatalf("got %s, want %s", stopped.kind, kind)
				}
				needles := []string{playwrightModule, "NODE_PATH", "WS_ALLOW_PLAYWRIGHT_SKIP=1"}
				if strings.HasPrefix(mode, "bad-") {
					needles = []string{"missing"}
				}
				for _, needle := range needles {
					if !strings.Contains(stopped.message, needle) {
						t.Errorf("message %q missing %q", stopped.message, needle)
					}
				}
			}()
			tb := playwrightTB{t}
			if mode == "bad-lookup" {
				LookupPlaywright(tb)
			} else {
				RequirePlaywrightEnv(tb, "CODE_BLOCK_PLAYWRIGHT_MODULE")
			}
		})
	}
}
