package execjob

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func requireCwdDiagnostic(t *testing.T, err error, root, cwd string) {
	t.Helper()
	if err == nil {
		t.Fatal("external cwd accepted")
	}
	msg := err.Error()
	for _, want := range []string{
		"session root: " + root,
		"cwd: " + cwd,
		"worktree: " + cwd,
		"agent.grant extra_paths",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("diagnostic %q missing %q", msg, want)
		}
	}
	if n := strings.Count(msg, "agent.grant"); n != 1 {
		t.Errorf("agent.grant hint appears %d times in %q", n, msg)
	}
}

// TestCwdRefusalWorkingDirRootsGrantsAndLegacy pins the grant-aware
// resolver diagnostic and the unchanged legacy single-root error.
func TestCwdRefusalWorkingDirRootsGrantsAndLegacy(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	extra := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)

	_, err := ResolveWorkingDirRoots(root, []string{extra}, outside)
	requireCwdDiagnostic(t, err, root, outside)
	if prefix := fmt.Sprintf("working_dir %q must resolve inside ws worktree root %q", outside, root); !strings.HasPrefix(err.Error(), prefix) {
		t.Errorf("grant-aware diagnostic lost the legacy prefix: %q", err)
	}

	_, legacyErr := ResolveWorkingDir(root, outside)
	wantLegacy := fmt.Sprintf("working_dir %q must resolve inside ws worktree root %q", outside, root)
	if legacyErr == nil || legacyErr.Error() != wantLegacy {
		t.Fatalf("legacy ResolveWorkingDir error = %v, want %q", legacyErr, wantLegacy)
	}
	_, zeroErr := ResolveWorkingDirRoots(root, nil, outside)
	if zeroErr == nil || zeroErr.Error() != wantLegacy {
		t.Fatalf("zero-reach ResolveWorkingDirRoots error = %v, want the legacy %q", zeroErr, wantLegacy)
	}
}

// TestCwdRefusalShellAndReadOnlyHintsOnce covers writable shell and both
// read-only launch builders, with and without grant roots: the dual-base
// diagnostic appears and the agent.grant hint appears exactly once.
func TestCwdRefusalShellAndReadOnlyHintsOnce(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	extra := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)

	builders := map[string]func(Reach) (HostedLaunch, error){
		"writable shell": func(reach Reach) (HostedLaunch, error) {
			return ShellLaunchReach("w", "exec.shell", root, outside, "echo hi", os.Environ(), nil, reach)
		},
		"readonly shell": func(reach Reach) (HostedLaunch, error) {
			return ReadOnlyShellLaunchReach("w", "exec.shell", root, outside, "git status", os.Environ(), nil, reach)
		},
		"readonly argv": func(reach Reach) (HostedLaunch, error) {
			return ReadOnlyArgvLaunchReach("w", "exec.run", root, outside, []string{"git", "status"}, os.Environ(), nil, reach)
		},
	}
	for name, build := range builders {
		for _, reach := range []Reach{{}, {Roots: []string{extra}}} {
			if _, err := build(reach); err != nil {
				requireCwdDiagnostic(t, err, root, outside)
			} else {
				t.Errorf("%s with roots %v accepted an ungranted external cwd", name, reach.Roots)
			}
		}
	}
}

// TestReadOnlyHostedLaunchCwdDiagnostic pins the launch-time read-only
// fence diagnostic (the resolved-cwd check inside Hosted.Launch).
func TestReadOnlyHostedLaunchCwdDiagnostic(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	defer func() { _ = fx.h.Close() }()
	root := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)

	req := HostedLaunch{Owner: "lead", Root: root, Cwd: outside, ReadOnly: true}
	v, err := fx.launch(context.Background(), nil, req)
	var refusal *ErrReadOnlyLaunch
	if !errors.As(err, &refusal) || v.ID != "" {
		t.Fatalf("job %q, error %v, want a read-only refusal before admission", v.ID, err)
	}
	if !strings.Contains(refusal.Reason, "outside the worktree root") {
		t.Fatalf("reason lost its tested substring: %q", refusal.Reason)
	}
	requireCwdDiagnostic(t, err, root, outside)
}

// TestHostedRemoteLockCwdDiagnosticUnchanged pins that the remote-profile
// cwd refusal keeps its own error and gains no local dual-base guidance.
func TestHostedRemoteLockCwdDiagnosticUnchanged(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer func() { _ = fx.h.Close() }()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	root := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)

	_, err := fx.h.Launch(context.Background(), make(chan struct{}), HostedLaunch{
		Owner: "lead", Tool: "exec.locked", Root: root, Cwd: outside,
		Argv: []string{"echo", "hi"}, Lock: &LockSpec{Profile: "builder", Lane: "heavy"},
	})
	if err == nil || !strings.Contains(err.Error(), "remote cwd must be inside session root") {
		t.Fatalf("remote cwd error = %v", err)
	}
	if strings.Contains(err.Error(), "agent.grant") || strings.Contains(err.Error(), "worktree: ") {
		t.Fatalf("remote cwd error gained local guidance: %v", err)
	}
}
