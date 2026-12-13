package execjob

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// confineFixture is a canonical session root with a few files, an outside
// directory, a read root and a fake cache whose artifact/ subtree is
// sanctioned while the rest of it is protected.
type confineFixture struct {
	root, outside, extra, cache string
	reach                       Reach
}

func newConfineFixture(t *testing.T) confineFixture {
	t.Helper()
	fx := confineFixture{
		root:    wstestutil.CanonicalTempDir(t),
		outside: wstestutil.CanonicalTempDir(t),
		extra:   wstestutil.CanonicalTempDir(t),
		cache:   wstestutil.CanonicalTempDir(t),
	}
	for _, f := range []string{
		filepath.Join(fx.root, "README.md"),
		filepath.Join(fx.root, "a.txt"),
		filepath.Join(fx.root, "data.json"),
		filepath.Join(fx.root, "sub", "f.txt"),
		filepath.Join(fx.outside, "secret"),
		filepath.Join(fx.outside, "dir", "x"),
		filepath.Join(fx.extra, "f"),
		filepath.Join(fx.cache, "artifact", "review.md"),
		filepath.Join(fx.cache, "dashboard", "localhost-secret"),
	} {
		writeConfineFile(t, f)
	}
	artifact := filepath.Join(fx.cache, "artifact")
	fx.reach = Reach{
		Roots: []string{fx.extra},
		Cache: func(p string) CacheVerdict {
			switch {
			case within(artifact, p):
				return CacheArtifact
			case within(fx.cache, p):
				return CacheProtected
			}
			return CacheOutside
		},
	}
	return fx
}

func writeConfineFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
}

// wantOperandRefusal asserts err is the uniform operand refusal naming
// exactly op, and nothing in leak.
func wantOperandRefusal(t *testing.T, err error, op string, leak ...string) {
	t.Helper()
	var ro *ErrReadOnlyLaunch
	if !errors.As(err, &ro) {
		t.Fatalf("operand %q: err = %v, want *ErrReadOnlyLaunch", op, err)
	}
	if want := fmt.Sprintf(operandRefusal, op); ro.Reason != want {
		t.Fatalf("operand %q: reason = %q, want %q", op, ro.Reason, want)
	}
	for _, l := range leak {
		if l != "" && strings.Contains(err.Error(), l) {
			t.Fatalf("operand %q: refusal leaks %q: %v", op, l, err)
		}
	}
}

func TestConfineOperandsAdmits(t *testing.T) {
	fx := newConfineFixture(t)
	for _, tc := range []struct {
		name, cwd, op string
		path          string
		source        operandSource
	}{
		{"relative existing", fx.root, "README.md", filepath.Join(fx.root, "README.md"), sourceWorkspace},
		{"relative missing", fx.root, "missing/new.txt", filepath.Join(fx.root, "missing", "new.txt"), sourceWorkspace},
		{"absolute existing", fx.root, filepath.Join(fx.root, "sub", "f.txt"), filepath.Join(fx.root, "sub", "f.txt"), sourceWorkspace},
		{"absolute missing", fx.root, filepath.Join(fx.root, "nope"), filepath.Join(fx.root, "nope"), sourceWorkspace},
		{"dot dot inside", filepath.Join(fx.root, "sub"), "../a.txt", filepath.Join(fx.root, "a.txt"), sourceWorkspace},
		{"dev null", fx.root, "/dev/null", "/dev/null", sourceDevNull},
		{"read root", fx.root, filepath.Join(fx.extra, "f"), filepath.Join(fx.extra, "f"), sourceReadRoot},
		{"read root cwd relative", fx.extra, "f", filepath.Join(fx.extra, "f"), sourceReadRoot},
		{"cache artifact", fx.root, filepath.Join(fx.cache, "artifact", "review.md"), filepath.Join(fx.cache, "artifact", "review.md"), sourceCacheArtifact},
		{"cache artifact missing", fx.root, filepath.Join(fx.cache, "artifact", "next.md"), filepath.Join(fx.cache, "artifact", "next.md"), sourceCacheArtifact},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if goruntime.GOOS == "windows" && strings.HasPrefix(tc.op, "/") && tc.op != "/dev/null" {
				t.Skip("rooted spelling is refused on Windows")
			}
			got, err := confineOperands(fx.root, tc.cwd, fx.reach, []string{tc.op})
			if err != nil {
				t.Fatalf("confineOperands(%q) = %v", tc.op, err)
			}
			want := admittedPath{path: comparablePath(tc.path), source: tc.source}
			if len(got) != 1 || got[0] != want {
				t.Fatalf("confineOperands(%q) = %+v, want [%+v]", tc.op, got, want)
			}
		})
	}
}

func TestConfineOperandsNoOperandsNoRoot(t *testing.T) {
	// Operand-free and /dev/null-only commands resolve nothing, so even a
	// root that does not exist is never looked at.
	got, err := confineOperands(filepath.Join(t.TempDir(), "gone"), t.TempDir(), Reach{}, []string{"/dev/null", "/dev/null"})
	if err != nil || len(got) != 1 || got[0].source != sourceDevNull {
		t.Fatalf("confineOperands = %+v, %v", got, err)
	}
}

func TestConfineOperandsRefuses(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Unix spellings; readonly_confine_windows_test.go covers Windows")
	}
	fx := newConfineFixture(t)
	for _, tc := range []struct {
		name, op string
		cwd      string
	}{
		{"etc hosts", "/etc/hosts", ""},
		{"outside temp dir", fx.outside, ""},
		{"outside file", filepath.Join(fx.outside, "secret"), ""},
		{"escape", "../../x", ""},
		{"escape from sub", "../../" + filepath.Base(fx.outside) + "/secret", filepath.Join(fx.root, "sub")},
		{"protected existing", filepath.Join(fx.cache, "dashboard", "localhost-secret"), ""},
		{"protected missing", filepath.Join(fx.cache, "dashboard", "endpoint.json"), ""},
		{"protected dir", fx.cache, ""},
		{"root dir", "/", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cwd := tc.cwd
			if cwd == "" {
				cwd = fx.root
			}
			_, err := confineOperands(fx.root, cwd, fx.reach, []string{"README.md", tc.op})
			wantOperandRefusal(t, err, tc.op)
		})
	}
}

func TestConfineOperandsProtectedRefusalIsNotAnOracle(t *testing.T) {
	fx := newConfineFixture(t)
	existing := filepath.Join(fx.cache, "dashboard", "localhost-secret")
	missing := filepath.Join(fx.cache, "dashboard", "endpoint.json")
	_, errExisting := confineOperands(fx.root, fx.root, fx.reach, []string{existing})
	_, errMissing := confineOperands(fx.root, fx.root, fx.reach, []string{missing})
	if errExisting == nil || errMissing == nil {
		t.Fatalf("protected paths admitted: %v, %v", errExisting, errMissing)
	}
	if strings.Replace(errExisting.Error(), "localhost-secret", "X", 1) != strings.Replace(errMissing.Error(), "endpoint.json", "X", 1) {
		t.Fatalf("existing and missing refusals differ:\n%v\n%v", errExisting, errMissing)
	}
	// The same spelling, once existing and once not, reads byte-identically.
	probe := filepath.Join(fx.cache, "dashboard", "probe")
	_, before := confineOperands(fx.root, fx.root, fx.reach, []string{probe})
	writeConfineFile(t, probe)
	_, after := confineOperands(fx.root, fx.root, fx.reach, []string{probe})
	if before == nil || after == nil || before.Error() != after.Error() {
		t.Fatalf("refusal depends on existence:\n%v\n%v", before, after)
	}
}

func TestConfineOperandsDenyFirstInsideWorkspace(t *testing.T) {
	fx := newConfineFixture(t)
	secret := filepath.Join(fx.root, ".state", "secret")
	writeConfineFile(t, secret)
	reach := fx.reach
	reach.Cache = func(p string) CacheVerdict {
		if within(filepath.Join(fx.root, ".state"), p) {
			return CacheProtected
		}
		return fx.reach.Cache(p)
	}
	for _, op := range []string{".state/secret", "sub/../.state/secret", ".state/missing"} {
		_, err := confineOperands(fx.root, fx.root, reach, []string{op})
		wantOperandRefusal(t, err, op)
	}
	if _, err := confineOperands(fx.root, fx.root, reach, []string{"README.md"}); err != nil {
		t.Fatalf("unprotected workspace file refused: %v", err)
	}
}

func TestConfineOperandsSymlinks(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Unix symlink fixtures")
	}
	fx := newConfineFixture(t)
	symlinkOrSkip(t, filepath.Join(fx.outside, "secret"), filepath.Join(fx.root, "filelink"))
	symlinkOrSkip(t, filepath.Join(fx.outside, "dir"), filepath.Join(fx.root, "dirlink"))
	symlinkOrSkip(t, filepath.Join(fx.outside, "missing"), filepath.Join(fx.root, "dangling"))
	symlinkOrSkip(t, "loopb", filepath.Join(fx.root, "loopa"))
	symlinkOrSkip(t, "loopa", filepath.Join(fx.root, "loopb"))
	symlinkOrSkip(t, "self", filepath.Join(fx.root, "self"))
	symlinkOrSkip(t, filepath.Join(fx.cache, "dashboard"), filepath.Join(fx.root, "cachelink"))
	symlinkOrSkip(t, "sub/f.txt", filepath.Join(fx.root, "innerlink"))
	symlinkOrSkip(t, filepath.Join(fx.extra, "f"), filepath.Join(fx.root, "grantlink"))
	for _, op := range []string{
		"filelink",
		"dirlink/x",
		"dirlink/missing",
		"dirlink/..",
		"dirlink/../secret",
		"dangling",
		"dangling/deeper",
		"loopa",
		"loopa/x",
		"self",
		"cachelink/localhost-secret",
		"cachelink/endpoint.json",
	} {
		_, err := confineOperands(fx.root, fx.root, fx.reach, []string{op})
		wantOperandRefusal(t, err, op, fx.outside, fx.cache)
	}
	got, err := confineOperands(fx.root, fx.root, fx.reach, []string{"innerlink"})
	if err != nil || len(got) != 1 || got[0].path != comparablePath(filepath.Join(fx.root, "sub", "f.txt")) {
		t.Fatalf("in-workspace link = %+v, %v", got, err)
	}
	// A link into a read root is admitted through it, so the spawn-lock
	// re-check sees its read-root source.
	got, err = confineOperands(fx.root, fx.root, fx.reach, []string{"grantlink"})
	if err != nil || len(got) != 1 || got[0].source != sourceReadRoot {
		t.Fatalf("link into read root = %+v, %v", got, err)
	}
	if admittedPathsStillGranted(got, nil) {
		t.Fatal("read-root spelling survived revocation")
	}
	if !admittedPathsStillGranted(got, []string{fx.extra}) {
		t.Fatal("read-root spelling dropped while granted")
	}
}

func TestConfineOperandsDarwinAliases(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("macOS /var and firmlink aliases")
	}
	canonical := wstestutil.CanonicalTempDir(t)
	if !strings.HasPrefix(canonical, "/private/var/") {
		t.Skipf("temp dir %q is not under /private/var", canonical)
	}
	alias := strings.TrimPrefix(canonical, "/private")
	writeConfineFile(t, filepath.Join(canonical, "f"))
	for _, tc := range []struct{ name, root, cwd, op string }{
		{"var root, private operand", alias, canonical, filepath.Join(canonical, "f")},
		{"private root, var operand", canonical, canonical, filepath.Join(alias, "f")},
		{"var root and cwd, var operand", alias, alias, filepath.Join(alias, "missing")},
		{"firmlink operand", canonical, canonical, darwinDataVolume + filepath.Join(canonical, "f")},
		{"firmlink missing operand", alias, canonical, darwinDataVolume + filepath.Join(canonical, "missing")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := confineOperands(tc.root, tc.cwd, Reach{}, []string{tc.op})
			if err != nil || len(got) == 0 || got[0].source != sourceWorkspace {
				t.Fatalf("confineOperands(%q under %q) = %+v, %v", tc.op, tc.root, got, err)
			}
		})
	}
	// A blocked cache path spelled through either alias stays refused.
	cache := wstestutil.CanonicalTempDir(t)
	writeConfineFile(t, filepath.Join(cache, "dashboard", "localhost-secret"))
	reach := Reach{Cache: func(p string) CacheVerdict {
		if within(cache, p) {
			return CacheProtected
		}
		return CacheOutside
	}}
	for _, op := range []string{
		filepath.Join(cache, "dashboard", "localhost-secret"),
		strings.TrimPrefix(filepath.Join(cache, "dashboard", "localhost-secret"), "/private"),
		darwinDataVolume + filepath.Join(cache, "dashboard", "localhost-secret"),
	} {
		_, err := confineOperands(canonical, canonical, reach, []string{op})
		wantOperandRefusal(t, err, op)
	}
}

// confineLaunch runs one read-only command through the shell or argv
// entrypoint.
func confineLaunch(entry, root, line string, argv []string, reach Reach) (HostedLaunch, error) {
	if entry == "shell" {
		return ReadOnlyShellLaunchReach("lead", "exec.shell", root, root, line, os.Environ(), nil, reach)
	}
	return ReadOnlyArgvLaunchReach("lead", "exec.run", root, root, argv, os.Environ(), nil, reach)
}

// programsAbsent names the first program of line missing on this host, as
// TestReadOnlyShellLineAllowed skips them.
func programsAbsent(t *testing.T, line string) string {
	t.Helper()
	segs, err := parseReadOnlyLine(line)
	if err != nil {
		t.Fatalf("parse %q: %v", line, err)
	}
	for _, seg := range segs {
		resolved, lookErr := wsgit.LookPathEnv(seg.words[0].text, os.Environ())
		if lookErr != nil {
			return seg.words[0].text
		}
		if ext := strings.ToLower(filepath.Ext(resolved)); goruntime.GOOS == "windows" && ext != ".exe" && ext != ".com" {
			return resolved + " is not a native executable on Windows"
		}
	}
	return ""
}

func TestReadOnlyLaunchConfinesOperandsPerProgram(t *testing.T) {
	fx := newConfineFixture(t)
	reach := fx.reach
	reach.Programs = []string{"uname"}
	for _, tc := range []struct {
		refused, op, allowed string
	}{
		{"cat /etc/hosts", "/etc/hosts", "cat README.md"},
		{"head -n 1 /etc/hosts", "/etc/hosts", "head -n 1 README.md"},
		{"tail -n 1 ../../x", "../../x", "tail -n 1 README.md"},
		{"wc -l /etc/hosts", "/etc/hosts", "wc -l README.md"},
		{"grep x /etc/hosts", "/etc/hosts", "grep x README.md"},
		{"rg x ../..", "../..", "rg x sub"},
		{"cut -f1 /etc/hosts", "/etc/hosts", "cut -f1 README.md"},
		{"nl /etc/hosts", "/etc/hosts", "nl README.md"},
		{"diff a.txt /etc/hosts", "/etc/hosts", "diff a.txt README.md"},
		{"cmp a.txt /etc/hosts", "/etc/hosts", "cmp a.txt README.md"},
		{"comm a.txt /etc/hosts", "/etc/hosts", "comm a.txt README.md"},
		{"stat /etc/hosts", "/etc/hosts", "stat README.md"},
		{"file /etc/hosts", "/etc/hosts", "file README.md"},
		{"ls /etc", "/etc", "ls sub"},
		{"du -s ../..", "../..", "du -s sub"},
		{"tree /etc", "/etc", "tree sub"},
		{"find / -name x", "/", "find sub -name x"},
		{"sort /etc/hosts", "/etc/hosts", "sort README.md"},
		{"sed -n '1,2p' /etc/hosts", "/etc/hosts", "sed -n '1,2p' README.md"},
		{"jq . /etc/hosts", "/etc/hosts", "jq . data.json"},
		{"realpath /etc", "/etc", "realpath sub"},
		{"git diff --stat /etc/hosts /dev/null", "/etc/hosts", "git diff --stat README.md /dev/null"},
		{"git diff --unified /etc/hosts /dev/null", "/etc/hosts", "git diff --unified=3 README.md /dev/null"},
		{"git diff -U /etc/hosts /dev/null", "/etc/hosts", "git diff -U3 README.md /dev/null"},
		{"git diff -pU /etc/hosts /dev/null", "/etc/hosts", "git diff -pU3 README.md /dev/null"},
		{"git diff --default /etc/hosts /dev/null", "/etc/hosts", "git diff --default-prefix README.md /dev/null"},
		{"git diff --unified " + filepath.Join(fx.cache, "dashboard", "localhost-secret") + " /dev/null", filepath.Join(fx.cache, "dashboard", "localhost-secret"), "git diff --unified=3 a.txt /dev/null"},
		{"git diff -U " + filepath.Join(fx.cache, "dashboard", "localhost-secret") + " /dev/null", filepath.Join(fx.cache, "dashboard", "localhost-secret"), "git diff -U3 a.txt /dev/null"},
		{"git blame -- ../../x", "../../x", "git blame -- README.md"},
		{"git log -- ../../x", "../../x", "git log -- README.md"},
		{"sha256sum /etc/hosts", "/etc/hosts", "sha256sum README.md"},
		{"sha512sum /etc/hosts", "/etc/hosts", "sha512sum README.md"},
		{"sha1sum /etc/hosts", "/etc/hosts", "sha1sum README.md"},
		{"md5sum /etc/hosts", "/etc/hosts", "md5sum README.md"},
		{"b2sum /etc/hosts", "/etc/hosts", "b2sum README.md"},
		{"cksum /etc/hosts", "/etc/hosts", "cksum README.md"},
		{"shasum /etc/hosts", "/etc/hosts", "shasum README.md"},
		{"uname /etc", "/etc", "uname -s"},
		{"cat README.md | grep x /etc/hosts", "/etc/hosts", "cat README.md | grep x a.txt"},
		{"cat " + filepath.Join(fx.cache, "dashboard", "localhost-secret"), filepath.Join(fx.cache, "dashboard", "localhost-secret"), "cat " + filepath.Join(fx.cache, "artifact", "review.md")},
		{"cat " + filepath.Join(fx.outside, "secret"), filepath.Join(fx.outside, "secret"), "cat " + filepath.Join(fx.extra, "f")},
	} {
		for _, entry := range []string{"shell", "run"} {
			t.Run(entry+"/"+tc.refused, func(t *testing.T) {
				if goruntime.GOOS == "windows" && strings.ContainsAny(tc.refused+tc.allowed, `\`) {
					t.Skip("POSIX spellings")
				}
				if entry == "run" && strings.Contains(tc.refused, "|") {
					t.Skip("pipelines are shell-only")
				}
				refusedArgv, allowedArgv := shellWords(t, tc.refused), shellWords(t, tc.allowed)
				_, err := confineLaunch(entry, fx.root, tc.refused, refusedArgv, reach)
				// Windows refuses a slash-leading sort word as a native sort.exe
				// option (windowsSortRefusal) before operand confinement runs.
				var sortErr *ErrReadOnlyLaunch
				if goruntime.GOOS == "windows" && len(refusedArgv) > 0 && refusedArgv[0] == "sort" {
					errors.As(windowsSortRefusal(refusedArgv[1:]), &sortErr)
				}
				if sortErr != nil {
					var ro *ErrReadOnlyLaunch
					if !errors.As(err, &ro) || ro.Reason != sortErr.Reason {
						t.Fatalf("%q: err = %v, want %v", tc.refused, err, sortErr)
					}
				} else {
					wantOperandRefusal(t, err, tc.op)
				}
				if absent := programsAbsent(t, tc.allowed); absent != "" {
					t.Skipf("%s is absent", absent)
				}
				launch, err := confineLaunch(entry, fx.root, tc.allowed, allowedArgv, reach)
				if err != nil {
					t.Fatalf("%q refused: %v", tc.allowed, err)
				}
				if tc.allowed != "uname -s" && len(launch.admittedPaths) == 0 {
					t.Fatalf("%q kept no admitted path", tc.allowed)
				}
			})
		}
	}
}

// shellWords splits a test line (no pipeline) into argv as the shell parser
// does; a pipeline yields nil (argv cases skip it).
func shellWords(t *testing.T, line string) []string {
	t.Helper()
	segs, err := parseReadOnlyLine(line)
	if err != nil {
		t.Fatalf("parse %q: %v", line, err)
	}
	if len(segs) != 1 {
		return nil
	}
	argv := make([]string, len(segs[0].words))
	for i, w := range segs[0].words {
		argv[i] = w.text
	}
	return argv
}

func TestHostedLaunchRechecksOperandReachAfterRevoke(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("cat fixture is Unix-only")
	}
	for _, stage := range []string{"approval", "holder"} {
		for _, kind := range []string{"run", "shell"} {
			t.Run(stage+"/"+kind, func(t *testing.T) {
				fx := newHostedFixture(t, time.Hour)
				defer fx.h.Close()
				root, err := filepath.EvalSymlinks(fx.exitDir)
				if err != nil {
					t.Fatal(err)
				}
				extra := wstestutil.CanonicalTempDir(t)
				granted := filepath.Join(extra, "f")
				writeConfineFile(t, granted)
				reach := Reach{Roots: []string{extra}}
				var req HostedLaunch
				if kind == "run" {
					req, err = ReadOnlyArgvLaunchReach("lead", "exec.run", root, root, []string{"cat", granted}, os.Environ(), nil, reach)
				} else {
					req, err = ReadOnlyShellLaunchReach("lead", "exec.shell", root, root, "cat "+granted, os.Environ(), nil, reach)
				}
				if err != nil {
					t.Fatal(err)
				}
				if len(req.admittedPaths) == 0 || req.admittedPaths[0].source != sourceReadRoot {
					t.Fatalf("admitted = %+v, want a read-root operand", req.admittedPaths)
				}
				entered, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
				release := sync.OnceFunc(func() { close(resume) })
				defer release()
				barrier := func() { close(entered); <-resume }
				fx.sessions.approve = func(context.Context, string, HostedCall) (bool, error) {
					if stage == "approval" {
						barrier()
					}
					return true, nil
				}
				if stage == "holder" {
					fx.holders.beforeLaunch = barrier
				}
				guard := &fx.sessions.authority
				req.CurrentReach = func() Reach { return reach }
				req.Async = true
				var view HostedView
				var launchErr error
				go func() { defer close(done); view, launchErr = fx.launch(context.Background(), nil, req) }()
				defer func() { release(); wstestutil.WaitSignal(t, "launch completion", done) }()
				wstestutil.WaitSignal(t, "launch waiting at "+stage, entered)
				guard.Lock()
				reach = Reach{}
				guard.Unlock()
				release()
				wstestutil.WaitSignal(t, "revoked launch refusal", done)
				if launchErr == nil || view.State != HostedFailed {
					t.Fatalf("revoked launch = %+v, %v", view, launchErr)
				}
				if !strings.Contains(launchErr.Error(), "path operand is outside the session's current granted reach") {
					t.Fatalf("refusal = %v", launchErr)
				}
				if strings.Contains(launchErr.Error(), extra) {
					t.Fatalf("refusal names the path: %v", launchErr)
				}
				fx.holders.mu.Lock()
				spawned := len(fx.holders.spawned)
				fx.holders.mu.Unlock()
				if spawned != 0 {
					t.Fatalf("spawned %d processes after revoke", spawned)
				}
			})
		}
	}
}
