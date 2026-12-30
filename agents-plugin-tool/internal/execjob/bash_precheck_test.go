package execjob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const bashTrap = "set -e\ntrap 'true' EXIT\n"

var bashBrokenLines = []string{
	"echo 'unclosed\n", "echo \"unclosed\n", "if true; then\n  echo hi\n", "(echo hi\n", "echo $(echo hi\n", "fi\n",
}

func TestBashShopt(t *testing.T) {
	for _, prefix := range []string{"", "true;", "false || ", "true && ", "true | ", "true\n", "if ", "if true; then ", "( ", "FOO=1 ", "A='x y' B=2 ", "builtin ", "command ", "command -p ", "$maybe ", "2>/dev/null ", "echo $((1 << 2))\n", "cat <<EOF\ntext\nEOF\n", "echo x; \\\n"} {
		if !invokesShopt(prefix + "shopt -s extglob\necho @(a|b)") {
			t.Errorf("missed after %q", prefix)
		}
	}
	for _, line := range []string{
		"# shopt", "'shopt'", "\"shopt\"", "echo shopt", "echo 'x; shopt'", "echo \"; shopt\"",
		"\\shopt", "echo \\; shopt", "shopt_var=1", "shopt=1", "myshopt", "echo $shopt", "echo shopt; fi",
		"echo $(date) shopt", "echo >shopt", "cat <<<shopt", "cat <<EOF\nshopt\nEOF\n",
		"cat <<-'END' <<E\\OF\n\tshopt\n\tEND\nshopt\nEOF\n",
		"cat <<\"END\"\nshopt\nEND\nfi", "echo 'shopt", "echo `shopt", "echo $(echo shopt", "if echo shopt",
		"trap 'true' EXIT\necho 'unclosed\n", "set -e\necho 'unclosed\n", "set -e; trap 'true' EXIT; echo 'unclosed",
	} {
		if invokesShopt(line) {
			t.Errorf("false exemption: %q", line)
		}
	}
	for _, pair := range [][2]string{{"''", ""}, {"\"\"", ""}, {"\"$END\"", "$END"}, {"E'N'D", "END"}, {"E\\OF", "EOF"}} {
		script := "cat <<" + pair[0] + "\nshopt\n" + pair[1] + "\n"
		if invokesShopt(script+"fi\n") || !invokesShopt(script+"shopt -s extglob\necho @(a|b)\n") {
			t.Errorf("wrong heredoc boundary: %q", script)
		}
	}
	for _, line := range bashBrokenLines {
		if invokesShopt(bashTrap+line) || invokesShopt("# shopt\n"+bashTrap+line) {
			t.Errorf("exempted parse failure: %q", line)
		}
	}
}

func TestBashVersion(t *testing.T) {
	for s, want := range map[string]int{"GNU bash, version 3.2.57(1)-release (arm64-apple-darwin25)\nCopyright": 3, "GNU bash, version 5.2.37": 5, "GNU bash, version 4.0": 4, "": 0, "zsh 3.1": 0, "GNU bash, version garbage": 0, "GNU bash, version 5.": 0} {
		if got, err := bashMajor(s); got != want || (err != nil) != (want == 0) {
			t.Errorf("version %q = %d, %v", s, got, err)
		}
	}
}

func bashFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "bash")
	if err := os.WriteFile(path, []byte("fixture"), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBashVersionCache(t *testing.T) {
	g := new(bashGuard)
	path := bashFile(t)
	var calls atomic.Int32
	probe := func() (int, error) { calls.Add(1); return 3, nil }
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if major, err := g.version(ctx, path, probe); major != 3 || err != nil {
				t.Errorf("version = %d, %v", major, err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("concurrent probes = %d", calls.Load())
	}
	original, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	replacement := path + ".new"
	if err := os.WriteFile(replacement, []byte("changed"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, original.ModTime(), original.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	check := func(file string) {
		t.Helper()
		if _, err := g.version(ctx, file, probe); err != nil {
			t.Fatal(err)
		}
	}
	check(path)
	if calls.Load() != 2 {
		t.Fatal("same-size replacement reused cached version")
	}
	for range 16 {
		check(bashFile(t))
	}
	check(path)
	if calls.Load() != 19 || len(g.versions) != 16 {
		t.Fatalf("probes=%d slots=%d", calls.Load(), len(g.versions))
	}
}

func fakeBash(run func(*exec.Cmd) (int, error)) *bashGuard {
	return &bashGuard{goos: "darwin", start: func(cmd *exec.Cmd) (bashWait, error) {
		code, err := run(cmd)
		return func() (int, error) { return code, err }, nil
	}}
}

func TestBashCheckPayload(t *testing.T) {
	for _, n := range []int{0, bashArgLimit} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			path := bashFile(t)
			dir := t.TempDir()
			script := "cat <<'END'\n$var \"literal\"\nEND\n#" + strings.Repeat("x", n) + "\n"
			const diagnostic = "  line one\nline two \n"
			calls := 0
			g := fakeBash(func(cmd *exec.Cmd) (int, error) {
				calls++
				if cmd.Path != path || cmd.Dir != dir || !slices.Contains(cmd.Env, "KEEP=1") || slices.ContainsFunc(cmd.Env, func(kv string) bool { return strings.HasPrefix(kv, "BASH_ENV=") }) {
					t.Fatalf("wrong check environment: %s %s %v", cmd.Path, cmd.Dir, cmd.Env)
				}
				if calls == 1 {
					if !slices.Equal(cmd.Args, []string{path, "--version"}) || cmd.Stdin != nil {
						t.Fatal("version probe arguments or input")
					}
					fmt.Fprintln(cmd.Stdout, "GNU bash, version 3.2.57(1)-release")
					return 0, nil
				}
				want := []string{path, "--noprofile", "--norc", "-n"}
				if n == 0 {
					want = append(want, "-c", script)
					if cmd.Stdin != nil {
						t.Fatal("unexpected stdin")
					}
				} else {
					if cmd.Stdin == nil {
						t.Fatal("missing fallback input")
					}
					got, err := io.ReadAll(cmd.Stdin)
					if err != nil || string(got) != script {
						t.Fatalf("fallback input bytes=%d, %v", len(got), err)
					}
				}
				if !slices.Equal(cmd.Args, want) {
					t.Fatal("changed syntax-check argv")
				}
				io.WriteString(cmd.Stderr, diagnostic)
				return 7, errors.New("exit status 7")
			})
			err := g.check(context.Background(), []string{path, "-c", script}, dir, []string{"BASH_ENV=bad", "KEEP=1", "BASH_ENV=worse"}, nil)
			if calls != 2 || err == nil || err.Error() != "bash -n failed (exit 7): "+diagnostic {
				t.Fatalf("calls=%d err=%q", calls, err)
			}
		})
	}
}

func TestBashCheckBypass(t *testing.T) {
	path := bashFile(t)
	for _, major := range []int{3, 4, 5} {
		probes := 0
		g := fakeBash(func(cmd *exec.Cmd) (int, error) {
			if cmd.Args[1] != "--version" {
				t.Fatal("unexpected syntax check")
			}
			probes++
			fmt.Fprintf(cmd.Stdout, "GNU bash, version %d.2.0", major)
			return 0, nil
		})
		for _, bin := range []string{"sh", "/bin/sh", "zsh", "bash-other"} {
			if g.applies([]string{bin, "-c", "true"}) {
				t.Fatalf("checked %s", bin)
			}
		}
		for _, platform := range []string{"linux", "windows"} {
			g.goos = platform
			if g.applies([]string{path, "-c", "true"}) {
				t.Fatalf("checked %s", g.goos)
			}
		}
		g.goos = "darwin"
		for range 2 {
			script := "fi"
			if major == 3 {
				script = "shopt -s extglob\necho @(a|b)"
			}
			if err := g.check(context.Background(), []string{path, "-c", script}, t.TempDir(), nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		if probes != 1 {
			t.Fatalf("probes=%d", probes)
		}
	}
}

func TestBashProbeRetry(t *testing.T) {
	path := bashFile(t)
	calls := 0
	g := fakeBash(func(cmd *exec.Cmd) (int, error) {
		calls++
		switch calls {
		case 1:
			return 9, errors.New("exit status 9")
		case 2:
			return 0, nil
		case 3:
			return -1, context.DeadlineExceeded
		}
		fmt.Fprint(cmd.Stdout, "GNU bash, version 5.2.37")
		return 0, nil
	})
	for i, want := range []string{"exit 9", "unrecognized", "deadline exceeded", ""} {
		err := g.check(context.Background(), []string{path, "-c", "true"}, t.TempDir(), nil, nil)
		if calls != i+1 || want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Fatalf("probe %d = %v (%d starts)", i, err, calls)
		}
	}
}

func TestBashTimeoutAndSignal(t *testing.T) {
	for _, timeout := range []bool{true, false} {
		ctx := context.Background()
		var cancel context.CancelFunc
		if timeout {
			ctx, cancel = wstestutil.ShortTimeoutContext(t, time.Millisecond)
			defer cancel()
		}
		g := fakeBash(func(cmd *exec.Cmd) (int, error) {
			if timeout {
				<-ctx.Done()
			}
			return -1, errors.New("signal: terminated")
		})
		script := "true"
		_, err := g.run(ctx, nil, bashFile(t), t.TempDir(), nil, &script)
		if err == nil || strings.Contains(err.Error(), "exit") || timeout && !errors.Is(err, context.DeadlineExceeded) || !timeout && !strings.Contains(err.Error(), "signal: terminated") {
			t.Fatalf("timeout=%v err=%v", timeout, err)
		}
	}
}
