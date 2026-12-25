package wslockremote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testCallID = "1735000000-0123456789abcdef0123456789abcdef"
const testCallDir = SFTPCallDirParent + "/" + testCallID

// fakeSFTP records batches and replays canned stdout. Batch `get` lines are
// simulated by writing the local target, so download post-checks run for real.
type fakeSFTP struct {
	t        *testing.T
	batches  []string
	outputs  []string
	errs     []error
	getSizes map[string]int64 // remote basename -> written local size
}

func (f *fakeSFTP) run(_ context.Context, batch string, stdout io.Writer) error {
	i := len(f.batches)
	f.batches = append(f.batches, batch)
	if i < len(f.outputs) && stdout != nil {
		_, _ = io.WriteString(stdout, f.outputs[i])
	}
	if i < len(f.errs) && f.errs[i] != nil {
		return f.errs[i]
	}
	for _, line := range strings.Split(strings.TrimSuffix(batch, "\n"), "\n") {
		if !strings.HasPrefix(line, "get ") {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(line, "get "), `" "`)
		if len(parts) != 2 {
			f.t.Fatalf("unexpected get line %q", line)
		}
		remote := strings.TrimPrefix(parts[0], `"`)
		local := strings.TrimSuffix(parts[1], `"`)
		size := int64(8)
		if n, ok := f.getSizes[remote[strings.LastIndexByte(remote, '/')+1:]]; ok {
			size = n
		}
		file, err := os.Create(filepath.FromSlash(local))
		if err != nil {
			f.t.Fatalf("fake get create: %v", err)
		}
		if err := file.Truncate(size); err != nil {
			f.t.Fatalf("fake get truncate: %v", err)
		}
		file.Close()
	}
	return nil
}

func lsLine(mode string, size int64, name string) string {
	return fmt.Sprintf("%s    ? 1000     1000     %8d Dec 25 10:00 %s\n", mode, size, name)
}

func TestSFTPComputerUseNewCallDirGrammar(t *testing.T) {
	now := time.Unix(1735000000, 0)
	a, err := NewSFTPCallDir(now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewSFTPCallDir(now)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatalf("call dirs must be unique, got %q twice", a)
	}
	for _, dir := range []string{a, b} {
		if !strings.HasPrefix(dir, SFTPCallDirParent+"/1735000000-") {
			t.Fatalf("call dir %q lacks unix-seconds prefix", dir)
		}
		if _, err := validateSFTPCallDir(dir); err != nil {
			t.Fatalf("generated dir %q rejected: %v", dir, err)
		}
	}
	if _, err := NewSFTPCallDir(time.Unix(-1, 0)); err == nil {
		t.Fatal("pre-epoch call dir accepted")
	}
}

func TestSFTPComputerUseRejectsUnsafeCallDirsBeforeSpawn(t *testing.T) {
	hex := "0123456789abcdef0123456789abcdef"
	bad := []string{
		"",
		SFTPCallDirParent,
		SFTPCallDirParent + "/",
		"other/1735000000-" + hex,
		"/" + SFTPCallDirParent + "/1735000000-" + hex,
		"C:/" + SFTPCallDirParent + "/1735000000-" + hex,
		SFTPCallDirParent + `\1735000000-` + hex,
		SFTPCallDirParent + "/../1735000000-" + hex,
		SFTPCallDirParent + "/1735000000-" + hex + "/x",
		SFTPCallDirParent + "/01735000000-" + hex,
		SFTPCallDirParent + "/1735000000-" + strings.ToUpper(hex),
		SFTPCallDirParent + "/1735000000-" + hex[:31],
		SFTPCallDirParent + "/1735000000-" + hex + "0",
		SFTPCallDirParent + "/12345678901234567890-" + hex,
		SFTPCallDirParent + "/1735000000-" + hex + "\n!sh",
		SFTPCallDirParent + "/1735000000-" + hex + `";rm -rf ~`,
		SFTPCallDirParent + "/1735000000-" + hex + "*",
		SFTPCallDirParent + "/-1-" + hex,
	}
	local := t.TempDir()
	for _, dir := range bad {
		f := &fakeSFTP{t: t}
		if err := sftpCreateCallDir(context.Background(), dir, f.run); err == nil {
			t.Errorf("create accepted %q", dir)
		}
		if err := sftpDownloadCaptures(context.Background(), dir, local, f.run); err == nil {
			t.Errorf("download accepted %q", dir)
		}
		if err := sftpRemoveCallDir(context.Background(), dir, f.run); err == nil {
			t.Errorf("remove accepted %q", dir)
		}
		if len(f.batches) != 0 {
			t.Errorf("dir %q reached sftp: %q", dir, f.batches)
		}
	}
}

func TestSFTPCreateCallDirBatch(t *testing.T) {
	f := &fakeSFTP{t: t}
	if err := sftpCreateCallDir(context.Background(), testCallDir, f.run); err != nil {
		t.Fatal(err)
	}
	// The parent is verified by SFTPEnsureCallDirParent beforehand; the child
	// batch never creates or touches it.
	want := `mkdir ".ws-computer-use/` + testCallID + `"` + "\n" +
		`-chmod 700 ".ws-computer-use/` + testCallID + `"` + "\n"
	if len(f.batches) != 1 || f.batches[0] != want {
		t.Fatalf("batches = %q, want %q", f.batches, want)
	}
	f = &fakeSFTP{t: t, errs: []error{errors.New("exit status 1")}}
	err := sftpCreateCallDir(context.Background(), testCallDir, f.run)
	if err == nil || !strings.Contains(err.Error(), testCallDir) {
		t.Fatalf("create error = %v, want wrapped error naming the dir", err)
	}
}

func TestSFTPDownloadCapturesSelectsLastFourSafePNGs(t *testing.T) {
	local := t.TempDir()
	prefix := testCallDir + "/"
	listing := "sftp> ls -ln \"" + testCallDir + "\"\n" +
		lsLine("-rw-r--r--", 10, prefix+"B.PNG") +
		lsLine("-rw-r--r--", 10, prefix+"a.png") +
		lsLine("-rw-r--r--", 10, prefix+"c.png") +
		lsLine("-rw-r--r--", 10, prefix+"d.png") +
		lsLine("-rw-r--r--", 10, prefix+"e.Png") +
		lsLine("-rw-r--r--", sftpCaptureLimit+1, prefix+"z-big.png") +
		lsLine("drwxr-xr-x", 0, prefix+"zz-dir.png") +
		lsLine("lrwxrwxrwx", 10, prefix+"zz-link.png") +
		lsLine("-rw-r--r--", 10, prefix+"zz space.png") +
		lsLine("-rw-r--r--", 10, prefix+"-zz-opt.png") +
		lsLine("-rw-r--r--", 10, prefix+`zz";!x.png`) +
		lsLine("-rw-r--r--", 10, prefix+"zz*.png") +
		lsLine("-rw-r--r--", 10, prefix+"zz-note.txt") +
		"Couldn't stat remote file: No such file or directory\n"
	f := &fakeSFTP{t: t, outputs: []string{listing}, getSizes: map[string]int64{"e.Png": sftpCaptureLimit + 1}}
	if err := sftpDownloadCaptures(context.Background(), testCallDir, local, f.run); err != nil {
		t.Fatal(err)
	}
	if len(f.batches) != 2 {
		t.Fatalf("batches = %q, want list + get", f.batches)
	}
	if want := `ls -ln "` + testCallDir + `"` + "\n"; f.batches[0] != want {
		t.Fatalf("list batch = %q, want %q", f.batches[0], want)
	}
	var want strings.Builder
	for i, name := range []string{"c.png", "d.png", "e.Png"} {
		fmt.Fprintf(&want, "get \"%s/%s\" \"%s\"\n", testCallDir, name, filepath.ToSlash(filepath.Join(local, fmt.Sprintf("remote-%d.png", i))))
	}
	if f.batches[1] != want.String() {
		t.Fatalf("get batch = %q, want %q", f.batches[1], want.String())
	}
	entries, err := os.ReadDir(local)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	// e.Png landed above the cap and is removed after transfer.
	if strings.Join(got, ",") != "remote-0.png,remote-1.png" {
		t.Fatalf("local captures = %v", got)
	}
}

func TestSFTPDownloadCapturesNoPNGIsNormal(t *testing.T) {
	local := t.TempDir()
	f := &fakeSFTP{t: t, outputs: []string{"sftp> ls -ln \"" + testCallDir + "\"\n" + lsLine("-rw-r--r--", 4, testCallDir+"/seq.txt")}}
	if err := sftpDownloadCaptures(context.Background(), testCallDir, local, f.run); err != nil {
		t.Fatal(err)
	}
	if len(f.batches) != 1 {
		t.Fatalf("batches = %q, want listing only", f.batches)
	}
}

func TestSFTPDownloadCapturesFailures(t *testing.T) {
	listing := lsLine("-rw-r--r--", 10, testCallDir+"/a.png") + lsLine("-rw-r--r--", 10, testCallDir+"/b.png")
	t.Run("listing error", func(t *testing.T) {
		f := &fakeSFTP{t: t, errs: []error{errors.New("exit status 1")}}
		if err := sftpDownloadCaptures(context.Background(), testCallDir, t.TempDir(), f.run); err == nil || len(f.batches) != 1 {
			t.Fatalf("err=%v batches=%q", err, f.batches)
		}
	})
	t.Run("listing overflow", func(t *testing.T) {
		huge := strings.Repeat(lsLine("-rw-r--r--", 10, testCallDir+"/a.png"), sftpListingLimit/40)
		f := &fakeSFTP{t: t, outputs: []string{huge}}
		err := sftpDownloadCaptures(context.Background(), testCallDir, t.TempDir(), f.run)
		if err == nil || !strings.Contains(err.Error(), "exceeds") || len(f.batches) != 1 {
			t.Fatalf("err=%v batches=%d", err, len(f.batches))
		}
	})
	t.Run("get error removes partial locals", func(t *testing.T) {
		local := t.TempDir()
		f := &fakeSFTP{t: t, outputs: []string{listing}, errs: []error{nil, errors.New("exit status 1")}}
		partial := filepath.Join(local, "remote-0.png")
		wrapped := func(ctx context.Context, batch string, stdout io.Writer) error {
			if strings.HasPrefix(batch, "get ") {
				if err := os.WriteFile(partial, []byte("partial"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			return f.run(ctx, batch, stdout)
		}
		if err := sftpDownloadCaptures(context.Background(), testCallDir, local, wrapped); err == nil {
			t.Fatal("get failure not reported")
		}
		if _, err := os.Lstat(partial); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial capture kept: %v", err)
		}
	})
	t.Run("existing local target", func(t *testing.T) {
		local := t.TempDir()
		if err := os.WriteFile(filepath.Join(local, "remote-1.png"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		f := &fakeSFTP{t: t, outputs: []string{listing}}
		if err := sftpDownloadCaptures(context.Background(), testCallDir, local, f.run); err == nil || len(f.batches) != 1 {
			t.Fatalf("err=%v batches=%q", err, f.batches)
		}
	})
	t.Run("invalid local dir", func(t *testing.T) {
		root := t.TempDir()
		file := filepath.Join(root, "file")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "link")
		if err := os.Symlink(root, link); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		for _, dir := range []string{"", "relative", filepath.Join(root, "missing"), file, link} {
			f := &fakeSFTP{t: t}
			if err := sftpDownloadCaptures(context.Background(), testCallDir, dir, f.run); err == nil || len(f.batches) != 0 {
				t.Errorf("local dir %q: err=%v batches=%q", dir, err, f.batches)
			}
		}
	})
}

func TestSFTPComputerUseParsesPOSIXAndWindowsListings(t *testing.T) {
	out := "sftp> ls -ln \".ws-computer-use\"\r\n" +
		// POSIX server, recent and year-form dates.
		"-rw-r--r--    ? 1000     1000          123 Dec 25 10:00 .ws-computer-use/x/a.png\n" +
		"drwx------    ? 1000     1000         4096 Jan  3  2025 .ws-computer-use/" + testCallID + "\n" +
		// Windows OpenSSH server via sftp.exe: CRLF, large numeric ids.
		"-rw-r--r--    ? 197609   197121       2048 Dec  5 09:01 shot-1.PNG\r\n" +
		"lrwxrwxrwx    ? 4294967295 4294967295     10 Dec  5 09:01 link\r\n" +
		// Client could not format the date.
		"-rw-r--r--    ? 0        0               7  nodate.png\n" +
		"Couldn't read directory: Permission denied\n"
	got := parseSFTPListing(out)
	want := []sftpListEntry{
		{'-', 123, "a.png"},
		{'d', 4096, testCallID},
		{'-', 2048, "shot-1.PNG"},
		{'l', 10, "link"},
		{'-', 7, "nodate.png"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
}

func TestSFTPComputerUseRemoveBatch(t *testing.T) {
	f := &fakeSFTP{t: t}
	if err := sftpRemoveCallDir(context.Background(), testCallDir, f.run); err != nil {
		t.Fatal(err)
	}
	want := "-rm " + testCallDir + "/*\nrmdir " + testCallDir + "\n"
	if len(f.batches) != 1 || f.batches[0] != want {
		t.Fatalf("batches = %q, want %q", f.batches, want)
	}
	f = &fakeSFTP{t: t, errs: []error{errors.New("exit status 255")}}
	if err := sftpRemoveCallDir(context.Background(), testCallDir, f.run); err == nil || !strings.Contains(err.Error(), testCallDir) {
		t.Fatalf("remove error = %v", err)
	}
}

func TestSFTPSweepCallDirsRemovesOnlyStaleManagedDirs(t *testing.T) {
	hex := "0123456789abcdef0123456789abcdef"
	before := time.Unix(1735000000, 0)
	p := SFTPCallDirParent + "/"
	var listing strings.Builder
	listing.WriteString("sftp> -ls -ln \".ws-computer-use\"\n")
	// 34 stale real directories listed newest first; only the 32 oldest go.
	for i := 33; i >= 0; i-- {
		listing.WriteString(lsLine("drwx------", 0, fmt.Sprintf("%s%d-%s", p, 1700000000+i, hex)))
	}
	for _, line := range []string{
		lsLine("drwx------", 0, p+"1735000000-"+hex),                  // not older than before
		lsLine("drwx------", 0, p+"1800000000-"+hex),                  // fresh
		lsLine("lrwxrwxrwx", 0, p+"1600000000-"+hex),                  // symlink, never followed
		lsLine("-rw-r--r--", 0, p+"1600000001-"+hex),                  // regular file
		lsLine("drwx------", 0, p+"keep-me"),                          // foreign name
		lsLine("drwx------", 0, p+"1600000002-"+strings.ToUpper(hex)), // not generated
		lsLine("drwx------", 0, p+"01600000003-"+hex),                 // leading zero
	} {
		listing.WriteString(line)
	}
	f := &fakeSFTP{t: t, outputs: []string{listing.String()}}
	if err := sftpSweepCallDirs(context.Background(), before, f.run); err != nil {
		t.Fatal(err)
	}
	if len(f.batches) != 2 || f.batches[0] != `-ls -ln ".ws-computer-use"`+"\n" {
		t.Fatalf("batches = %q", f.batches)
	}
	var want strings.Builder
	for i := 0; i < sftpSweepLimit; i++ {
		dir := fmt.Sprintf("%s%d-%s", p, 1700000000+i, hex)
		want.WriteString("-rm " + dir + "/*\n-rmdir " + dir + "\n")
	}
	if f.batches[1] != want.String() {
		t.Fatalf("sweep batch = %q, want %q", f.batches[1], want.String())
	}
}

func TestSFTPSweepCallDirsEdges(t *testing.T) {
	before := time.Unix(1735000000, 0)
	f := &fakeSFTP{t: t}
	if err := sftpSweepCallDirs(context.Background(), time.Time{}, f.run); err == nil || len(f.batches) != 0 {
		t.Fatalf("zero threshold: err=%v batches=%q", err, f.batches)
	}
	// Missing parent: the tolerant `-ls` prints only a diagnostic.
	f = &fakeSFTP{t: t, outputs: []string{"Can't ls: \"/home/u/.ws-computer-use\" not found\n"}}
	if err := sftpSweepCallDirs(context.Background(), before, f.run); err != nil || len(f.batches) != 1 {
		t.Fatalf("missing parent: err=%v batches=%q", err, f.batches)
	}
	f = &fakeSFTP{t: t, errs: []error{errors.New("exit status 255")}}
	if err := sftpSweepCallDirs(context.Background(), before, f.run); err == nil || len(f.batches) != 1 {
		t.Fatalf("transport loss: err=%v batches=%q", err, f.batches)
	}
	// An overflowing listing still sweeps its complete lines.
	line := lsLine("drwx------", 0, SFTPCallDirParent+"/1700000000-0123456789abcdef0123456789abcdef")
	f = &fakeSFTP{t: t, outputs: []string{line + strings.Repeat("x", sftpListingLimit)}}
	if err := sftpSweepCallDirs(context.Background(), before, f.run); err != nil || len(f.batches) != 2 {
		t.Fatalf("overflow: err=%v batches=%q", err, f.batches)
	}
}

func TestSFTPComputerUseDiagnosticExcerptRedacts(t *testing.T) {
	prof := Profile{Host: "host", User: "alice", IdentityFile: "/home/alice/.ssh/id_secret"}
	diag := "Load key \"/home/alice/.ssh/id_secret\": bad\n\x1b[31malice@host: Permission denied (publickey).\n" +
		"no such identity: id_secret\n" + strings.Repeat("z", 2*sftpDiagExcerpt)
	got := sftpDiagnosticExcerpt(diag, prof)
	for _, leak := range []string{"id_secret", "alice", "\x1b", "\n"} {
		if strings.Contains(got, leak) {
			t.Fatalf("excerpt leaks %q: %q", leak, got)
		}
	}
	if len(got) > sftpDiagExcerpt+len(": ...") {
		t.Fatalf("excerpt not bounded: %d bytes", len(got))
	}
	short := sftpDiagnosticExcerpt("Load key \"/home/alice/.ssh/id_secret\": bad\nalice@host: denied", prof)
	if short != `: Load key "<identity>": bad <user>@host: denied` {
		t.Fatalf("short excerpt = %q", short)
	}
	if sftpDiagnosticExcerpt(" \n", prof) != "" {
		t.Fatal("blank diagnostics must not add an excerpt")
	}
}

// homeListing renders an `ls -lan .` listing of the login home with a private
// foreign entry that must never reach an error.
func homeListing(lines ...string) string {
	return "sftp> ls -lan .\n" +
		lsLine("drwxr-xr-x", 160, "./.") +
		lsLine("drwxr-xr-x", 96, "./..") +
		lsLine("-rw-------", 12, "./secret-home-entry") +
		lsLine("drwx------", 64, "./.ws-computer-use2") +
		strings.Join(lines, "")
}

const (
	ensureListBatch   = "ls -lan .\n"
	ensureCreateBatch = `mkdir ".ws-computer-use"` + "\n" + `chmod 700 ".ws-computer-use"` + "\n"
)

func TestSFTPEnsureCallDirParentAcceptsPrivateDirectory(t *testing.T) {
	for _, line := range []string{
		lsLine("drwx------", 64, "./"+SFTPCallDirParent),
		lsLine("drwx--x--x", 64, "./"+SFTPCallDirParent),
		lsLine("drwxr-xr-x", 64, SFTPCallDirParent),
		// Windows client CRLF and an undated line.
		"drwx------    ? 197609   197121          0  ./" + SFTPCallDirParent + "\r\n",
	} {
		f := &fakeSFTP{t: t, outputs: []string{homeListing(line)}}
		if err := sftpEnsureCallDirParent(context.Background(), f.run); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if len(f.batches) != 1 || f.batches[0] != ensureListBatch {
			t.Fatalf("%q: batches = %q, want one no-follow listing", line, f.batches)
		}
	}
}

func TestSFTPEnsureCallDirParentCreatesAbsentThenVerifies(t *testing.T) {
	private := homeListing(lsLine("drwx------", 64, "./"+SFTPCallDirParent))
	f := &fakeSFTP{t: t, outputs: []string{homeListing(), "", private}}
	if err := sftpEnsureCallDirParent(context.Background(), f.run); err != nil {
		t.Fatal(err)
	}
	if want := []string{ensureListBatch, ensureCreateBatch, ensureListBatch}; fmt.Sprint(f.batches) != fmt.Sprint(want) {
		t.Fatalf("batches = %q, want %q", f.batches, want)
	}

	// The server accepted chmod but the fresh entry stays writable (an
	// inherited Windows ACL): refused by the same check, never retried.
	f = &fakeSFTP{t: t, outputs: []string{homeListing(), "", homeListing(lsLine("drwxrwxrwx", 0, "./"+SFTPCallDirParent))}}
	err := sftpEnsureCallDirParent(context.Background(), f.run)
	var refusal *SFTPParentError
	if !errors.As(err, &refusal) || refusal.Reason != SFTPParentGroupOtherWritable || refusal.Mode != "drwxrwxrwx" || len(f.batches) != 3 {
		t.Fatalf("created-writable: err=%v batches=%q", err, f.batches)
	}

	f = &fakeSFTP{t: t, outputs: []string{homeListing(), "", homeListing()}}
	err = sftpEnsureCallDirParent(context.Background(), f.run)
	if !errors.As(err, &refusal) || refusal.Reason != SFTPParentUnverified || len(f.batches) != 3 {
		t.Fatalf("missing after create: err=%v batches=%q", err, f.batches)
	}

	// A failed mkdir (an entry appeared, or the server refused) fails closed
	// without chmod reaching anything else and without a replay.
	f = &fakeSFTP{t: t, outputs: []string{homeListing()}, errs: []error{nil, errors.New("exit status 1")}}
	err = sftpEnsureCallDirParent(context.Background(), f.run)
	if err == nil || errors.As(err, &refusal) || len(f.batches) != 2 || f.batches[1] != ensureCreateBatch {
		t.Fatalf("mkdir failure: err=%v batches=%q", err, f.batches)
	}

	f = &fakeSFTP{t: t, outputs: []string{homeListing(), "", "x"}, errs: []error{nil, nil, errors.New("exit status 255")}}
	if err = sftpEnsureCallDirParent(context.Background(), f.run); err == nil || errors.As(err, &refusal) || len(f.batches) != 3 {
		t.Fatalf("verify transport failure: err=%v batches=%q", err, f.batches)
	}
}

func TestSFTPEnsureCallDirParentRefusals(t *testing.T) {
	entry := func(mode string) string { return lsLine(mode, 64, "./"+SFTPCallDirParent) }
	cases := []struct {
		name   string
		out    string
		reason SFTPParentRefusal
		mode   string
	}{
		{"symlink", homeListing(entry("lrwxr-xr-x")), SFTPParentSymlink, ""},
		{"symlink-rwx", homeListing(entry("lrwxrwxrwx")), SFTPParentSymlink, ""},
		{"regular", homeListing(entry("-rw-------")), SFTPParentNotDirectory, ""},
		{"socket", homeListing(entry("srwx------")), SFTPParentNotDirectory, ""},
		{"fifo", homeListing(entry("prw-------")), SFTPParentNotDirectory, ""},
		{"group-writable", homeListing(entry("drwxrwx---")), SFTPParentGroupOtherWritable, "drwxrwx---"},
		{"other-writable", homeListing(entry("drwx----w-")), SFTPParentGroupOtherWritable, "drwx----w-"},
		{"sticky-world", homeListing(entry("drwxrwxrwt")), SFTPParentGroupOtherWritable, "drwxrwxrwt"},
		{"acl-suffix", homeListing(entry("drwx------+")), SFTPParentUnknownMode, ""},
		{"unknown-type", homeListing(entry("?rwx------")), SFTPParentUnknownMode, ""},
		{"bad-perm-letter", homeListing(entry("drwz------")), SFTPParentUnknownMode, ""},
		{"short-mode", homeListing(entry("drwx-----")), SFTPParentUnknownMode, ""},
		{"ambiguous", homeListing(entry("drwx------"), lsLine("drwx------", 64, SFTPCallDirParent)), SFTPParentAmbiguous, ""},
		{"duplicate", homeListing(entry("drwx------"), entry("drwx------")), SFTPParentAmbiguous, ""},
		{"bad-size", homeListing(strings.Replace(entry("drwx------"), "64", "x4", 1)), SFTPParentMalformed, ""},
		{"not-last", homeListing("drwx------    ? 1000 1000 64 Dec 25 10:00 ./" + SFTPCallDirParent + " -> /tmp\n"), SFTPParentMalformed, ""},
		{"spaced-name", homeListing("drwx------    ? 1000 1000 64 Dec 25 10:00 ./" + SFTPCallDirParent + " x\n"), SFTPParentMalformed, ""},
		{"overflow", homeListing(entry("drwx------")) + strings.Repeat("x", sftpListingLimit), SFTPParentListingOverflow, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeSFTP{t: t, outputs: []string{c.out}}
			err := sftpEnsureCallDirParent(context.Background(), f.run)
			var refusal *SFTPParentError
			if !errors.As(err, &refusal) || refusal.Reason != c.reason || refusal.Mode != c.mode {
				t.Fatalf("err = %#v, want reason %d mode %q", err, c.reason, c.mode)
			}
			// Refused or unverifiable: no mkdir, chmod, or anything else.
			if len(f.batches) != 1 || f.batches[0] != ensureListBatch {
				t.Fatalf("batches = %q, want the listing only", f.batches)
			}
			msg := err.Error()
			if !strings.Contains(msg, "~/"+SFTPCallDirParent) || strings.Contains(msg, "secret-home-entry") || strings.Contains(msg, "1000") {
				t.Fatalf("refusal must name the parent and never echo the listing: %s", msg)
			}
			if c.mode != "" && (!strings.Contains(msg, "(mode "+c.mode+")") || !strings.Contains(msg, "chmod 700") || !strings.Contains(msg, "ACL")) {
				t.Fatalf("writable refusal lacks mode or POSIX/Windows guidance: %s", msg)
			}
		})
	}
}

func TestSFTPEnsureCallDirParentListingFailure(t *testing.T) {
	f := &fakeSFTP{t: t, outputs: []string{homeListing()}, errs: []error{errors.New("exit status 255")}}
	err := sftpEnsureCallDirParent(context.Background(), f.run)
	var refusal *SFTPParentError
	if err == nil || errors.As(err, &refusal) || len(f.batches) != 1 || strings.Contains(err.Error(), "secret-home-entry") {
		t.Fatalf("listing failure: err=%v batches=%q", err, f.batches)
	}
}

func TestSFTPParentErrorMessagesAreActionable(t *testing.T) {
	for r := SFTPParentSymlink; r <= SFTPParentUnverified; r++ {
		msg := (&SFTPParentError{Reason: r, Mode: "drwxrwx---"}).Error()
		if !strings.Contains(msg, "~/"+SFTPCallDirParent) || strings.HasSuffix(msg, "was refused") {
			t.Fatalf("reason %d: %q", r, msg)
		}
	}
}
