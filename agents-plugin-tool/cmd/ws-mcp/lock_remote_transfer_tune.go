package main

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

const remoteTransferTuneRequestTimeout = 2 * time.Second

type remoteTransferTuneSender func(context.Context, wsdashboard.LockTransferTuneBody) (int, error)

type lockRemoteTransferTuner struct {
	mu                  sync.Mutex
	profile             string
	factory             func(context.Context) remoteTransferTuneSender
	send                remoteTransferTuneSender
	initialized, failed bool
	local               wslockremote.TransferTuner
}

func newLockRemoteTransferTuner(profile string, rts ...*lockRuntime) *lockRemoteTransferTuner {
	return newLockRemoteTransferTuneSender(profile, func(context.Context) remoteTransferTuneSender {
		// Discover lazily once; never launch or repair a daemon from a lock call.
		dir, err := wsdashboard.Dir(selectLockRuntime(rts...).cacheHome())
		if err != nil {
			return nil
		}
		ep, err := wsdashboard.ReadEndpoint(dir)
		if err != nil {
			return nil
		}
		client := &http.Client{
			Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
			Timeout:       remoteTransferTuneRequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		return func(ctx context.Context, body wsdashboard.LockTransferTuneBody) (int, error) {
			return wsdashboard.SendLockTransferTune(ctx, client, ep, body)
		}
	})
}

func newLockRemoteTransferTuneSender(profile string, factory func(context.Context) remoteTransferTuneSender) *lockRemoteTransferTuner {
	return &lockRemoteTransferTuner{profile: profile, factory: factory,
		local: wslockremote.NewAdaptiveController(nil, 1).Tuner(profile)}
}

// request runs under mu, serializing discovery, observations and the permanent
// fallback transition even when sync and fetch overlap. Failure never retries
// this daemon during the subprocess lifetime (including an old daemon's 404).
func (t *lockRemoteTransferTuner) request(direction string, sample *wsdashboard.LockTransferSample) (wslockremote.CompressionTier, bool) {
	if t.failed {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteTransferTuneRequestTimeout)
	defer cancel()
	if !t.initialized {
		t.initialized = true
		t.send = t.factory(ctx)
		if t.send == nil {
			t.failed = true
			return 0, false
		}
	}
	tier, err := t.send(ctx, wsdashboard.LockTransferTuneBody{Profile: t.profile, Direction: direction, Sample: sample})
	if err != nil || tier < int(wslockremote.TierOff) || tier > int(wslockremote.TierBetter) {
		t.failed = true
		return 0, false
	}
	return wslockremote.CompressionTier(tier), true
}

func (t *lockRemoteTransferTuner) Tier(direction string) wslockremote.CompressionTier {
	t.mu.Lock()
	defer t.mu.Unlock()
	if tier, ok := t.request(direction, nil); ok {
		return tier
	}
	return t.local.Tier(direction)
}

func (t *lockRemoteTransferTuner) Observe(direction string, stats wslockremote.TransferStats, compressed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Always keep this call's samples so a mid-call daemon loss retains its work.
	t.local.Observe(direction, stats, compressed)
	if stats.WireBytes < wslockremote.QualifyingWireBytes {
		return
	}
	t.request(direction, &wsdashboard.LockTransferSample{TransferStats: stats, Compressed: compressed})
}
