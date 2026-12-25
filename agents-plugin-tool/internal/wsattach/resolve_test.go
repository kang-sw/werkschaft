package wsattach

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wssensitive"
)

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func homeEnv(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}
func requireRejected(t *testing.T, path string, roots []string, reason string) {
	t.Helper()
	r, err := Resolve(path, roots)
	if err == nil {
		_ = r.Close()
		t.Fatalf("accepted %q", path)
	}
	var rejected *Error
	if !errors.As(err, &rejected) || rejected.Code != "attachment_rejected" || !strings.Contains(rejected.Detail, reason) || strings.Contains(rejected.Detail, filepath.Dir(path)) {
		t.Fatalf("non-path-free error: %v", err)
	}
}
func TestResolveContainment(t *testing.T) {
	base := t.TempDir()
	homeEnv(t, filepath.Join(base, "home"))
	root := filepath.Join(base, "allowed")
	path := filepath.Join(root, "hello.txt")
	writeTestFile(t, path, []byte("hello"))
	r, err := Resolve("hello.txt", []string{root})
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "hello.txt" || r.Size != 5 {
		t.Fatalf("resolved %+v", r)
	}
	_ = r.Close()
	other := filepath.Join(base, "outside", "outside.txt")
	writeTestFile(t, other, nil)
	requireRejected(t, other, []string{root}, "outside the allowed folders")
	requireRejected(t, filepath.Join(root, "..", "outside", "outside.txt"), []string{root}, "outside the allowed folders")
	requireRejected(t, root, []string{root}, "not a regular file")
	git := filepath.Join(root, ".git", "config")
	writeTestFile(t, git, nil)
	requireRejected(t, git, []string{root}, "protected location")
	large := filepath.Join(root, "large")
	f, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(MaxPlaintext + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	requireRejected(t, large, []string{root}, "too large (max 25 MiB)")
	if err := ValidateCount(9); err == nil || !strings.Contains(err.Error(), "too many attachments (max 8)") {
		t.Fatal(err)
	}
}
func TestResolveOutsideReasonLabels(t *testing.T) {
	base := t.TempDir()
	homeEnv(t, filepath.Join(base, "home"))
	root := filepath.Join(base, "allowed")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside", "file.txt")
	writeTestFile(t, outside, []byte("x"))
	for _, tc := range []struct {
		name, path string
		roots      []string
	}{
		{"no roots", outside, nil},
		{"nul byte", "file\x00.txt", []string{root}},
		{"outside root", outside, []string{root}},
		{"relative escape", ".." + string(filepath.Separator) + filepath.Join("outside", "file.txt"), []string{root}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Resolve(tc.path, tc.roots)
			if err == nil {
				_ = r.Close()
				t.Fatalf("accepted %q", tc.path)
			}
			var rejected *Error
			if !errors.As(err, &rejected) || rejected.Code != "attachment_rejected" {
				t.Fatalf("error = %v", err)
			}
			detail := rejected.Detail
			// The display name precedes the only colon-space; the sender-side
			// relabeling splits there, so the reason must not add another.
			if i := strings.Index(detail, ": "); i < 0 || i != strings.LastIndex(detail, ": ") || !strings.HasPrefix(detail[i+2:], "outside the allowed folders (") {
				t.Fatalf("detail shape: %q", detail)
			}
			for _, label := range []string{"worktree", "session inbox", "review/report/prompt artifact folders", "existing outbox/ folder in the session scratchpad", "absolute path"} {
				if !strings.Contains(detail, label) {
					t.Fatalf("detail missing %q: %q", label, detail)
				}
			}
			for _, host := range []string{base, root, filepath.Dir(outside), string(filepath.Separator) + "outside"} {
				if strings.Contains(detail, host) {
					t.Fatalf("detail leaks host path %q: %q", host, detail)
				}
			}
		})
	}
}
func TestResolveCaseVariantSibling(t *testing.T) {
	base := t.TempDir()
	homeEnv(t, filepath.Join(base, "home"))
	root, sibling := filepath.Join(base, "Project"), filepath.Join(base, "project")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sibling, 0700); err != nil {
		if os.IsExist(err) {
			t.Skip("temp filesystem cannot create distinct case-variant directories")
		}
		t.Fatal(err)
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	siblingInfo, err := os.Stat(sibling)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(rootInfo, siblingInfo) {
		t.Skip("temp filesystem aliases case-variant directories")
	}
	path := filepath.Join(sibling, "private.txt")
	writeTestFile(t, path, []byte("outside"))
	requireRejected(t, path, []string{root}, "outside the allowed folders")
}

func TestResolveCaseInsensitiveRoot(t *testing.T) {
	base := t.TempDir()
	homeEnv(t, filepath.Join(base, "home"))
	root := filepath.Join(base, "X")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "x")
	aliasInfo, err := os.Stat(alias)
	if os.IsNotExist(err) {
		t.Skip("temp filesystem is case-sensitive")
	}
	if err != nil {
		t.Fatal(err)
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(rootInfo, aliasInfo) {
		t.Fatal("case variant does not identify the created root")
	}
	path := filepath.Join(root, "nested", "inside.txt")
	writeTestFile(t, path, []byte("inside"))
	r, err := Resolve(path, []string{alias})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
}

func TestResolveSensitiveHomeRelative(t *testing.T) {
	home := t.TempDir()
	homeEnv(t, home)
	for _, name := range wssensitive.HomeRelative() {
		path := filepath.Join(home, filepath.FromSlash(name), "secret")
		writeTestFile(t, path, []byte("secret"))
		requireRejected(t, path, []string{home}, "protected location")
	}
	// Home-relative names do not prohibit a project's unrelated .ssh directory.
	path := filepath.Join(home, "project", ".ssh", "fixture")
	writeTestFile(t, path, nil)
	r, err := Resolve(path, []string{home})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	custom := filepath.Join(home, "custom-credentials")
	writeTestFile(t, custom, nil)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", custom)
	requireRejected(t, custom, []string{home}, "protected location")
}
func TestResolveSymlinksAndHardlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires Windows privileges")
	}
	base := t.TempDir()
	homeEnv(t, base)
	root := filepath.Join(base, "project")
	path := filepath.Join(root, "inside")
	writeTestFile(t, path, []byte("x"))
	outside := filepath.Join(base, "outside")
	writeTestFile(t, outside, nil)
	for _, tc := range []struct {
		name, target string
		ok           bool
	}{{"good", path, true}, {"bad", outside, false}} {
		alias := filepath.Join(root, tc.name)
		if err := os.Symlink(tc.target, alias); err != nil {
			t.Fatal(err)
		}
		r, err := Resolve(alias, []string{root})
		if tc.ok {
			if err != nil {
				t.Fatal(err)
			}
			_ = r.Close()
		} else if err == nil {
			_ = r.Close()
			t.Fatal("escaped symlink")
		}
	}
	aliasRoot := filepath.Join(base, "root-link")
	if err := os.Symlink(root, aliasRoot); err != nil {
		t.Fatal(err)
	}
	r, err := Resolve(filepath.Join(aliasRoot, "inside"), []string{aliasRoot})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	secret := filepath.Join(base, ".ssh", "secret")
	writeTestFile(t, secret, nil)
	link := filepath.Join(root, "hardlink")
	hardlinkFile(t, secret, link)
	requireRejected(t, link, []string{root}, "protected location")
}
