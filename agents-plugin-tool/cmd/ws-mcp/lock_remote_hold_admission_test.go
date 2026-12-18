package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const holdLeaseBudget = 7 * time.Second

// The controller launches SSH as a subprocess. Run the real worker there,
// using a loopback connection to fire just its lease timer from the test.
// No keepalive ticks or additional worker protocol frames are involved.
func init() {
	if os.Getenv("LOCK_CONTROLLER_FAKE_SSH") != "hold-clock" || len(os.Args) < 2 || os.Args[1] != "-T" {
		return
	}
	i := slices.Index(os.Args, "lock-remote-worker")
	if i < 0 {
		os.Exit(80)
	}
	args := append(os.Args[i+1:], "--lock-root", os.Getenv("LOCK_CONTROLLER_ROOT"), "--profile-file", os.Getenv("LOCK_CONTROLLER_PROFILE"))
	clock := newControllerTimerClock(time.Unix(20, 0))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(81)
	}
	go func() {
		for timer := range clock.timerCh {
			if timer.duration != holdLeaseBudget {
				continue
			}
			fmt.Fprintln(os.Stderr, "lease-clock", listener.Addr())
			conn, err := listener.Accept()
			if err != nil {
				return // Worker finished without firing the lease timer.
			}
			_ = conn.Close()
			select {
			case timer.ch <- clock.Now().Add(holdLeaseBudget):
			case <-timer.stoppedCh:
			}
			return
		}
	}()
	code := lockRemoteWorkerWithClock(args, os.Stdin, os.Stdout, os.Stderr, clock, 0)
	_ = listener.Close()
	os.Exit(code)
}

type expiredHoldAdmission struct{ context.Context }

func (expiredHoldAdmission) Err() error { return context.DeadlineExceeded }

func TestLockRemoteHoldAdmission(t *testing.T) {
	for _, tc := range []struct {
		name      string
		committed bool
		lease     time.Duration
		code      int
		outcome   string
	}{
		{"lease-before-commit", false, holdLeaseBudget, 124, wslock.OutcomeTimeout},
		{"lease-after-commit", true, holdLeaseBudget, 124, wslock.OutcomeTimeout},
		{"stop-before-commit", false, 0, 1, wslock.OutcomeStopped},
		{"stop-after-commit", true, 0, 1, wslock.OutcomeStopped},
		{"admission-expiry", false, 0, 3, wslock.OutcomeFail},
		{"admission-expiry-with-lease", false, holdLeaseBudget, 3, wslock.OutcomeFail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Remote.Hold, opts.Remote.TimeoutSet = true, true
			opts.Payload = []string{f.self, "remote-fixture", "tree", "0"}
			marker := filepath.Join(f.work, "payload-ran")
			opts.Env = append(opts.Env, "REMOTE_FIXTURE_FILE="+marker)
			wantControl := wslockremote.ControlCancel
			opts.Timeout = tc.lease
			if tc.lease > 0 {
				opts.Env = remoteEnvOverlay(opts.Env, map[string]string{"LOCK_CONTROLLER_FAKE_SSH": "hold-clock"})
			}
			if tc.outcome == wslock.OutcomeTimeout {
				wantControl = wslockremote.ControlFinish
			}

			watchdog, cancel := wstestutil.WaitContext(t)
			defer cancel()
			entered := make(chan struct{})
			drain := make(chan struct{})
			var parent context.Context
			var budget time.Duration
			opts.admitContext = func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
				parent, budget = ctx, d
				child, stop := context.WithCancel(ctx)
				stall := func() {
					close(entered)
					if tc.outcome != wslock.OutcomeFail {
						select {
						case <-ctx.Done():
						case <-watchdog.Done():
							stop()
						}
					}
					select {
					case <-drain:
					case <-watchdog.Done():
					}
				}
				if tc.committed {
					// opts.admit defers this call between the raw handoff
					// and the controller's PID notification.
					return child, func() {
						stop()
						stall()
					}
				}
				stall()
				if tc.outcome == wslock.OutcomeFail {
					// Expire only the admission child, leaving the parent live.
					stop()
					return expiredHoldAdmission{child}, stop
				}
				return child, stop
			}

			var identity wslock.Identity
			var pid, publications atomic.Int64
			releasing := make(chan struct{})
			allowRelease := make(chan struct{})
			release := sync.OnceFunc(func() { close(allowRelease) })
			defer release()
			var controls []string
			a := f.start(t, opts, lockRemoteControllerDeps{
				LocalStarted: func(id wslock.Identity) { identity = id },
				OnPayloadPID: func(id int) {
					pid.Store(int64(id))
					publications.Add(1)
				},
				SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
					if m.Type == wslockremote.ControlCancel || m.Type == wslockremote.ControlFinish {
						select {
						case <-drain:
						default:
							t.Errorf("sent %s while local admission was still blocked", m.Type)
						}
						controls = append(controls, m.Type)
						if len(controls) == 1 {
							close(releasing)
							select {
							case <-allowRelease:
							case <-watchdog.Done():
							}
						}
					}
					return c.SendControl(m)
				},
			})
			if code, early := wstestutil.WaitSignalOr(t, "local admission stalled", entered, a.result); early {
				t.Fatalf("controller exited before admission: %d, %s", code, a.stderr.String())
			}
			if budget != lockAdmitTimeout || parent.Err() != nil {
				t.Fatalf("admission budget=%v parent=%v", budget, parent.Err())
			}
			var actual, child int
			if tc.committed {
				line := a.out.line(t, "READY ")
				if _, err := fmt.Sscanf(line, "READY %d %d", &actual, &child); err != nil || actual <= 0 || child <= 0 {
					t.Fatal(line, err)
				}
			}
			local, err := wslock.OpenDomain(identity)
			if err != nil {
				t.Fatal(err)
			}
			defer local.Close()
			if local.Probe() != wslock.Alive {
				t.Fatalf("missing live local anchor during admission: %+v", identity)
			}
			var addr string
			if tc.lease > 0 {
				addr = strings.TrimPrefix(a.stderr.line(t, "lease-clock "), "lease-clock ")
			}
			switch tc.outcome {
			case wslock.OutcomeTimeout:
				conn, err := (&net.Dialer{}).DialContext(watchdog, "tcp", addr)
				if err != nil {
					t.Fatal(err)
				}
				_ = conn.Close()
			case wslock.OutcomeStopped:
				a.cancel()
			}
			if tc.outcome != wslock.OutcomeFail {
				wstestutil.WaitSignal(t, "local admission withdrawn before drain", parent.Done())
			}
			if watchdog.Err() != nil || publications.Load() != 0 {
				t.Fatalf("stalled admission: watchdog=%v publications=%d", watchdog.Err(), publications.Load())
			}
			remoteHeld(t, f.root, opts.Lane, opts.Domain)
			close(drain)

			if code, early := wstestutil.WaitSignalOr(t, "release after local join", releasing, a.result); early {
				t.Fatalf("controller exited without release: %d, %s", code, a.stderr.String())
			}
			if empty, err := local.Empty(); err != nil || !empty {
				t.Fatalf("local domain before release: empty=%v err=%v", empty, err)
			}
			remoteHeld(t, f.root, opts.Lane, opts.Domain)
			release()
			a.wait(t, tc.code)
			if got, _, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, tc.code); !ok || got != tc.outcome {
				t.Fatal(a.stderr.String())
			}
			if !slices.Equal(controls, []string{wantControl}) {
				t.Fatalf("release controls=%v want [%s]", controls, wantControl)
			}
			if tc.committed {
				if publications.Load() != 1 || pid.Load() != int64(actual) {
					t.Fatalf("published PID=%d count=%d want %d once", pid.Load(), publications.Load(), actual)
				}
			} else if _, err := os.Stat(marker); !os.IsNotExist(err) || publications.Load() != 0 {
				t.Fatalf("withdrawn admission: marker=%v publications=%d", err, publications.Load())
			}
			if tc.outcome == wslock.OutcomeFail && !strings.Contains(a.stderr.String(), context.DeadlineExceeded.Error()) {
				t.Fatal(a.stderr.String())
			}
			remoteEmpty(t, f.root, opts.Lane, opts.Domain)
		})
	}
}
