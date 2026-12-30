package execjob

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsharnessenv"
)

const (
	bashArgLimit      = 128 << 10
	bashProbeTimeout  = 500 * time.Millisecond
	bashSyntaxTimeout = 5 * time.Second
)

type bashGuard struct {
	goos  string
	start func(*exec.Cmd) (bashWait, error)

	mu       sync.Mutex
	versions [16]bashVersion
	next     int
}

type bashVersion struct {
	path    string
	info    os.FileInfo
	major   int
	pending chan struct{}
}

// Reserve a slot per identity so concurrent launches share a successful probe.
// Never hold the cache lock through approval, process start or wait.
func (g *bashGuard) version(ctx context.Context, path string, probe func() (int, error)) (int, error) {
	waitCtx, cancel := context.WithTimeout(ctx, bashProbeTimeout)
	defer cancel()
	for {
		if err := waitCtx.Err(); err != nil {
			return 0, fmt.Errorf("bash --version: %w", err)
		}
		info, err := os.Stat(path)
		if err != nil {
			return 0, fmt.Errorf("bash --version: %w", err)
		}
		g.mu.Lock()
		var slot *bashVersion
		var wait chan struct{}
		for i := range g.versions {
			v := &g.versions[i]
			if v.path == path && os.SameFile(info, v.info) && info.Size() == v.info.Size() && info.ModTime().Equal(v.info.ModTime()) {
				if v.pending == nil {
					major := v.major
					g.mu.Unlock()
					return major, nil
				}
				wait = v.pending
				break
			}
		}
		if wait == nil {
			for range g.versions {
				v := &g.versions[g.next]
				g.next = (g.next + 1) % len(g.versions)
				if v.pending == nil {
					slot = v
					break
				}
				wait = v.pending
			}
		}
		if slot == nil {
			g.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-waitCtx.Done():
				return 0, fmt.Errorf("bash --version: %w", waitCtx.Err())
			}
		}
		*slot = bashVersion{path: path, info: info, pending: make(chan struct{})}
		g.mu.Unlock()

		major, err := probe()
		g.mu.Lock()
		close(slot.pending)
		slot.pending = nil
		slot.major = major
		if err != nil {
			*slot = bashVersion{}
		}
		g.mu.Unlock()
		return major, err
	}
}

func bashMajor(output string) (int, error) {
	text, ok := strings.CutPrefix(output, "GNU bash, version ")
	digits, rest, dot := strings.Cut(text, ".")
	major, err := strconv.Atoi(digits)
	if !ok || !dot || rest == "" || rest[0] < '0' || rest[0] > '9' || err != nil || major < 1 {
		return 0, errors.New("bash --version: unrecognized GNU Bash version")
	}
	return major, nil
}

// Only shell launches produce these two shapes. Read-only policy rewrites
// the script and adds startup flags, so Command is not the payload to check.
func (g *bashGuard) applies(argv []string) bool {
	return g.goos == "darwin" && (len(argv) == 3 || len(argv) == 5 && argv[1] == "--noprofile" && argv[2] == "--norc") &&
		argv[len(argv)-2] == "-c" && filepath.Base(argv[0]) == "bash"
}

// Apple Bash 3.2 can let a successful EXIT trap hide a later parse error
// under set -e. Parsing ahead can still reject scripts enabling extglob
// indirectly (source, eval, BASH_ENV), or invalid text after a top-level exit.
func (g *bashGuard) check(ctx context.Context, argv []string, dir string, env []string, acquire func() (func(), error)) error {
	path, script := argv[0], argv[len(argv)-1]
	if !filepath.IsAbs(path) {
		// Preserve symlink/.. traversal exactly as exec in the job directory.
		path = dir + string(os.PathSeparator) + path
	}
	// A cached modern Bash needs no environment copy.
	clean := sync.OnceValue(func() []string {
		if wsharnessenv.IsWorker(env) {
			env = wsharnessenv.WorkerExec(env)
		}
		out := make([]string, 0, len(env)+1)
		for _, kv := range env {
			if !strings.HasPrefix(kv, "BASH_ENV=") {
				out = append(out, kv)
			}
		}
		return out
	})
	major, err := g.version(ctx, path, func() (int, error) {
		out, err := g.run(ctx, acquire, path, dir, clean(), nil)
		if err != nil {
			return 0, err
		}
		return bashMajor(out)
	})
	if err != nil || major >= 4 || invokesShopt(script) {
		return err
	}

	_, err = g.run(ctx, acquire, path, dir, clean(), &script)
	return err
}

type bashWait func() (int, error)

// Bound output from a PATH wrapper. Refuse overflow rather than returning
// partial diagnostics (which could also cut across a live token).
type bashOutput struct {
	buf      strings.Builder
	overflow bool
}

func (b *bashOutput) Write(p []byte) (int, error) {
	if len(p) > 1<<20-b.buf.Len() {
		b.overflow = true
	}
	if !b.overflow {
		return b.buf.Write(p)
	}
	return len(p), nil
}

// A nil script requests the version. The syntax check gets either a
// closed input or the exact oversized script, never the launch's stdin.
func (g *bashGuard) run(parent context.Context, acquire func() (func(), error), path, dir string, env []string, script *string) (string, error) {
	if err := parent.Err(); err != nil {
		return "", err
	}
	release := func() {}
	if acquire != nil {
		var err error
		release, err = acquire()
		if err != nil {
			return "", err
		}
	}
	timeout, label := bashProbeTimeout, "--version"
	args := []string{label}
	if script == nil {
		env = append(env, "LC_ALL=C")
	} else {
		timeout, label = bashSyntaxTimeout, "-n"
		args = []string{"--noprofile", "--norc", label}
		if len(*script) <= bashArgLimit {
			args = append(args, "-c", *script)
		}
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir, cmd.Env = dir, env
	if script != nil && len(*script) > bashArgLimit {
		cmd.Stdin = strings.NewReader(*script)
	}
	var out, diagnostic bashOutput
	if script == nil {
		cmd.Stdout = &out
	}
	cmd.Stderr = &diagnostic
	wait, err := g.start(cmd)
	release()
	code := -1
	if err == nil {
		code, err = wait()
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		return "", fmt.Errorf("bash %s timed out: %w", label, context.DeadlineExceeded)
	case ctx.Err() != nil:
		return "", fmt.Errorf("bash %s: %w", label, ctx.Err())
	case out.overflow || diagnostic.overflow:
		return "", fmt.Errorf("bash %s: output exceeded 1 MiB", label)
	case code > 0:
		return "", fmt.Errorf("bash %s failed (exit %d): %s", label, code, diagnostic.buf.String())
	case err != nil:
		return "", fmt.Errorf("bash %s: %w", label, err)
	}
	return out.buf.String(), nil
}
