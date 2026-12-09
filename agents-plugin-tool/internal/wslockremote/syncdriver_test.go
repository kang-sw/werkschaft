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
				// Production callers canonicalize roots before scanning or archiving.
				root, err := canonicalRoot(t.TempDir())
				mustSync(t, err)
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
				dst, err := canonicalRoot(t.TempDir())
				mustSync(t, err)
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

func TestSftpClientSelectionWindowsOpenSSHPairAndCustomClients(t *testing.T) {
	const (
		nativeSftp = `C:\Windows\System32\OpenSSH\sftp.exe`
		nativeSSH  = `C:\Windows\System32\OpenSSH\ssh.exe`
		pathSftp   = `C:\Program Files\Git\usr\bin\sftp.exe`
		customSftp = `C:\tools\custom-sftp.exe`
		customSSH  = `C:\Program Files\OpenSSH\ssh.exe`
	)
	files := func(paths ...string) func(string) bool {
		set := make(map[string]bool, len(paths))
		for _, p := range paths {
			set[strings.ToLower(strings.ReplaceAll(p, `\`, `/`))] = true
		}
		return func(p string) bool {
			return set[strings.ToLower(strings.ReplaceAll(p, `\`, `/`))]
		}
	}
	look := func(mapping map[string]string) func(string, []string) (string, error) {
		return func(name string, _ []string) (string, error) {
			if p, ok := mapping[name]; ok {
				return p, nil
			}
			return "", exec.ErrNotFound
		}
	}
	winEnv := []string{`SystemRoot=C:\Windows`}
	cases := []struct {
		name        string
		resolver    sftpClientResolver
		env         []string
		sftpProgram string
		sshProgram  string
		wantSftp    string
		wantSSH     string
		wantErr     bool
	}{
		{
			name:        "windows both defaults prefers native pair over path",
			resolver:    sftpClientResolver{goos: "windows", lookPath: look(map[string]string{"sftp": pathSftp}), isFile: files(nativeSftp, nativeSSH), getenv: func(string) string { return "" }},
			env:         winEnv,
			sftpProgram: "",
			sshProgram:  "ssh",
			wantSftp:    nativeSftp,
			wantSSH:     nativeSSH,
		},
		{
			name:        "windows explicit default sftp and ssh.exe prefers native pair",
			resolver:    sftpClientResolver{goos: "windows", lookPath: look(map[string]string{"sftp": pathSftp}), isFile: files(nativeSftp, nativeSSH), getenv: func(string) string { return "" }},
			env:         winEnv,
			sftpProgram: "sftp",
			sshProgram:  "ssh.exe",
			wantSftp:    nativeSftp,
			wantSSH:     nativeSSH,
		},
		{
			name:        "windows explicit default sftp.exe and empty ssh prefers native pair",
			resolver:    sftpClientResolver{goos: "windows", lookPath: look(nil), isFile: files(nativeSftp, nativeSSH), getenv: func(string) string { return "" }},
			env:         winEnv,
			sftpProgram: "sftp.exe",
			sshProgram:  "",
			wantSftp:    nativeSftp,
			wantSSH:     nativeSSH,
		},
		{
			name:       "windows partial native pair (missing ssh.exe) falls back to path",
			resolver:   sftpClientResolver{goos: "windows", lookPath: look(map[string]string{"sftp": pathSftp}), isFile: files(nativeSftp), getenv: func(string) string { return "" }},
			env:        winEnv,
			sshProgram: "ssh",
			wantSftp:   pathSftp,
			wantSSH:    "ssh",
		},
		{
			name:       "windows missing path and missing native pair errors",
			resolver:   sftpClientResolver{goos: "windows", lookPath: look(nil), isFile: files(), getenv: func(string) string { return "" }},
			env:        winEnv,
			sshProgram: "ssh",
			wantErr:    true,
		},
		{
			name:        "windows explicit custom SftpProgram path preserved without overriding ssh",
			resolver:    sftpClientResolver{goos: "windows", lookPath: look(map[string]string{"sftp": pathSftp}), isFile: files(nativeSftp, nativeSSH), getenv: func(string) string { return "" }},
			env:         winEnv,
			sftpProgram: customSftp,
			sshProgram:  "ssh",
			wantSftp:    customSftp,
			wantSSH:     "ssh",
		},
		{
			name:        "windows explicit custom bare SftpProgram resolved via env",
			resolver:    sftpClientResolver{goos: "windows", lookPath: look(map[string]string{"my-sftp": customSftp}), isFile: files(nativeSftp, nativeSSH), getenv: func(string) string { return "" }},
			env:         winEnv,
			sftpProgram: "my-sftp",
			sshProgram:  "ssh",
			wantSftp:    customSftp,
			wantSSH:     "ssh",
		},
		{
			name:       "windows custom ssh preserves custom ssh and resolves path sftp without sibling inference",
			resolver:   sftpClientResolver{goos: "windows", lookPath: look(map[string]string{"sftp": pathSftp}), isFile: files(nativeSftp, nativeSSH, `C:\Program Files\OpenSSH\sftp.exe`), getenv: func(string) string { return "" }},
			env:        winEnv,
			sshProgram: customSSH,
			wantSftp:   pathSftp,
			wantSSH:    customSSH,
		},
		{
			name:       "linux uses PATH sftp and preserves sshProgram",
			resolver:   sftpClientResolver{goos: "linux", lookPath: look(map[string]string{"sftp": "/usr/bin/sftp"}), isFile: files(nativeSftp, nativeSSH), getenv: func(string) string { return `C:\Windows` }},
			sshProgram: "/opt/bin/ssh",
			wantSftp:   "/usr/bin/sftp",
			wantSSH:    "/opt/bin/ssh",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotSftp, gotSSH, err := tc.resolver.resolve(tc.env, tc.sftpProgram, tc.sshProgram)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v wantErr=%v (sftp=%q ssh=%q)", err, tc.wantErr, gotSftp, gotSSH)
			}
			if tc.wantErr {
				return
			}
			if gotSftp != tc.wantSftp || gotSSH != tc.wantSSH {
				t.Fatalf("got=(%q, %q) want=(%q, %q)", gotSftp, gotSSH, tc.wantSftp, tc.wantSSH)
			}
		})
	}
}

func TestSftpMissingClientAutoFallbackTarDotRoot(t *testing.T) {
	missingResolver := &sftpClientResolver{
		goos:     "windows",
		lookPath: func(string, []string) (string, error) { return "", exec.ErrNotFound },
		isFile:   func(string) bool { return false },
		getenv:   func(string) string { return "" },
	}
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "src/keep", "from tar fallback")
	putSync(t, local, "cache/ignored", "skip")
	putSync(t, remote, "obsolete/old", "remove")
	putSync(t, remote, "cache/keep", "protected")
	f := newSyncFixture(t, remote)
	plan := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Excludes: []string{"**/cache/"}, Transport: f, Profile: Profile{Host: "host"}}
	sftpOnly := sftpSyncDriver{clients: missingResolver}
	if err := PushSyncDrivers(f.ctx, []SyncDriver{sftpOnly}, plan); err == nil {
		t.Fatal("explicit sftp succeeded without sftp binary")
	}
	if err := PushSyncDrivers(f.ctx, []SyncDriver{sftpOnly, muxSyncDriver(SyncDriverTar)}, plan); err != nil {
		t.Fatalf("auto fallback tar failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(remote, "src/keep"))
	if err != nil || string(got) != "from tar fallback" {
		t.Fatalf("remote src/keep=%q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(remote, "obsolete")); !os.IsNotExist(err) {
		t.Fatalf("obsolete survived tar fallback: %v", err)
	}
	if _, err := os.Stat(filepath.Join(remote, "cache/keep")); err != nil {
		t.Fatalf("excluded remote path removed: %v", err)
	}
	// Policy failures must fail closed rather than falling back to tar.
	makeSyncLink(t, "src/keep", filepath.Join(local, "link"))
	policyPlan := SyncPlan{LocalRoot: local, Dirs: []string{"."}, SymlinkPolicy: SymlinkError, Transport: f, Profile: Profile{Host: "host"}}
	if err := PushSyncDrivers(f.ctx, []SyncDriver{sftpOnly, muxSyncDriver(SyncDriverTar)}, policyPlan); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("policy failure fell back or wrong err: %v", err)
	}
}

func TestMuxTarWithSyncV2ChecksSameSizeMtimeContent(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "file", "new")
	putSync(t, remote, "file", "old")
	f := newSyncFixture(t, remote)
	plan := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Hello: Control{Features: []string{FeatureSyncV2}}, Transport: f, Profile: Profile{Host: "host"}}
	if err := (muxSyncDriver(SyncDriverTar)).Push(f.ctx, plan); err != nil {
		t.Fatalf("tar sync_v2 failed: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(remote, "file")); err != nil || string(got) != "new" {
		t.Fatalf("remote file=%q err=%v", got, err)
	}
}

func TestSyncRemoteLinkRootsProjectionAndQuota(t *testing.T) {
	maxUserExcludes := make([]string, 128)
	for i := range maxUserExcludes {
		maxUserExcludes[i] = fmt.Sprintf("ignored-%03d", i)
	}

	t.Run("128 user excludes plus remote_links stays within quota and protects link", func(t *testing.T) {
		local, remote, outside := t.TempDir(), t.TempDir(), t.TempDir()
		putSync(t, local, "src/main.go", "package main")
		putSync(t, local, "ignored-000", "skip-user")
		putSync(t, local, "deps/sdk/local-only", "never-upload")
		putSync(t, outside, "prebuilt.lib", "host-sdk")
		mustSync(t, os.MkdirAll(filepath.Join(remote, "deps"), 0755))
		makeSyncLink(t, outside, filepath.Join(remote, "deps/sdk"))

		f := newWorkspaceFixture(t, Workspace{Root: remote, RemoteLinkRoots: []string{"deps/sdk"}})
		plan := SyncPlan{
			LocalRoot:       local,
			Dirs:            []string{"."},
			Excludes:        maxUserExcludes,
			RemoteLinkRoots: []string{"deps/sdk"},
			Transport:       f,
			Profile:         Profile{Host: "host"},
		}
		mustSync(t, (muxSyncDriver(SyncDriverTar)).Push(f.ctx, plan))

		if _, err := os.Stat(filepath.Join(remote, "src/main.go")); err != nil {
			t.Fatalf("expected synced file: %v", err)
		}
		if _, err := os.Stat(filepath.Join(remote, "ignored-000")); !os.IsNotExist(err) {
			t.Fatalf("user exclude ignored-000 uploaded: %v", err)
		}
		if _, err := os.Stat(filepath.Join(outside, "local-only")); !os.IsNotExist(err) {
			t.Fatalf("local file inside remote_links was uploaded: %v", err)
		}
		if got, err := os.ReadFile(filepath.Join(outside, "prebuilt.lib")); err != nil || string(got) != "host-sdk" {
			t.Fatalf("remote link target modified: %q err=%v", got, err)
		}

		// Exceeding 128 user excludes must still fail validateExcludes.
		plan.Excludes = append(append([]string{}, maxUserExcludes...), "extra-129")
		if err := (muxSyncDriver(SyncDriverTar)).Push(f.ctx, plan); err == nil || !strings.Contains(err.Error(), "too many sync excludes") {
			t.Fatalf("expected quota error for 129 user excludes, got %v", err)
		}
	})

	t.Run("subdir sync scopes link excludes and rejects overlap", func(t *testing.T) {
		local, remote, outside := t.TempDir(), t.TempDir(), t.TempDir()
		putSync(t, local, "deps/app.txt", "sync-me")
		putSync(t, local, "deps/sdk/client-file", "never-upload")
		putSync(t, outside, "cache.bin", "keep")
		mustSync(t, os.MkdirAll(filepath.Join(remote, "deps"), 0755))
		makeSyncLink(t, outside, filepath.Join(remote, "deps/sdk"))

		f := newWorkspaceFixture(t, Workspace{Root: remote, RemoteLinkRoots: []string{"deps/sdk", "other/cache"}})
		plan := SyncPlan{
			LocalRoot: local,
			Dirs:      []string{"deps"},
			Transport: f,
			Profile: Profile{
				Host:        "host",
				RemoteLinks: map[string]string{"deps/sdk": outside, "other/cache": outside},
			},
		}
		mustSync(t, (muxSyncDriver(SyncDriverTar)).Push(f.ctx, plan))
		if _, err := os.Stat(filepath.Join(remote, "deps/app.txt")); err != nil {
			t.Fatalf("expected deps/app.txt: %v", err)
		}
		if _, err := os.Stat(filepath.Join(outside, "client-file")); !os.IsNotExist(err) {
			t.Fatalf("subdir sync leaked into deps/sdk link: %v", err)
		}
		if _, err := os.Stat(filepath.Join(outside, "cache.bin")); err != nil {
			t.Fatalf("link target deleted: %v", err)
		}

		// Sync root equal to or nested inside remote_links fails before mutation.
		for _, badDir := range []string{"deps/sdk", "deps/sdk/nested"} {
			putSync(t, local, badDir+"/f", "x")
			badPlan := plan
			badPlan.Dirs = []string{badDir}
			if err := (muxSyncDriver(SyncDriverTar)).Push(f.ctx, badPlan); err == nil || !strings.Contains(err.Error(), "overlaps remote_links") {
				t.Fatalf("dir %q overlap check failed: %v", badDir, err)
			}
		}
	})
}

func TestExternalSyncWindowsCmdLine(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"builtin", `exit 23`, `cmd.exe /d /s /c "exit 23"`},
		{"quoted executable and arguments", `"C:\Program Files\sync tool.exe" "source folder" "C:\dest folder\"`, `cmd.exe /d /s /c ""C:\Program Files\sync tool.exe" "source folder" "C:\dest folder\""`},
		{"compound", `"C:\tools\sync.exe" "a&b" && echo "done"`, `cmd.exe /d /s /c ""C:\tools\sync.exe" "a&b" && echo "done""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := externalSyncWindowsCmdLine(tc.raw); got != tc.want {
				t.Fatalf("command line=%q want=%q", got, tc.want)
			}
		})
	}
}
