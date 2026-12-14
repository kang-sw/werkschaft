package execjob

import (
	"io/fs"
	"os"
	"path/filepath"
	goruntime "runtime"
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
		{"windows", []string{"-tf", `dir\x:y.tar`}, `dir\x:y.tar`},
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
		{"linux", []string{"-tf", `x\y:a.tar`}, "remote host:path"},
		{"linux", []string{"-tf", `x\y@h:a.tar`}, "remote host:path"},
		{"darwin", []string{"-tf", `x\y:a.tar`}, "remote host:path"},
		{"darwin", []string{"-tf", `x\y@h:a.tar`}, "remote host:path"},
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
		{[]string{"-l", "-x", "m", "a.zip"}, "must follow the archive"},
		{[]string{"-x", "-l", "a.zip"}, "must follow the archive"},
		{[]string{"-Z", "-x", "m", "a.zip"}, "must follow the archive"},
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
		{"relative explicit path", "windows", `.\tar.exe`, []string{`SystemRoot=C:\Windows`}, statOnly(sys, false), ""},
		{"mixed case SYSTEMROOT over windir", "windows", "tar", []string{`WinDir=D:\Other`, `sYsTeMrOoT=C:\Windows`}, statOnly(sys, false), sys},
		{"duplicate SystemRoot last wins", "windows", "tar", []string{`SYSTEMROOT=D:\Other`, `SystemRoot=C:\Windows`}, statOnly(sys, false), sys},
		{"duplicate windir last wins", "windows", "tar", []string{`windir=D:\Other`, `WINDIR=C:\Windows`}, statOnly(sys, false), sys},
		{"forward slash trailing separator", "windows", "tar", []string{"SystemRoot=C:/Windows/"}, statOnly(`C:/Windows\System32\tar.exe`, false), `C:/Windows\System32\tar.exe`},
		{"bare git skipped", "windows", "git", []string{`SystemRoot=C:\Windows`}, statOnly(sys, false), ""},
	}
	for _, tc := range cases {
		got, ok := resolveWindowsBuiltInTar(tc.goos, tc.program, tc.environ, tc.stat)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: resolveWindowsBuiltInTar = (%q, %v), want %q", tc.name, got, ok, tc.want)
		}
	}
}

// archiveStubBin creates a self-contained PATH directory with executable stubs
// for the named programs so launch-builder integration tests do not depend on
// host-installed tar, unzip, or cat binaries.
func archiveStubBin(t *testing.T, names ...string) (string, []string) {
	t.Helper()
	bin := t.TempDir()
	for _, name := range names {
		file := name
		if goruntime.GOOS == "windows" {
			file += ".exe"
		}
		if err := os.WriteFile(filepath.Join(bin, file), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if goruntime.GOOS == "windows" {
		env := make([]string, 0, len(os.Environ())+1)
		pathSeen := false
		for _, kv := range os.Environ() {
			if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "PATH") {
				env = append(env, "PATH="+bin+string(os.PathListSeparator)+v)
				pathSeen = true
				continue
			}
			env = append(env, kv)
		}
		if !pathSeen {
			env = append(env, "PATH="+bin)
		}
		return bin, env
	}
	return bin, []string{"PATH=" + bin}
}

func archiveLaunch(t *testing.T, entry, root, line string, argv, env []string, reach Reach) (HostedLaunch, error) {
	t.Helper()
	if entry == "shell" {
		l, err := ReadOnlyShellLaunchReach("lead", "exec.shell", root, root, line, env, nil, reach)
		if err != nil && goruntime.GOOS == "windows" && strings.Contains(err.Error(), "no Git Bash found") {
			t.Skip("Git Bash unavailable for shell launch")
		}
		return l, err
	}
	return ReadOnlyArgvLaunchReach("lead", "exec.run", root, root, argv, env, nil, reach)
}

func TestReadOnlyArchiveNoBlanketGrant(t *testing.T) {
	t.Parallel()
	if ReadOnlyProgramAllowed("tar") {
		t.Fatal("ReadOnlyProgramAllowed(\"tar\") = true, want false")
	}
	if ReadOnlyProgramAllowed("unzip") {
		t.Fatal("ReadOnlyProgramAllowed(\"unzip\") = true, want false")
	}
	fx := newConfineFixture(t)
	_, env := archiveStubBin(t, "tar", "unzip")
	writeConfineFile(t, filepath.Join(fx.root, "a.tar"))
	writeConfineFile(t, filepath.Join(fx.root, "a.zip"))
	for _, tc := range []struct {
		line string
		argv []string
		prog string
	}{
		{"tar -tf a.tar", []string{"tar", "-tf", "a.tar"}, "tar"},
		{"unzip -l a.zip", []string{"unzip", "-l", "a.zip"}, "unzip"},
	} {
		for _, entry := range []string{"run", "shell"} {
			_, err := archiveLaunch(t, entry, fx.root, tc.line, tc.argv, env, fx.reach)
			requireArchiveRefusal(t, err, `program "`+tc.prog+`" is not an allowed read command`)
			requireArchiveRefusal(t, err, "agent.grant extra_commands")
		}
	}
}

func TestReadOnlyArchiveLaunchIntegration(t *testing.T) {
	t.Parallel()
	fx := newConfineFixture(t)
	_, env := archiveStubBin(t, "tar", "unzip", "cat")
	inRootTar := filepath.Join(fx.root, "a.tar")
	inRootZip := filepath.Join(fx.root, "a.zip")
	inRootNoSuffix := filepath.Join(fx.root, "archive")
	grantedTar := filepath.Join(fx.extra, "granted.tar")
	grantedZip := filepath.Join(fx.extra, "granted.zip")
	outsideTar := filepath.Join(fx.outside, "secret.tar")
	outsideZip := filepath.Join(fx.outside, "secret.zip")
	protectedTar := filepath.Join(fx.cache, "dashboard", "secret.tar")
	for _, f := range []string{inRootTar, inRootZip, inRootNoSuffix, grantedTar, grantedZip, outsideTar, outsideZip, protectedTar} {
		writeConfineFile(t, f)
	}

	tarReach := fx.reach
	tarReach.Programs = []string{"tar"}
	for _, tc := range []struct {
		name     string
		line     string
		argv     []string
		wantPath string
		wantSrc  operandSource
	}{
		{"tar list in-root", "tar -tf a.tar", []string{"tar", "-tf", "a.tar"}, inRootTar, sourceWorkspace},
		{"tar extract stdout member", "tar -xOf a.tar sub/f.txt", []string{"tar", "-xOf", "a.tar", "sub/f.txt"}, inRootTar, sourceWorkspace},
		{"tar stdin", "tar -tf -", []string{"tar", "-tf", "-"}, "", 0},
		{"tar granted root", "tar -tf " + filepath.ToSlash(grantedTar), []string{"tar", "-tf", grantedTar}, grantedTar, sourceReadRoot},
	} {
		for _, entry := range []string{"run", "shell"} {
			t.Run(entry+"/"+tc.name, func(t *testing.T) {
				launch, err := archiveLaunch(t, entry, fx.root, tc.line, tc.argv, env, tarReach)
				if err != nil {
					t.Fatalf("%s refused: %v", tc.name, err)
				}
				if tc.wantPath == "" {
					if len(launch.admittedPaths) != 0 {
						t.Fatalf("admittedPaths = %+v, want none for stdin", launch.admittedPaths)
					}
					return
				}
				want := admittedPath{path: comparablePath(tc.wantPath), source: tc.wantSrc}
				if !slices.Contains(launch.admittedPaths, want) {
					t.Fatalf("admittedPaths = %+v, want %+v", launch.admittedPaths, want)
				}
			})
		}
	}

	t.Run("shell/cat pipe tar stdin", func(t *testing.T) {
		launch, err := archiveLaunch(t, "shell", fx.root, "cat a.tar | tar -tf -", nil, env, tarReach)
		if err != nil {
			t.Fatalf("cat | tar refused: %v", err)
		}
		want := admittedPath{path: comparablePath(inRootTar), source: sourceWorkspace}
		if !slices.Contains(launch.admittedPaths, want) {
			t.Fatalf("admittedPaths = %+v, want %+v", launch.admittedPaths, want)
		}
		if !slices.Equal(launch.requestedPrograms, []string{"cat", "tar"}) {
			t.Fatalf("requestedPrograms = %q, want [cat tar]", launch.requestedPrograms)
		}
	})

	for _, tc := range []struct {
		name string
		line string
		argv []string
		op   string
	}{
		{"tar outside archive", "tar -tf " + filepath.ToSlash(outsideTar), []string{"tar", "-tf", outsideTar}, outsideTar},
		{"tar attached traversal", "tar -tf../outside.tar", []string{"tar", "-tf../outside.tar"}, "../outside.tar"},
		{"tar protected cache", "tar -tf " + filepath.ToSlash(protectedTar), []string{"tar", "-tf", protectedTar}, protectedTar},
	} {
		for _, entry := range []string{"run", "shell"} {
			t.Run(entry+"/"+tc.name, func(t *testing.T) {
				op := tc.op
				if entry == "shell" && tc.op == outsideTar {
					op = filepath.ToSlash(outsideTar)
				} else if entry == "shell" && tc.op == protectedTar {
					op = filepath.ToSlash(protectedTar)
				}
				_, err := archiveLaunch(t, entry, fx.root, tc.line, tc.argv, env, tarReach)
				wantOperandRefusal(t, err, op)
			})
		}
	}
	for _, entry := range []string{"run", "shell"} {
		t.Run(entry+"/tar extract without -O", func(t *testing.T) {
			_, err := archiveLaunch(t, entry, fx.root, "tar -xf a.tar", []string{"tar", "-xf", "a.tar"}, env, tarReach)
			requireArchiveRefusal(t, err, "without -O/--to-stdout")
		})
	}

	unzipReach := fx.reach
	unzipReach.Programs = []string{"unzip"}
	for _, tc := range []struct {
		name  string
		line  string
		argv  []string
		wants []admittedPath
	}{
		{
			"unzip in-root zip",
			"unzip -l a.zip",
			[]string{"unzip", "-l", "a.zip"},
			[]admittedPath{{path: comparablePath(inRootZip), source: sourceWorkspace}},
		},
		{
			"unzip without .zip suffix",
			"unzip -p archive sub/f.txt",
			[]string{"unzip", "-p", "archive", "sub/f.txt"},
			[]admittedPath{
				{path: comparablePath(inRootNoSuffix), source: sourceWorkspace},
				{path: comparablePath(inRootNoSuffix + ".zip"), source: sourceWorkspace},
				{path: comparablePath(inRootNoSuffix + ".ZIP"), source: sourceWorkspace},
			},
		},
		{
			"unzip granted root",
			"unzip -l " + filepath.ToSlash(grantedZip),
			[]string{"unzip", "-l", grantedZip},
			[]admittedPath{{path: comparablePath(grantedZip), source: sourceReadRoot}},
		},
	} {
		for _, entry := range []string{"run", "shell"} {
			t.Run(entry+"/"+tc.name, func(t *testing.T) {
				launch, err := archiveLaunch(t, entry, fx.root, tc.line, tc.argv, env, unzipReach)
				if err != nil {
					t.Fatalf("%s refused: %v", tc.name, err)
				}
				for _, w := range tc.wants {
					if !slices.Contains(launch.admittedPaths, w) {
						t.Fatalf("admittedPaths = %+v, missing %+v", launch.admittedPaths, w)
					}
				}
			})
		}
	}

	for _, tc := range []struct {
		name string
		line string
		argv []string
		op   string
	}{
		{"unzip outside archive", "unzip -l " + filepath.ToSlash(outsideZip), []string{"unzip", "-l", outsideZip}, outsideZip},
		{"unzip relative escape", "unzip -l ../outside.zip", []string{"unzip", "-l", "../outside.zip"}, "../outside.zip"},
	} {
		for _, entry := range []string{"run", "shell"} {
			t.Run(entry+"/"+tc.name, func(t *testing.T) {
				op := tc.op
				if entry == "shell" && tc.op == outsideZip {
					op = filepath.ToSlash(outsideZip)
				}
				_, err := archiveLaunch(t, entry, fx.root, tc.line, tc.argv, env, unzipReach)
				wantOperandRefusal(t, err, op)
			})
		}
	}
	for _, entry := range []string{"run", "shell"} {
		t.Run(entry+"/unzip trailing -d after -x", func(t *testing.T) {
			_, err := archiveLaunch(t, entry, fx.root, "unzip -l a.zip -x m -d /tmp", []string{"unzip", "-l", "a.zip", "-x", "m", "-d", "/tmp"}, env, unzipReach)
			requireArchiveRefusal(t, err, "output directory")
		})
	}
}

// fsCaseInsensitive reports whether dir sits on a case-insensitive filesystem
// by creating a probe file and lstat'ing its upper-case spelling.
func fsCaseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	lower := filepath.Join(dir, "caseprobe")
	f, err := os.OpenFile(lower, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	defer func() { _ = os.Remove(lower) }()
	_, err = os.Lstat(filepath.Join(dir, "CASEPROBE"))
	return err == nil
}

func TestReadOnlyUnzipSymlinkEscapeLaunch(t *testing.T) {
	t.Parallel()
	for _, suffix := range []string{".zip", ".ZIP"} {
		t.Run("symlink_"+suffix, func(t *testing.T) {
			fx := newConfineFixture(t)
			_, env := archiveStubBin(t, "unzip")
			reach := fx.reach
			reach.Programs = []string{"unzip"}
			writeConfineFile(t, filepath.Join(fx.root, "a"))
			symlinkOrSkip(t, filepath.Join(fx.outside, "secret"), filepath.Join(fx.root, "a"+suffix))
			caseInsensitive := suffix == ".ZIP" && fsCaseInsensitive(t, fx.root)
			for _, entry := range []string{"run", "shell"} {
				t.Run(entry, func(t *testing.T) {
					_, err := archiveLaunch(t, entry, fx.root, "unzip -l a", []string{"unzip", "-l", "a"}, env, reach)
					op := "a" + suffix
					if caseInsensitive && err != nil && strings.Contains(err.Error(), `"a.zip"`) {
						op = "a.zip"
					}
					wantOperandRefusal(t, err, op, fx.outside)
				})
			}
		})
	}
}

func TestResolveReadOnlyArgvForPlatformCases(t *testing.T) {
	t.Parallel()
	bin, _ := archiveStubBin(t, "tar")
	tarName := "tar"
	if goruntime.GOOS == "windows" {
		tarName = "tar.exe"
	}
	wantStub := filepath.Join(bin, tarName)
	miss := func(string) (os.FileInfo, error) { return nil, fs.ErrNotExist }

	for _, archive := range []string{`C:\x\a.tar`, "C:/x/a.tar"} {
		_, err := resolveReadOnlyArgvFor("windows", []string{"tar", "-tf", archive}, []string{`SystemRoot=C:\Windows`, "PATH=" + bin}, miss)
		requireArchiveRefusal(t, err, "GNU tar")
	}

	for _, args := range [][]string{{"-tf", "a.tar"}, {"-xOf", "sub/a.tar"}} {
		got, err := resolveReadOnlyArgvFor("windows", append([]string{"tar"}, args...), []string{`SystemRoot=C:\Windows`, "PATH=" + bin}, miss)
		if err != nil {
			if strings.Contains(err.Error(), "GNU tar") || strings.Contains(err.Error(), "drive-letter") {
				t.Fatalf("relative archive %q hit drive-letter fallback refusal: %v", args, err)
			}
			t.Fatalf("resolveReadOnlyArgvFor(windows, %q) = %v", args, err)
		}
		if got != wantStub {
			t.Fatalf("resolveReadOnlyArgvFor(windows, %q) = %q, want %q", args, got, wantStub)
		}
	}

	pinHit := statOnly(`C:\Windows\System32\tar.exe`, false)
	got, err := resolveReadOnlyArgvFor("linux", []string{"tar", "-tf", "a.tar"}, []string{`SystemRoot=C:\Windows`, `WINDIR=C:\Windows`, "PATH=" + bin}, pinHit)
	if err != nil {
		t.Fatalf("resolveReadOnlyArgvFor(linux) = %v", err)
	}
	if got != wantStub {
		t.Fatalf("resolveReadOnlyArgvFor(linux) = %q, want %q (must ignore SystemRoot)", got, wantStub)
	}
}
