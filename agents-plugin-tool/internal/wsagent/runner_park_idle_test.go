package wsagent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep these tests serial: file-operation counters are process-wide.
func parkSweepIdleIO(file, operation string) int64 {
	var total int64
	for site, n := range wsstate.FileIOCounters() {
		if strings.Contains(site, "wslive/"+file+":") && strings.HasSuffix(site, ":"+operation) {
			total += n
		}
	}
	return total
}

func parkSweepIdleRunner(log io.Writer) *Runner {
	// Unfinished startup and no conversations must not gate shared maintenance.
	return &Runner{opts: Options{Log: log}, startupLoaded: make(chan struct{})}
}

func parkSweepIdleAll(r *Runner, tick time.Time) {
	// Each registration required a counted open. This upper bound visits the
	// whole cursor without assuming earlier tests left the global queue empty.
	opens := wsstate.FileIOCounters()["file_io_open_file"]
	for i := int64(0); i <= opens; i++ {
		r.parkSweepTick(tick, wslive.ExpireIdleAppendHandles)
	}
}

func parkSweepIdleObservation(i int) []wslive.ObservedRecord {
	return []wslive.ObservedRecord{{ModelObservation: wslive.ModelObservation{
		ID: fmt.Sprintf("idle-%d", i), Model: "model", Source: "pi.assistant", At: int64(i),
	}}}
}

func TestParkSweepIdleTick(t *testing.T) {
	var log bytes.Buffer
	r := parkSweepIdleRunner(&log)
	tick := time.Unix(1000, 0)
	calls := 0
	failure := errors.New("fixture close failed")
	for i := 0; i < 2; i++ {
		r.parkSweepTick(tick, func(got time.Time) error {
			calls++
			if !got.Equal(tick) {
				t.Errorf("expiry time = %v, want %v", got, tick)
			}
			if calls == 1 {
				return failure
			}
			return nil
		})
		if calls != i+1 {
			t.Fatalf("tick %d called expiry %d times", i, calls)
		}
	}
	if !strings.Contains(log.String(), failure.Error()) || !strings.Contains(log.String(), "idle expiry") {
		t.Fatalf("expiry failure missing from diagnostics: %q", log.String())
	}
}

func TestParkSweepIdleRetainedLogsAndDefaultPin(t *testing.T) {
	dir := t.TempDir()
	before := wsstate.FileIOTotal()
	observed := wslive.NewObservedLog(dir)
	rates := wslive.NewOutputRateLog(dir)
	t.Cleanup(func() { _ = observed.Close(); _ = rates.Close() })
	if delta := wsstate.FileIOTotal() - before; delta != 0 {
		t.Fatalf("lazy MCP-style log construction performed %d file operations", delta)
	}
	ringDir := wslive.RingDir(dir)
	release := wslive.PinRing(ringDir)
	t.Cleanup(func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	})
	appends := []struct {
		file   string
		append func() error
	}{
		{"observed_log.go", func() error { return observed.Append(parkSweepIdleObservation(1)) }},
		{"output_rate.go", func() error { return rates.Append(&wslive.OutputRate{OutputTps: 10, At: 1}) }},
		{"ring_store.go", func() error {
			return wslive.AppendRing(ringDir, []wslive.RingEntry{{Kind: wslive.RingReply, Text: "retained"}})
		}},
	}
	for _, a := range appends {
		if err := a.append(); err != nil {
			t.Fatal(err)
		}
		before := parkSweepIdleIO(a.file, "open_file")
		if err := a.append(); err != nil {
			t.Fatal(err)
		}
		if delta := parkSweepIdleIO(a.file, "open_file") - before; delta != 0 {
			t.Fatalf("%s warm append reopened %d handles", a.file, delta)
		}
	}
	cutoff := time.Now() // Sample after every append's real last-use timestamp.
	var log bytes.Buffer
	r := parkSweepIdleRunner(&log)
	parkSweepIdleAll(r, cutoff.Add(2*time.Minute))
	if log.Len() != 0 {
		t.Fatalf("sweep diagnostics: %s", &log)
	}
	before = wsstate.FileIOTotal()
	if tail, pinned := wslive.ReadPinnedRingTail(ringDir, 10); !pinned || len(tail) != 2 {
		t.Fatalf("expiry lost pinned RAM records: pinned=%t records=%d", pinned, len(tail))
	}
	if delta := wsstate.FileIOTotal() - before; delta != 0 {
		t.Fatalf("pinned tail read performed %d file operations", delta)
	}
	for _, a := range appends {
		before := parkSweepIdleIO(a.file, "open_file")
		if err := a.append(); err != nil {
			t.Fatal(err)
		}
		if delta := parkSweepIdleIO(a.file, "open_file") - before; delta != 1 {
			t.Fatalf("%s append after idle expiry opened %d handles, want 1", a.file, delta)
		}
	}
}

func TestParkSweepIdleSnapshotHeartbeatAndClose(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	w := newLiveWriter(dir, "idle-heartbeat", "pi", func() time.Time { return now }, io.Discard)
	t.Cleanup(w.closeSlot)
	if err := w.observedLog.Append(parkSweepIdleObservation(1)); err != nil {
		t.Fatal(err)
	}
	if err := w.outputRates.Append(&wslive.OutputRate{OutputTps: 10, At: 1}); err != nil {
		t.Fatal(err)
	}
	if !w.writeSnapshot() {
		t.Fatal("initial snapshot was not written")
	}
	cutoff := time.Now()
	tick := cutoff.Add(2 * time.Minute)
	now = cutoff.Add(time.Minute)
	_ = w.st.Snapshot(now.UnixMilli())
	if !w.heartbeatSnapshot() {
		t.Fatal("heartbeat snapshot was not written")
	}
	if w.pendingOutputRate != nil || w.streamPending {
		t.Fatal("heartbeat fixture has pending writes")
	}
	parkSweepIdleAll(parkSweepIdleRunner(io.Discard), tick)
	// If heartbeat or snapshot refreshed last-use, closeSlot would close a
	// still-held handle here. Neither call may close an expired handle again.
	for i := 0; i < 2; i++ {
		observedBefore := parkSweepIdleIO("observed_log.go", "close")
		rateBefore := parkSweepIdleIO("output_rate.go", "close")
		w.closeSlot()
		if delta := parkSweepIdleIO("observed_log.go", "close") - observedBefore; delta != 0 {
			t.Fatalf("closeSlot %d closed %d observed handles after expiry", i, delta)
		}
		if delta := parkSweepIdleIO("output_rate.go", "close") - rateBefore; delta != 0 {
			t.Fatalf("closeSlot %d closed %d rate handles after expiry", i, delta)
		}
	}
}

func TestParkSweepIdleConcurrentAppendAndClose(t *testing.T) {
	dir := t.TempDir()
	w := newLiveWriter(dir, "idle-concurrent", "pi", time.Now, io.Discard)
	t.Cleanup(w.closeSlot)
	if err := w.observedLog.Append(parkSweepIdleObservation(1)); err != nil {
		t.Fatal(err)
	}
	if err := w.outputRates.Append(&wslive.OutputRate{OutputTps: 10, At: 1}); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Now()
	tick := cutoff.Add(time.Hour)
	r := parkSweepIdleRunner(io.Discard)
	start, ready, done := make(chan struct{}), make(chan struct{}, 4), make(chan struct{})
	errs := make(chan error, 4)
	var wg sync.WaitGroup
	jobs := []func() error{
		func() error {
			for i := 2; i <= 64; i++ {
				if err := w.observedLog.Append(parkSweepIdleObservation(i)); err != nil {
					return err
				}
			}
			return nil
		},
		func() error {
			for i := 2; i <= 64; i++ {
				if err := w.outputRates.Append(&wslive.OutputRate{OutputTps: 10, At: int64(i)}); err != nil {
					return err
				}
			}
			return nil
		},
		func() error {
			for i := 0; i < 64; i++ {
				r.parkSweepTick(tick, wslive.ExpireIdleAppendHandles)
			}
			return nil
		},
		func() error {
			for i := 0; i < 64; i++ {
				if err := wslive.ExpireIdleAppendHandles(tick); err != nil {
					return err
				}
			}
			return nil
		},
	}
	var release sync.Once
	t.Cleanup(func() {
		release.Do(func() { close(start) })
		wstestutil.WaitSignal(t, "idle append/sweep workers joined", done)
	})
	for _, job := range jobs {
		wg.Add(1)
		go func(job func() error) {
			defer wg.Done()
			ready <- struct{}{}
			<-start
			if err := job(); err != nil {
				errs <- err
			}
		}(job)
	}
	go func() { wg.Wait(); close(done) }()
	for range jobs {
		wstestutil.WaitSignal(t, "idle append/sweep worker ready", ready)
	}
	release.Do(func() { close(start) })
	// Only synchronized handles are used by workers. The conversation-owned
	// liveWriter snapshot/reducer methods are never invoked concurrently.
	w.closeSlot()
	wstestutil.WaitSignal(t, "idle append/sweep workers finished", done)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	w.closeSlot()
	records, complete, err := wslive.ReadObservedFold(dir)
	if err != nil || !complete || len(records) != 64 {
		t.Fatalf("concurrent observed fold: records=%d complete=%t err=%v", len(records), complete, err)
	}
	rate, err := wslive.ReadOutputRate(dir)
	if err != nil || rate == nil || rate.At != 64 {
		t.Fatalf("concurrent output rate: rate=%+v err=%v", rate, err)
	}
}
