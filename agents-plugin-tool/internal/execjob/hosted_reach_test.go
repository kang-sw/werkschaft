package execjob

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHostedLaunchRechecksReachAfterRevoke(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uname shell fixture is Unix-only")
	}
	for _, stage := range []string{"approval", "holder"} {
		for _, kind := range []string{"run", "shell", "pipeline", "cwd"} {
			t.Run(stage+"/"+kind, func(t *testing.T) {
				fx := newHostedFixture(t, time.Hour)
				defer fx.h.Close()
				root, err := filepath.EvalSymlinks(fx.exitDir)
				if err != nil {
					t.Fatal(err)
				}
				extra, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				reach := Reach{Roots: []string{extra}, Programs: []string{"uname"}}
				var req HostedLaunch
				switch kind {
				case "run":
					req, err = ReadOnlyArgvLaunchReach("lead", "exec.run", root, root, []string{"uname"}, os.Environ(), nil, reach)
				case "shell":
					req, err = ReadOnlyShellLaunchReach("lead", "exec.shell", root, root, "uname -s", os.Environ(), nil, reach)
				case "pipeline":
					req, err = ReadOnlyShellLaunchReach("lead", "exec.shell", root, root, "echo x | uname", os.Environ(), nil, reach)
				case "cwd":
					req = HostedLaunch{Root: root, Cwd: extra, Argv: []string{"/bin/echo"}, ExtraRoots: reach.Roots}
				}
				if err != nil {
					t.Fatal(err)
				}
				entered, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
				release := sync.OnceFunc(func() { close(resume) })
				defer release()
				barrier := func() { close(entered); <-resume }
				fx.sessions.approve = func(context.Context, string, HostedCall) (bool, error) {
					if stage == "approval" {
						barrier()
					}
					// Explicit approval must not bypass live grant validation.
					return true, nil
				}
				if stage == "holder" {
					fx.holders.beforeLaunch = barrier
				}
				guard := &fx.sessions.authority
				req.CurrentReach = func() Reach {
					if guard.TryLock() {
						guard.Unlock()
						t.Error("reach read outside admission guard")
					}
					return reach
				}
				req.Async = true
				var view HostedView
				var launchErr error
				go func() { defer close(done); view, launchErr = fx.launch(context.Background(), nil, req) }()
				// Cleanup releases the barrier and joins before the fixture closes.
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
				if kind != "cwd" && !strings.Contains(launchErr.Error(), "uname") {
					t.Fatalf("lost original program: %v", launchErr)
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
