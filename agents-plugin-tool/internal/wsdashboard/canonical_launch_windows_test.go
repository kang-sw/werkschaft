package wsdashboard

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func canonicalProcessPath(pid int) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, 32768)
	n := uint32(len(b))
	if err := windows.QueryFullProcessImageName(h, 0, &b[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(b[:n]), nil
}

func TestCanonicalDaemonAndBothHolderImages(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 3*time.Minute))
	defer cancel()
	root := t.TempDir()
	// Build a real entrypoint: test-helper images do not exercise main's early
	// identity check or holder bootstrap/service selection.
	source := filepath.Join(root, "source.exe")
	build := exec.CommandContext(ctx, "go", "build", "-o", source, "./cmd/ws-mcp")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, key := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "WS_CONFIG_HOME", "WS_CACHE_HOME"} {
		t.Setenv(key, root)
	}
	t.Setenv("WS_MCP_NAMESPACE", "")
	// Never spawn the real topmost startup-splash window under go test. A
	// literal keeps wsdashboard independent of internal/wssplash.
	t.Setenv("WS_MCP_DAEMON_NO_SPLASH", "1")
	dir, err := Dir("")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	candidate, err := LaunchCandidate(source, dir)
	if err != nil {
		t.Fatal(err)
	}
	sum := ExecutableContentHash(candidate)
	cmd, err := startLaunchDetached(ctx, candidate, []string{"dashboard", "--port", "0"}, dir, nil, nil, detachCold)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		cmd.Process.Kill()
		select {
		case <-done:
		case <-ctx.Done():
		}
	})
	var ep Endpoint
	wstestutil.Wait(t, "isolated daemon endpoint", func() (bool, string) { var err error; ep, err = ReadEndpoint(dir); return err == nil, fmt.Sprint(err) })
	canonical := filepath.Join(dir, stagedBinDir, canonicalDaemonName)
	image, err := canonicalProcessPath(ep.PID)
	if err != nil || !wsexecidentity.MatchesPath(image, canonical) {
		t.Fatalf("daemon image=%s err=%v", image, err)
	}
	info, err := Health(ctx, &http.Client{Timeout: DefaultHealthTimeout}, ep)
	if err != nil || info.ContentHash != sum {
		t.Fatalf("daemon hash=%s err=%v", info.ContentHash, err)
	}
	for _, kind := range []string{"core", "pty"} {
		t.Run(kind, func(t *testing.T) {
			client, err := wsholdergo.EnsureHolder(ctx, wsholdergo.EnsureOptions{Kind: kind, CacheDir: dir, Executable: wsholdergo.ExecutableIdentity{Path: canonical, Hash: sum}, PrepareLaunch: func(ctx context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
				path, release, err := PrepareHolderLaunch(ctx, dir, canonical, sum, io.Discard)
				return wsholdergo.ExecutableIdentity{Path: path, Hash: sum}, release, err
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			entries, err := wsholdergo.Discover(ctx, wsholdergo.DiscoveryOptions{Kind: kind, CacheDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, e := range entries {
				if e.Authenticated && e.Record.BinaryHash == sum {
					image, err := canonicalProcessPath(e.Record.PID)
					if err != nil || !wsexecidentity.MatchesPath(image, canonical) {
						t.Fatalf("holder image=%s err=%v", image, err)
					}
					found = true
				}
			}
			zero := int64(0)
			_, shutdownErr := client.Shutdown(ctx, wsholdergo.ShutdownOptions{GraceMS: &zero})
			if shutdownErr != nil {
				t.Error(shutdownErr)
			}
			if !found {
				t.Fatal("no authenticated canonical holder")
			}
		})
	}
	cmd.Process.Kill()
	<-done
}
