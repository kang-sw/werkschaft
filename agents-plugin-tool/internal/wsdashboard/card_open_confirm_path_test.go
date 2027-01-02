package wsdashboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func cardConfirmHardlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Link(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("hard links unavailable on this filesystem: %v", err)
		}
		t.Fatal(err)
	}
}

func TestCardOpenConfirmQueuePathValidation(t *testing.T) {
	f := startCardOpenFixture(t)
	credential := filepath.Join(f.root, ".codex", "auth.json")
	alias := filepath.Join(f.away, "credential-alias")
	curlSymlink(t, filepath.Dir(credential), alias)
	hard := filepath.Join(f.away, "hardlink.txt")
	cardConfirmHardlink(t, credential, hard)
	final := filepath.Join(f.away, "final-link")
	curlSymlink(t, filepath.Join(f.away, "secret.txt"), final)
	parent := filepath.Join(f.away, "parent-link")
	curlSymlink(t, filepath.Join(f.away, "dir"), parent)
	for _, tc := range []struct {
		name string
		kind CardOpenKind
		path string
		line int
		want error
	}{
		{"credential", CardOpenPreview, credential, 0, errCardPathDenied},
		{"credential alias", CardOpenPreview, filepath.Join(alias, "auth.json"), 0, errCardPathOutside},
		{"credential hardlink", CardOpenPreview, hard, 0, errCardPathOutside},
		{"final symlink", CardOpenPreview, final, 0, errCardPathOutside},
		{"tilde", CardOpenPreview, "~", 0, errCardPathHome},
		{"tilde slash", CardOpenPreview, "~/file", 0, errCardPathHome},
		{"tilde named", CardOpenExplorer, "~user", 0, errCardPathHome},
		{"tilde named file", CardOpenPreview, "~user/file", 0, errCardPathHome},
		{"file for explorer", CardOpenExplorer, filepath.Join(f.away, "secret.txt"), 0, errCardPathOutside},
		{"dir for preview", CardOpenPreview, f.away, 0, errCardPathOutside},
		{"invalid kind", CardOpenKind("confirm"), f.away, 0, errCardOpenKind},
		{"directory line", CardOpenExplorer, f.away, 1, errCardOpenLine},
		{"negative line", CardOpenPreview, filepath.Join(f.away, "secret.txt"), -1, errCardOpenLine},
		{"network", CardOpenPreview, `\\server\share\secret.txt`, 0, errCardPathDenied},
		{"network slash", CardOpenPreview, "//server/share/secret.txt", 0, errCardPathDenied},
		{"device namespace", CardOpenPreview, `\\?\GLOBALROOT\Device\secret.txt`, 0, errCardPathDenied},
		{"NUL", CardOpenPreview, filepath.Join(f.away, "secret.txt") + "\x00", 0, errCardPathDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := f.d.OpenSessionCard(context.Background(), CardOpenRequest{ReplyID: "livesession", Kind: tc.kind, Path: tc.path, Line: tc.line})
			if !errors.Is(err, tc.want) || res.RequestID != "" {
				t.Fatalf("queue = %+v %v, want %v", res, err, tc.want)
			}
			if strings.Contains(err.Error(), f.away) || strings.Contains(err.Error(), f.root) {
				t.Fatal("refusal leaked path")
			}
		})
	}
	// Parent symlinks are resolved at queue time and their original spelling is
	// retained so replacement of that link can be detected before approval.
	res := cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(parent, "secret.txt"), 0)
	if w := cardConfirmRequest(f.d, "approve", res.RequestID); w.Code != 200 || !strings.Contains(w.Body.String(), filepath.Base(f.away)) {
		t.Fatalf("resolved parent = %d %s", w.Code, w.Body.String())
	}
	if len(f.d.cardOpens.confirmations) != 0 {
		t.Fatal("refused inputs left pending decisions")
	}
}

func TestCardOpenConfirmOutsideTargetStrictValidation(t *testing.T) {
	f := cardFiles(t, t.TempDir())
	cases := []struct {
		path string
		kind CardOpenKind
		want error
	}{
		{filepath.Join(f.away, "secret.txt"), CardOpenExplorer, errCardPathNotDir},
		{f.away, CardOpenPreview, errCardPathNotFile},
		{filepath.Join(f.root, ".ssh"), CardOpenExplorer, errCardPathDenied},
		{"~user/file", CardOpenPreview, errCardPathHome},
		{"~/file", CardOpenPreview, errCardPathHome},
		{`\\server\share`, CardOpenExplorer, errCardPathDenied},
		{`\\.\NUL`, CardOpenPreview, errCardPathDenied},
		{filepath.Join(f.away, "missing"), CardOpenPreview, errCardPathMissing},
		{filepath.Join(f.away, "secret.txt"), CardOpenKind("web"), errCardOpenKind},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			struct {
				path string
				kind CardOpenKind
				want error
			}{filepath.Join(f.away, "CON"), CardOpenPreview, errCardPathDenied},
			struct {
				path string
				kind CardOpenKind
				want error
			}{"../CON", CardOpenPreview, errCardPathDenied},
			struct {
				path string
				kind CardOpenKind
				want error
			}{"CON/..", CardOpenExplorer, errCardPathDenied},
			struct {
				path string
				kind CardOpenKind
				want error
			}{`..\sub\con.txt`, CardOpenPreview, errCardPathDenied},
			struct {
				path string
				kind CardOpenKind
				want error
			}{"C:../sibling.txt", CardOpenPreview, errCardPathDenied},
		)
	}
	for _, tc := range cases {
		if got, err := cardOpenOutsideTarget(f.root, tc.kind, tc.path); !errors.Is(err, tc.want) || got != "" {
			t.Errorf("target %q = %q %v, want %v", tc.path, got, err, tc.want)
		}
	}
}

func TestCardOpenConfirmOutsideTargetRelativeParent(t *testing.T) {
	clearCredentialEnv(t)
	parent := wstestutil.CanonicalTempDir(t)
	root := filepath.Join(parent, "project")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	sibling := filepath.Join(parent, "sibling.txt")
	writeFile(t, sibling, "sibling")

	got, err := cardOpenOutsideTarget(root, CardOpenExplorer, "..")
	if err != nil || got != parent {
		t.Fatalf("explorer .. = %q %v, want %q nil", got, err, parent)
	}
	got, err = cardOpenOutsideTarget(root, CardOpenPreview, "../sibling.txt")
	if err != nil || got != sibling {
		t.Fatalf("preview ../sibling.txt = %q %v, want %q nil", got, err, sibling)
	}
	if runtime.GOOS == "windows" {
		got, err = cardOpenOutsideTarget(root, CardOpenPreview, `..\sibling.txt`)
		if err != nil || got != sibling {
			t.Fatalf("preview ..\\sibling.txt = %q %v, want %q nil", got, err, sibling)
		}
	}
}

func TestCardOpenConfirmTargetRecheckedAtMetadataAndApproval(t *testing.T) {
	for _, action := range []string{"metadata", "approve"} {
		for _, swap := range []string{"final symlink", "parent symlink", "credential alias", "credential hardlink", "file becomes dir", "dir becomes file", "missing"} {
			t.Run(action+"/"+swap, func(t *testing.T) {
				f := startCardOpenFixture(t)
				target := filepath.Join(f.away, "target.txt")
				writeFile(t, target, "target")
				kind := CardOpenPreview
				if swap == "parent symlink" {
					target = filepath.Join(f.away, "parent", "target.txt")
					writeFile(t, target, "original")
				}
				if swap == "dir becomes file" {
					target = filepath.Join(f.away, "directory")
					if err := os.Mkdir(target, 0700); err != nil {
						t.Fatal(err)
					}
					kind = CardOpenExplorer
				}
				res := cardConfirmOpen(t, f.d, kind, target, 0)
				if swap == "parent symlink" {
					other := filepath.Join(f.away, "other")
					writeFile(t, filepath.Join(other, "target.txt"), "other")
					if err := os.RemoveAll(filepath.Dir(target)); err != nil {
						t.Fatal(err)
					}
					curlSymlink(t, other, filepath.Dir(target))
				} else {
					if err := os.Remove(target); err != nil {
						t.Fatal(err)
					}
					switch swap {
					case "final symlink":
						curlSymlink(t, filepath.Join(f.away, "secret.txt"), target)
					case "credential alias":
						curlSymlink(t, filepath.Join(f.root, ".codex", "auth.json"), target)
					case "credential hardlink":
						cardConfirmHardlink(t, filepath.Join(f.root, ".codex", "auth.json"), target)
					case "file becomes dir":
						if err := os.Mkdir(target, 0700); err != nil {
							t.Fatal(err)
						}
					case "dir becomes file":
						writeFile(t, target, "replacement")
					}
				}
				want := 410
				if swap == "final symlink" || swap == "parent symlink" {
					want = 409
				}
				w := cardConfirmRequest(f.d, action, res.RequestID)
				if w.Code != want {
					t.Fatalf("recheck = %d %s, want %d", w.Code, w.Body.String(), want)
				}
				if strings.Contains(w.Body.String(), f.away) || strings.Contains(f.log.String(), f.away) {
					t.Fatal("recheck refusal leaked path")
				}
				if w := cardConfirmRequest(f.d, "approve", res.RequestID); w.Code != 410 {
					t.Fatal("failed recheck did not remove stale card")
				}
			})
		}
	}
}

func TestCardOpenConfirmOriginalParentAliasRechecked(t *testing.T) {
	f := startCardOpenFixture(t)
	original := filepath.Join(f.away, "original")
	replacement := filepath.Join(f.away, "replacement")
	writeFile(t, filepath.Join(original, "file.txt"), "original")
	writeFile(t, filepath.Join(replacement, "file.txt"), "replacement")
	alias := filepath.Join(f.away, "alias")
	curlSymlink(t, original, alias)
	res := cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(alias, "file.txt"), 0)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	curlSymlink(t, replacement, alias)
	if w := cardConfirmRequest(f.d, "approve", res.RequestID); w.Code != 409 {
		t.Fatalf("swapped original alias = %d %s", w.Code, w.Body.String())
	}
}

func TestCardOpenConfirmHandoffDuringRecheck(t *testing.T) {
	f := startCardOpenFixture(t)
	for _, action := range []string{"metadata", "approve"} {
		changed := false
		d := f.quiet(func(host *stubAgentMetaHost) {
			if !changed {
				return
			}
			host.mu.Lock()
			host.records["livesession"] = AgentRecordSnapshot{ReplyID: "livesession", Lead: true, HandedOffAt: "2026-01-02T03:04:05Z"}
			host.mu.Unlock()
		})
		d.dir = f.dir
		res := cardConfirmOpen(t, d, CardOpenPreview, filepath.Join(f.away, "secret.txt"), 0)
		changed = true
		// AgentRecord returns its pre-hook snapshot on the first call. The final
		// authority check must see the handoff that happened during that lookup.
		if w := cardConfirmRequest(d, action, res.RequestID); w.Code != 410 {
			t.Fatalf("handoff during %s = %d", action, w.Code)
		}
	}
}
