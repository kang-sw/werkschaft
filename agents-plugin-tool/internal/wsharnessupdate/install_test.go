package wsharnessupdate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	claudePkg = "@anthropic-ai/claude-code"
	codexPkg  = "@openai/codex"
)

func writeFixture(t *testing.T, p, data string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeManifest(t *testing.T, dir, name string, optional map[string]string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"name": name, "optionalDependencies": optional})
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "package.json"), string(raw))
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func launchOf(prog string, pre ...string) func() (string, []string, error) {
	return func() (string, []string, error) { return prog, pre, nil }
}

// claudeNpm lays out an npm prefix whose shim runs the package's native exe
// (the shape of testdata/npm-cmd-shim-claude.cmd in wsagent).
type claudeNpm struct{ prefix, shim, pkg, exe, rg string }

func newClaudeNpm(t *testing.T) claudeNpm {
	t.Helper()
	prefix := filepath.Join(wstestutil.CanonicalTempDir(t), "npm")
	pkg := filepath.Join(prefix, "node_modules", "@anthropic-ai", "claude-code")
	f := claudeNpm{
		prefix: prefix,
		shim:   writeFixture(t, filepath.Join(prefix, "claude.cmd"), "@ECHO off\r\n"),
		pkg:    pkg,
		exe:    writeFixture(t, filepath.Join(pkg, "bin", "claude.exe"), "exe"),
		rg:     writeFixture(t, filepath.Join(pkg, "vendor", "ripgrep", "x64-win32", "rg.exe"), "exe"),
	}
	writeManifest(t, pkg, claudePkg, nil)
	writeFixture(t, filepath.Join(pkg, "vendor", "node.exe"), "interpreter")
	writeFixture(t, filepath.Join(pkg, "cli.js"), "js")
	return f
}

// codexNpm lays out an npm prefix whose shim runs node.exe and the package
// script, with vendored exes in a nested and a hoisted optional package.
type codexNpm struct{ prefix, shim, node, pkg, script, nested, nestedRg, hoisted string }

func newCodexNpm(t *testing.T) codexNpm {
	t.Helper()
	prefix := filepath.Join(wstestutil.CanonicalTempDir(t), "npm")
	modules := filepath.Join(prefix, "node_modules")
	pkg := filepath.Join(modules, "@openai", "codex")
	writeManifest(t, pkg, codexPkg, map[string]string{
		"@openai/codex-win32-x64":   "npm:@openai/codex@0.177.1-win32-x64",
		"@openai/codex-win32-arm64": "npm:@openai/codex@0.177.1-win32-arm64",
		"@openai/codex-linux-x64":   "npm:@openai/codex@0.177.1-linux-x64",
		"left-pad":                  "1.0.0",
	})
	nestedDir := filepath.Join(pkg, "node_modules", "@openai", "codex-win32-x64")
	writeManifest(t, nestedDir, codexPkg, nil)
	hoistedDir := filepath.Join(modules, "@openai", "codex-win32-arm64")
	writeManifest(t, hoistedDir, "@openai/codex-win32-arm64", nil)
	writeManifest(t, filepath.Join(modules, "left-pad"), "left-pad", nil)
	writeFixture(t, filepath.Join(modules, "left-pad", "tool.exe"), "unrelated")
	writeFixture(t, filepath.Join(modules, "other-cli", "bin", "other.exe"), "unrelated")
	return codexNpm{
		prefix:   prefix,
		shim:     writeFixture(t, filepath.Join(prefix, "codex.cmd"), "@ECHO off\r\n"),
		node:     writeFixture(t, filepath.Join(prefix, "node.exe"), "interpreter"),
		pkg:      pkg,
		script:   writeFixture(t, filepath.Join(pkg, "bin", "codex.js"), "js"),
		nested:   writeFixture(t, filepath.Join(nestedDir, "vendor", "x86_64-pc-windows-msvc", "codex", "codex.exe"), "exe"),
		nestedRg: writeFixture(t, filepath.Join(nestedDir, "vendor", "x86_64-pc-windows-msvc", "path", "rg.exe"), "exe"),
		hoisted:  writeFixture(t, filepath.Join(hoistedDir, "vendor", "aarch64-pc-windows-msvc", "codex", "codex.exe"), "exe"),
	}
}

func sorted(paths ...string) []string {
	out := slices.Clone(paths)
	slices.Sort(out)
	return out
}

func TestHarnessUpdateInstallCatalog(t *testing.T) {
	got := Catalog()
	want := map[string]string{"claude": claudePkg, "codex": codexPkg, "agy": ""}
	if len(got) != len(want) {
		t.Fatalf("Catalog() = %+v, want %d targets", got, len(want))
	}
	for _, tg := range got {
		pkg, ok := want[tg.Name]
		if !ok || tg.NPMPackage != pkg || tg.Label == "" {
			t.Errorf("Catalog() target %+v, want package %q and a label", tg, pkg)
		}
	}
	got[0].Name = "mutated"
	if Catalog()[0].Name == "mutated" {
		t.Error("Catalog() exposes its backing array")
	}
}

func TestHarnessUpdateInstallChannels(t *testing.T) {
	cases := []struct {
		platform, name, path string
		channel, cmd         string
	}{
		{"darwin", "claude", "/opt/homebrew/Caskroom/claude-code/2.1.3/claude", ChannelHomebrew, "brew upgrade --cask claude-code"},
		{"linux", "codex", "/home/linuxbrew/.linuxbrew/Cellar/codex/0.177.1/bin/codex", ChannelHomebrew, "brew upgrade codex"},
		{"darwin", "codex", "/opt/homebrew/bin/codex", ChannelHomebrew, ""},
		{"darwin", "codex", "/opt/homebrew/lib/node_modules/@openai/codex/bin/codex.js", ChannelNPM, "npm i -g @openai/codex@latest"},
		{"linux", "claude", "/usr/lib/node_modules/@anthropic-ai/claude-code/cli.js", ChannelNPM, "npm i -g @anthropic-ai/claude-code@latest"},
		{"linux", "claude", "/usr/lib/node_modules/@openai/codex/bin/codex.js", ChannelUnknown, ""},
		{"linux", "codex", "/usr/lib/node_modules/@openai/codex-fork/bin/codex.js", ChannelUnknown, ""},
		{"darwin", "claude", "/Users/u/.local/share/claude/versions/2.1.3", ChannelClaudeNative, "claude update"},
		{"darwin", "codex", "/Users/u/.local/share/claude/versions/2.1.3", ChannelUnknown, ""},
		{"darwin", "agy", "/Applications/Antigravity.app/Contents/Resources/app/bin/agy", ChannelAppBundle, ""},
		{"darwin", "claude", "/Users/u/.volta/tools/image/packages/@anthropic-ai/claude-code/lib/node_modules/@anthropic-ai/claude-code/cli.js", ChannelUnknown, ""},
		{"darwin", "claude", "/Users/u/.claude/local/node_modules/@anthropic-ai/claude-code/cli.js", ChannelUnknown, ""},
		{"linux", "codex", "/Users/u/.bun/install/global/node_modules/@openai/codex/bin/codex.js", ChannelUnknown, ""},
		{"linux", "codex", "/usr/local/bin/codex", ChannelUnknown, ""},
		{"windows", "codex", `C:\Users\u\AppData\Local\Microsoft\WinGet\Links\codex.exe`, ChannelWinget, ""},
		{"windows", "codex", `C:\Users\u\scoop\shims\codex.exe`, ChannelScoop, ""},
		{"windows", "claude", `C:\Users\u\AppData\Roaming\npm\claude.cmd`, ChannelUnknown, ""}, // unverifiable on disk
		{"windows", "claude", `C:\Users\u\.local\bin\claude.exe`, ChannelClaudeNative, "claude update"},
		{"windows", "agy", `C:\Users\u\.local\bin\agy.exe`, ChannelUnknown, ""},
		{"windows", "agy", `C:\Users\u\AppData\Local\Programs\Antigravity\bin\agy.exe`, ChannelUnknown, ""},
		{"darwin", "other", "/opt/homebrew/Caskroom/other/1.0.0/other", ChannelUnknown, ""},
		{"darwin", "claude", "", ChannelUnknown, ""},
	}
	asIs := func(p string) (string, error) { return p, nil }
	for _, c := range cases {
		got := classify(c.platform, c.name, c.path, asIs)
		if got.Channel != c.channel || got.Cmd != c.cmd || got.Argv != nil {
			t.Errorf("Classify(%q, %q, %q) = %+v, want channel %q cmd %q and no argv", c.platform, c.name, c.path, got, c.channel, c.cmd)
		}
	}
}

func TestHarnessUpdateInstallWindowsNpm(t *testing.T) {
	claude := newClaudeNpm(t)
	codex := newCodexNpm(t)
	cases := []struct {
		name, path string
		argv       []string
	}{
		{"claude", claude.shim, []string{"npm", "i", "-g", "@anthropic-ai/claude-code@latest"}},
		{"claude", claude.exe, []string{"npm", "i", "-g", "@anthropic-ai/claude-code@latest"}},
		{"codex", codex.shim, []string{"npm", "i", "-g", "@openai/codex@latest"}},
	}
	for _, c := range cases {
		got := Classify("windows", c.name, c.path)
		if got.Channel != ChannelNPM || got.Cmd != strings.Join(c.argv, " ") || !slices.Equal(got.Argv, c.argv) {
			t.Errorf("Classify(windows, %q, %q) = %+v, want npm argv %q", c.name, c.path, got, c.argv)
		}
	}
	// The shim must belong to the classified harness and its package.
	for _, c := range []struct{ name, path string }{{"codex", claude.shim}, {"agy", codex.shim}} {
		if got := Classify("windows", c.name, c.path); got.Channel != ChannelUnknown || got.Argv != nil {
			t.Errorf("Classify(windows, %q, %q) = %+v, want unknown", c.name, c.path, got)
		}
	}
	// On Unix an npm install only gets copyable text.
	if got := Classify("linux", "claude", claude.exe); got.Channel != ChannelNPM || got.Argv != nil {
		t.Errorf("Classify(linux, claude, %q) = %+v, want npm without argv", claude.exe, got)
	}
}

func TestHarnessUpdateInstallWindowsNpmRejectsForeignPackage(t *testing.T) {
	codex := newCodexNpm(t)
	writeManifest(t, codex.pkg, "@openai/codex-fork", nil)
	if got := Classify("windows", "codex", codex.shim); got.Channel != ChannelUnknown || got.Argv != nil {
		t.Errorf("Classify with a foreign package.json = %+v, want unknown", got)
	}

	claude := newClaudeNpm(t)
	outside := filepath.Join(wstestutil.CanonicalTempDir(t), "checkout")
	writeManifest(t, outside, claudePkg, nil)
	if err := os.RemoveAll(claude.pkg); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, outside, claude.pkg)
	if got := Classify("windows", "claude", claude.shim); got.Channel != ChannelUnknown || got.Argv != nil {
		t.Errorf("Classify with a linked package = %+v, want unknown", got)
	}
}

func TestHarnessUpdateInstallNative(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	exe := writeFixture(t, filepath.Join(home, ".local", "bin", "claude.exe"), "exe")
	got := Classify("windows", "claude", exe)
	if got.Channel != ChannelClaudeNative || !slices.Equal(got.Argv, []string{exe, "update"}) {
		t.Errorf("Classify(windows, claude, %q) = %+v, want native argv [%q update]", exe, got, exe)
	}
	if got := Classify("darwin", "claude", exe); got.Channel != ChannelUnknown || got.Argv != nil {
		t.Errorf("Classify(darwin, claude, %q) = %+v, want unknown", exe, got)
	}

	version := writeFixture(t, filepath.Join(home, ".local", "share", "claude", "versions", "2.1.3"), "bin")
	link := filepath.Join(home, ".local", "bin", "claude")
	symlinkOrSkip(t, version, link)
	if got := Classify("darwin", "claude", link); got.Channel != ChannelClaudeNative || got.Cmd != "claude update" || got.Argv != nil {
		t.Errorf("Classify(darwin, claude, %q) = %+v, want native copyable command", link, got)
	}
}

func TestHarnessUpdateImageClaudeNpmShim(t *testing.T) {
	f := newClaudeNpm(t)
	got, err := ImagePaths("claude", f.shim, launchOf(f.exe))
	if err != nil {
		t.Fatal(err)
	}
	if want := sorted(f.exe, f.rg); !slices.Equal(got, want) {
		t.Errorf("ImagePaths = %q, want %q", got, want)
	}
}

func TestHarnessUpdateImageCodexNpmShim(t *testing.T) {
	f := newCodexNpm(t)
	got, err := ImagePaths("codex", f.shim, launchOf(f.node, f.script))
	if err != nil {
		t.Fatal(err)
	}
	if want := sorted(f.nested, f.nestedRg, f.hoisted); !slices.Equal(got, want) {
		t.Errorf("ImagePaths = %q, want %q", got, want)
	}
	for _, p := range got {
		if genericInterpreter(p) {
			t.Errorf("ImagePaths includes interpreter %q", p)
		}
	}
}

func TestHarnessUpdateImageExactNative(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	exe := writeFixture(t, filepath.Join(home, ".local", "bin", "claude.exe"), "exe")
	got, err := ImagePaths("claude", exe, launchOf(exe))
	if err != nil || !slices.Equal(got, []string{exe}) {
		t.Fatalf("ImagePaths = %q, %v; want [%q]", got, err, exe)
	}
	agy := writeFixture(t, filepath.Join(home, "Programs", "Antigravity", "bin", "agy.exe"), "exe")
	got, err = ImagePaths("agy", agy, launchOf(agy))
	if err != nil || !slices.Equal(got, []string{agy}) {
		t.Fatalf("ImagePaths(agy) = %q, %v; want [%q]", got, err, agy)
	}
	other := writeFixture(t, filepath.Join(home, "other.exe"), "exe")
	if got, err := ImagePaths("claude", exe, launchOf(other)); !errors.Is(err, ErrNoSafeImage) {
		t.Errorf("ImagePaths with a launch target other than the binary = %q, %v; want ErrNoSafeImage", got, err)
	}
}

func TestHarnessUpdateImageRefusesUnsafeShapes(t *testing.T) {
	launchErr := errors.New("launch failed")
	if _, err := ImagePaths("claude", "claude.cmd", func() (string, []string, error) { return "", nil, launchErr }); !errors.Is(err, launchErr) {
		t.Errorf("launch error = %v, want it surfaced", err)
	}
	if _, err := ImagePaths("claude", "", launchOf("x.exe")); !errors.Is(err, ErrNoSafeImage) {
		t.Errorf("empty binary path = %v, want ErrNoSafeImage", err)
	}

	t.Run("foreign package name", func(t *testing.T) {
		f := newCodexNpm(t)
		writeManifest(t, f.pkg, "@openai/codex-fork", nil)
		if got, err := ImagePaths("codex", f.shim, launchOf(f.node, f.script)); !errors.Is(err, ErrNoSafeImage) {
			t.Errorf("ImagePaths = %q, %v; want ErrNoSafeImage", got, err)
		}
	})
	t.Run("script outside the package", func(t *testing.T) {
		f := newCodexNpm(t)
		script := writeFixture(t, filepath.Join(f.prefix, "elsewhere", "codex.js"), "js")
		if got, err := ImagePaths("codex", f.shim, launchOf(f.node, script)); !errors.Is(err, ErrNoSafeImage) {
			t.Errorf("ImagePaths = %q, %v; want ErrNoSafeImage", got, err)
		}
	})
	t.Run("interpreter for a harness without a package", func(t *testing.T) {
		f := newCodexNpm(t)
		shim := writeFixture(t, filepath.Join(f.prefix, "agy.cmd"), "@ECHO off\r\n")
		if got, err := ImagePaths("agy", shim, launchOf(f.node, f.script)); !errors.Is(err, ErrNoSafeImage) {
			t.Errorf("ImagePaths = %q, %v; want ErrNoSafeImage", got, err)
		}
	})
	t.Run("linked package directory", func(t *testing.T) {
		f := newCodexNpm(t)
		outside := filepath.Join(wstestutil.CanonicalTempDir(t), "checkout")
		writeManifest(t, outside, codexPkg, nil)
		script := writeFixture(t, filepath.Join(outside, "bin", "codex.js"), "js")
		if err := os.RemoveAll(f.pkg); err != nil {
			t.Fatal(err)
		}
		symlinkOrSkip(t, outside, f.pkg)
		if got, err := ImagePaths("codex", f.shim, launchOf(f.node, script)); !errors.Is(err, ErrNoSafeImage) {
			t.Errorf("ImagePaths = %q, %v; want ErrNoSafeImage", got, err)
		}
	})
	t.Run("linked package falls back to the exact native target", func(t *testing.T) {
		f := newClaudeNpm(t)
		outside := filepath.Join(wstestutil.CanonicalTempDir(t), "checkout")
		writeManifest(t, outside, claudePkg, nil)
		exe := writeFixture(t, filepath.Join(outside, "bin", "claude.exe"), "exe")
		writeFixture(t, filepath.Join(outside, "bin", "helper.exe"), "exe")
		if err := os.RemoveAll(f.pkg); err != nil {
			t.Fatal(err)
		}
		symlinkOrSkip(t, outside, f.pkg)
		got, err := ImagePaths("claude", f.shim, launchOf(f.exe))
		if err != nil || !slices.Equal(got, []string{exe}) {
			t.Errorf("ImagePaths = %q, %v; want only [%q]", got, err, exe)
		}
	})
	t.Run("linked entries inside the package are skipped", func(t *testing.T) {
		f := newClaudeNpm(t)
		outside := writeFixture(t, filepath.Join(wstestutil.CanonicalTempDir(t), "tool.exe"), "exe")
		symlinkOrSkip(t, outside, filepath.Join(f.pkg, "bin", "linked.exe"))
		symlinkOrSkip(t, filepath.Dir(outside), filepath.Join(f.pkg, "vendor", "linkdir"))
		got, err := ImagePaths("claude", f.shim, launchOf(f.exe))
		if want := sorted(f.exe, f.rg); err != nil || !slices.Equal(got, want) {
			t.Errorf("ImagePaths = %q, %v; want %q", got, err, want)
		}
	})
	t.Run("linked optional package fails closed", func(t *testing.T) {
		f := newCodexNpm(t)
		hoisted := filepath.Join(f.prefix, "node_modules", "@openai", "codex-win32-arm64")
		outside := filepath.Join(wstestutil.CanonicalTempDir(t), "arm64")
		writeManifest(t, outside, "@openai/codex-win32-arm64", nil)
		if err := os.RemoveAll(hoisted); err != nil {
			t.Fatal(err)
		}
		symlinkOrSkip(t, outside, hoisted)
		if got, err := ImagePaths("codex", f.shim, launchOf(f.node, f.script)); !errors.Is(err, ErrNoSafeImage) {
			t.Errorf("ImagePaths = %q, %v; want ErrNoSafeImage", got, err)
		}
	})
	t.Run("optional package with a foreign name fails closed", func(t *testing.T) {
		f := newCodexNpm(t)
		writeManifest(t, filepath.Join(f.prefix, "node_modules", "@openai", "codex-win32-arm64"), "evil", nil)
		if got, err := ImagePaths("codex", f.shim, launchOf(f.node, f.script)); !errors.Is(err, ErrNoSafeImage) {
			t.Errorf("ImagePaths = %q, %v; want ErrNoSafeImage", got, err)
		}
	})
	t.Run("package nesting beyond the walk bound", func(t *testing.T) {
		f := newClaudeNpm(t)
		deep := []string{f.pkg}
		for i := 0; i <= walkMaxDepth; i++ {
			deep = append(deep, "d")
		}
		writeFixture(t, filepath.Join(append(deep, "x.exe")...), "exe")
		if got, err := ImagePaths("claude", f.shim, launchOf(f.exe)); !errors.Is(err, ErrNoSafeImage) {
			t.Errorf("ImagePaths = %q, %v; want ErrNoSafeImage", got, err)
		}
	})
}
