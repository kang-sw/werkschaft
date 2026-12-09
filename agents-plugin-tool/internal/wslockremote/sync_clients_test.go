//go:build !windows

package wslockremote

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func clientWords(s string) []string {
	var words []string
	var word strings.Builder
	quoted, escaped, active := false, false, false
	for _, r := range s {
		if escaped {
			word.WriteRune(r)
			escaped = false
			active = true
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if r == '"' {
			quoted = !quoted
			active = true
			continue
		}
		if r == ' ' && !quoted {
			if active {
				words = append(words, word.String())
				word.Reset()
				active = false
			}
			continue
		}
		word.WriteRune(r)
		active = true
	}
	if active {
		words = append(words, word.String())
	}
	return words
}

func TestSyncDriverClientHelper(t *testing.T) {
	if os.Getenv("WS_CLIENT_HELPER") != "1" {
		return
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 2 {
		os.Exit(81)
	}
	mode, args := args[1], args[2:]
	if os.Getenv("WS_EXPECT_JOB_ENV") == "1" && os.Getenv("SSH_AUTH_SOCK") != "job-agent-socket" {
		os.Exit(89)
	}
	log, err := os.OpenFile(os.Getenv("WS_CLIENT_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(82)
	}
	_ = json.NewEncoder(log).Encode(append([]string{mode}, args...))
	_ = log.Close()
	if mode == "rsync" {
		if code, _ := strconv.Atoi(os.Getenv("WS_RSYNC_EXIT")); code > 0 {
			// A deterministic timeout peer validates --timeout before returning
			// rsync's transport timeout status; no network or real-time wait.
			if code == 30 && !strings.Contains(strings.Join(args, " "), "--timeout=") {
				os.Exit(83)
			}
			os.Exit(code)
		}
		source := args[len(args)-2]
		_, target, _ := strings.Cut(args[len(args)-1], ":")
		sourceInfo, statErr := os.Stat(source)
		if statErr != nil {
			t.Fatal(statErr)
		}
		fileSource := sourceInfo.Mode().IsRegular()
		links := !strings.Contains(strings.Join(args, " "), "--no-links")
		err = filepath.WalkDir(source, func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			rel, e := filepath.Rel(source, p)
			if e != nil {
				return e
			}
			dst := filepath.Join(target, rel)
			if fileSource {
				dst = filepath.Join(target, filepath.Base(source))
			}
			if d.IsDir() {
				return os.MkdirAll(dst, 0755)
			}
			if d.Type()&os.ModeSymlink != 0 {
				if !links {
					return nil
				}
				link, e := os.Readlink(p)
				if e != nil {
					return e
				}
				return os.Symlink(link, dst)
			}
			if err := copyClientFile(p, dst); err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if err := os.Chmod(dst, info.Mode().Perm()); err != nil {
				return err
			}
			return os.Chtimes(dst, info.ModTime(), info.ModTime())
		})
	} else {
		if os.Getenv("WS_SFTP_NOISE") == "1" {
			fmt.Print("diag-head\n")
			fmt.Print(strings.Repeat("n", 80<<10))
			fmt.Print("\ndiag-tail\n")
		}
		if code, _ := strconv.Atoi(os.Getenv("WS_SFTP_EXIT")); code > 0 {
			os.Exit(code)
		}
		if os.Getenv("WS_SFTP_STALL") == "1" {
			// A real blocking syscall keeps the fake transfer alive until the
			// controller's per-transfer deadline kills and joins it.
			listener, e := net.Listen("tcp", "127.0.0.1:0")
			if e != nil {
				os.Exit(84)
			}
			defer listener.Close()
			_, _ = listener.Accept()
			os.Exit(85)
		}
		sftpMode := os.Getenv("WS_SFTP_MODE")
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			words := clientWords(scanner.Text())
			if len(words) != 3 || words[0] != "put" {
				os.Exit(86)
			}
			if path := os.Getenv("WS_UPLOAD_LOG"); path != "" {
				f, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if e != nil {
					os.Exit(88)
				}
				_ = json.NewEncoder(f).Encode(words)
				_ = f.Close()
			}
			if sftpMode == "missing" || (sftpMode == "missing-second" && strings.HasSuffix(words[2], "/1")) {
				continue
			}
			if e := copyClientFile(words[1], words[2]); e != nil {
				err = e
				break
			}
			if os.Getenv("WS_SFTP_CORRUPT") == "1" && strings.HasSuffix(words[2], "/changes.tar") {
				err = os.WriteFile(words[2], []byte("invalid archive"), 0600)
			} else if sftpMode == "truncate-archive" && strings.HasSuffix(words[2], "/changes.tar") {
				if info, statErr := os.Stat(words[2]); statErr != nil {
					err = statErr
				} else {
					err = os.Truncate(words[2], max(1, info.Size()/2))
				}
			} else if sftpMode == "truncate-second" && strings.HasSuffix(words[2], "/1") {
				if info, statErr := os.Stat(words[2]); statErr != nil {
					err = statErr
				} else {
					err = os.Truncate(words[2], max(1, info.Size()-1))
				}
			} else if sftpMode == "corrupt-second" && strings.HasSuffix(words[2], "/1") {
				b, readErr := os.ReadFile(words[2])
				if readErr != nil {
					err = readErr
				} else if len(b) > 0 {
					b[0] ^= 0xff
					err = os.WriteFile(words[2], b, 0600)
				}
			}
		}
		if err == nil {
			err = scanner.Err()
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(87)
	}
	os.Exit(0)
}

func copyClientFile(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	g, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(g, f)
	closeErr := g.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func fakeSyncClients(t *testing.T) (string, string) {
	t.Helper()
	bin := t.TempDir()
	for _, mode := range []string{"sftp", "rsync", "ssh"} {
		body := "#!/bin/sh\nexec '" + strings.ReplaceAll(os.Args[0], "'", "'\\''") + "' -test.run=^TestSyncDriverClientHelper$ -- " + mode + " \"$@\"\n"
		mustSync(t, os.WriteFile(filepath.Join(bin, mode), []byte(body), 0755))
	}
	log := filepath.Join(t.TempDir(), "clients.jsonl")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WS_CLIENT_HELPER", "1")
	t.Setenv("WS_CLIENT_LOG", log)
	return filepath.Join(bin, "rsync"), log
}

func takeClientCalls(t *testing.T, log string) [][]string {
	t.Helper()
	b, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	mustSync(t, err)
	mustSync(t, os.Remove(log))
	var out [][]string
	scanner := bufio.NewScanner(strings.NewReader(string(b)))
	for scanner.Scan() {
		var args []string
		mustSync(t, json.Unmarshal(scanner.Bytes(), &args))
		out = append(out, args)
	}
	return out
}

func v2SyncHello(rsync bool) Control {
	return Control{HasRsync: rsync, Features: []string{FeatureSyncV2, FeatureSyncSftp}}
}

func TestSyncDriverAutoDirectAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, exit    string
		local, remote bool
		want          string
	}{
		{"direct", "", true, true, "rsync"}, {"no local", "", false, true, "sftp"},
		{"no remote", "", true, false, "sftp"}, {"transport", "12", true, true, "sftp"},
		{"stall", "30", true, true, "sftp"}, {"start failure", "", true, true, "sftp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rsync, log := fakeSyncClients(t)
			if !tc.local {
				rsync = ""
			}
			t.Setenv("WS_RSYNC_EXIT", tc.exit)
			local, remote := t.TempDir(), t.TempDir()
			putSync(t, local, "tree/file", "UNIQUE FILE CONTENT MUST NEVER CROSS MUX")
			f := newSyncFixture(t, remote)
			drivers, err := SelectSyncDriver(SyncDriverAuto, v2SyncHello(tc.remote), rsync)
			mustSync(t, err)
			p := SyncPlan{LocalRoot: local, RemoteWorkdir: remote, Dirs: []string{"tree"}, Transport: f, LocalRsync: rsync, Profile: Profile{Host: "host"}, StallTimeout: time.Until(wstestutil.Deadline(t, 15*time.Second))}
			// The clients must see job overrides, including SSH authentication,
			// while the parent process retains a different value.
			p.Env = append(os.Environ(), "WS_EXPECT_JOB_ENV=1", "SSH_AUTH_SOCK=job-agent-socket")
			if tc.name == "start failure" {
				p.LocalRsync = filepath.Join(t.TempDir(), "missing")
			}
			mustSync(t, PushSyncDrivers(f.ctx, drivers, p))
			calls := takeClientCalls(t, log)
			if len(calls) == 0 || calls[len(calls)-1][0] != tc.want {
				t.Fatalf("calls=%v", calls)
			}
			b, err := os.ReadFile(filepath.Join(remote, "tree/file"))
			mustSync(t, err)
			if !strings.Contains(string(b), "UNIQUE FILE") {
				t.Fatal(string(b))
			}
			if strings.Contains(string(f.record.take()), string(b)) {
				t.Fatal("file contents crossed mux")
			}
		})
	}
}

func TestRsyncDirectPrescanPolicies(t *testing.T) {
	for _, policy := range []string{SymlinkPreserve, SymlinkSkip, SymlinkError} {
		for _, target := range []string{"file", "../outside"} {
			t.Run(policy+"/"+target, func(t *testing.T) {
				rsync, log := fakeSyncClients(t)
				local, remote := t.TempDir(), t.TempDir()
				putSync(t, local, "file", "body")
				makeSyncLink(t, target, filepath.Join(local, "link"))
				f := newSyncFixture(t, remote, policy)
				err := (directRsyncDriver{}).Push(f.ctx, SyncPlan{LocalRoot: local, RemoteWorkdir: remote, Dirs: []string{"."}, SymlinkPolicy: policy, Transport: f, LocalRsync: rsync, Profile: Profile{Host: "host"}})
				wantError := policy == SymlinkError || policy == SymlinkPreserve && target != "file"
				if (err != nil) != wantError {
					t.Fatalf("error=%v", err)
				}
				calls := takeClientCalls(t, log)
				if wantError {
					if len(calls) > 0 {
						t.Fatal("client ran before pre-scan")
					}
					return
				}
				flag := "--links"
				if policy == SymlinkSkip {
					flag = "--no-links"
				}
				if len(calls) != 1 || !strings.Contains(strings.Join(calls[0], " "), flag) {
					t.Fatal(calls)
				}
				_, err = os.Lstat(filepath.Join(remote, "link"))
				if policy == SymlinkSkip && !os.IsNotExist(err) {
					t.Fatal("skip sent link", err)
				}
			})
		}
	}
}

func TestSftpManifestDeltasAndStaging(t *testing.T) {
	_, log := fakeSyncClients(t)
	uploads := filepath.Join(t.TempDir(), "uploads.jsonl")
	t.Setenv("WS_UPLOAD_LOG", uploads)
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "src/sp ace[1]$file", "initial")
	putSync(t, local, ".ws-staging/local/data", "never send")
	putSync(t, local, ".ws-ephemeral/local/data", "never send")
	f := newSyncFixture(t, remote)
	p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}, Excludes: []string{"**/cache/"}}
	push := func(want int, archive bool) {
		t.Helper()
		mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
		calls := takeClientCalls(t, log)
		if len(calls) != want {
			t.Fatalf("calls=%v want=%d", calls, want)
		}
		puts := takeClientCalls(t, uploads)
		if len(puts) != want {
			t.Fatalf("uploads=%v want=%d", puts, want)
		}
		if want > 0 {
			if strings.HasSuffix(puts[0][2], "/changes.tar") != archive {
				t.Fatalf("archive=%v uploads=%v", archive, puts)
			}
			b, _ := os.ReadDir(filepath.Join(remote, ".ws-staging"))
			for _, e := range b {
				if strings.HasPrefix(e.Name(), "sync-") {
					t.Fatal("staging not cleaned", b)
				}
			}
		}
	}
	push(1, true)
	if got, err := os.ReadFile(filepath.Join(remote, "src/sp ace[1]$file")); err != nil || string(got) != "initial" {
		t.Fatalf("initial remote body=%q err=%v", got, err)
	}
	push(0, false)
	// Non-racy same-(size, mtime) rewrites are the accepted rsync -a blind spot.
	putSync(t, local, "src/sp ace[1]$file", "changed")
	push(0, false)
	if got, err := os.ReadFile(filepath.Join(remote, "src/sp ace[1]$file")); err != nil || string(got) != "initial" {
		t.Fatalf("same-(size, mtime) rewrite was not skipped: %q err=%v", got, err)
	}
	stamp := time.Unix(1700000010, 0)
	mustSync(t, os.Chtimes(filepath.Join(local, "src/sp ace[1]$file"), stamp, stamp))
	push(1, false)
	if got, err := os.ReadFile(filepath.Join(remote, "src/sp ace[1]$file")); err != nil || string(got) != "changed" {
		t.Fatalf("updated remote body=%q err=%v", got, err)
	}
	putSync(t, remote, "cache/keep", "excluded")
	putSync(t, remote, ".ws-staging/stale/data", "keep")
	putSync(t, remote, ".ws-ephemeral/stale/data", "keep")
	putSync(t, remote, "obsolete/file", "delete")
	for i := 0; i < 17; i++ {
		putSync(t, local, fmt.Sprintf("src/file-%02d", i), "many")
	}
	push(1, true)
	for _, name := range []string{"cache/keep", ".ws-staging/stale/data", ".ws-ephemeral/stale/data", "src/sp ace[1]$file"} {
		if _, err := os.Stat(filepath.Join(remote, name)); err != nil {
			t.Fatal(name, err)
		}
	}
	for _, name := range []string{"obsolete", ".ws-staging/local", ".ws-ephemeral/local"} {
		if _, err := os.Stat(filepath.Join(remote, name)); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
	if strings.Contains(string(f.record.take()), "stale/data") {
		t.Fatal("reserved paths in diff")
	}
}

func TestSftpTransferStallTimeoutAndCleanup(t *testing.T) {
	_, _ = fakeSyncClients(t)
	t.Setenv("WS_SFTP_STALL", "1")
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "file", "body")
	f := newSyncFixture(t, remote)
	p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}, StallTimeout: time.Until(wstestutil.Deadline(t, 5*time.Second))}
	err := (sftpSyncDriver{}).Push(f.ctx, p)
	if err == nil || !strings.Contains(err.Error(), "sftp transport transfer timeout") {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "worker removes failed staging", func() (bool, string) {
		entries, err := os.ReadDir(filepath.Join(remote, ".ws-staging"))
		return err == nil && len(entries) == 0, fmt.Sprint(entries, err)
	})
}

func TestSftpApplyFailureCleansStage(t *testing.T) {
	_, _ = fakeSyncClients(t)
	t.Setenv("WS_SFTP_CORRUPT", "1")
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "file", "body")
	f := newSyncFixture(t, remote)
	err := (sftpSyncDriver{}).Push(f.ctx, SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}})
	if err == nil {
		t.Fatal("corrupt staged archive applied")
	}
	wstestutil.Wait(t, "worker removes corrupt archive stage", func() (bool, string) {
		entries, err := os.ReadDir(filepath.Join(remote, ".ws-staging"))
		return err == nil && len(entries) == 0, fmt.Sprint(entries, err)
	})
}

func TestSftpManifestStreamsBeyondOneFrame(t *testing.T) {
	_, log := fakeSyncClients(t)
	local, remote := t.TempDir(), t.TempDir()
	// Enough entries to exceed MaxFramePayload, while each record stays small.
	for i := 0; i < 700; i++ {
		putSync(t, remote, fmt.Sprintf("old-%04d-%s", i, strings.Repeat("x", 80)), "old")
	}
	putSync(t, local, "current", "new")
	f := newSyncFixture(t, remote)
	mustSync(t, (sftpSyncDriver{}).Push(f.ctx, SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}}))
	if calls := takeClientCalls(t, log); len(calls) != 1 {
		t.Fatal(calls)
	}
	files, err := os.ReadDir(remote)
	mustSync(t, err)
	if len(files) != 2 {
		t.Fatalf("delete set left %d entries", len(files))
	}
}

func TestSftpSymlinkPoliciesAndProtectedDeletes(t *testing.T) {
	for _, policy := range []string{SymlinkPreserve, SymlinkSkip, SymlinkError} {
		t.Run(policy, func(t *testing.T) {
			_, _ = fakeSyncClients(t)
			local, remote := t.TempDir(), t.TempDir()
			putSync(t, local, "file", "body")
			makeSyncLink(t, "file", filepath.Join(local, "link"))
			f := newSyncFixture(t, remote, policy)
			p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, SymlinkPolicy: policy, Transport: f, Profile: Profile{Host: "host"}}
			err := (sftpSyncDriver{}).Push(f.ctx, p)
			if policy == SymlinkError {
				if err == nil {
					t.Fatal("link accepted")
				}
				return
			}
			mustSync(t, err)
			_, err = os.Lstat(filepath.Join(remote, "link"))
			if policy == SymlinkSkip && !os.IsNotExist(err) {
				t.Fatal("sent skipped link")
			}
			if policy == SymlinkPreserve {
				mustSync(t, err)
			}
			// Force the individual apply path for a new link or a protected
			// receiver-only link under a remotely obsolete directory.
			makeSyncLink(t, "file", filepath.Join(local, "second"))
			if policy == SymlinkSkip {
				putSync(t, remote, "orphan/file", "delete")
				makeSyncLink(t, "/outside", filepath.Join(remote, "orphan/keep"))
			}
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
			if policy == SymlinkSkip {
				if _, err := os.Lstat(filepath.Join(remote, "orphan/keep")); err != nil {
					t.Fatal("deleted protected link", err)
				}
			} else if target, err := os.Readlink(filepath.Join(remote, "second")); err != nil || target != "file" {
				t.Fatal(target, err)
			}
		})
	}
}

func TestSftpAndRsyncSSHOptions(t *testing.T) {
	p := SyncPlan{SSHProgram: `C:\Program Files\OpenSSH\ssh.exe`, Profile: Profile{Host: "host", User: "user", Port: 2200, IdentityFile: `C:\keys\space key`, KeepaliveSec: 30}}
	args := sftpArgs(p)
	if strings.Contains(strings.Join(args, " "), "-T") || !strings.Contains(strings.Join(args, " "), "-P 2200") || !strings.Contains(strings.Join(args, " "), "-S "+p.SSHProgram) || !strings.Contains(strings.Join(args, " "), "-o User=user") || strings.Contains(strings.Join(args, " "), "-l user") {
		t.Fatal(args)
	}
	got := rsyncShell(p.SSHProgram, sshOptions(p.Profile))
	if !strings.Contains(got, `"C:/Program Files/OpenSSH/ssh.exe"`) || !strings.Contains(got, `"C:/keys/space key"`) {
		t.Fatal(got)
	}
	quote, err := sftpQuote(`/tmp/a [1] "file"`)
	mustSync(t, err)
	if !reflect.DeepEqual(clientWords("put "+quote+" "+quote), []string{"put", `/tmp/a [1] "file"`, `/tmp/a [1] "file"`}) {
		t.Fatal(quote)
	}
}

func TestSyncDriverV2SelectionAndFatalRsync(t *testing.T) {
	for _, remote := range []bool{false, true} {
		for _, local := range []string{"", "rsync"} {
			drivers, err := SelectSyncDriver(SyncDriverAuto, v2SyncHello(remote), local)
			mustSync(t, err)
			var names []string
			for _, d := range drivers {
				names = append(names, d.Name())
			}
			want := []string{SyncDriverSftp, SyncDriverTar}
			if remote && local != "" {
				want = []string{SyncDriverRsync, SyncDriverSftp, SyncDriverTar}
			}
			if !reflect.DeepEqual(names, want) {
				t.Fatalf("drivers=%v want=%v", names, want)
			}
		}
	}
	for _, feature := range [][]string{nil, {FeatureDeadline, FeatureFetchAlways, FeatureWave2aOptions}, {FeatureSyncV2}} {
		drivers, err := SelectSyncDriver(SyncDriverAuto, Control{HasRsync: true, Features: feature}, "rsync")
		mustSync(t, err)
		if _, ok := drivers[0].(muxSyncDriver); !ok {
			t.Fatal("legacy choice lost", drivers)
		}
	}
	rsync, log := fakeSyncClients(t)
	t.Setenv("WS_RSYNC_EXIT", "23")
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "file", "body")
	f := newSyncFixture(t, remote)
	drivers, err := SelectSyncDriver(SyncDriverAuto, v2SyncHello(true), rsync)
	mustSync(t, err)
	err = PushSyncDrivers(f.ctx, drivers, SyncPlan{LocalRoot: local, RemoteWorkdir: remote, Dirs: []string{"."}, Transport: f, LocalRsync: rsync, Profile: Profile{Host: "host"}})
	if err == nil {
		t.Fatal("partial transfer accepted")
	}
	if calls := takeClientCalls(t, log); len(calls) != 1 || calls[0][0] != "rsync" {
		t.Fatal(calls)
	}
	_, err = SelectSyncDriver(SyncDriverTar, v2SyncHello(true), rsync)
	mustSync(t, err)
}

func TestSftpUploadIntegrityBeforeMutationAndBoundedDiagnostics(t *testing.T) {
	cases := []struct {
		name       string
		mode       string
		noise      string
		packed     bool
		wantErr    bool
		wantBodyA  string
		wantBodyB  string
		wantDiag   bool
		wantNoTail bool
	}{
		{
			name:       "missing archive fails before mutation with bounded sftp output",
			mode:       "missing",
			noise:      "1",
			packed:     true,
			wantErr:    true,
			wantBodyA:  "old-a",
			wantBodyB:  "old-b",
			wantDiag:   true,
			wantNoTail: true,
		},
		{
			name:      "truncated archive fails before mutating earlier entries",
			mode:      "truncate-archive",
			packed:    true,
			wantErr:   true,
			wantBodyA: "old-a",
			wantBodyB: "old-b",
		},
		{
			name:      "missing second individual file leaves first file unmutated",
			mode:      "missing-second",
			wantErr:   true,
			wantBodyA: "old-a",
			wantBodyB: "old-b",
		},
		{
			name:      "truncated second individual file leaves first file unmutated",
			mode:      "truncate-second",
			wantErr:   true,
			wantBodyA: "old-a",
			wantBodyB: "old-b",
		},
		{
			name:      "corrupted same-size second individual file leaves tree unmutated",
			mode:      "corrupt-second",
			wantErr:   true,
			wantBodyA: "old-a",
			wantBodyB: "old-b",
		},
		{
			name:      "bounded noisy output on sftp success",
			noise:     "1",
			wantErr:   false,
			wantBodyA: "new-a",
			wantBodyB: "new-b-longer",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _ = fakeSyncClients(t)
			t.Setenv("WS_SFTP_MODE", tc.mode)
			t.Setenv("WS_SFTP_NOISE", tc.noise)
			local, remote := t.TempDir(), t.TempDir()
			putSync(t, remote, "a", "old-a")
			putSync(t, remote, "b", "old-b")
			putSync(t, local, "a", "new-a")
			putSync(t, local, "b", "new-b-longer")
			if tc.mode == "corrupt-second" {
				putSync(t, local, "b", "new-b")
			}
			// Integrity cases need real deltas under the size/mtime fast path.
			stamp := time.Unix(1700000010, 0)
			for _, name := range []string{"a", "b"} {
				mustSync(t, os.Chtimes(filepath.Join(local, name), stamp, stamp))
			}
			syncMode := SyncModeIncremental
			if tc.packed {
				syncMode = SyncModeEphemeral
				for i := 0; i < 18; i++ {
					putSync(t, local, fmt.Sprintf("extra-%02d", i), strings.Repeat("x", 2048))
				}
			}
			f := newSyncFixture(t, remote)
			err := (sftpSyncDriver{}).Push(f.ctx, SyncPlan{LocalRoot: local, Dirs: []string{"."}, SyncMode: syncMode, Transport: f, Profile: Profile{Host: "host"}})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v wantErr=%v", err, tc.wantErr)
			}
			if tc.wantErr {
				var fb *sftpFallbackError
				if !errors.As(err, &fb) {
					t.Fatalf("expected classified fallback error, got=%v", err)
				}
				msg := err.Error()
				for _, needle := range []string{"local size=", "sha256=", "remote", "sftp=", "ssh="} {
					if !strings.Contains(msg, needle) {
						t.Fatalf("missing %q in verification error=%q", needle, msg)
					}
				}
			}
			if tc.wantDiag {
				if err == nil || !strings.Contains(err.Error(), "diag-head") {
					t.Fatalf("missing bounded sftp output in err=%v", err)
				}
				if len(err.Error()) > maxDiagnosticBytes+4096 {
					t.Fatalf("diagnostics exceeded bound: len=%d", len(err.Error()))
				}
			}
			if tc.wantNoTail && err != nil && strings.Contains(err.Error(), "diag-tail") {
				t.Fatalf("unbounded diagnostics retained tail: len=%d", len(err.Error()))
			}
			if got, readErr := os.ReadFile(filepath.Join(remote, "a")); readErr != nil || string(got) != tc.wantBodyA {
				t.Fatalf("remote a=%q want=%q err=%v", got, tc.wantBodyA, readErr)
			}
			if got, readErr := os.ReadFile(filepath.Join(remote, "b")); readErr != nil || string(got) != tc.wantBodyB {
				t.Fatalf("remote b=%q want=%q err=%v", got, tc.wantBodyB, readErr)
			}
			if tc.wantErr {
				if _, statErr := os.Stat(filepath.Join(remote, "extra-00")); !os.IsNotExist(statErr) {
					t.Fatalf("extra-00 written despite integrity failure: %v", statErr)
				}
			}
			wstestutil.Wait(t, "worker cleans sftp staging", func() (bool, string) {
				entries, readErr := os.ReadDir(filepath.Join(remote, ".ws-staging"))
				return readErr == nil && len(entries) == 0, fmt.Sprint(entries, readErr)
			})
		})
	}
}

type preFallbackCheckDriver struct {
	before func()
	next   SyncDriver
}

func (d preFallbackCheckDriver) Name() string { return d.next.Name() }
func (d preFallbackCheckDriver) Push(ctx context.Context, p SyncPlan) error {
	if d.before != nil {
		d.before()
	}
	return d.next.Push(ctx, p)
}

func TestSyncDriverAutoFallbackTarDotRootAndCustomSftp(t *testing.T) {
	t.Run("auto sftp transport failure falls back to tar on dot sync root", func(t *testing.T) {
		_, log := fakeSyncClients(t)
		t.Setenv("WS_SFTP_EXIT", "255")
		local, remote := t.TempDir(), t.TempDir()
		putSync(t, local, "src/keep", "from tar fallback")
		putSync(t, local, "cache/ignored", "skip")
		putSync(t, remote, "obsolete/old", "remove")
		putSync(t, remote, "cache/keep", "protected")
		f := newSyncFixture(t, remote)
		drivers, err := SelectSyncDriver(SyncDriverAuto, v2SyncHello(false), "")
		mustSync(t, err)
		mustSync(t, PushSyncDrivers(f.ctx, drivers, SyncPlan{LocalRoot: local, Dirs: []string{"."}, Excludes: []string{"**/cache/"}, Transport: f, Profile: Profile{Host: "host"}}))
		if calls := takeClientCalls(t, log); len(calls) != 1 || calls[0][0] != "sftp" {
			t.Fatalf("calls=%v", calls)
		}
		if got, err := os.ReadFile(filepath.Join(remote, "src/keep")); err != nil || string(got) != "from tar fallback" {
			t.Fatalf("remote src/keep=%q err=%v", got, err)
		}
		if _, err := os.Stat(filepath.Join(remote, "obsolete")); !os.IsNotExist(err) {
			t.Fatalf("obsolete survived fallback: %v", err)
		}
		if _, err := os.Stat(filepath.Join(remote, "cache/keep")); err != nil {
			t.Fatalf("excluded remote path removed: %v", err)
		}
		wstestutil.Wait(t, "aborted sftp stage removed", func() (bool, string) {
			entries, readErr := os.ReadDir(filepath.Join(remote, ".ws-staging"))
			return readErr == nil && len(entries) == 0, fmt.Sprint(entries, readErr)
		})
	})

	for _, mode := range []string{"missing", "truncate-archive"} {
		t.Run("auto silent "+mode+" archive leaves remote unchanged before tar fallback", func(t *testing.T) {
			_, _ = fakeSyncClients(t)
			t.Setenv("WS_SFTP_MODE", mode)
			local, remote := t.TempDir(), t.TempDir()
			putSync(t, local, "file", "new")
			putSync(t, local, "second", strings.Repeat("z", 2048))
			putSync(t, remote, "file", "old")
			putSync(t, remote, "obsolete", "delete")
			f := newSyncFixture(t, remote)
			checkedPreFallback := false
			drivers := []SyncDriver{
				sftpSyncDriver{},
				preFallbackCheckDriver{
					before: func() {
						checkedPreFallback = true
						if got, err := os.ReadFile(filepath.Join(remote, "file")); err != nil || string(got) != "old" {
							t.Fatalf("remote mutated before tar fallback: %q err=%v", got, err)
						}
						if _, err := os.Stat(filepath.Join(remote, "second")); !os.IsNotExist(err) {
							t.Fatalf("second appeared before tar fallback: %v", err)
						}
						if _, err := os.Stat(filepath.Join(remote, "obsolete")); err != nil {
							t.Fatalf("obsolete deleted before tar fallback: %v", err)
						}
					},
					next: muxSyncDriver(SyncDriverTar),
				},
			}
			mustSync(t, PushSyncDrivers(f.ctx, drivers, SyncPlan{LocalRoot: local, Dirs: []string{"."}, SyncMode: SyncModeEphemeral, Hello: v2SyncHello(false), Transport: f, Profile: Profile{Host: "host"}}))
			if !checkedPreFallback {
				t.Fatal("tar fallback was not invoked")
			}
			if got, err := os.ReadFile(filepath.Join(remote, "file")); err != nil || string(got) != "new" {
				t.Fatalf("remote file=%q err=%v", got, err)
			}
			if _, err := os.Stat(filepath.Join(remote, "obsolete")); !os.IsNotExist(err) {
				t.Fatalf("obsolete survived tar fallback: %v", err)
			}
		})
	}

	t.Run("auto does not fall back after earlier directory committed", func(t *testing.T) {
		_, _ = fakeSyncClients(t)
		local, remote := t.TempDir(), t.TempDir()
		putSync(t, local, "dir1/a", "one")
		putSync(t, local, "dir2/b", "two")
		f := newSyncFixture(t, remote)
		// Run dir1 cleanly, then inject WS_SFTP_EXIT only for dir2 via a custom SftpProgram wrapper.
		customDir := t.TempDir()
		wrapper := filepath.Join(customDir, "sftp-fail-second")
		state := filepath.Join(customDir, "count")
		script := fmt.Sprintf("#!/bin/sh\nif [ -f '%s' ]; then exit 255; fi\ntouch '%s'\nexec '%s' -test.run=^TestSyncDriverClientHelper$ -- sftp \"$@\"\n",
			strings.ReplaceAll(state, "'", "'\\''"),
			strings.ReplaceAll(state, "'", "'\\''"),
			strings.ReplaceAll(os.Args[0], "'", "'\\''"),
		)
		mustSync(t, os.WriteFile(wrapper, []byte(script), 0755))
		tarCalled := false
		drivers := []SyncDriver{
			sftpSyncDriver{},
			preFallbackCheckDriver{
				before: func() { tarCalled = true },
				next:   muxSyncDriver(SyncDriverTar),
			},
		}
		err := PushSyncDrivers(f.ctx, drivers, SyncPlan{LocalRoot: local, Dirs: []string{"dir1", "dir2"}, SftpProgram: wrapper, Transport: f, Profile: Profile{Host: "host"}})
		if err == nil {
			t.Fatal("multi-dir partial sync succeeded")
		}
		if tarCalled {
			t.Fatal("tar fallback ran after dir1 already committed")
		}
	})

	t.Run("explicit custom SftpProgram and SSHProgram preserved", func(t *testing.T) {
		_, log := fakeSyncClients(t)
		customDir := t.TempDir()
		customSftp := filepath.Join(customDir, "my-sftp")
		body := "#!/bin/sh\nexec '" + strings.ReplaceAll(os.Args[0], "'", "'\\''") + "' -test.run=^TestSyncDriverClientHelper$ -- sftp \"$@\"\n"
		mustSync(t, os.WriteFile(customSftp, []byte(body), 0755))
		local, remote := t.TempDir(), t.TempDir()
		putSync(t, local, "tree/file", "custom-sftp-body")
		f := newSyncFixture(t, remote)
		customSSH := filepath.Join(customDir, "my-ssh")
		mustSync(t, (sftpSyncDriver{}).Push(f.ctx, SyncPlan{LocalRoot: local, Dirs: []string{"."}, SftpProgram: customSftp, SSHProgram: customSSH, Transport: f, Profile: Profile{Host: "host"}}))
		calls := takeClientCalls(t, log)
		if len(calls) != 1 || !strings.Contains(strings.Join(calls[0], " "), "-S "+customSSH) {
			t.Fatalf("custom ssh not preserved: calls=%v", calls)
		}
		if got, err := os.ReadFile(filepath.Join(remote, "tree/file")); err != nil || string(got) != "custom-sftp-body" {
			t.Fatalf("remote tree/file=%q err=%v", got, err)
		}
	})
}

func TestExcludedAbsoluteDirectoryLinksSurviveIncrementalSync(t *testing.T) {
	for _, driver := range []string{"tar", "sftp"} {
		t.Run(driver, func(t *testing.T) {
			fakeSyncClients(t)
			local, remote, outside := t.TempDir(), t.TempDir(), t.TempDir()
			putSync(t, local, "file", "first")
			putSync(t, outside, "keep", "outside")
			for _, root := range []string{local, remote} {
				mustSync(t, os.Symlink(outside, filepath.Join(root, "cache")))
			}
			f := newSyncFixture(t, remote)
			push := func() error {
				if driver == "tar" {
					return PushSync(f.ctx, f, SyncOptions{LocalRoot: local, Dirs: []string{"."}, Excludes: []string{"cache/"}, Transport: "tar"})
				}
				return (sftpSyncDriver{}).Push(f.ctx, SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}, Excludes: []string{"cache/"}})
			}
			mustSync(t, push())
			putSync(t, local, "file", "second")
			mustSync(t, push())
			target, err := os.Readlink(filepath.Join(remote, "cache"))
			mustSync(t, err)
			if target != outside {
				t.Fatalf("link target=%q", target)
			}
			body, err := os.ReadFile(filepath.Join(outside, "keep"))
			mustSync(t, err)
			if string(body) != "outside" {
				t.Fatal("outside target changed")
			}
			// Removing the exclusion must expose strict absolute-target rejection.
			_, err = scanTree(f.ctx, local, nil, true)
			if err == nil {
				t.Fatal("accepted nonexcluded absolute link")
			}
		})
	}
}

func TestSftpFileToDirectoryReplacementPreflight(t *testing.T) {
	for _, packed := range []bool{false, true} {
		t.Run(fmt.Sprint(packed), func(t *testing.T) {
			_, log := fakeSyncClients(t)
			uploads := filepath.Join(t.TempDir(), "uploads.jsonl")
			t.Setenv("WS_UPLOAD_LOG", uploads)
			local, remote := t.TempDir(), t.TempDir()
			putSync(t, local, "replace", "old")
			f := newSyncFixture(t, remote)
			p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"}}
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
			takeClientCalls(t, log)
			takeClientCalls(t, uploads)
			mustSync(t, os.Remove(filepath.Join(local, "replace")))
			putSync(t, local, "replace/nested/file", "new")
			if packed {
				for i := 0; i < sftpSmallFiles; i++ {
					putSync(t, local, fmt.Sprintf("extra-%d", i), "new")
				}
			}
			mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
			body, err := os.ReadFile(filepath.Join(remote, "replace/nested/file"))
			mustSync(t, err)
			if string(body) != "new" {
				t.Fatalf("body=%q", body)
			}
			calls := takeClientCalls(t, log)
			if len(calls) != 1 {
				t.Fatalf("calls=%v", calls)
			}
			puts := takeClientCalls(t, uploads)
			if len(puts) != 1 || strings.HasSuffix(puts[0][2], "/changes.tar") != packed {
				t.Fatalf("packed=%v uploads=%v", packed, puts)
			}
		})
	}
}

func TestSftpAndDirectRsyncRemoteLinkExcludesQuotaAndSubdir(t *testing.T) {
	maxUserExcludes := make([]string, 128)
	for i := range maxUserExcludes {
		maxUserExcludes[i] = fmt.Sprintf("ignored-%03d", i)
	}
	rsync, log := fakeSyncClients(t)

	for _, tc := range []struct {
		name   string
		driver SyncDriver
		dir    string
		wantEx string
	}{
		{name: "sftp root with 128 excludes", driver: sftpSyncDriver{}, dir: ".", wantEx: ""},
		{name: "sftp subdir projection", driver: sftpSyncDriver{}, dir: "deps", wantEx: ""},
		{name: "direct rsync subdir with 128 excludes", driver: directRsyncDriver{}, dir: "deps", wantEx: "--exclude=/sdk"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, remote, outside := t.TempDir(), t.TempDir(), t.TempDir()
			putSync(t, local, "deps/app.txt", "sync-body")
			if tc.wantEx == "" {
				putSync(t, local, "deps/sdk/local-skip", "skip")
			}
			putSync(t, local, "ignored-000", "skip-user")
			putSync(t, outside, "host-sdk.dat", "keep")
			mustSync(t, os.MkdirAll(filepath.Join(remote, "deps"), 0755))
			mustSync(t, os.Symlink(outside, filepath.Join(remote, "deps/sdk")))

			f := newWorkspaceFixture(t, Workspace{Root: remote, RemoteLinkRoots: []string{"deps/sdk"}})
			plan := SyncPlan{
				LocalRoot:       local,
				RemoteWorkdir:   remote,
				Dirs:            []string{tc.dir},
				Excludes:        maxUserExcludes,
				RemoteLinkRoots: []string{"deps/sdk"},
				LocalRsync:      rsync,
				Transport:       f,
				Profile:         Profile{Host: "host"},
			}
			mustSync(t, tc.driver.Push(f.ctx, plan))
			calls := takeClientCalls(t, log)
			if tc.wantEx != "" {
				if len(calls) != 1 || !strings.Contains(strings.Join(calls[0], " "), tc.wantEx) {
					t.Fatalf("expected %s in rsync argv, got calls=%v", tc.wantEx, calls)
				}
			}
			if _, err := os.Stat(filepath.Join(remote, "deps/app.txt")); err != nil {
				t.Fatalf("expected deps/app.txt: %v", err)
			}
			if _, err := os.Stat(filepath.Join(outside, "local-skip")); !os.IsNotExist(err) {
				t.Fatalf("local-skip uploaded into link target: %v", err)
			}
			if got, err := os.ReadFile(filepath.Join(outside, "host-sdk.dat")); err != nil || string(got) != "keep" {
				t.Fatalf("link target disturbed: %q err=%v", got, err)
			}
		})
	}
}

func TestRemoteLinkRootsBracketLiteralExclusion(t *testing.T) {
	got, err := RemoteLinkExcludesForSync([]string{"cache[1]", "cache[2", "cache]3"}, ".")
	if err != nil {
		t.Fatalf("RemoteLinkExcludesForSync: %v", err)
	}
	want := []string{`/cache\[1\]`, `/cache\[2`, `/cache]3`}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("RemoteLinkExcludesForSync root = %v, want %v", got, want)
	}
	sub, err := RemoteLinkExcludesForSync([]string{"deps/cache[1]"}, "deps")
	if err != nil {
		t.Fatalf("RemoteLinkExcludesForSync subdir: %v", err)
	}
	if len(sub) != 1 || sub[0] != `/cache\[1\]` {
		t.Fatalf("RemoteLinkExcludesForSync subdir = %v, want [/cache\\[1\\]]", sub)
	}
	if !excluded("cache[1]", true, got) || !excluded("cache[1]/nested.bin", false, got) {
		t.Fatalf("expected literal cache[1] to be excluded by %v", got)
	}
	if excluded("cache1", true, got) || excluded("cache1/keep.txt", false, got) {
		t.Fatalf("expected sibling cache1 not to be excluded by %v", got)
	}
	if !excluded("cache[2", true, got) || !excluded("cache]3", true, got) {
		t.Fatalf("expected unclosed/closing bracket roots to be excluded by %v", got)
	}

	rsync, log := fakeSyncClients(t)
	for _, tc := range []struct {
		name   string
		driver SyncDriver
	}{
		{name: "tar", driver: muxSyncDriver(SyncDriverTar)},
		{name: "sftp", driver: sftpSyncDriver{}},
	} {
		t.Run(tc.name+" two consecutive syncs", func(t *testing.T) {
			local, remote, outside := t.TempDir(), t.TempDir(), t.TempDir()
			putSync(t, local, "cache[1]/local-only", "never-upload")
			putSync(t, local, "cache1/keep.txt", "v1")
			putSync(t, outside, "host.dat", "keep")

			f := newWorkspaceFixture(t, Workspace{Root: remote, RemoteLinkRoots: []string{"cache[1]"}})
			plan := SyncPlan{
				LocalRoot:       local,
				RemoteWorkdir:   remote,
				Dirs:            []string{"."},
				RemoteLinkRoots: []string{"cache[1]"},
				LocalRsync:      rsync,
				Transport:       f,
				Profile:         Profile{Host: "host"},
			}
			// Pass 1: exclude local cache[1] before remote link creation while uploading cache1.
			mustSync(t, tc.driver.Push(f.ctx, plan))
			if _, err := os.Lstat(filepath.Join(remote, "cache[1]")); !os.IsNotExist(err) {
				t.Fatalf("pass 1 uploaded bracketed link root cache[1]: err=%v", err)
			}
			if data, err := os.ReadFile(filepath.Join(remote, "cache1/keep.txt")); err != nil || string(data) != "v1" {
				t.Fatalf("pass 1 cache1/keep.txt = %q err=%v, want v1", data, err)
			}

			// Simulate setupRemoteLinks attaching the external host cache between runs.
			mustSync(t, os.Symlink(outside, filepath.Join(remote, "cache[1]")))
			putSync(t, local, "cache1/keep.txt", "v2-updated")

			// Pass 2: preserve the external symlink without confinement error and update cache1.
			mustSync(t, tc.driver.Push(f.ctx, plan))
			info, err := os.Lstat(filepath.Join(remote, "cache[1]"))
			if err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("pass 2 did not preserve cache[1] symlink: info=%v err=%v", info, err)
			}
			if _, err := os.Stat(filepath.Join(outside, "local-only")); !os.IsNotExist(err) {
				t.Fatalf("pass 2 leaked local-only into external link target: err=%v", err)
			}
			if data, err := os.ReadFile(filepath.Join(outside, "host.dat")); err != nil || string(data) != "keep" {
				t.Fatalf("pass 2 modified host.dat = %q err=%v", data, err)
			}
			if data, err := os.ReadFile(filepath.Join(remote, "cache1/keep.txt")); err != nil || string(data) != "v2-updated" {
				t.Fatalf("pass 2 cache1/keep.txt = %q err=%v, want v2-updated", data, err)
			}
		})
	}

	t.Run("direct rsync escapes bracket root", func(t *testing.T) {
		local, remote, outside := t.TempDir(), t.TempDir(), t.TempDir()
		putSync(t, local, "cache1/keep.txt", "v1")
		mustSync(t, os.Symlink(outside, filepath.Join(remote, "cache[1]")))
		_ = takeClientCalls(t, log)

		f := newWorkspaceFixture(t, Workspace{Root: remote, RemoteLinkRoots: []string{"cache[1]"}})
		plan := SyncPlan{
			LocalRoot:       local,
			RemoteWorkdir:   remote,
			Dirs:            []string{"."},
			RemoteLinkRoots: []string{"cache[1]"},
			LocalRsync:      rsync,
			Transport:       f,
			Profile:         Profile{Host: "host"},
		}
		mustSync(t, (directRsyncDriver{}).Push(f.ctx, plan))
		calls := takeClientCalls(t, log)
		if len(calls) != 1 || !strings.Contains(strings.Join(calls[0], " "), `--exclude=/cache\[1\]`) {
			t.Fatalf("expected escaped exclude in rsync argv, got calls=%v", calls)
		}
	})
}
