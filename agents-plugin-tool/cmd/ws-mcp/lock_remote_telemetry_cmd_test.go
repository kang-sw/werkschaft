package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Fake SSH supplies the same isolated profile flag as direct test workers.
func telemetryCommandFixtureMain(argv []string) int {
	if mode := os.Getenv("LOCK_TELEMETRY_IDENTITY_FIXTURE"); mode != "" {
		fs := flag.NewFlagSet("fixture", flag.ContinueOnError)
		nonceText := fs.String("nonce", "", "")
		fs.String("interval", "", "")
		fs.String("lock-root", "", "")
		fs.String("profile-file", "", "")
		if fs.Parse(argv) != nil {
			return 2
		}
		nonce, err := wslockremote.ParseNonce(*nonceText)
		if err != nil {
			return 2
		}
		c := wslockremote.NewConn(os.Stdin, os.Stdout, nonce, wslockremote.ConnOptions{})
		if c.Start(context.Background()) != nil {
			return 1
		}
		defer c.Close()
		hello := wslockremote.Control{Type: wslockremote.ControlHello, Version: wslockremote.ProtocolVersion,
			Features: []string{wslockremote.FeatureTelemetry}}
		frame := wslockremote.TelemetryFrame{SampledAt: 7}
		switch mode {
		case "hello":
			hello.QueueID = "fixture-queue"
			hello.DeclaredLanes = map[string]wslockremote.DeclaredLane{"default": {Capacity: 4, BaseCapacity: 2}}
			_ = c.SendControl(hello)
			<-c.Done()
			return 0
		case "empty-queue":
			hello.DeclaredLanes = map[string]wslockremote.DeclaredLane{"default": {Capacity: 4}}
		case "legacy":
			hello.Version = 1
		case "invalid-hello":
			hello.Version = wslockremote.ProtocolVersion + 1
			hello.QueueID = "untrusted-queue"
		case "spoof":
			frame.QueueID = "fixture-queue"
			frame.ProfileFingerprint = "worker-spoof"
		}
		_ = c.SendControl(hello)
		if mode != "invalid-hello" {
			_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlTelemetry, Telemetry: &frame})
		}
		<-c.Done()
		return 0
	}
	if os.Getenv("LOCK_TELEMETRY_OLD") == "1" {
		fmt.Fprintln(os.Stderr, "unknown subcommand: lock-remote-telemetry")
		fmt.Fprint(os.Stderr, string(bytes.Repeat([]byte("old diagnostic "), 100000)))
		return 2
	}
	if os.Getenv("LOCK_TELEMETRY_TEST_TICKS") == "1" {
		return lockRemoteTelemetryWithClock(argv, os.Stdin, os.Stdout, os.Stderr, telemetryCommandClock{})
	}
	return lockRemoteTelemetryMain(argv, os.Stdin, os.Stdout, os.Stderr)
}

type telemetryCommandClock struct{}

func (telemetryCommandClock) Now() time.Time { return time.Unix(1000, 0) }
func (c telemetryCommandClock) NewTicker(d time.Duration) wslockremote.Ticker {
	t := &telemetryTestTicker{ticks: make(chan time.Time, 2), done: make(chan struct{})}
	if d == remoteTelemetryInterval {
		t.ticks <- c.Now().Add(d)
		t.ticks <- c.Now().Add(2 * d)
	}
	return t
}

type telemetryWatchClock struct {
	*telemetryTestClock
	elapsed atomic.Int64
}

func (c *telemetryWatchClock) Now() time.Time {
	return time.Unix(1000, 0).Add(time.Duration(c.elapsed.Load()))
}

type telemetryCommandProcess struct {
	cmd        *exec.Cmd
	c          *wslockremote.Conn
	input      *os.File
	done       chan struct{}
	err        error
	diagnostic bytes.Buffer
}

func startTelemetryCommand(t *testing.T, root string, profiles ...string) *telemetryCommandProcess {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(wstestutil.CanonicalTempDir(t), "missing-profile.json")
	if len(profiles) > 0 {
		profile = profiles[0]
	}
	ctx, cancel := wstestutil.WaitContext(t)
	p := &telemetryCommandProcess{cmd: exec.CommandContext(ctx, self, "lock-remote-telemetry",
		"--nonce", nonce.String(), "--lock-root", root, "--profile-file", profile), done: make(chan struct{})}
	p.cmd.Env = append(os.Environ(), "LOCK_TELEMETRY_TEST_TICKS=1")
	// Own the output pipe so Wait cannot truncate the second telemetry frame.
	inR, inW, err := os.Pipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		cancel()
		_ = inR.Close()
		_ = inW.Close()
		t.Fatal(err)
	}
	p.input = inW
	p.cmd.Stdin, p.cmd.Stdout, p.cmd.Stderr = inR, outW, &p.diagnostic
	if err = p.cmd.Start(); err != nil {
		cancel()
		_ = inR.Close()
		_ = inW.Close()
		_ = outR.Close()
		_ = outW.Close()
		t.Fatal(err)
	}
	_ = inR.Close()
	_ = outW.Close()
	// Single waiter and cleanup registered immediately on successful Start,
	// before the fallible Conn.Start. Wait cannot truncate final frames:
	// Stdout is our own pipe whose read end outR stays open here, so Conn
	// still consumes every buffered frame until EOF.
	go func() { p.err = p.cmd.Wait(); close(p.done) }()
	t.Cleanup(func() {
		cancel()
		if p.c != nil {
			_ = p.c.Close()
		}
		_ = outR.Close()
		_ = p.input.Close()
		wstestutil.WaitSignal(t, "telemetry command reaped", p.done)
	})
	p.c = wslockremote.NewConn(outR, inW, nonce, wslockremote.ConnOptions{})
	if err := p.c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	return p
}

func telemetryCommandControl(t *testing.T, c *wslockremote.Conn) wslockremote.Control {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case m, ok := <-c.Controls():
		if !ok {
			t.Fatalf("telemetry connection ended: %v", c.Err())
		}
		return m
	case <-ctx.Done():
		t.Fatal("waiting for telemetry control")
		return wslockremote.Control{}
	}
}

func TestLockRemoteTelemetryCommandFrames(t *testing.T) {
	holder := newTelemetryWorkerFixture(t)
	start := holder.run(t, false, "")
	p := startTelemetryCommand(t, holder.root)
	hello := telemetryCommandControl(t, p.c)
	if hello.Type != wslockremote.ControlHello || hello.Version != wslockremote.ProtocolVersion ||
		hello.Release != version || hello.OS != runtime.GOOS || hello.Arch != runtime.GOARCH ||
		!wslockremote.HasFeature(hello.Features, wslockremote.FeatureTelemetry) {
		t.Fatal(hello)
	}
	for i := 1; i <= 2; i++ {
		m := telemetryCommandControl(t, p.c)
		if m.Type != wslockremote.ControlTelemetry || m.Telemetry == nil ||
			m.Telemetry.SampledAt != time.Unix(1000, 0).Add(time.Duration(i)*remoteTelemetryInterval).UnixMilli() {
			t.Fatal(m)
		}
		f := m.Telemetry
		var lanes map[string]wslock.Snapshot
		if err := json.Unmarshal(f.Lanes, &lanes); err != nil || len(lanes[start.Lane].Attempts) != 1 {
			t.Fatalf("lanes=%s: %v", f.Lanes, err)
		}
		if len(f.Slots) != 1 || f.Slots[0].Attempt != start.Domain || f.Slots[0].Lane != start.Lane {
			t.Fatal(f.Slots)
		}
		slot := f.Slots[0]
		if runtime.GOOS == "linux" && (slot.Procs < 1 || slot.MemBytes == 0 || slot.UnavailableReason != "") {
			t.Fatal(slot)
		}
		if runtime.GOOS == "windows" && slot.UnavailableReason != wslockremote.SlotUnsupportedRemoteOS {
			t.Fatal(slot)
		}
	}
	if err := p.c.SendControl(wslockremote.Control{Type: wslockremote.ControlCancel}); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "telemetry command cancel exits", p.done)
	if p.err != nil || p.cmd.ProcessState.ExitCode() != 0 {
		t.Fatalf("exit=%v stderr=%s", p.err, p.diagnostic.String())
	}
	holder.finish(t)
}

func TestLockRemoteTelemetryCommandEOF(t *testing.T) {
	p := startTelemetryCommand(t, wstestutil.CanonicalTempDir(t))
	telemetryCommandControl(t, p.c)
	if err := p.input.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "telemetry command EOF exits", p.done)
	if p.err != nil || p.cmd.ProcessState.ExitCode() != 0 {
		t.Fatalf("exit=%v stderr=%s", p.err, p.diagnostic.String())
	}
}

func TestLockRemoteTelemetryCommandIntervalsAndWatchdog(t *testing.T) {
	for _, tc := range []struct {
		arg  string
		want time.Duration
	}{{"", remoteTelemetryInterval}, {"1ms", time.Second}, {"0s", time.Second}, {"-1s", time.Second}, {"20s", 10 * time.Second}} {
		t.Run(tc.arg, func(t *testing.T) {
			nonce, err := wslockremote.NewNonce()
			if err != nil {
				t.Fatal(err)
			}
			inR, inW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			outR, outW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			clock := &telemetryWatchClock{telemetryTestClock: newTelemetryTestClock()}
			var diagnostic bytes.Buffer
			args := []string{"--nonce", nonce.String(), "--lock-root", wstestutil.CanonicalTempDir(t), "--profile-file", filepath.Join(wstestutil.CanonicalTempDir(t), "missing.json")}
			if tc.arg != "" {
				args = append(args, "--interval", tc.arg)
			}
			done := make(chan struct{})
			code := -1
			go func() {
				code = lockRemoteTelemetryWithClock(args, inR, outW, &diagnostic, clock)
				close(done)
			}()
			c := wslockremote.NewConn(outR, inW, nonce, wslockremote.ConnOptions{})
			if err := c.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			// Registered first so it runs after the join cleanup below:
			// close the goroutine's pipe ends once it has been joined.
			t.Cleanup(func() {
				_ = inR.Close()
				_ = outW.Close()
			})
			t.Cleanup(func() {
				_ = c.Close()
				wstestutil.WaitSignal(t, "injected telemetry command joined", done)
			})
			telemetryCommandControl(t, c)
			sampling := clock.ticker(t, tc.want)
			watchdog := clock.ticker(t, 15*time.Second)
			clock.elapsed.Store(int64(60 * time.Second))
			watchdog.ticks <- clock.Now()
			wstestutil.WaitSignal(t, "telemetry watchdog exits", done)
			wstestutil.WaitSignal(t, "telemetry sampler stopped", sampling.done)
			wstestutil.WaitSignal(t, "telemetry watchdog stopped", watchdog.done)
			if code != 0 {
				t.Fatalf("code=%d stderr=%s", code, diagnostic.String())
			}
		})
	}
}

func TestLockRemoteTelemetryCommandArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"--nonce", "bad"}, {"--interval", "bad"}, {"--unexpected"}, {"extra"}} {
		var diagnostic bytes.Buffer
		if code := lockRemoteTelemetryMain(args, bytes.NewReader(nil), &bytes.Buffer{}, &diagnostic); code != 2 {
			t.Fatalf("args=%v code=%d", args, code)
		}
	}
}

func TestLockRemoteTelemetryIdleIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		known      bool
	}{
		{"elastic", "{\"lanes\":{\"default\":{\"max_concurrent\":2,\"elastic\":{\"max_slots\":6}}}}", true},
		{"invalid", "{\"lanes\":{\"default\":{\"max_concurrent\":-2}}}", false},
		{"corrupt", "{", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			profile := filepath.Join(wstestutil.CanonicalTempDir(t), "profile.json")
			controllerPut(t, profile, tc.body)
			p := startTelemetryCommand(t, root, profile)
			hello := telemetryCommandControl(t, p.c)
			if hello.Version != 1 || hello.QueueID != wslock.QueueID(root) || hello.QueueID == "" {
				t.Fatalf("hello=%+v", hello)
			}
			d, ok := hello.DeclaredLanes["default"]
			if !ok || d.CapacityKnown == nil || *d.CapacityKnown != tc.known || hello.CapacityKnown != tc.known {
				t.Fatalf("declarations=%+v known=%v", hello.DeclaredLanes, hello.CapacityKnown)
			}
			if tc.known && (d.Capacity != 6 || d.BaseCapacity != 2) {
				t.Fatal(d)
			}
			frame := telemetryCommandControl(t, p.c).Telemetry
			if frame == nil || frame.QueueID != hello.QueueID || !reflect.DeepEqual(frame.DeclaredLanes, hello.DeclaredLanes) || len(frame.Slots) != 0 || frame.ProfileFingerprint != "" {
				t.Fatalf("idle frame=%+v hello=%+v", frame, hello)
			}
		})
	}
}
func TestLockRemoteTelemetryUnavailableIdentity(t *testing.T) {
	root := filepath.Join(wstestutil.CanonicalTempDir(t), "not-directory")
	controllerPut(t, root, "file")
	p := startTelemetryCommand(t, root)
	hello := telemetryCommandControl(t, p.c)
	frame := telemetryCommandControl(t, p.c).Telemetry
	if hello.QueueID != "" || hello.DeclaredLanes != nil || hello.CapacityKnown ||
		frame == nil || frame.QueueID != "" || frame.DeclaredLanes != nil || frame.SampledAt == 0 {
		t.Fatalf("optional identity disabled sampling: hello=%+v frame=%+v", hello, frame)
	}
}
