package wslockremote

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPathsSyncRoots(t *testing.T) {
	for _, p := range []string{".", "./", "a/./b//"} {
		if _, err := ValidateSyncRoot(p); err != nil {
			t.Errorf("%q: %v", p, err)
		}
	}
	for _, p := range []string{"", "..", "a/../b", "/x", "//host/x", "C:/x", "C:x", "a\x00b", "a\\b", "NUL", "a/COM¹", "x.", ".ws-staging", "a/.ws-staging/data", ".ws-ephemeral/run"} {
		if _, err := ValidateSyncRoot(p); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	if _, err := ValidateRelPath("."); err == nil {
		t.Fatal("cwd/fetch root accepted")
	}
}

func TestExcludesRecursiveSegments(t *testing.T) {
	for _, p := range []string{"a/**/b", "**/node_modules/", "/build/**", "/a/*", "a/b"} {
		mustSync(t, validateExcludes([]string{p}))
	}
	for _, p := range []string{"../x", "a/../x", "/../x", "//x", "C:/x", "C:x", "a\x00b", "NUL", "a/**x", "a//b"} {
		if err := validateExcludes([]string{p}); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	for _, tc := range []struct {
		pattern, name string
		dir, want     bool
	}{
		{"a/**/b", "a/b", false, true}, {"a/**/b", "a/x/y/b/file", false, true},
		{"a/**/b", "x/a/b", false, false}, {"a/**/b", "a/x/by", false, false},
		{"**/node_modules/", "node_modules", true, true}, {"**/node_modules/", "node_modules", false, false},
		{"**/node_modules/", "a/node_modules/pkg/file", false, true}, {"**/node_modules/", "a/node_modules", false, false},
		{"/build/**", "build", true, true}, {"/build/**", "build/a/file", false, true},
		{"/build/**", "x/build/file", false, false}, {"/build/*", "build/file", false, true},
		{"/build", "x/build", true, false}, {"a/?/b", "a/x/b", false, true},
	} {
		if got := excluded(tc.name, tc.dir, []string{tc.pattern}); got != tc.want {
			t.Errorf("%q %q dir=%v got=%v want=%v", tc.pattern, tc.name, tc.dir, got, tc.want)
		}
	}
}

func TestRsyncExcludesRecursiveExpansion(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"a/**/b", []string{"a/b", "a/**/b"}},
		{"**/node_modules/", []string{"**/node_modules/"}},
		{"/build/**", []string{"/build"}},
		{"a/**/", []string{"/a/"}},
		{"a/**/**/b", []string{"a/b", "a/**/b"}},
		{"a/**/b/**/c", []string{"a/b/c", "a/b/**/c", "a/**/b/c", "a/**/b/**/c"}},
	} {
		got, err := rsyncExcludes([]string{tc.in})
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s=%v err=%v want=%v", tc.in, got, err, tc.want)
		}
	}
	if _, err := rsyncExcludes([]string{strings.Repeat("a/**/", 12) + "b"}); err == nil {
		t.Fatal("unbounded expansion")
	}
}

func TestSyncRootAndRecursiveExcludesProtectDeletes(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "a/x/b/local", "must not send")
	putSync(t, local, "src/keep", "send")
	putSync(t, remote, "a/x/b/remote", "must not delete")
	putSync(t, remote, "orphan/deep/node_modules/pkg", "protected descendant")
	putSync(t, remote, "obsolete", "delete")
	f := newSyncFixture(t, remote)
	mustSync(t, PushSync(f.ctx, f, SyncOptions{LocalRoot: local, Dirs: []string{"."},
		Transport: SyncDriverTar, Excludes: []string{"a/**/b", "**/node_modules/"}}))
	for _, name := range []string{"a/x/b/remote", "orphan/deep/node_modules/pkg", "src/keep"} {
		if _, err := os.Stat(filepath.Join(remote, filepath.FromSlash(name))); err != nil {
			t.Fatal(name, err)
		}
	}
	for _, name := range []string{"a/x/b/local", "obsolete"} {
		if _, err := os.Stat(filepath.Join(remote, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestSyncDriverSelection(t *testing.T) {
	for _, driver := range []string{"", SyncDriverAuto, SyncDriverTar, SyncDriverRsync, SyncDriverNone, SyncDriverExternal, SyncDriverSftp, "bad"} {
		for _, local := range []string{"", "rsync"} {
			for _, remote := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/local=%s/remote=%v", driver, local, remote), func(t *testing.T) {
					got, err := SelectSyncDriver(driver, Control{HasRsync: remote, Features: []string{FeatureSyncV2}}, local)
					wantError := driver == "bad" || driver == SyncDriverSftp || driver == SyncDriverRsync && (local == "" || !remote)
					if (err != nil) != wantError {
						t.Fatalf("drivers=%v err=%v", got, err)
					}
					if wantError {
						return
					}
					want := driver
					if want == "" || want == SyncDriverAuto {
						want = ChooseTransport(local, remote)
					}
					if len(got) != 1 || got[0].Name() != want {
						t.Fatalf("drivers=%v want=%s", got, want)
					}
				})
			}
		}
	}
	for _, dirs := range [][]string{{"."}, {"./"}} {
		if !SyncNeedsV2(dirs, nil) {
			t.Fatal("root needs sync_v2")
		}
	}
	if !SyncNeedsV2(nil, []string{"a/**/b"}) || SyncNeedsV2([]string{"tree"}, []string{"*.o", "/cache/"}) {
		t.Fatal("feature detection")
	}
}

func TestSyncDriverNoneSendsNothing(t *testing.T) {
	drivers, err := SelectSyncDriver(SyncDriverNone, Control{}, "")
	mustSync(t, err)
	// No transport and no valid root: a no-op must not touch either.
	mustSync(t, drivers[0].Push(context.Background(), SyncPlan{LocalRoot: "absent", Dirs: []string{"."}}))
}

func TestSyncDriverExternalHelper(t *testing.T) {
	if os.Getenv("WS_SYNC_HELPER") != "1" {
		return
	}
	values := map[string]string{}
	for _, key := range []string{"WS_SYNC_LOCAL_ROOT", "WS_SYNC_DIRS", "WS_SYNC_EXCLUDES", "WS_SYNC_REMOTE_HOST", "WS_SYNC_REMOTE_ROOT", "WS_SYNC_REMOTE_WORKDIR", "WS_SYNC_SYMLINK_POLICY", "WS_SYNC_MODE"} {
		values[key] = os.Getenv(key)
	}
	b, _ := json.Marshal(values)
	if err := os.WriteFile("hook-env.json", b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSyncDriverExternalEnvAndFailure(t *testing.T) {
	t.Setenv("WS_SYNC_HELPER", "1")
	t.Setenv("WS_SYNC_REMOTE_HOST", "stale inherited value")
	root := t.TempDir()
	p := SyncPlan{LocalRoot: root, Dirs: []string{".", "space dir"}, Excludes: []string{"a/**/b"}, SymlinkPolicy: SymlinkSkip,
		RemoteWorkdir: "/work/run", Profile: Profile{Host: "host", RemoteRoot: "/remote", SyncExternalCmd: fmt.Sprintf("\"%s\" -test.run=^TestSyncDriverExternalHelper$", os.Args[0])}}
	d := externalSyncDriver{}
	mustSync(t, d.Push(context.Background(), p))
	b, err := os.ReadFile(filepath.Join(root, "hook-env.json"))
	mustSync(t, err)
	var got map[string]string
	mustSync(t, json.Unmarshal(b, &got))
	canonical, err := canonicalRoot(root)
	mustSync(t, err)
	want := map[string]string{"WS_SYNC_LOCAL_ROOT": canonical, "WS_SYNC_DIRS": `[".","space dir"]`, "WS_SYNC_EXCLUDES": `["a/**/b"]`,
		"WS_SYNC_REMOTE_HOST": "host", "WS_SYNC_REMOTE_ROOT": "/remote", "WS_SYNC_REMOTE_WORKDIR": "/work/run", "WS_SYNC_SYMLINK_POLICY": SymlinkSkip, "WS_SYNC_MODE": SyncModeIncremental}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("env=%v want=%v", got, want)
	}
	p.Profile.SyncExternalCmd = "exit 23"
	err = d.Push(context.Background(), p)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("failure=%v", err)
	}
}

func TestSyncTarSymlinkPolicyMatrix(t *testing.T) {
	for _, policy := range []string{SymlinkPreserve, SymlinkSkip, SymlinkError} {
		for _, target := range []string{"file", "../outside", "/absolute"} {
			t.Run(policy+"/"+target, func(t *testing.T) {
				root := t.TempDir()
				putSync(t, root, "file", "body")
				makeSyncLink(t, target, filepath.Join(root, "link"))
				entries, err := scanTree(context.Background(), root, nil, true, policy)
				wantError := policy == SymlinkError || policy == SymlinkPreserve && target != "file"
				if (err != nil) != wantError {
					t.Fatalf("scan=%v err=%v", entries, err)
				}
				var archive bytes.Buffer
				i, err := os.Lstat(filepath.Join(root, "link"))
				mustSync(t, err)
				err = writeTar(context.Background(), &archive, root, []entry{{Path: "link", Type: "link", Link: target, Mode: uint32(i.Mode().Perm()), Mtime: i.ModTime().Unix()}}, nil, policy)
				if (err != nil) != wantError {
					t.Fatalf("writeTar=%v", err)
				}
				dst := t.TempDir()
				b := craftedTar(t, &tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: target})
				err = applyTar(context.Background(), dst, bytes.NewReader(b), "", nil, nil, policy)
				if (err != nil) != wantError {
					t.Fatalf("applyTar=%v", err)
				}
				_, err = os.Lstat(filepath.Join(dst, "link"))
				if policy == SymlinkSkip && !os.IsNotExist(err) {
					t.Fatal("skip created link")
				}
			})
		}
	}
}

func TestSyncTarSkipProtectsRemoteLinks(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "tree/file", "body")
	makeSyncLink(t, "/outside", filepath.Join(local, "tree/local-link"))
	putSync(t, remote, "tree/orphan/file", "delete")
	makeSyncLink(t, "/outside", filepath.Join(remote, "tree/orphan/link"))
	f := newSyncFixture(t, remote, SymlinkSkip)
	mustSync(t, PushSync(f.ctx, f, SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: SyncDriverTar, SymlinkPolicy: SymlinkSkip}))
	if _, err := os.Lstat(filepath.Join(remote, "tree/local-link")); !os.IsNotExist(err) {
		t.Fatal("sent skipped link", err)
	}
	if _, err := os.Lstat(filepath.Join(remote, "tree/orphan/link")); err != nil {
		t.Fatal("deleted protected remote link", err)
	}
	if _, err := os.Stat(filepath.Join(remote, "tree/orphan/file")); !os.IsNotExist(err) {
		t.Fatal("did not delete unprotected file", err)
	}
	putSync(t, local, "tree/orphan", "cannot replace a protected directory")
	if err := PushSync(f.ctx, f, SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: SyncDriverTar, SymlinkPolicy: SymlinkSkip}); err == nil || !strings.Contains(err.Error(), "protected") {
		t.Fatalf("replace=%v", err)
	}
}
