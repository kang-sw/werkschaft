package execjob

import (
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// requireArchiveRefusal fails unless err is a read-only refusal whose text
// contains want.
func requireArchiveRefusal(t *testing.T, err error, want string) {
	t.Helper()
	if _, ok := err.(*ErrReadOnlyLaunch); !ok {
		t.Fatalf("err = %v (%T), want *ErrReadOnlyLaunch", err, err)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %q, want it to contain %q", err.Error(), want)
	}
}

func TestParseTarArgsAdmitted(t *testing.T) {
	t.Parallel()
	cases := []struct {
		goos    string
		args    []string
		archive string
	}{
		{"linux", []string{"-tf", "a.tar"}, "a.tar"},
		{"linux", []string{"-tvf", "a.tar"}, "a.tar"},
		{"linux", []string{"-tfarchive.tar"}, "archive.tar"},
		{"linux", []string{"--list", "-f", "a.tar"}, "a.tar"},
		{"linux", []string{"--list", "--file=a.tar", "--verbose"}, "a.tar"},
		{"linux", []string{"-xOf", "a.tar"}, "a.tar"},
		{"linux", []string{"-xzOf", "a.tgz", "dir/m"}, "a.tgz"},
		{"linux", []string{"-xf", "a.tar", "-O", "m"}, "a.tar"},
		{"linux", []string{"--extract", "--to-stdout", "--file", "a.tar"}, "a.tar"},
		{"linux", []string{"--get", "-O", "-f", "a.tar", "--", "-m"}, "a.tar"},
		{"linux", []string{"-tf", "-"}, "-"},
		{"linux", []string{"-tf", "a.tar", "--wildcards", "--exclude", "*.o", "--exclude=*.a", "--strip-components=1", "--strip-components", "2", "m"}, "a.tar"},
		{"linux", []string{"-tjJaf", "a.tar"}, "a.tar"},
		{"linux", []string{"-tfv", "x"}, "v"},
		{"linux", []string{"-xOfC"}, "C"},
		{"linux", []string{"-tf", "dir/x:y.tar"}, "dir/x:y.tar"},
		{"windows", []string{"-tf", `C:\Users\u\a.zip`}, `C:\Users\u\a.zip`},
		{"windows", []string{"-tf", "c:/a.tar"}, "c:/a.tar"},
	}
	for _, tc := range cases {
		got, err := parseTarArgs(tc.goos, tc.args)
		if err != nil {
			t.Errorf("parseTarArgs(%s, %q): %v", tc.goos, tc.args, err)
			continue
		}
		if got.archive != tc.archive {
			t.Errorf("parseTarArgs(%s, %q).archive = %q, want %q", tc.goos, tc.args, got.archive, tc.archive)
		}
	}
}

func TestParseTarArgsRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		goos string
		args []string
		want string
	}{
		{"linux", nil, "tar needs a mode"},
		{"linux", []string{"xf", "a.tar"}, "old-style"},
		{"linux", []string{"-xf", "a.tar"}, "without -O/--to-stdout"},
		{"linux", []string{"-xf", "a.tar", "m", "-O"}, "after member"},
		{"linux", []string{"-cf", "a.tar", "x"}, "creates or modifies"},
		{"linux", []string{"-rf", "a.tar"}, "creates or modifies"},
		{"linux", []string{"-uf", "a.tar"}, "creates or modifies"},
		{"linux", []string{"-Af", "a.tar"}, "creates or modifies"},
		{"linux", []string{"-df", "a.tar"}, "compares"},
		{"linux", []string{"--diff", "-f", "a.tar"}, "compares"},
		{"linux", []string{"-tf", "a.tar", "-C", "/tmp"}, "changes the directory"},
		{"linux", []string{"-tf", "a.tar", "--directory=/tmp"}, "changes the directory"},
		{"linux", []string{"-xOf", "a.tar", "--to-command=id"}, "runs a program"},
		{"linux", []string{"-xOf", "a.tar", "m", "--to-command=id"}, "after member"},
		{"linux", []string{"-tIf", "id", "a.tar"}, "runs a program"},
		{"linux", []string{"-tf", "a.tar", "--use-compress-program=id"}, "runs a program"},
		{"linux", []string{"-tf", "a.tar", "--rsh-command=id"}, "runs a program"},
		{"linux", []string{"-tf", "a.tar", "-T", "list"}, "file list"},
		{"linux", []string{"-tf", "a.tar", "-X", "list"}, "file list"},
		{"linux", []string{"-tf", "a.tar", "--index-file=out"}, "writes a file"},
		{"linux", []string{"-tf", "a.tar", "--lis"}, "allowlist"},
		{"linux", []string{"-tkf", "a.tar"}, "allowlist"},
		{"linux", []string{"-tf", "a.tar", "--verbose=1"}, "takes no value"},
		{"linux", []string{"-tf", "a.tar", "--strip-components=x"}, "decimal"},
		{"linux", []string{"-tf", "a.tar", "-f", "b.tar"}, "already named"},
		{"linux", []string{"-tf", "a.tar", "--file=b.tar"}, "already named"},
		{"linux", []string{"-t"}, "needs -f"},
		{"linux", []string{"-tf"}, "needs an archive"},
		{"linux", []string{"-tx", "-f", "a.tar"}, "only one mode"},
		{"linux", []string{"-tf", "--to-command=id"}, "starts with '-'"},
		{"linux", []string{"--list", "--file="}, "archive is empty"},
		{"linux", []string{"-tf", "host:archive.tar"}, "remote host:path"},
		{"linux", []string{"-tf", "user@host:archive.tar"}, "remote host:path"},
		{"linux", []string{"-tf", `C:\a.tar`}, "remote host:path"},
		{"windows", []string{"-tf", "C:archive.tar"}, "remote host:path"},
		{"windows", []string{"-tf", "host:archive.tar"}, "remote host:path"},
	}
	for _, tc := range cases {
		_, err := parseTarArgs(tc.goos, tc.args)
		if err == nil {
			t.Errorf("parseTarArgs(%s, %q) admitted, want refusal containing %q", tc.goos, tc.args, tc.want)
			continue
		}
		requireArchiveRefusal(t, err, tc.want)
	}
}

func TestTarOperands(t *testing.T) {
	t.Parallel()
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"-tfv", "x"}, []string{"v"}},
		{[]string{"-tf", "dir/a.tar", "member"}, []string{"dir/a.tar"}},
		{[]string{"-xOf", "a.tar", "--", "m"}, []string{"a.tar"}},
		{[]string{"-tf", "-"}, nil},
		{[]string{"-tf../outside.tar"}, []string{"../outside.tar"}},
	}
	for _, tc := range cases {
		got, err := tarOperands(tc.args)
		if err != nil {
			t.Errorf("tarOperands(%q): %v", tc.args, err)
			continue
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("tarOperands(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
	_, err := tarOperands([]string{"-xf", "a.tar"})
	requireArchiveRefusal(t, err, "without -O/--to-stdout")
}

func TestTarFallbackRefusal(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"-tf", `C:\a.tar`}, {"-tf", "C:/a.tar"}, {"-tf", `dir\a:b.tar`}} {
		requireArchiveRefusal(t, tarFallbackRefusal(args), "GNU tar")
	}
	requireArchiveRefusal(t, tarFallbackRefusal([]string{"-cf", "a.tar"}), "creates or modifies")
	for _, args := range [][]string{{"-tf", "a.tar"}, {"-tf", `dir\a.tar`}, {"-xOf", "-"}} {
		if err := tarFallbackRefusal(args); err != nil {
			t.Errorf("tarFallbackRefusal(%q): %v", args, err)
		}
	}
}

func TestResolveReadOnlyArgvForWindowsTarFallbackRefusesDriveLetter(t *testing.T) {
	t.Parallel()
	miss := func(string) (os.FileInfo, error) { return nil, fs.ErrNotExist }
	_, err := resolveReadOnlyArgvFor("windows", []string{"tar", "-tf", `C:\a.tar`}, []string{`SystemRoot=C:\Windows`}, miss)
	requireArchiveRefusal(t, err, "GNU tar")
}

func TestParseUnzipArgsAdmitted(t *testing.T) {
	t.Parallel()
	cases := []struct {
		args    []string
		archive string
	}{
		{[]string{"-l", "a.zip"}, "a.zip"},
		{[]string{"-v", "a.zip"}, "a.zip"},
		{[]string{"-t", "a.zip"}, "a.zip"},
		{[]string{"-z", "a.zip"}, "a.zip"},
		{[]string{"-Z1", "a.zip"}, "a.zip"},
		{[]string{"-Z", "-l", "a.zip"}, "a.zip"},
		{[]string{"-Z", "-2smhtzC", "a.zip", "-x", "m"}, "a.zip"},
		{[]string{"-p", "a.zip", "member"}, "a.zip"},
		{[]string{"-c", "a.zip", "member"}, "a.zip"},
		{[]string{"-qql", "a.zip"}, "a.zip"},
		{[]string{"-l", "-q", "-C", "a.zip"}, "a.zip"},
		{[]string{"-l", "a.zip", "-x", "member"}, "a.zip"},
		{[]string{"-l", "a.zip", "m*", "n?"}, "a.zip"},
		{[]string{"-l", "archive"}, "archive"},
	}
	for _, tc := range cases {
		got, err := parseUnzipArgs(tc.args)
		if err != nil {
			t.Errorf("parseUnzipArgs(%q): %v", tc.args, err)
			continue
		}
		if got.archive != tc.archive {
			t.Errorf("parseUnzipArgs(%q).archive = %q, want %q", tc.args, got.archive, tc.archive)
		}
	}
}

func TestParseUnzipArgsRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"a.zip"}, "without a read-only mode"},
		{nil, "without a read-only mode"},
		{[]string{"-l"}, "needs an archive"},
		{[]string{"-l", "a.zip", "-d", "/tmp"}, "output directory"},
		{[]string{"-ld/tmp", "a.zip"}, "output directory"},
		{[]string{"-l", "a.zip", "m", "-d", "/tmp"}, "output directory"},
		{[]string{"-l", "a.zip", "-x", "m", "-d", "/tmp"}, "output directory"},
		{[]string{"-lM", "a.zip"}, "pager"},
		{[]string{"-Z", "-M", "a.zip"}, "pager"},
		{[]string{"-ZM", "a.zip"}, "pager"},
		{[]string{"-lT", "a.zip"}, "timestamp"},
		{[]string{"-Z", "-T", "a.zip"}, "allowlist"},
		{[]string{"-o", "a.zip"}, "writes extracted files"},
		{[]string{"-l", "-u", "a.zip"}, "writes extracted files"},
		{[]string{"-l", "-f", "a.zip"}, "writes extracted files"},
		{[]string{"-lx", "a.zip"}, "stand alone"},
		{[]string{"-l", "-Z", "a.zip"}, "first option"},
		{[]string{"-l", "-k", "a.zip"}, "allowlist"},
		{[]string{"--l", "a.zip"}, `starting with "--"`},
		{[]string{"-l", "-"}, "lone '-'"},
		{[]string{"-l", "*.zip"}, "wildcard"},
		{[]string{"-l", "a[1].zip"}, "wildcard"},
	}
	for _, tc := range cases {
		_, err := parseUnzipArgs(tc.args)
		if err == nil {
			t.Errorf("parseUnzipArgs(%q) admitted, want refusal containing %q", tc.args, tc.want)
			continue
		}
		requireArchiveRefusal(t, err, tc.want)
	}
}

func TestUnzipOperands(t *testing.T) {
	t.Parallel()
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"-l", "dir/a.zip", "m", "-x", "n"}, []string{"dir/a.zip"}},
		{[]string{"-l", "A.ZIP"}, []string{"A.ZIP"}},
		{[]string{"-p", "dir/archive", "m"}, []string{"dir/archive", "dir/archive.zip", "dir/archive.ZIP"}},
	}
	for _, tc := range cases {
		got, err := unzipOperands(tc.args)
		if err != nil {
			t.Errorf("unzipOperands(%q): %v", tc.args, err)
			continue
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("unzipOperands(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
	_, err := unzipOperands([]string{"a.zip"})
	requireArchiveRefusal(t, err, "without a read-only mode")
}

// archiveFileInfo is a stat result for the resolveWindowsBuiltInTar seam.
type archiveFileInfo struct{ dir bool }

func (i archiveFileInfo) Name() string       { return "tar.exe" }
func (i archiveFileInfo) Size() int64        { return 0 }
func (i archiveFileInfo) Mode() fs.FileMode  { return 0 }
func (i archiveFileInfo) ModTime() time.Time { return time.Time{} }
func (i archiveFileInfo) IsDir() bool        { return i.dir }
func (i archiveFileInfo) Sys() any           { return nil }

// statOnly returns a stat seam where only path exists (as a directory when
// dir is set).
func statOnly(path string, dir bool) func(string) (os.FileInfo, error) {
	return func(p string) (os.FileInfo, error) {
		if p == path {
			return archiveFileInfo{dir: dir}, nil
		}
		return nil, fs.ErrNotExist
	}
}

func TestResolveWindowsBuiltInTar(t *testing.T) {
	t.Parallel()
	const sys = `C:\Windows\System32\tar.exe`
	cases := []struct {
		name    string
		goos    string
		program string
		environ []string
		stat    func(string) (os.FileInfo, error)
		want    string
	}{
		{"SystemRoot", "windows", "tar", []string{`SystemRoot=C:\Windows`}, statOnly(sys, false), sys},
		{"upper SYSTEMROOT and tar.exe", "windows", "TAR.EXE", []string{`SYSTEMROOT=C:\Windows`}, statOnly(sys, false), sys},
		{"trailing separator", "windows", "Tar", []string{`SystemRoot=C:\Windows\`}, statOnly(sys, false), sys},
		{"SystemRoot ahead of windir", "windows", "tar", []string{`windir=D:\Other`, `SystemRoot=C:\Windows`}, statOnly(sys, false), sys},
		{"windir fallback", "windows", "tar", []string{`PATH=x`, `windir=C:\Windows`}, statOnly(sys, false), sys},
		{"empty SystemRoot uses WINDIR", "windows", "tar", []string{`SystemRoot=`, `WINDIR=C:\Windows`}, statOnly(sys, false), sys},
		{"missing tar.exe", "windows", "tar", []string{`SystemRoot=C:\Windows`}, statOnly(`C:\other`, false), ""},
		{"directory", "windows", "tar", []string{`SystemRoot=C:\Windows`}, statOnly(sys, true), ""},
		{"no root variable", "windows", "tar", []string{`PATH=C:\bin`}, statOnly(sys, false), ""},
		{"not windows", "linux", "tar", []string{`SystemRoot=C:\Windows`}, statOnly(sys, false), ""},
		{"other program", "windows", "unzip", []string{`SystemRoot=C:\Windows`}, statOnly(sys, false), ""},
		{"tar.cmd", "windows", "tar.cmd", []string{`SystemRoot=C:\Windows`}, statOnly(sys, false), ""},
		{"explicit path", "windows", `C:\bin\tar.exe`, []string{`SystemRoot=C:\Windows`}, statOnly(sys, false), ""},
	}
	for _, tc := range cases {
		got, ok := resolveWindowsBuiltInTar(tc.goos, tc.program, tc.environ, tc.stat)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: resolveWindowsBuiltInTar = (%q, %v), want %q", tc.name, got, ok, tc.want)
		}
	}
}
