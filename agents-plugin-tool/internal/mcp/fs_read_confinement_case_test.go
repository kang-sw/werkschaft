package mcp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func fsReadCaseInsensitive(t *testing.T, stored, alias string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin stored-case handle paths")
	}
	a, err := os.Stat(stored)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(alias)
	if os.IsNotExist(err) {
		t.Skip("test volume is case-sensitive")
	}
	if err != nil || !os.SameFile(a, b) {
		t.Fatalf("case alias identity: %v", err)
	}
}

// Exercise production admission, real opened handles, and directory walks for
// both absolute parent grants and the bound worktree. No handle seam is used.
func TestFSReadConfinementCaseAliases(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin stored-case handle paths")
	}
	for _, kind := range []string{"worktree", "directory-grant", "file-grant"} {
		t.Run(kind, func(t *testing.T) {
			f := newFSReadConfinementFixture(t)
			stored, alias := f.root, filepath.Join(filepath.Dir(f.root), strings.ToUpper(filepath.Base(f.root)))
			single := kind == "file-grant"
			if kind != "worktree" {
				stored = filepath.Join(f.external, "StoredCase")
				alias = filepath.Join(f.external, "storedcase")
				if single {
					stored += ".txt"
					alias += ".txt"
					fsReadUnitWrite(t, stored)
				} else {
					mustWrite(t, stored, "sample.txt", "granted needle\n")
				}
			}
			fsReadCaseInsensitive(t, stored, alias)
			canonical, err := filepath.EvalSymlinks(alias)
			if err != nil || canonical != alias {
				t.Fatalf("grant spelling: %q, %v; want %q", canonical, err, alias)
			}
			if kind == "worktree" {
				f.binding.Root, f.binding.Cwd = alias, alias
			} else {
				f.setGrants(canonical)
			}
			if !single {
				mustWrite(t, stored, "ignored.txt", "ignored needle\n")
				mustWrite(t, stored, ".gitignore", "ignored.txt\n")
				// Grant discovery must stop before this ungranted parent.
				mustWrite(t, filepath.Dir(stored), ".gitignore", "sample.txt\n")
			}
			for _, mode := range []string{"warn", "enforce"} {
				f.setMode(t, f.key, mode)
				for _, inner := range []bool{false, true} {
					for _, action := range fsReadConfinementActions() {
						if single && action.directory {
							continue
						}
						t.Run(fmt.Sprintf("%s/inner=%v/%s", mode, inner, action.name), func(t *testing.T) {
							args := action.args(alias, f.key)
							if single {
								args["path"] = alias
							}
							resp := fsReadConfinementInvoke(t, f, inner, action.tool, args)
							_, diagnostic := fsReadConfinementBlocks(t, resp)
							text := fsReadConfinementPayload(t, resp)
							control := "sample.txt"
							if !action.directory {
								control = "needle"
								if single {
									control = "fixture"
								}
							}
							if responseIsError(resp) || diagnostic != "" || !strings.Contains(text, control) {
								t.Fatalf("authorized case alias: %s; diagnostic=%s", text, diagnostic)
							}
							if (action.tool == "fs.grep" || action.tool == "fs.glob") && strings.Contains(text, "ignored.txt") {
								t.Fatalf("ignore boundary lost: %s", text)
							}
						})
					}
				}
			}
		})
	}
}

func TestFSReadConfinementCaseSensitiveSibling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Darwin case-sensitive boundary")
	}
	base := wstestutil.CanonicalTempDir(t)
	root, sibling := filepath.Join(base, "StoredCase"), filepath.Join(base, "storedcase")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sibling, 0700); err == nil {
		t.Log("real case-sensitive sibling check")
		path := filepath.Join(sibling, "file")
		fsReadUnitWrite(t, path)
		p, _ := fsReadUnitProtection("enforce", root, path, path)
		if p.guard.reach.contains(path) || p.CheckPath(path) == nil {
			t.Fatal("case-sensitive sibling widened reach")
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := fsCheckOpened(f, p); !errors.Is(err, errFSReadConfinement) {
			t.Fatalf("sibling handle admitted: %v", err)
		}
		// A case-only sibling symlink must not normalize a replaced grant.
		if err := os.RemoveAll(root); err != nil {
			t.Fatal(err)
		}
		fsReadConfinementSymlink(t, sibling, root)
		if p.CheckPath(filepath.Join(root, "file")) == nil {
			t.Fatal("case-only sibling link widened reach")
		}
	} else if !os.IsExist(err) {
		t.Fatal(err)
	} else {
		t.Log("case-insensitive volume; deterministic stored-spelling/identity checks follow")
	}
	// These proofs model a case-sensitive volume even on an insensitive host.
	// Real independent inode identities distinguish spelling from identity; the
	// same-identity case also rejects separately stored names (e.g. hard links).
	a, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	otherDir := wstestutil.CanonicalTempDir(t)
	b, err := os.Stat(otherDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, stored string
		info         os.FileInfo
	}{
		{"distinct-stored-sibling", sibling, b},
		{"same-identity-distinct-spelling", sibling, a},
		{"same-spelling-distinct-identity", root, b},
		{"unverified-prefix", root, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probes := 0
			probe := func(path string) (string, os.FileInfo) {
				probes++
				if path == root {
					return root, a
				}
				if path != sibling {
					t.Fatalf("probed beyond authority prefix: %q", path)
				}
				return tc.stored, tc.info
			}
			matched, stored := fsReadCaseMatch(root, filepath.Join(sibling, "missing", "file"), probe)
			if matched != "" || stored != "" || probes != 2 {
				t.Fatalf("unproved sibling admitted: %q %q; probes=%d", matched, stored, probes)
			}
		})
	}
}

func TestFSReadConfinementCaseReplacedAuthority(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin stored-case handle paths")
	}
	for _, ancestor := range []bool{false, true} {
		t.Run(fmt.Sprintf("ancestor=%v", ancestor), func(t *testing.T) {
			base := wstestutil.CanonicalTempDir(t)
			stored := filepath.Join(base, "StoredCase")
			alias := filepath.Join(base, "storedcase")
			replaced := stored
			if ancestor {
				stored = filepath.Join(stored, "NestedCase")
				alias = filepath.Join(alias, "nestedcase")
			}
			mustWrite(t, stored, "file", "fixture\n")
			fsReadCaseInsensitive(t, stored, alias)
			requested := filepath.Join(alias, "file")
			p, d := fsReadUnitProtection("enforce", filepath.Join(base, "work"), requested, requested, alias)
			if err := p.CheckPath(requested); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(requested)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if _, err := fsCheckOpened(f, p); err != nil || d.active {
				t.Fatalf("initial handle: %v", err)
			}
			r := p.guard.reach
			if got := r.admittedRoot(filepath.Join(stored, "file")); got != stored {
				t.Fatalf("stored ignore boundary = %q, want %q", got, stored)
			}
			if len(r.caseRoots) != len(r.roots) || r.caseRoots[1] != stored {
				t.Fatalf("stored authority spellings = %q", r.caseRoots)
			}
			variant := filepath.Join(base, "STOREDCASE")
			if ancestor {
				variant = filepath.Join(variant, "NESTEDCASE")
			}
			if !r.contains(filepath.Join(variant, "file")) {
				t.Fatal("independently verified third spelling refused")
			}
			if r.caseRoots[1] != stored {
				t.Fatal("arbitrary spelling replaced stored authority")
			}
			moved := filepath.Join(base, "Moved")
			if err := os.Rename(replaced, moved); err != nil {
				t.Fatal(err)
			}
			fsReadConfinementSymlink(t, moved, replaced)
			if r.contains(filepath.Join(variant, "file")) {
				t.Fatal("previous proof retained an arbitrary spelling")
			}
			if err := p.CheckPath(requested); !errors.Is(err, errFSReadConfinement) {
				t.Fatalf("replacement widened cached reach: %v", err)
			}
			if _, err := fsCheckOpened(f, p); !errors.Is(err, errFSReadConfinement) {
				t.Fatalf("moved handle retained reach: %v", err)
			}
			fresh, _ := fsReadUnitProtection("enforce", filepath.Join(base, "work"), requested, requested, alias)
			if err := fresh.CheckPath(requested); !errors.Is(err, errFSReadConfinement) {
				t.Fatalf("replacement widened fresh reach: %v", err)
			}
		})
	}
}
