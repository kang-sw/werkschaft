package main

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

type telemetryHostFixture struct {
	samples, closed int
	disk            bool
}

func (h *telemetryHostFixture) Sample(_ time.Time, disk bool) wsostelemetry.HostSample {
	h.samples++
	h.disk = disk
	return wsostelemetry.HostSample{Status: wsostelemetry.StatusOK, CPUPct: 25, MemUsedBytes: 100,
		MemTotalBytes: 400, MemPct: 25, DiskReadBps: 10, DiskWriteBps: 20}
}
func (h *telemetryHostFixture) Close() error { h.closed++; return nil }

func TestRemoteTelemetryCollectorHeldSlots(t *testing.T) {
	f := newTelemetryWorkerFixture(t)
	s := f.run(t, false, "")
	c := newRemoteTelemetryCollector(f.root)
	defer c.Close()
	now := time.Now()
	frame := c.Frame(context.Background(), now, true)
	if frame.SampledAt != now.UnixMilli() || frame.OS != runtime.GOOS || len(frame.Slots) != 1 {
		t.Fatal(frame)
	}
	slot := frame.Slots[0]
	if slot.Attempt != s.Domain || slot.Lane != s.Lane || slot.Slot != 0 || len(slot.Slots) != 1 || slot.Slots[0] != 0 || slot.Capacity != 1 {
		t.Fatal(slot)
	}
	if runtime.GOOS == "linux" && (slot.Procs < 1 || slot.MemBytes == 0 || slot.UnavailableReason != "") {
		t.Fatal(slot)
	}
	var lanes map[string]wslock.Snapshot
	if err := json.Unmarshal(frame.Lanes, &lanes); err != nil || len(lanes[s.Lane].Attempts) != 1 {
		t.Fatalf("lanes=%s %v", frame.Lanes, err)
	}
	observer := c.lanes[s.Lane]
	before := observer.CountFileIO()
	frame = c.Frame(context.Background(), now.Add(5*time.Second), false)
	if frame.Lanes != nil || c.lanes[s.Lane] != observer {
		t.Fatal("observer or optional lanes changed")
	}
	if after := observer.CountFileIO(); after.Opens != before.Opens || after.Reads != before.Reads {
		t.Fatalf("unchanged lane reopened records: before=%+v after=%+v", before, after)
	}
	f.finish(t)
	if frame := c.Frame(context.Background(), now.Add(10*time.Second), true); len(frame.Slots) != 0 {
		t.Fatal(frame)
	}
}

func TestRemoteTelemetryCollectorWindowsSlots(t *testing.T) {
	f := newTelemetryWorkerFixture(t)
	s := f.run(t, false, "")
	host := &telemetryHostFixture{}
	c := newRemoteTelemetryCollector(f.root, remoteTelemetryCollectorOptions{OS: "windows", Sampler: host,
		ReadUsage: func([]*wslock.Lock) []wslock.UsageReading {
			t.Fatal("Windows remote queried per-slot usage")
			return nil
		}})
	frame := c.Frame(context.Background(), time.Now(), true)
	if frame.OS != "windows" || frame.Host.CPUPct != 25 || frame.Host.MemTotalBytes != 400 || frame.Host.DiskWriteBps != 20 || !host.disk {
		t.Fatal(frame)
	}
	if len(frame.Slots) != 1 {
		t.Fatal(frame.Slots)
	}
	slot := frame.Slots[0]
	if slot.Lane != s.Lane || slot.Attempt != s.Domain || slot.UnavailableReason != wslockremote.SlotUnsupportedRemoteOS ||
		slot.CPUPct != 0 || slot.MemBytes != 0 || slot.Procs != 0 || slot.IOReadBps != 0 || slot.IOWriteBps != 0 {
		t.Fatal(slot)
	}
	c.Close()
	if host.closed != 1 || len(c.lanes) != 0 {
		t.Fatal("collector did not close held resources")
	}
	f.finish(t)
}

func TestRemoteTelemetryCollectorDeltas(t *testing.T) {
	f := newTelemetryWorkerFixture(t)
	s := f.run(t, false, "")
	n := 0
	c := newRemoteTelemetryCollector(f.root, remoteTelemetryCollectorOptions{OS: "linux", Sampler: &telemetryHostFixture{},
		ReadUsage: func(locks []*wslock.Lock) []wslock.UsageReading {
			if len(locks) != 1 {
				t.Fatalf("observers=%d", len(locks))
			}
			n++
			return []wslock.UsageReading{{Attempt: s.Domain, CPU: time.Duration(n) * time.Second, ReadBytes: uint64(n * 100), WriteBytes: uint64(n * 200), Procs: 2, MemBytes: 42}}
		}})
	defer c.Close()
	now := time.Now()
	first := c.Frame(context.Background(), now, false).Slots[0]
	second := c.Frame(context.Background(), now.Add(time.Second), false).Slots[0]
	if first.CPUPct != 0 || second.CPUPct != 100 || second.IOReadBps != 100 || second.IOWriteBps != 200 || second.MemBytes != 42 || second.Procs != 2 {
		t.Fatal(first, second)
	}
	f.finish(t)
	c.Frame(context.Background(), now.Add(2*time.Second), false)
	// Removed attempts must lose their counter baseline.
	if cpu, _, _ := c.deltas.Rates(s.Domain, now.Add(3*time.Second), 10*time.Second, 1000, 2000); cpu != 0 {
		t.Fatal(cpu)
	}
}

func TestRemoteTelemetryCollectorLaneDegradation(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	host := &telemetryHostFixture{}
	c := newRemoteTelemetryCollector(root, remoteTelemetryCollectorOptions{Sampler: host})
	defer c.Close()
	frame := c.Frame(context.Background(), time.Now(), true)
	if string(frame.Lanes) != "{}" {
		t.Fatal(string(frame.Lanes))
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("absent lanes created: %v %v", entries, err)
	}
	for _, lane := range []string{"good", "bad"} {
		dir := filepath.Join(root, lane)
		l, err := wslock.New(dir, wslock.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
	controllerPut(t, filepath.Join(root, "bad", "malformed-record"), "bad")
	frame = c.Frame(context.Background(), time.Now(), true)
	var lanes map[string]wslock.Snapshot
	if err := json.Unmarshal(frame.Lanes, &lanes); err != nil || len(lanes) != 1 || lanes["good"].Dir == "" {
		t.Fatalf("%s %v", frame.Lanes, err)
	}
	if len(c.lanes) != 2 {
		t.Fatal("lane observers not retained")
	}
	// Close before removal on Windows, whose held directory handles preclude
	// deleting a lane. Linux also exercises disappearance with an open handle.
	if runtime.GOOS == "windows" {
		_ = c.lanes["good"].Close()
	}
	if err := os.RemoveAll(filepath.Join(root, "good")); err != nil {
		t.Fatal(err)
	}
	c.Frame(context.Background(), time.Now(), false)
	if c.lanes["good"] != nil || host.samples != 3 {
		t.Fatalf("vanished lane=%v samples=%d", c.lanes["good"], host.samples)
	}
}

func TestRemoteTelemetryCollectorOwnAttemptOnly(t *testing.T) {
	f := newTelemetryWorkerFixture(t)
	own := f.run(t, false, "")
	other := newTelemetryWorkerFixture(t, f.root)
	otherStart := other.run(t, false, "", "different")
	if own.Domain == otherStart.Domain {
		t.Fatal("fixture attempts coincide")
	}
	calls := 0
	c := newRemoteTelemetryCollector(f.root, remoteTelemetryCollectorOptions{
		OS: "linux", Sampler: &telemetryHostFixture{}, Lane: own.Lane, Attempt: own.Domain,
		ReadUsage: func([]*wslock.Lock) []wslock.UsageReading {
			t.Fatal("scoped collector used unfiltered accounting")
			return nil
		},
		ReadUsageOf: func(locks []*wslock.Lock, attempt string) []wslock.UsageReading {
			calls++
			if attempt != own.Domain || len(locks) != 1 {
				t.Fatalf("usage target=%q observers=%d", attempt, len(locks))
			}
			return []wslock.UsageReading{{Attempt: attempt, MemBytes: 42}}
		},
	})
	defer c.Close()
	// An unrelated lane must not be discovered, opened, or sampled.
	extra, err := wslock.New(filepath.Join(f.root, "unrelated"), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err = extra.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		frame := c.Frame(context.Background(), time.Unix(1000+int64(i)*5, 0), i == 1)
		if frame.Lanes != nil || len(frame.Slots) != 1 || frame.Slots[0].Attempt != own.Domain || frame.Slots[0].MemBytes != 42 || len(c.lanes) != 1 {
			t.Fatalf("scoped frame=%+v observers=%d", frame, len(c.lanes))
		}
	}
	if calls != 2 {
		t.Fatal("filtered usage calls", calls)
	}
	other.finish(t)
	f.finish(t)
}
