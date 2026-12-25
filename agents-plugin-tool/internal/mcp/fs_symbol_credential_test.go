package mcp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Kind mode judges root-joined names lexically. These tests configure a
// credential base through a spelling other than the worktree's canonical
// one and require the code index (clean rows on a warm cache and dirty
// files) and the text tier to hide it exactly as raw fs.grep does.

// fsSymbolProtectedCounts asserts one kind page: the definition names, the
// confirmed and text counts, and that no protected marker appears in either
// the JSON or the bounded text reply.
func fsSymbolProtectedCounts(t *testing.T, fx *fsFixture, label string, wantDefs []string, wantConfirmed, wantText int, leaks ...string) {
	t.Helper()
	for _, ignore := range []bool{true, false} {
		args := fsSymbolQ("Hello", "kind", "fn", "respect_gitignore", ignore)
		out := fsSymbolCall(t, fx, args)
		if got := fsSymbolDefNames(out); !slices.Equal(got, wantDefs) || out.Counts.Confirmed != wantConfirmed ||
			out.Counts.Text == nil || *out.Counts.Text != wantText || out.IndexStatus != "" {
			t.Fatalf("%s respect_gitignore=%v: defs %v, %+v", label, ignore, fsSymbolDefNames(out), out)
		}
		delete(args, "format")
		text, failed := fx.call("fs.grep", args)
		want := fmt.Sprintf("counts: {confirmed: %d, exact: 0, candidates: 0, text: %d}", wantConfirmed, wantText)
		if failed || !strings.Contains(text, want) || !strings.Contains(text, "pub.txt") {
			t.Fatalf("%s respect_gitignore=%v text reply, want %q: %v %s", label, ignore, want, failed, text)
		}
		for _, leak := range leaks {
			if strings.Contains(text, leak) || strings.Contains(fmt.Sprint(out), leak) {
				t.Fatalf("%s respect_gitignore=%v: protected %q leaked: %s", label, ignore, leak, text)
			}
		}
	}
}

func TestFSSymbolCredentialAliasSpellingsStayInvisible(t *testing.T) {
	// Not parallel: the credential deny set reads the process environment.
	blobDir := fsSymbolGrammarBlobDir(t) // before the fixture replaces HOME
	fx := newFSFixture(t, "codex")
	fsSymbolInjectManager(t, fx, nil)
	fsSymbolUseGoGrammar(t, fx, blobDir)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc HelloPublic() {}\n")
	mustWrite(t, fx.root, "ghconf/secret.go", "package ghconf\n\nfunc HelloSecret() {}\n")
	fsSymbolCommit(t, fx.root)
	mustWrite(t, fx.root, "pub.txt", "Hello pub\n")
	mustWrite(t, fx.root, "ghconf/hosts.txt", "HelloSecret token\n")
	mustWrite(t, fx.root, "ghconf/fresh.go", "package ghconf\n\nfunc HelloFresh() {}\n")

	links := t.TempDir()
	alias := filepath.Join(links, "alias")
	if err := os.Symlink(fx.root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(links, "outside"), 0o755); err != nil {
		t.Fatal(err)
	}
	direct := filepath.Join(links, "outside", "gh")
	if err := os.Symlink(filepath.Join(fx.root, "ghconf"), direct); err != nil {
		t.Fatal(err)
	}
	unprotected := os.Getenv("GH_CONFIG_DIR")
	for _, tc := range []struct{ name, base string }{
		// macOS: t.TempDir is under /var, a symlink to /private/var, while
		// git reports the worktree by its real path.
		{"temp dir spelling", filepath.Join(fx.root, "ghconf")},
		{"symlinked worktree", filepath.Join(alias, "ghconf")},
		{"link outside the worktree to the base", direct},
	} {
		// Each case starts from a warm index that serves the base's rows, so
		// the hidden verdict comes from this call's Include and openers.
		t.Setenv("GH_CONFIG_DIR", unprotected)
		fsSymbolProtectedCounts(t, fx, tc.name+" unprotected",
			[]string{"HelloFresh", "HelloPublic", "HelloSecret"}, 3, 5)

		t.Setenv("GH_CONFIG_DIR", tc.base)
		if text, failed := fx.call("fs.grep", map[string]any{"path": ".", "pattern": "Hello"}); failed ||
			strings.Contains(text, "ghconf") || !strings.Contains(text, "pub.txt") {
			t.Fatalf("%s: raw grep does not hide the fixture: %v %s", tc.name, failed, text)
		}
		fsSymbolProtectedCounts(t, fx, tc.name, []string{"HelloPublic"}, 1, 2,
			"ghconf", "Secret", "Fresh", "token")
	}
}

// An incomplete native credential identity scan is no verdict on a linked
// worktree file: kind mode fails as raw fs.grep does instead of silently
// dropping the file from both tiers.
func TestFSSymbolCredentialScanBudgetFailsTheCall(t *testing.T) {
	// Not parallel: the credential deny set reads the process environment.
	blobDir := fsSymbolGrammarBlobDir(t) // before the fixture replaces HOME
	fx := newFSFixture(t, "codex")
	fsSymbolInjectManager(t, fx, nil)
	fsSymbolUseGoGrammar(t, fx, blobDir)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc HelloPublic() {}\n")
	fsSymbolCommit(t, fx.root)
	mustWrite(t, fx.root, "fresh.go", "package a\n\nfunc HelloFresh() {}\n")
	if err := os.Link(filepath.Join(fx.root, "fresh.go"), filepath.Join(fx.root, "twin.go")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	// The scan stops at depth 32, so a deeper native base exhausts it.
	base := filepath.Join(t.TempDir(), "gh")
	deep := base
	for range 33 {
		deep = filepath.Join(deep, "d")
	}
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CONFIG_DIR", base)

	if text, failed := fx.call("fs.grep", map[string]any{"path": ".", "pattern": "Hello"}); !failed ||
		!strings.Contains(text, "scan budget") {
		t.Fatalf("raw grep did not fail on the scan budget: %v %s", failed, text)
	}
	text, failed := fx.call("fs.grep", map[string]any{"path": ".", "pattern": "Hello", "kind": "fn", "format": "json"})
	if !failed || !strings.Contains(text, "scan budget") {
		t.Fatalf("kind mode did not fail on the scan budget: %v %s", failed, text)
	}

	// Both openers report the budget error itself, never not-found.
	protection := newFSProtection(nil)
	sc, err := fx.s.newFSSymbolScope(fx.root, fx.root, true, "", protection)
	if err != nil {
		t.Fatal(err)
	}
	for name, open := range map[string]func(string) (*os.File, error){"openIndexed": sc.openIndexed, "openText": sc.openText} {
		f, err := open(filepath.Join(fx.root, "twin.go"))
		if f != nil {
			f.Close()
		}
		if !errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) || errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s(linked) = %v; want the scan budget error", name, err)
		}
	}
	if !errors.Is(sc.err(), wsdashboard.ErrProviderCredentialScanBudget) {
		t.Fatalf("scope did not record the budget error: %v", sc.err())
	}
}
