package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func transferTuneSlowSample() wslockremote.TransferStats {
	return wslockremote.TransferStats{WireBytes: wslockremote.QualifyingWireBytes,
		RawBytes: 2 * wslockremote.QualifyingWireBytes, WireIONs: int64(time.Second), StreamNs: int64(time.Second)}
}

func TestRemoteTransferTunerSuccess(t *testing.T) {
	factories := 0
	var bodies []wsdashboard.LockTransferTuneBody
	tuner := newLockRemoteTransferTuneSender("builder", func(ctx context.Context) remoteTransferTuneSender {
		factories++
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("discovery has no deadline")
		}
		return func(ctx context.Context, body wsdashboard.LockTransferTuneBody) (int, error) {
			if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > remoteTransferTuneRequestTimeout {
				t.Fatal("request has no bounded deadline")
			}
			bodies = append(bodies, body)
			return int(wslockremote.TierDefault), nil
		}
	})
	tuner.Observe("upload", wslockremote.TransferStats{WireBytes: wslockremote.QualifyingWireBytes - 1}, true)
	if factories != 0 {
		t.Fatal("tiny sample discovered daemon")
	}
	if tier := tuner.Tier("upload"); tier != wslockremote.TierDefault {
		t.Fatal(tier)
	}
	sample := transferTuneSlowSample()
	tuner.Observe("download", sample, true)
	if factories != 1 || len(bodies) != 2 {
		t.Fatal(factories, bodies)
	}
	if bodies[0].Profile != "builder" || bodies[0].Direction != "upload" || bodies[0].Sample != nil {
		t.Fatal(bodies[0])
	}
	b := bodies[1]
	if b.Profile != "builder" || b.Direction != "download" || b.Sample == nil || b.Sample.TransferStats != sample || !b.Sample.Compressed {
		t.Fatal(b)
	}
}

func TestRemoteTransferTunerStickyFallback(t *testing.T) {
	for _, failure := range []struct {
		name   string
		err    error
		absent bool
		tier   int
	}{
		{name: "discovery", absent: true},
		{name: "unsupported", err: wsdashboard.ErrLockTransferTuneUnsupported},
		{name: "transport", err: errors.New("disconnected")},
		{name: "invalid tier", tier: 4},
	} {
		t.Run(failure.name, func(t *testing.T) {
			factories, sends := 0, 0
			tuner := newLockRemoteTransferTuneSender("builder", func(context.Context) remoteTransferTuneSender {
				factories++
				if failure.absent {
					return nil
				}
				return func(context.Context, wsdashboard.LockTransferTuneBody) (int, error) {
					sends++
					return failure.tier, failure.err
				}
			})
			if tier := tuner.Tier("upload"); tier != wslockremote.TierFastest {
				t.Fatal(tier)
			}
			tuner.Observe("upload", transferTuneSlowSample(), true)
			if tier := tuner.Tier("upload"); tier != wslockremote.TierDefault {
				t.Fatal(tier)
			}
			tuner.Observe("upload", transferTuneSlowSample(), true)
			if tier := tuner.Tier("upload"); tier != wslockremote.TierBetter {
				t.Fatal(tier)
			}
			if tier := tuner.Tier("download"); tier != wslockremote.TierFastest {
				t.Fatal(tier)
			}
			wantSends := 1
			if failure.absent {
				wantSends = 0
			}
			if factories != 1 || sends != wantSends {
				t.Fatalf("factory=%d sends=%d", factories, sends)
			}
		})
	}
}

func TestRemoteTransferTunerMidCallFallback(t *testing.T) {
	sends := 0
	tuner := newLockRemoteTransferTuneSender("builder", func(context.Context) remoteTransferTuneSender {
		return func(context.Context, wsdashboard.LockTransferTuneBody) (int, error) {
			sends++
			if sends > 1 {
				return 0, errors.New("daemon lost")
			}
			return int(wslockremote.TierDefault), nil
		}
	})
	tuner.Observe("upload", transferTuneSlowSample(), true)
	if tier := tuner.Tier("upload"); tier != wslockremote.TierDefault {
		t.Fatalf("lost successful sample: %d", tier)
	}
	tuner.Observe("upload", transferTuneSlowSample(), true)
	if tier := tuner.Tier("upload"); tier != wslockremote.TierBetter {
		t.Fatal(tier)
	}
	if sends != 2 {
		t.Fatal(sends)
	}
}

func TestRemoteTransferTunerFixedLevels(t *testing.T) {
	for compression, tier := range map[string]wslockremote.CompressionTier{
		wslockremote.CompressionOff:     wslockremote.TierOff,
		wslockremote.CompressionFastest: wslockremote.TierFastest,
		wslockremote.CompressionDefault: wslockremote.TierDefault,
		wslockremote.CompressionBetter:  wslockremote.TierBetter,
	} {
		t.Run(compression, func(t *testing.T) {
			daemon := newLockRemoteTransferTuneSender("builder", func(context.Context) remoteTransferTuneSender {
				t.Fatal("fixed compression discovered daemon")
				return nil
			})
			tuner := wslockremote.TunerFor(compression, daemon)
			if got := tuner.Tier("upload"); got != tier {
				t.Fatal(got)
			}
			tuner.Observe("download", transferTuneSlowSample(), true)
			if got := tuner.Tier("download"); got != tier {
				t.Fatal(got)
			}
		})
	}
}

func TestRemoteTransferTunerConcurrent(t *testing.T) {
	factories, sends := 0, 0
	tuner := newLockRemoteTransferTuneSender("builder", func(context.Context) remoteTransferTuneSender {
		factories++
		return func(context.Context, wsdashboard.LockTransferTuneBody) (int, error) {
			sends++
			return int(wslockremote.TierFastest), nil
		}
	})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tuner.Tier("upload")
			tuner.Observe("download", transferTuneSlowSample(), true)
		}()
	}
	wg.Wait()
	if factories != 1 || sends != 16 {
		t.Fatal(factories, sends)
	}
}
