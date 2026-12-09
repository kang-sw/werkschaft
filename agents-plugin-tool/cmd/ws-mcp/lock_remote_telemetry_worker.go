package main

import (
	"context"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

const remoteWorkerTelemetryInterval = 5 * time.Second

type remoteTelemetryTicker struct{ *time.Ticker }

func (t remoteTelemetryTicker) C() <-chan time.Time { return t.Ticker.C }

func remoteTelemetryRun(s wslockremote.Control) bool {
	return s.Mode == "" || s.Mode == wslockremote.ModeRun
}

// Called only after the running state is sent. The returned stop joins the
// sampler and its last send before any exit trailer can be published.
func startRemoteWorkerTelemetry(ctx context.Context, c *wslockremote.Conn, start wslockremote.Control, root string, clock wslockremote.Clock) func() {
	if !remoteTelemetryRun(start) || !wslockremote.HasFeature(start.Features, wslockremote.FeatureTelemetry) {
		return func() {}
	}
	var ticker wslockremote.Ticker
	if clock == nil {
		ticker = remoteTelemetryTicker{time.NewTicker(remoteWorkerTelemetryInterval)}
	} else {
		ticker = clock.NewTicker(remoteWorkerTelemetryInterval)
	}
	// start was validated before the running hook; wslock uses Domain as its attempt ID.
	lane, _ := wslock.NormalizeLane(start.Lane)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		defer ticker.Stop()
		collector := newRemoteTelemetryCollector(root, remoteTelemetryCollectorOptions{Lane: lane, Attempt: start.Domain})
		defer collector.Close()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-c.Done():
				return
			case now := <-ticker.C():
				// A queued tick must not win over shutdown and start another scan.
				select {
				case <-stop:
					return
				case <-ctx.Done():
					return
				default:
				}
				frame := collector.Frame(ctx, now, false)
				// Conn.send serializes all frames with writeMu, including controls.
				if c.SendControl(wslockremote.Control{Type: wslockremote.ControlTelemetry, Telemetry: &frame}) != nil {
					return
				}
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(stop) }); <-done }
}
