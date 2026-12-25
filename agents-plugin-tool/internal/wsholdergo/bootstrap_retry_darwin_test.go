//go:build darwin

package wsholdergo_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// darwinForeignHolder stands in for an unfixed 0.56.2 image: it records
// whether the launcher enabled the identity line, then fails identity proof
// with no output exactly like VerifyBootstrapIdentity does.
const darwinForeignHolder = "#!/bin/sh\nprintf '%%s\\n' \"$WS_HOLDER_GO_IDENTITY_LINE\" >> %q\nexit 1\n"

// clobberDarwinCanonical replays the 0.56.2 publish: temp copy, chmod and an
// os.Rename onto bin/ws-mcp-dashboard that ignores the publisher lock.
func clobberDarwinCanonical(binDir string, image []byte) error {
	tmp, err := os.CreateTemp(binDir, ".ws-mcp-dashboard-0562-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(image); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(binDir, "ws-mcp-dashboard"))
}

func TestDarwinHolderBootstrapRetryRestoresCanonical(t *testing.T) {
	own := wsholdergo.HolderBinaryForTest(t)
	for _, tc := range []struct {
		name string
		// preclobbered: a foreign build already owns canonical before Ensure.
		preclobbered bool
		// raced: attempts whose image is replaced after PrepareHolderLaunch
		// restored canonical but before exec.
		raced    int32
		attempts int32
	}{
		{name: "existing clobber", preclobbered: true, attempts: 1},
		{name: "unlocked rename after prepare", raced: 1, attempts: 2},
		{name: "persistent writer exhausts attempts", raced: 3, attempts: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dashboard, root, logs := t.TempDir(), t.TempDir(), t.TempDir()
			binDir := filepath.Join(dashboard, "bin")
			canonical := filepath.Join(binDir, "ws-mcp-dashboard")
			foreignLog := filepath.Join(logs, "foreign.log")
			foreign := []byte(fmt.Sprintf(darwinForeignHolder, foreignLog))
			if err := os.MkdirAll(binDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.preclobbered {
				if err := clobberDarwinCanonical(binDir, foreign); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() { wsholdergo.CleanupCoreForTest(t, root) })
			var prepared, released atomic.Int32
			hook := func(ctx context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
				n := prepared.Add(1)
				if r := released.Load(); r != n-1 {
					t.Errorf("attempt %d prepared after %d releases", n, r)
				}
				path, release, err := wsdashboard.PrepareHolderLaunch(ctx, dashboard, own.Path, own.Hash, io.Discard)
				if err != nil {
					return wsholdergo.ExecutableIdentity{}, nil, err
				}
				if n <= tc.raced {
					if err := clobberDarwinCanonical(binDir, foreign); err != nil {
						release()
						return wsholdergo.ExecutableIdentity{}, nil, err
					}
				}
				return wsholdergo.ExecutableIdentity{Path: path, Hash: own.Hash}, func() { release(); released.Add(1) }, nil
			}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			c, err := wsholdergo.EnsureCoreHolder(ctx, wsholdergo.EnsureOptions{CacheDir: root, Executable: own, PrepareLaunch: hook})
			if c != nil {
				defer c.Close()
			}
			if p, r := prepared.Load(), released.Load(); p != tc.attempts || r != tc.attempts {
				t.Fatalf("prepared=%d released=%d, want %d each (err=%v)", p, r, tc.attempts, err)
			}
			// Every foreign exec saw the identity line enabled and failed proof.
			b, readErr := os.ReadFile(foreignLog)
			if readErr != nil && !os.IsNotExist(readErr) {
				t.Fatal(readErr)
			}
			if want := strings.Repeat("1\n", int(tc.raced)); string(b) != want {
				t.Fatalf("foreign execs = %q, want %q", b, want)
			}
			lock := flock.New(filepath.Join(binDir, "ws-mcp-dashboard.publish.lock"))
			if ok, err := lock.TryLock(); err != nil || !ok {
				t.Fatalf("publisher lock still held after Ensure: ok=%t err=%v", ok, err)
			}
			lock.Unlock()
			if tc.raced == tc.attempts {
				if err == nil || !strings.Contains(err.Error(), "verify holder child identity") {
					t.Fatalf("exhausted retry error = %v", err)
				}
				if _, statErr := os.Stat(filepath.Join(root, "holders-go", own.Generation()+".json")); !os.IsNotExist(statErr) {
					t.Fatalf("failed launch published a record: %v", statErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.Endpoint().BinaryHash != own.Hash {
				t.Fatalf("holder hash %s, want %s", c.Endpoint().BinaryHash, own.Hash)
			}
			info, err := os.Lstat(canonical)
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0o755 || info.Sys().(*syscall.Stat_t).Nlink != 1 {
				t.Fatalf("canonical mode=%v nlink=%d, want 0755 single-link regular file", info.Mode(), info.Sys().(*syscall.Stat_t).Nlink)
			}
			got, err := wsholdergo.HashExecutable(canonical, nil)
			if err != nil || got.Hash != own.Hash {
				t.Fatalf("canonical hash=%s err=%v, want %s", got.Hash, err, own.Hash)
			}
		})
	}
}
