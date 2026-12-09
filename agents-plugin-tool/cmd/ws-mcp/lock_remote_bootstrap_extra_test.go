package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func init() {
	if len(os.Args) < 2 {
		return
	}
	switch os.Args[1] {
	case "bootstrap-output":
		fmt.Fprint(os.Stdout, strings.Repeat("x", 2<<20))
		os.Exit(0)
	case "bootstrap-block":
		if os.WriteFile(os.Args[2], []byte("ready"), 0600) != nil {
			os.Exit(93)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
}
func TestLockBootstrapOutputAndCancellation(t *testing.T) {
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	b, e := lockBootstrapOutput(exec.Command(self, "bootstrap-output"))
	if e == nil || len(b) != 1<<20 {
		t.Fatalf("bytes=%d err=%v", len(b), e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	marker := wstestutil.CanonicalTempDir(t) + "/ready"
	cmd := exec.CommandContext(ctx, self, "bootstrap-block", marker)
	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}
	reaped := make(chan struct{})
	started := false
	t.Cleanup(func() {
		cancel()
		w.Close()
		if started {
			<-reaped
		}
		r.Close()
	})
	cmd.Stdin = r
	done := make(chan error, 1)
	started = true
	go func() {
		defer close(reaped)
		_, e := lockBootstrapOutput(cmd)
		done <- e
	}()
	wstestutil.Wait(t, "child entered", func() (bool, string) { _, e := os.Stat(marker); return e == nil, fmt.Sprint(e) })
	cancel()
	if e := spikeResult(t, "bootstrap child reaped", done); e == nil || cmd.ProcessState == nil {
		t.Fatalf("state=%v err=%v", cmd.ProcessState, e)
	}
}
func TestLockBootstrapStopDuringDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake remote uses sh")
	}
	old := version
	version = "0.55.3"
	defer func() { version = old }()
	f := newControllerFixture(t)
	entered := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()
	t.Setenv("WS_MCP_RELEASE_BASE_URL", server.URL)
	t.Setenv("XDG_CACHE_HOME", wstestutil.CanonicalTempDir(t))
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote}})
	opts := f.opts
	opts.Env = append(opts.Env, "LOCK_BOOTSTRAP_HOME="+wstestutil.CanonicalTempDir(t), "LOCK_BOOTSTRAP_RELEASE="+version)
	a := f.start(t, opts, lockRemoteControllerDeps{})
	wstestutil.WaitSignal(t, "manifest download entered", entered)
	a.stop <- os.Interrupt
	a.wait(t, lockSignalCode(os.Interrupt))
}
func TestLockBootstrapRawProbeOutput(t *testing.T) {
	for _, tc := range []struct{ raw, os, arch string }{
		{"Windows_NT AMD64\r\n'uname' is not recognized as an internal or external command,\r\noperable program or batch file.\r\n", "windows", "amd64"},
		{"%OS% %PROCESSOR_ARCHITECTURE%\nLinux x86_64\n", "linux", "amd64"},
		{"%OS% %PROCESSOR_ARCHITECTURE%\nDarwin arm64\n", "darwin", "arm64"},
	} {
		o, a, e := lockTarget("", tc.raw)
		if e != nil || o != tc.os || a != tc.arch {
			t.Fatalf("%q: %s %s %v", tc.raw, o, a, e)
		}
	}
	// Exercise the exact polyglot command through sh. cmd.exe's corresponding
	// echo/command-separator/exit grammar is represented by the raw fixture above.
	if runtime.GOOS != "windows" {
		b, e := exec.Command("sh", "-c", "echo %OS% %PROCESSOR_ARCHITECTURE% & uname -sm & exit 0").CombinedOutput()
		if e != nil {
			t.Fatal(e)
		}
		if _, _, e = lockTarget("", string(b)); e != nil {
			t.Fatal(e)
		}
	}
}
func TestLockBootstrapBoundedManifest(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, strings.Repeat("x", (1<<20)+1)) }))
	defer s.Close()
	if _, _, e := lockDownload(context.Background(), s.URL, "ws-mcp-linux-amd64"); e == nil || !strings.Contains(e.Error(), "exceeds") {
		t.Fatal(e)
	}
}
func TestLockBootstrapReleaseOverrides(t *testing.T) {
	old := version
	version = "1.2.3"
	defer func() { version = old }()
	t.Setenv("WS_MCP_RELEASE_BASE_URL", "")
	t.Setenv("WS_MCP_RELEASE_REPOSITORY", "fixture/repo")
	t.Setenv("WS_MCP_RELEASE_TAG", "")
	base, e := lockReleaseBase()
	if e != nil {
		t.Fatal(e)
	}
	if base != "https://github.com/fixture/repo/releases/download/v1.2.3" {
		t.Fatal(base)
	}
	t.Setenv("WS_MCP_RELEASE_TAG", "custom")
	base, e = lockReleaseBase()
	if e != nil || !strings.HasSuffix(base, "/custom") {
		t.Fatalf("%s %v", base, e)
	}
	t.Setenv("WS_MCP_RELEASE_BASE_URL", "file:///fixture")
	base, e = lockReleaseBase()
	if e != nil || base != "file:///fixture" {
		t.Fatalf("%s %v", base, e)
	}
}

// A Windows controller must read file:///C:/... release mirrors and its own
// cache paths; url.Path keeps a leading slash before the drive letter.
func TestLockBootstrapFileURLPaths(t *testing.T) {
	for _, c := range []struct{ raw, goos, want string }{
		{"file:///C:/mirror/SHA256SUMS", "windows", `C:\mirror\SHA256SUMS`},
		{"file://server/share/SHA256SUMS", "windows", `\\server\share\SHA256SUMS`},
		{"file:///srv/mirror/SHA256SUMS", "linux", "/srv/mirror/SHA256SUMS"},
	} {
		u, e := url.Parse(c.raw)
		if e != nil {
			t.Fatal(e)
		}
		if got := lockFileURLPath(u, c.goos); got != c.want {
			t.Fatalf("%s on %s: %q, want %q", c.raw, c.goos, got, c.want)
		}
	}
	dir := wstestutil.CanonicalTempDir(t)
	if e := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte("sums"), 0600); e != nil {
		t.Fatal(e)
	}
	base := "file://" + filepath.ToSlash(dir)
	if runtime.GOOS == "windows" {
		base = "file:///" + filepath.ToSlash(dir)
	}
	if b, e := lockFetch(context.Background(), base+"/SHA256SUMS", 16); e != nil || string(b) != "sums" {
		t.Fatalf("%q %v", b, e)
	}
}
