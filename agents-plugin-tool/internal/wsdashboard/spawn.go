package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// appendLockWaitIfMissing appends "--lock-wait <wait>" to a copy of args unless
// args already specifies --lock-wait.
func appendLockWaitIfMissing(args []string, wait string) []string {
	out := append([]string(nil), args...)
	for _, a := range out {
		if a == "--lock-wait" || strings.HasPrefix(a, "--lock-wait=") {
			return out
		}
	}
	return append(out, "--lock-wait", wait)
}

// stagedBinDir holds retained, content-addressed daemon executables.
const stagedBinDir = "bin"

// SpawnDetached starts exe with args as a process detached from the caller:
// its own session (POSIX) or its own process group with its own hidden
// console (Windows), stderr in dashboard.stderr.log, and dir as its working
// directory. This cold-start path warns and accepts caller Job lifetime when
// Windows denies full breakaway. Prepared replacements require an explicit
// job-lifetime opt-in; strict Electron starts retain their own retry contract.
// It returns once the process has started and reaps it in the background if
// it exits while the caller lives.
//
// On macOS dashboard starts retain the starter as their OS parent. Other
// non-strict starts first try launchd to escape inherited utility QoS.
func SpawnDetached(exe string, args []string, dir string) error {
	return SpawnDetachedContext(context.Background(), exe, args, dir, false)
}

// SpawnDetachedStrict preserves the Electron breakaway refusal contract.
func SpawnDetachedStrict(exe string, args []string, dir string) error {
	return SpawnDetachedContext(context.Background(), exe, args, dir, true)
}

// SpawnDetachedContext bounds publication and early identity by the starter's
// context. Full daemon readiness remains owned by Ensure.
func SpawnDetachedContext(ctx context.Context, exe string, args []string, dir string, strict bool) error {
	_, err := SpawnDetachedContextWithExit(ctx, exe, args, dir, strict)
	return err
}

// SpawnDetachedContextWithExit is SpawnDetachedContext plus the child's exit
// signal: on a live-cmd launch a single reaper goroutine calls cmd.Wait()
// exactly once and sends its result (nil on exit code 0) on a cap-1 buffered
// channel that is never closed, so a fast exit cannot be lost before the
// caller starts watching and a later exit cannot block the reaper after the
// caller has stopped watching. A launchd launch has no Cmd handle and
// returns (nil, nil); callers fall back to readiness polling.
func SpawnDetachedContextWithExit(ctx context.Context, exe string, args []string, dir string, strict bool) (<-chan error, error) {
	// Cutover eligibility is decided under the child's dashboard.lock.
	// Even an unflagged cold start can census. Keep the starter in the
	// kernel parent chain for both Census and ForceStop. launchd's shell
	// would make it an unrelated, potentially killable ws-mcp instead.
	dashboard := len(args) > 0 && args[0] == "dashboard"
	if !strict && !dashboard && launchdSpawn(exe, args, dir) == nil {
		return nil, nil
	}
	mode := detachCold
	if strict {
		mode = detachStrict
	}
	cmd, err := startLaunchDetached(ctx, exe, args, dir, nil, nil, mode)
	if err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return done, nil
}

// PrepareDetachedSuccessor launches a detached dashboard and waits for its
// pre-lock readiness byte. Closing the admission pipe denies startup when
// the predecessor cannot be drained or the starter exits.
func PrepareDetachedSuccessor(ctx context.Context, exe string, args []string, dir string, strict bool) (func(bool) error, error) {
	input, admit, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	ready, output, err := os.Pipe()
	if err != nil {
		input.Close()
		admit.Close()
		return nil, err
	}
	defer ready.Close()
	args = appendLockWaitIfMissing(args, SuccessorLockWait.String())
	args = append(args, "--desktop-preflight")
	mode := detachReplace
	if strict {
		mode = detachStrict
	}
	cmd, err := startLaunchDetached(ctx, exe, args, dir, input, output, mode)
	input.Close()
	output.Close()
	if err != nil {
		admit.Close()
		return nil, err
	}
	go func() { _ = cmd.Wait() }()
	result := make(chan error, 1)
	go func() {
		var signal [1]byte
		_, err := io.ReadFull(ready, signal[:])
		if err == nil && signal[0] != 1 {
			err = fmt.Errorf("unexpected successor readiness byte %d", signal[0])
		}
		result <- err
	}()
	select {
	case err = <-result:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		admit.Close()
		return nil, fmt.Errorf("wait for successor readiness: %w", err)
	}
	return func(allow bool) error {
		defer admit.Close()
		if allow {
			_, err := admit.Write([]byte{1})
			return err
		}
		return nil
	}, nil
}

// AwaitDesktopPreflight reports completed pre-lock setup before waiting for
// admission to take dashboard.lock.
func AwaitDesktopPreflight(input io.Reader, output io.Writer) bool {
	if _, err := output.Write([]byte{1}); err != nil {
		return false
	}
	var admit [1]byte
	_, err := io.ReadFull(input, admit[:])
	return err == nil && admit[0] == 1
}

// DaemonExecutable returns a retained copy outside the starter's installation.
// Hosted launchers can restart it after that installation disappears. On Windows
// this also avoids locking the starter's versioned plugin directory.
func DaemonExecutable(exe, dir string) (string, error) {
	return StageExecutable(exe, filepath.Join(dir, stagedBinDir))
}

// StageExecutable copies exe into binDir under a content-addressed name,
// reusing an existing copy. Other entries are left alone: one of them is
// the executable the running daemon was started from (it respawns itself
// from that path on a LAN mode change). Old copies are collected in the
// background by the daemon that holds the lock, around an explicit pin set
// (PruneStagedExecutables, cache_gc.go). The launcher stages the same names;
// each failed copy cleans only its own temp file in copyExecutable (and the
// Python launcher's stage_daemon_binary).
func StageExecutable(exe, binDir string) (string, error) {
	target, _, err := stageExecutable(exe, binDir)
	return target, err
}

func stagedExecutableName(exe, sum string) string {
	return "ws-mcp-dashboard-" + sum[:16] + strings.ToLower(filepath.Ext(exe))
}

func stageExecutable(exe, binDir string) (string, string, error) {
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", "", err
	}
	preInfo, preErr := wsstate.Lstat(exe)
	sum, err := fileSHA256(exe)
	if err != nil {
		return "", "", err
	}
	postInfo, postErr := wsstate.Lstat(exe)
	target := filepath.Join(binDir, stagedExecutableName(exe, sum))
	if preErr == nil && postErr == nil &&
		preInfo.Mode().IsRegular() && postInfo.Mode().IsRegular() &&
		os.SameFile(preInfo, postInfo) &&
		preInfo.Size() == postInfo.Size() && preInfo.ModTime().Equal(postInfo.ModTime()) {
		if targetInfo, err := wsstate.Lstat(target); err == nil && targetInfo.Mode().IsRegular() &&
			os.SameFile(postInfo, targetInfo) &&
			postInfo.Size() == targetInfo.Size() && postInfo.ModTime().Equal(targetInfo.ModTime()) {
			return target, sum, nil
		}
	}
	if existing, err := fileSHA256(target); err == nil && existing == sum {
		return target, sum, nil
	}
	if err := copyExecutableVerified(exe, target, sum); err != nil {
		return "", "", err
	}
	return target, sum, nil
}

// ExecutableContentHash is the sha256 of the file at path, the daemon's
// content identity for /health (HealthInfo.ContentHash); "" when the file
// cannot be read.
func ExecutableContentHash(path string) string {
	sum, err := fileSHA256(path)
	if err != nil {
		return ""
	}
	return sum
}

// fileSHA256 is replaceable by serialized launch tests to count full digest reads.
var fileSHA256 = digestFileSHA256

func digestFileSHA256(path string) (string, error) {
	f, err := wsstate.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyExecutable writes src to a temp file beside dst and renames it into
// place, so a concurrent spawner never runs a half-written copy.
func copyExecutable(src, dst string) error {
	return copyExecutableVerified(src, dst, "")
}

// copyExecutableVerified hashes the bytes actually copied, rejecting a changed
// source before publishing it. An empty expected hash supports mutable launch
// twins whose content identity is not supplied by the caller.
func copyExecutableVerified(src, dst, expected string) error {
	name, sum, err := copyExecutableTemp(src, filepath.Dir(dst))
	if err != nil {
		return err
	}
	defer os.Remove(name)
	if expected != "" && sum != expected {
		return fmt.Errorf("running executable %s changed on disk (got sha256 %s, want %s)", src, sum, expected)
	}
	return publishExecutableTemp(name, dst, sum)
}

// copyExecutableTemp returns a closed temporary file and the hash of its bytes.
func copyExecutableTemp(src, dir string) (name, sum string, err error) {
	in, err := wsstate.Open(src)
	if err != nil {
		return "", "", err
	}
	defer in.Close()
	tmp, err := wsstate.CreateTemp(dir, "ws-mcp-dashboard.*.tmp")
	if err != nil {
		return "", "", err
	}
	name = tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(name)
		}
	}()
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(tmp, h), in)
	closeErr := tmp.Close()
	if copyErr != nil {
		return name, "", fmt.Errorf("copy daemon binary: %w", copyErr)
	}
	if closeErr != nil {
		return name, "", closeErr
	}
	return name, hex.EncodeToString(h.Sum(nil)), nil
}

func publishExecutableTemp(name, dst, sum string) error {
	if err := os.Chmod(name, 0o755); err != nil {
		return err
	}
	if err := os.Rename(name, dst); err != nil {
		// A concurrent spawner that renamed the same content first wins.
		if existing, hashErr := fileSHA256(dst); hashErr == nil && existing == sum {
			return nil
		}
		return err
	}
	return nil
}
