package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os/signal"
	"runtime"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

const remoteTelemetryInterval = 1500 * time.Millisecond

func lockRemoteTelemetryMain(argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return lockRemoteTelemetryWithClock(argv, stdin, stdout, stderr, nil)
}

// The injected clock drives both sampling and the transport watchdog.
func lockRemoteTelemetryWithClock(argv []string, stdin io.Reader, stdout, stderr io.Writer, clock wslockremote.Clock) int {
	fs := flag.NewFlagSet("lock-remote-telemetry", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var nonceText, root string
	var interval time.Duration
	fs.StringVar(&nonceText, "nonce", "", "session nonce")
	fs.DurationVar(&interval, "interval", remoteTelemetryInterval, "sampling interval (1s to 10s)")
	fs.StringVar(&root, "lock-root", "", "")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	nonce, err := wslockremote.ParseNonce(nonceText)
	if err != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "invalid remote telemetry arguments")
		return 2
	}
	interval = max(time.Second, min(10*time.Second, interval))
	ctx, stop := signal.NotifyContext(context.Background(), lockStopSignals()...)
	defer stop()
	c := wslockremote.NewConn(stdin, stdout, nonce, wslockremote.ConnOptions{Keepalive: 60 * time.Second, Clock: clock})
	if err = c.Start(ctx); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer c.Close()
	if err = c.SendControl(wslockremote.Control{Type: wslockremote.ControlHello,
		Version: wslockremote.ProtocolVersion, Release: version, OS: runtime.GOOS, Arch: runtime.GOARCH,
		Features: []string{wslockremote.FeatureTelemetry}}); err != nil {
		return 0 // A disconnected viewer is a normal shutdown.
	}
	if root == "" {
		root, err = wslock.Root()
		if err != nil {
			remoteError(c, "lock", err)
			return 1
		}
	}
	collector := newRemoteTelemetryCollector(root)
	defer collector.Close()
	var ticker wslockremote.Ticker
	if clock == nil {
		ticker = remoteTelemetryTicker{time.NewTicker(interval)}
	} else {
		ticker = clock.NewTicker(interval)
	}
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return 0
		case <-c.Done():
			return 0
		case m, ok := <-c.Controls():
			if !ok || m.Type == wslockremote.ControlCancel {
				return 0
			}
		case now := <-ticker.C():
			frame := collector.Frame(ctx, now, true)
			if err := c.SendControl(wslockremote.Control{Type: wslockremote.ControlTelemetry, Telemetry: &frame}); err != nil {
				return 0
			}
		}
	}
}
