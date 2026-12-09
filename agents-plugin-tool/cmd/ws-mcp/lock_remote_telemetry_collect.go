package main

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

type remoteTelemetryCollectorOptions struct {
	// Attempt scopes collection to that ID in Lane (already normalized by the worker).
	Lane, Attempt string
	ReadUsageOf   func([]*wslock.Lock, string) []wslock.UsageReading
	OS            string
	Sampler       wsostelemetry.Sampler
	ReadUsage     func([]*wslock.Lock) []wslock.UsageReading
}

// One owner samples a collector. Host handles and lane observers stay open
// between ticks. Full-host frames discover lanes once per frame; scoped
// worker frames observe only their own lane and account only their attempt.
type remoteTelemetryCollector struct {
	root, os      string
	lane, attempt string
	host          wsostelemetry.Sampler
	lanes         map[string]*wslock.Lock
	deltas        *wsostelemetry.SlotDeltas
	readUsage     func([]*wslock.Lock) []wslock.UsageReading
	readUsageOf   func([]*wslock.Lock, string) []wslock.UsageReading
}

func newRemoteTelemetryCollector(root string, options ...remoteTelemetryCollectorOptions) *remoteTelemetryCollector {
	opts := remoteTelemetryCollectorOptions{}
	if len(options) > 0 {
		opts = options[0]
	}
	if opts.OS == "" {
		opts.OS = runtime.GOOS
	}
	if opts.Sampler == nil {
		opts.Sampler = wsostelemetry.NewHostSampler()
	}
	if opts.ReadUsage == nil {
		opts.ReadUsage = wslock.ReadUsage
	}
	if opts.ReadUsageOf == nil {
		opts.ReadUsageOf = wslock.ReadUsageOf
	}
	return &remoteTelemetryCollector{lane: opts.Lane, attempt: opts.Attempt, readUsageOf: opts.ReadUsageOf, root: root, os: opts.OS, host: opts.Sampler,
		lanes: make(map[string]*wslock.Lock), deltas: wsostelemetry.NewSlotDeltas(), readUsage: opts.ReadUsage}
}

func (c *remoteTelemetryCollector) Frame(ctx context.Context, now time.Time, includeLanes bool) wslockremote.TelemetryFrame {
	h := c.host.Sample(now, true)
	f := wslockremote.TelemetryFrame{SampledAt: now.UnixMilli(), OS: c.os, Host: wslockremote.TelemetryHost{
		Status: h.Status, CPUPct: h.CPUPct, MemUsedBytes: h.MemUsedBytes, MemTotalBytes: h.MemTotalBytes, MemPct: h.MemPct,
		DiskReadBps: h.DiskReadBps, DiskWriteBps: h.DiskWriteBps, DiskUnavailableReason: h.DiskUnavailableReason}}
	snapshots := make(map[string]wslock.Snapshot)
	current := make(map[string]struct{})
	var observers []*wslock.Lock
	names := []string{c.lane}
	var err error
	if c.attempt == "" {
		names, err = wslock.ListLanes(c.root)
	}
	if err == nil {
		seen := make(map[string]bool, len(names))
		for _, name := range names {
			seen[name] = true
			l := c.lanes[name]
			if l == nil {
				dir, e := wslock.LaneDir(c.root, name)
				if e != nil {
					continue
				}
				// New creates its directory: never open an already absent lane.
				if info, e := os.Stat(dir); e != nil || !info.IsDir() {
					continue
				}
				l, e = wslock.New(dir, wslock.Options{})
				if e != nil {
					continue
				}
				c.lanes[name] = l
			}
			snap, e := l.Snapshot(ctx)
			if e != nil {
				continue
			}
			snapshots[name] = snap
			observers = append(observers, l)
			for _, a := range snap.Attempts {
				// wslock publishes held, including the sync/fetch lease windows.
				if c.attempt != "" && a.ID != c.attempt {
					continue
				}
				if a.Phase != "held" && a.Phase != "running" {
					continue
				}
				f.Slots = append(f.Slots, wslockremote.TelemetrySlot{Lane: name, Attempt: a.ID, Slot: a.Slot,
					Slots: append([]int(nil), a.Slots...), Capacity: max(1, a.Capacity)})
			}
		}
		for name, l := range c.lanes {
			if !seen[name] {
				_ = l.Close()
				delete(c.lanes, name)
			}
		}
	}
	usage := make(map[string]wslock.UsageReading)
	if c.os == "linux" && len(f.Slots) > 0 {
		var readings []wslock.UsageReading
		if c.attempt == "" {
			readings = c.readUsage(observers)
		} else {
			readings = c.readUsageOf(observers, c.attempt)
		}
		for _, r := range readings {
			usage[r.Attempt] = r
		}
	}
	for i := range f.Slots {
		s := &f.Slots[i]
		if c.os != "linux" {
			s.UnavailableReason = wslockremote.SlotUnsupportedRemoteOS
			continue
		}
		r, ok := usage[s.Attempt]
		if !ok {
			s.UnavailableReason = wslock.UsageNoHandle
			continue
		}
		s.MemBytes, s.Procs, s.Breakaway, s.UnavailableReason = r.MemBytes, r.Procs, r.Breakaway, r.Unavailable
		if r.Unavailable == "" {
			current[s.Attempt] = struct{}{}
			s.CPUPct, s.IOReadBps, s.IOWriteBps = c.deltas.Rates(s.Attempt, now, r.CPU, r.ReadBytes, r.WriteBytes)
		}
	}
	c.deltas.Retain(current)
	if includeLanes && c.attempt == "" {
		f.Lanes, _ = json.Marshal(snapshots)
	}
	return f
}

func (c *remoteTelemetryCollector) Close() {
	for name, l := range c.lanes {
		_ = l.Close()
		delete(c.lanes, name)
	}
	c.deltas.Reset()
	_ = c.host.Close()
}
