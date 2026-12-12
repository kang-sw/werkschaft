package wsdashboard

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func canonicalContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
	t.Cleanup(cancel)
	return ctx
}

func TestCanonicalImageHelper(t *testing.T) {
	if os.Getenv("WS_CANONICAL_IMAGE_HELPER") == "stall" {
		conn, err := net.Dial("tcp4", os.Args[len(os.Args)-1])
		if err != nil {
			os.Exit(33)
		}
		fmt.Fprintln(conn, os.Getpid())
		io.Copy(io.Discard, conn)
		os.Exit(0)
	}
	if os.Getenv("WS_CANONICAL_IMAGE_HELPER") != "1" {
		return
	}
	if err := wsexecidentity.VerifyEnvironment(os.Stdout); err != nil {
		os.Exit(31)
	}
	if slices.Contains(os.Args, "canonical-preflight-child") {
		os.Stdout.Write([]byte{1})
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	p, _ := os.Executable()
	fmt.Fprintln(os.Stdout, p)
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func TestPublisherLockHelper(t *testing.T) {
	if os.Getenv("WS_PUBLISHER_LOCK_HELPER") == "" {
		return
	}
	release, err := AcquirePublisher(context.Background(), os.Getenv("WS_PUBLISHER_LOCK_HELPER"))
	if err != nil {
		os.Exit(32)
	}
	defer release()
	fmt.Fprintln(os.Stdout, "locked")
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func TestPublisherExclusionCloseAndProcessDeath(t *testing.T) {
	ctx := canonicalContext(t)
	binDir := t.TempDir()
	release, err := AcquirePublisher(ctx, binDir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	p, _ := windows.UTF16PtrFromString(filepath.Join(binDir, publisherLockName))
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err == nil {
		windows.CloseHandle(h)
		t.Fatal("second exclusive handle succeeded")
	}
	if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatal(err)
	}
	acquired := make(chan func(), 1)
	go func() {
		r, e := AcquirePublisher(ctx, binDir)
		if e == nil {
			acquired <- r
		} else {
			acquired <- nil
		}
	}()
	release()
	select {
	case r := <-acquired:
		if r == nil {
			t.Fatal("retry failed")
		}
		r()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	self, _ := os.Executable()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestPublisherLockHelper$")
	cmd.Env = append(os.Environ(), "WS_PUBLISHER_LOCK_HELPER="+binDir)
	input, _ := cmd.StdinPipe()
	defer input.Close()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("ready=%q %v", line, err)
	}
	h, err = windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err == nil {
		windows.CloseHandle(h)
		t.Fatal("process lock not exclusive")
	}
	cmd.Process.Kill()
	cmd.Wait()
	r, err := AcquirePublisher(ctx, binDir)
	if err != nil {
		t.Fatal(err)
	}
	r()
}

func TestCanonicalRenameAsideRunningImageAndCleanup(t *testing.T) {
	ctx := canonicalContext(t)
	dir := t.TempDir()
	self, _ := os.Executable()
	canonical, err := LaunchExecutable(self, dir)
	if err != nil {
		t.Fatal(err)
	}
	sum := ExecutableContentHash(canonical)
	release, err := AcquirePublisher(ctx, filepath.Dir(canonical))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, canonical, "-test.run=^TestCanonicalImageHelper$")
	cmd.Env = append(os.Environ(), "WS_CANONICAL_IMAGE_HELPER=1", wsexecidentity.ExpectedEnvironment+"="+sum)
	input, _ := cmd.StdinPipe()
	defer input.Close()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		release()
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if err := wsexecidentity.Await(ctx, out, sum); err != nil {
		release()
		t.Fatal(err)
	}
	reader := bufio.NewReader(out)
	image, err := reader.ReadString('\n')
	release()
	if err != nil || !wsexecidentity.MatchesPath(strings.TrimSpace(image), canonical) {
		t.Fatalf("image=%q err=%v", image, err)
	}
	replacement := filepath.Join(dir, "new.exe")
	bytesV2, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(replacement, append(bytesV2, []byte("second-build-overlay")...), 0755); err != nil {
		t.Fatal(err)
	}
	staged, sum2, err := stageExecutable(replacement, filepath.Dir(canonical))
	if err != nil {
		t.Fatal(err)
	}
	release, err = AcquirePublisher(ctx, filepath.Dir(canonical))
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	got, err := publishCanonical(staged, sum2, dir, &log)
	release()
	if err != nil || got != canonical {
		t.Fatalf("publish=%s %v", got, err)
	}
	if log.Len() == 0 {
		t.Fatal("running-image aside was not reported")
	}
	if cmd.ProcessState != nil {
		t.Fatal("old image exited during publication")
	}
	var aside string
	entries, _ := os.ReadDir(filepath.Dir(canonical))
	for _, e := range entries {
		if canonicalAsideName(e.Name()) {
			aside = filepath.Join(filepath.Dir(canonical), e.Name())
		}
	}
	if aside == "" {
		t.Fatal("running image aside missing")
	}
	if ExecutableContentHash(aside) != sum || ExecutableContentHash(canonical) != sum2 {
		t.Fatal("image bytes changed")
	}
	input.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	release, err = AcquirePublisher(ctx, filepath.Dir(canonical))
	if err != nil {
		t.Fatal(err)
	}
	cleanupCanonicalAsides(filepath.Dir(canonical), &log)
	release()
	if _, err := os.Stat(aside); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("aside remains after exit: %v", err)
	}
}

func TestCanonicalRenameAsideRollbackAndShortPath(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, canonicalDaemonName)
	temp := filepath.Join(dir, "ws-mcp-dashboard.123.tmp")
	os.WriteFile(dst, []byte("old"), 0755)
	os.WriteFile(temp, []byte("new"), 0755)
	injected := errors.New("publish failed")
	err := renameCanonicalAside(temp, dst, func(a, b string) error {
		if a == temp {
			return injected
		}
		return os.Rename(a, b)
	})
	if !errors.Is(err, injected) || ExecutableContentHash(dst) != ExecutableContentHash(writeCanonicalFixture(t, dir, "old.exe", "old")) {
		t.Fatalf("rollback failed: %v", err)
	}
	ptr, _ := windows.UTF16PtrFromString(dst)
	buffer := make([]uint16, 32768)
	n, err := windows.GetShortPathName(ptr, &buffer[0], uint32(len(buffer)))
	if err != nil {
		t.Fatal(err)
	}
	short := windows.UTF16ToString(buffer[:n])
	if !wsexecidentity.MatchesPath(dst, short) {
		t.Fatalf("short/long path differ: %s %s", dst, short)
	}
}

func writeCanonicalFixture(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCanonicalIdentityWaitCancellationReleasesPublisher(t *testing.T) {
	ctx, cancel := context.WithCancel(canonicalContext(t))
	defer cancel()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("WS_CANONICAL_IMAGE_HELPER", "stall")
	self, _ := os.Executable()
	dir := t.TempDir()
	result := make(chan error, 1)
	go func() {
		_, err := startLaunchDetached(ctx, self, []string{"-test.run=^TestCanonicalImageHelper$", "--", listener.Addr().String()}, dir, nil, nil, detachCold)
		result <- err
	}()
	accepted := make(chan net.Conn, 1)
	go func() { conn, _ := listener.Accept(); accepted <- conn }()
	var conn net.Conn
	select {
	case conn = <-accepted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if conn == nil {
		t.Fatal("no child connection")
	}
	defer conn.Close()
	var pid int
	if _, err := fmt.Fscanln(conn, &pid); err != nil {
		t.Fatal(err)
	}
	// The fixture has reached its deliberate pre-identity stall. Publication
	// must still be excluded, independently of scheduler timing.
	path, _ := windows.UTF16PtrFromString(filepath.Join(dir, stagedBinDir, publisherLockName))
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err == nil {
		windows.CloseHandle(h)
		t.Fatal("publisher released before identity")
	}
	if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled child launch succeeded")
		}
	case <-canonicalContext(t).Done():
		t.Fatal("identity waiter did not return")
	}
	release, err := AcquirePublisher(canonicalContext(t), filepath.Join(dir, stagedBinDir))
	if err != nil {
		t.Fatal(err)
	}
	release()
	if image, err := canonicalProcessPath(pid); err == nil {
		t.Fatalf("specific unverified child survived: %s", image)
	}
}

func TestCanonicalLaunchDigestReads(t *testing.T) {
	for _, prepared := range []bool{false, true} {
		t.Run(fmt.Sprint("prepared=", prepared), func(t *testing.T) {
			dir := t.TempDir()
			// Windows may release the mapped image just after Wait observes exit.
			t.Cleanup(func() {
				wstestutil.Wait(t, "launched image released", func() (bool, string) {
					err := os.RemoveAll(dir)
					return err == nil, fmt.Sprint(err)
				})
			})
			t.Setenv("WS_MCP_DAEMON_JOB_LIFETIME", "1")
			self, _ := os.Executable()
			candidate, err := LaunchCandidate(self, dir)
			if err != nil {
				t.Fatal(err)
			}
			// Establish the existing-twin/canonical baseline before counting launch.
			staged, sum, err := stageExecutable(candidate, filepath.Join(dir, stagedBinDir))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := publishCanonical(staged, sum, dir, nil); err != nil {
				t.Fatal(err)
			}
			if prepared {
				// A prepared upgrade must replace a predecessor's canonical bytes.
				if err := os.WriteFile(filepath.Join(dir, stagedBinDir, canonicalDaemonName), []byte("predecessor"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("WS_CANONICAL_IMAGE_HELPER", "1")
			original := fileSHA256
			candidateReads := 0
			fileSHA256 = func(path string) (string, error) {
				if strings.EqualFold(filepath.Clean(path), filepath.Clean(candidate)) {
					candidateReads++
				}
				return original(path)
			}
			defer func() { fileSHA256 = original }()
			input, admit, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			defer admit.Close()
			ready, output, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer ready.Close()
			defer output.Close()
			var stdout *os.File
			mode := detachCold
			if prepared {
				stdout = output
				mode = detachReplace
			}
			cmd, err := startLaunchDetached(canonicalContext(t), candidate, []string{"-test.run=^TestCanonicalImageHelper$", "--", "canonical-preflight-child"}, dir, input, stdout, mode)
			if err != nil {
				t.Fatal(err)
			}
			admit.Close()
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			if prepared {
				var signal [1]byte
				if _, err := io.ReadFull(ready, signal[:]); err != nil || signal[0] != 1 {
					t.Fatalf("preflight=%v err=%v", signal, err)
				}
			}
			if candidateReads != 1 {
				t.Fatalf("candidate digest reads=%d want 1 (previously 2)", candidateReads)
			}
		})
	}
}
