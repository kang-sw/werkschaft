package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

const remoteTelemetryRequestTimeout = 2 * time.Second

type remoteTelemetrySender func(context.Context, wsdashboard.LockTelemetryBody) error

type lockRemoteTelemetryForwarder struct {
	frames chan wslockremote.TelemetryFrame
	done   chan struct{}
	cancel context.CancelFunc
}

func newLockRemoteTelemetryForwarder(profile string, rts ...*lockRuntime) *lockRemoteTelemetryForwarder {
	return newLockRemoteTelemetrySender(profile, func(ctx context.Context) remoteTelemetrySender {
		// Discover once, just as newLockWakes does, without starting a daemon.
		dir, err := wsdashboard.Dir(selectLockRuntime(rts...).cacheHome())
		if err != nil {
			return nil
		}
		ep, err := wsdashboard.ReadEndpoint(dir)
		if err != nil {
			return nil
		}
		transport := &http.Transport{Proxy: nil}
		go func() { <-ctx.Done(); transport.CloseIdleConnections() }()
		client := &http.Client{Transport: transport, Timeout: remoteTelemetryRequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		return func(ctx context.Context, body wsdashboard.LockTelemetryBody) error {
			return wsdashboard.SendLockTelemetry(ctx, client, ep, body)
		}
	})
}

func newLockRemoteTelemetrySender(profile string, factory func(context.Context) remoteTelemetrySender) *lockRemoteTelemetryForwarder {
	ctx, cancel := context.WithCancel(context.Background())
	f := &lockRemoteTelemetryForwarder{frames: make(chan wslockremote.TelemetryFrame, 1), done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(f.done)
		defer cancel()
		send := factory(ctx)
		if send == nil {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case frame := <-f.frames:
				if ctx.Err() != nil {
					return
				}
				bounded, done := context.WithTimeout(ctx, remoteTelemetryRequestTimeout)
				err := send(bounded, wsdashboard.LockTelemetryBody{Profile: profile, Frame: frame})
				done()
				if errors.Is(err, wsdashboard.ErrLockTelemetryUnsupported) {
					return
				}
			}
		}
	}()
	return f
}

func (f *lockRemoteTelemetryForwarder) offer(frame *wslockremote.TelemetryFrame) {
	if frame == nil {
		return
	}
	select {
	case <-f.done:
		return
	default:
	}
	// One in-flight request and one pending frame; control never waits on HTTP.
	select {
	case f.frames <- *frame:
	default:
	}
}

func (f *lockRemoteTelemetryForwarder) close() {
	f.cancel()
	<-f.done // Cancels an in-flight HTTP request; each request also has a 2s cap.
}
