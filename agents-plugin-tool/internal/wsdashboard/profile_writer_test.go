package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	profileSidecarKeys        = "reason captured_at_unix_ms pid daemon_started_at daemon_version daemon_build_time dropped_triggers rss_bytes rss_window rss_delta_bytes gc_cycles_total gc_heap_goal_bytes gc_heap_live_bytes alloc_bytes_total calls"
	profileSidecarTriggerKeys = " trigger_at_unix_ms trigger_gc_cycles_total"
)

// profileCollector reports a settable RSS.
type profileCollector struct {
	selfMetricsFakeCollector
	mu    sync.Mutex
	rss   uint64
	noRSS bool // set before the sampler reads the capabilities
}

func (c *profileCollector) Capabilities() wsostelemetry.SelfCapabilities {
	caps := c.selfMetricsFakeCollector.Capabilities()
	caps.RSS = !c.noRSS
	return caps
}

func (c *profileCollector) Read() (wsostelemetry.SelfReading, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return wsostelemetry.SelfReading{RSSBytes: c.rss}, nil
}

func (c *profileCollector) set(rss uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rss = rss
}

// profileRig runs a self-metrics manager with capture on, a fake clock and a
// fake heap profile.
type profileRig struct {
	m         *selfMetricsManager
	clock     *metricsFakeClock
	collector *profileCollector
	log       *syncBuffer
	dir       string // the state directory
	mu        sync.Mutex
	gc        uint64
	heap      func(io.Writer) error
	calls     func() ProfileCalls
	stop      func()
}

func (r *profileRig) profiles() string { return filepath.Join(r.dir, profilesDirName) }

func newProfileRig(t *testing.T, opts ...func(*profileCollector)) *profileRig {
	t.Helper()
	r := &profileRig{clock: newMetricsFakeClock(), collector: &profileCollector{rss: profileTestBase}, log: &syncBuffer{}, dir: t.TempDir(), gc: 1}
	for _, opt := range opts {
		opt(r.collector)
	}
	r.m = newSelfMetricsManager(r.collector, nil, r.clock.clock())
	r.m.sampler = wsostelemetry.NewSelfSampler(wsostelemetry.SelfSources{Collector: r.collector, Runtime: func() wsostelemetry.SelfRuntime {
		r.mu.Lock()
		defer r.mu.Unlock()
		return wsostelemetry.SelfRuntime{GCCyclesTotal: r.gc, GCHeapGoalBytes: 11, GCHeapLiveBytes: 22, AllocBytesTotal: 33}
	}}, wsostelemetry.RingBucket, wsostelemetry.RingCapacity)
	r.m.capture = newSelfMetricsCapture(r.m, r.dir, "9.9.9", 1234, func() ProfileCalls {
		if r.calls == nil {
			return ProfileCalls{}
		}
		return r.calls()
	}, r.log)
	r.m.capture.writer.writeHeap = func(w io.Writer) error {
		r.mu.Lock()
		heap := r.heap
		r.mu.Unlock()
		if heap != nil {
			return heap(w)
		}
		_, err := io.WriteString(w, "heap")
		return err
	}
	return r
}

func (r *profileRig) setHeap(f func(io.Writer) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.heap = f
}

func (r *profileRig) start(t *testing.T) {
	t.Helper()
	r.stop = startSelfMetricsLoop(t, r.m)
	r.clock.wantDelay(t, wsostelemetry.RingBucket) // baseline sample completed
}

// tick runs one sample after a gap; it returns once the sampling goroutine
// has offered its captures.
func (r *profileRig) tick(t *testing.T, gap time.Duration, rss, gc uint64) {
	t.Helper()
	r.collector.set(rss)
	r.mu.Lock()
	r.gc = gc
	r.mu.Unlock()
	r.clock.advance(gap)
	r.clock.ticks <- r.clock.now()
	r.clock.wantDelay(t, wsostelemetry.RingBucket)
}

func (r *profileRig) settle(t *testing.T) {
	t.Helper()
	waitProfileWriter(t, r.m.capture.writer)
}

func waitProfileWriter(t *testing.T, w *profileWriter) {
	t.Helper()
	wstestutil.Wait(t, "heap capture written", func() (bool, string) { return !w.busy.Load(), "busy" })
}

// blockHeap makes the fake profile wait. entered closes when it starts.
func (r *profileRig) blockHeap(t *testing.T) (entered chan struct{}, release func()) {
	t.Helper()
	entered, gate := make(chan struct{}), make(chan struct{})
	var in, out sync.Once
	release = func() { out.Do(func() { close(gate) }) }
	t.Cleanup(release)
	r.setHeap(func(w io.Writer) error {
		in.Do(func() { close(entered) })
		<-gate
		_, err := io.WriteString(w, "heap")
		return err
	})
	return entered, release
}

func profileFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// readProfileSidecars returns the decoded sidecars, oldest first.
func readProfileSidecars(t *testing.T, dir string) (raw []json.RawMessage, out []profileSidecar) {
	t.Helper()
	for _, name := range profileFiles(t, dir) {
		if !strings.HasSuffix(name, profileMetaSuffix) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		var s profileSidecar
		if err := json.Unmarshal(data, &s); err != nil {
			t.Fatal(err)
		}
		raw, out = append(raw, data), append(out, s)
	}
	return raw, out
}

func TestProfileCaptureRunWritesOnlyAfterStep(t *testing.T) {
	r := newProfileRig(t)
	r.start(t)
	r.tick(t, 5*time.Second, profileTestBase, 1)
	r.tick(t, 5*time.Second, profileTestBase, 1)
	if _, err := os.Lstat(r.profiles()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("profiles directory before a capture: %v", err)
	}
	r.tick(t, 5*time.Second, 2*profileTestBase, 1)
	r.settle(t)
	stem := fmt.Sprintf("heap-20231114T221335.000Z-%d-step", os.Getpid())
	if got, want := profileFiles(t, r.profiles()), []string{stem + profileMetaSuffix, stem + profileHeapSuffix}; !reflect.DeepEqual(got, want) {
		t.Fatalf("files=%v want=%v", got, want)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(r.profiles()); err != nil || st.Mode().Perm() != 0o700 {
			t.Fatalf("directory mode=%v err=%v", st.Mode(), err)
		}
		for _, name := range profileFiles(t, r.profiles()) {
			if st, err := os.Stat(filepath.Join(r.profiles(), name)); err != nil || st.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode=%v err=%v", name, st.Mode(), err)
			}
		}
	}
	_, sidecars := readProfileSidecars(t, r.profiles())
	s := sidecars[0]
	now := r.clock.now().UnixMilli()
	if s.CapturedAtUnixMS != now || *s.TriggerAtUnixMS != now || *s.TriggerGCCyclesTotal != s.GCCyclesTotal || s.RSSDeltaBytes != int64(profileTestBase) || len(s.RSSWindow) != 3 || s.RSSWindow[2] != (profileRSSPoint{now, s.RSSBytes}) {
		t.Fatalf("step sidecar=%+v", s)
	}
	if s.PID != r.m.pid || s.DaemonStartedAt != r.m.startedAt.UTC().Format(time.RFC3339) || s.DaemonVersion != "9.9.9" || s.DaemonBuildTime != 1234 || s.GCHeapGoalBytes != 11 || s.GCHeapLiveBytes != 22 || s.AllocBytesTotal != 33 {
		t.Fatalf("identity or runtime=%+v", s)
	}
	r.stop()
	if r.log.String() != "" {
		t.Fatalf("log=%s", r.log.String())
	}
}

func TestProfileCaptureUnreadableRSSStepsNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		noRSS bool
		rss   []uint64
	}{
		// A failed read reports 0, which must not become the window minimum.
		{"zero sample", false, []uint64{profileTestBase, 0, profileTestBase}},
		{"no RSS capability", true, []uint64{profileTestBase, 2 * profileTestBase}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newProfileRig(t, func(c *profileCollector) { c.noRSS = tc.noRSS })
			r.start(t)
			for _, rss := range tc.rss {
				r.tick(t, 5*time.Second, rss, 1)
			}
			r.stop() // joins the writer, so an accepted capture is on disk
			if _, err := os.Lstat(r.profiles()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("captured %v (err=%v)", profileFiles(t, r.profiles()), err)
			}
		})
	}
}

func TestProfileCaptureSidecarKeysAndPrivacy(t *testing.T) {
	r := newProfileRig(t)
	r.calls = func() ProfileCalls {
		return ProfileCalls{InFlight: []ProfileCall{{ToolName: "fs.read", StartUnixMS: 1, ReqBytes: 2}}, Completed: []ProfileCall{{ToolName: "unknown", StartUnixMS: 1, ReqBytes: 2, EndUnixMS: 3, RespBytes: 4}}}
	}
	r.start(t)
	r.tick(t, 5*time.Second, profileTestBase, 1)
	r.tick(t, 5*time.Second, 2*profileTestBase, 1)
	r.settle(t)
	r.tick(t, 5*time.Second, 2*profileTestBase, 2)
	r.tick(t, 5*time.Second, 2*profileTestBase, 3)
	r.settle(t)
	r.calls = nil
	r.tick(t, 5*time.Minute, profileTestBase, 3)
	r.settle(t)
	raw, sidecars := readProfileSidecars(t, r.profiles())
	if len(raw) != 3 || sidecars[0].Reason != profileStep || sidecars[1].Reason != profileFollowUp || sidecars[2].Reason != profileBaseline {
		t.Fatalf("sidecars=%+v", sidecars)
	}
	if *sidecars[1].TriggerAtUnixMS != sidecars[0].CapturedAtUnixMS || *sidecars[1].TriggerGCCyclesTotal != 1 || sidecars[1].GCCyclesTotal != 3 {
		t.Fatalf("follow-up link=%+v", sidecars[1])
	}
	for i, data := range raw {
		keys := profileSidecarKeys
		if sidecars[i].Reason != profileBaseline {
			keys += profileSidecarTriggerKeys
		}
		root := selfMetricsKeys(t, data, keys)
		calls := selfMetricsKeys(t, root["calls"], "in_flight completed")
		var window, inFlight, completed []json.RawMessage
		for from, to := range map[string]*[]json.RawMessage{string(root["rss_window"]): &window, string(calls["in_flight"]): &inFlight, string(calls["completed"]): &completed} {
			if from == "null" || json.Unmarshal([]byte(from), to) != nil {
				t.Fatalf("not an array: %s", from)
			}
		}
		for _, p := range window {
			selfMetricsKeys(t, p, "ts_ms rss_bytes")
		}
		if sidecars[i].Reason == profileBaseline {
			if len(inFlight)+len(completed) != 0 {
				t.Fatalf("calls=%s", root["calls"])
			}
			continue
		}
		if len(inFlight) != 1 || len(completed) != 1 {
			t.Fatalf("calls=%s", root["calls"])
		}
		selfMetricsKeys(t, inFlight[0], "tool_name start_unix_ms req_bytes")
		selfMetricsKeys(t, completed[0], "tool_name start_unix_ms req_bytes end_unix_ms resp_bytes")
		if bytes.Contains(data, []byte(filepath.Base(filepath.Dir(r.dir)))) {
			t.Fatalf("sidecar holds a path: %s", data)
		}
	}
}

func TestProfileCaptureBusyWriterCountsDrops(t *testing.T) {
	r := newProfileRig(t)
	entered, release := r.blockHeap(t)
	r.start(t)
	r.tick(t, 5*time.Minute, profileTestBase, 1) // baseline occupies the writer
	wstestutil.WaitSignal(t, "baseline profile started", entered)
	snapshots := 0
	r.calls = func() ProfileCalls { snapshots++; return ProfileCalls{} }
	r.tick(t, 5*time.Second, 2*profileTestBase, 1)
	r.tick(t, 5*time.Second, 2*profileTestBase, 1)
	if snapshots != 0 {
		t.Fatalf("call snapshots without a slot=%d", snapshots)
	}
	release()
	r.settle(t)
	r.tick(t, 5*time.Second, 2*profileTestBase, 1)
	r.settle(t)
	r.tick(t, 5*time.Second, 2*profileTestBase, 2)
	r.tick(t, 5*time.Second, 2*profileTestBase, 3)
	r.settle(t)
	_, sidecars := readProfileSidecars(t, r.profiles())
	if len(sidecars) != 3 || sidecars[1].Reason != profileStep || sidecars[1].DroppedTriggers != 2 || sidecars[2].Reason != profileFollowUp || sidecars[2].DroppedTriggers != 0 {
		t.Fatalf("sidecars=%+v", sidecars)
	}
	if !strings.Contains(r.log.String(), "dropped 2 RSS step") {
		t.Fatalf("log=%q", r.log.String())
	}
}

func TestProfileCaptureStopJoinsBlockedWriteAndLogsDrop(t *testing.T) {
	r := newProfileRig(t)
	entered, release := r.blockHeap(t)
	r.m.capture.writer.writeHeap = func(inner func(io.Writer) error) func(io.Writer) error {
		return func(w io.Writer) error {
			err := inner(w)
			select {
			case <-r.m.done:
				t.Error("done closed before the profile returned")
			default:
			}
			return err
		}
	}(r.m.capture.writer.writeHeap)
	stop := make(chan struct{})
	t.Cleanup(func() { release(); wstestutil.WaitSignal(t, "manager joined", r.m.done) })
	go r.m.run(stop)
	r.clock.wantDelay(t, wsostelemetry.RingBucket)
	r.tick(t, 5*time.Minute, profileTestBase, 1)
	wstestutil.WaitSignal(t, "baseline profile started", entered)
	r.tick(t, 5*time.Second, 2*profileTestBase, 1) // dropped, and nothing comes after it
	close(stop)
	// The loop stops its timer on the way out, after joining nothing yet.
	wstestutil.WaitSignal(t, "loop left", r.clock.stopped)
	select {
	case <-r.m.done:
		t.Fatal("done closed while the profile was blocked")
	default:
	}
	release()
	wstestutil.WaitSignal(t, "manager joined", r.m.done)
	if got := profileFiles(t, r.profiles()); len(got) != 2 {
		t.Fatalf("accepted capture not finished: %v", got)
	}
	if !strings.Contains(r.log.String(), "dropped 1 RSS step") {
		t.Fatalf("log=%q", r.log.String())
	}
}

func TestProfileWriterFinishesQueuedJobAtClose(t *testing.T) {
	w := newProfileWriter(filepath.Join(t.TempDir(), profilesDirName), func(io.Writer) error { return nil }, io.Discard)
	if !w.offer(func() profileSidecar { return testProfileJob(profileStep, 1) }) {
		t.Fatal("first offer refused")
	}
	if w.offer(func() profileSidecar { t.Error("built without the slot"); return profileSidecar{} }) {
		t.Fatal("second offer accepted")
	}
	w.noteDrop()
	w.noteDrop() // the wake slot is full: must not block
	go w.run()
	w.close()
	if got := profileFiles(t, w.dir); len(got) != 2 {
		t.Fatalf("files=%v", got)
	}
}

func TestProfileCaptureStopBeforeBaseline(t *testing.T) {
	r := newProfileRig(t)
	stop := make(chan struct{})
	close(stop)
	go r.m.run(stop)
	wstestutil.WaitSignal(t, "manager joined", r.m.done)
	wstestutil.WaitSignal(t, "writer joined", r.m.capture.writer.done)
	if got := profileFiles(t, r.dir); len(got) != 0 {
		t.Fatalf("files=%v", got)
	}
}

func TestProfileWriterFailedProfileKeepsSidecar(t *testing.T) {
	log := &syncBuffer{}
	fail := errors.New("no profile")
	heap := func(w io.Writer) error { _, _ = io.WriteString(w, "part"); return fail }
	w := newProfileWriter(filepath.Join(t.TempDir(), profilesDirName), func(out io.Writer) error { return heap(out) }, log)
	w.capture(testProfileJob(profileStep, 1))
	heap = func(out io.Writer) error { _, _ = io.WriteString(out, "part"); panic("boom") }
	w.capture(testProfileJob(profileStep, 2))
	if w.busy.Load() {
		t.Fatal("writer stayed busy after a panic")
	}
	heap = func(out io.Writer) error { _, err := io.WriteString(out, "heap"); return err }
	w.capture(testProfileJob(profileStep, 3))
	one, two, three := testProfileJob(profileStep, 1), testProfileJob(profileStep, 2), testProfileJob(profileStep, 3)
	want := []string{one.stem() + profileMetaSuffix, two.stem() + profileMetaSuffix, three.stem() + profileMetaSuffix, three.stem() + profileHeapSuffix}
	if got := profileFiles(t, w.dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("files=%v want=%v", got, want)
	}
	if out := log.String(); !strings.Contains(out, "no profile") || !strings.Contains(out, "panic: boom") {
		t.Fatalf("log=%q", out)
	}
}

func TestProfileWriterSidecarBeforeProfile(t *testing.T) {
	var during []string
	var w *profileWriter
	w = newProfileWriter(filepath.Join(t.TempDir(), profilesDirName), func(io.Writer) error { during = profileFiles(t, w.dir); return nil }, io.Discard)
	job := testProfileJob(profileStep, 1)
	w.capture(job)
	if len(during) != 2 || during[0] != job.stem()+profileMetaSuffix || !strings.HasSuffix(during[1], ".tmp") {
		t.Fatalf("files during the profile=%v", during)
	}
}

func TestProfileWriterRefusesNonDirectory(t *testing.T) {
	dir, log := t.TempDir(), &syncBuffer{}
	path := filepath.Join(dir, profilesDirName)
	writeFile(t, path, "not mine")
	w := newProfileWriter(path, func(io.Writer) error { return nil }, log)
	w.capture(testProfileJob(profileStep, 1))
	if data, err := os.ReadFile(path); err != nil || string(data) != "not mine" || !strings.Contains(log.String(), "not a directory") {
		t.Fatalf("data=%q err=%v log=%q", data, err, log.String())
	}
}

func testProfileJob(reason profileReason, second int) profileSidecar {
	return profileSidecar{Reason: reason, PID: 42, CapturedAtUnixMS: time.Unix(1700000000+int64(second), 0).UnixMilli()}
}

// seedProfile creates a capture's two files; size is the profile's.
func seedProfile(t *testing.T, dir string, reason profileReason, second int, size int64) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	job := testProfileJob(reason, second)
	stem := job.stem()
	writeFile(t, filepath.Join(dir, stem+profileMetaSuffix), "{}")
	writeFile(t, filepath.Join(dir, stem+profileHeapSuffix), "")
	if err := os.Truncate(filepath.Join(dir, stem+profileHeapSuffix), size); err != nil {
		t.Fatal(err)
	}
	return stem
}

// keptProfiles checks that exactly these captures remain, each as a pair.
func keptProfiles(t *testing.T, dir string, stems ...string) {
	t.Helper()
	want := map[string]bool{}
	for _, s := range stems {
		want[s+profileMetaSuffix], want[s+profileHeapSuffix] = true, true
	}
	got := map[string]bool{}
	for _, name := range profileFiles(t, dir) {
		got[name] = true
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("kept=%v\nwant=%v", got, want)
	}
}

func newPruneWriter(t *testing.T) *profileWriter {
	return newProfileWriter(filepath.Join(t.TempDir(), profilesDirName), func(io.Writer) error { return nil }, io.Discard)
}

func TestProfilePruneCounts(t *testing.T) {
	w := newPruneWriter(t)
	var steps, baselines []string
	for i := 0; i < 14; i++ {
		reason := profileStep
		if i%2 == 1 {
			reason = profileFollowUp
		}
		steps = append(steps, seedProfile(t, w.dir, reason, 100+i, 1))
	}
	for i := 0; i < 6; i++ {
		baselines = append(baselines, seedProfile(t, w.dir, profileBaseline, i, 1))
	}
	if err := w.prune(steps[13]); err != nil {
		t.Fatal(err)
	}
	keptProfiles(t, w.dir, append(steps[2:], baselines[2:]...)...)
}

func TestProfilePruneCountsLoneFiles(t *testing.T) {
	w := newPruneWriter(t)
	var steps []string
	for i := 0; i < 13; i++ {
		steps = append(steps, seedProfile(t, w.dir, profileStep, i, 1))
	}
	// Each half of a pair counts as one capture.
	for _, name := range []string{steps[0] + profileHeapSuffix, steps[1] + profileMetaSuffix} {
		if err := os.Remove(filepath.Join(w.dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.prune(steps[12]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(w.dir, steps[1]+profileHeapSuffix)); err != nil {
		t.Fatalf("lone profile within the cap: %v", err)
	}
	if got := profileFiles(t, w.dir); len(got) != 23 {
		t.Fatalf("files=%d: %v", len(got), got)
	}
}

func TestProfilePruneBytes(t *testing.T) {
	w := newPruneWriter(t)
	oldBaseline := seedProfile(t, w.dir, profileBaseline, 0, 10<<20)
	newBaseline := seedProfile(t, w.dir, profileBaseline, 1, 30<<20)
	oldStep := seedProfile(t, w.dir, profileStep, 2, 20<<20)
	written := seedProfile(t, w.dir, profileFollowUp, 3, 30<<20)
	if err := w.prune(written); err != nil {
		t.Fatal(err)
	}
	keptProfiles(t, w.dir, newBaseline, written)
	_, _ = oldBaseline, oldStep

	// The two protected captures stay even when they alone exceed the cap.
	large := seedProfile(t, w.dir, profileStep, 4, 70<<20)
	if err := w.prune(large); err != nil {
		t.Fatal(err)
	}
	keptProfiles(t, w.dir, newBaseline, large)
}

func TestProfilePruneBytesStopsUnderCap(t *testing.T) {
	w := newPruneWriter(t)
	seedProfile(t, w.dir, profileStep, 0, 20<<20)
	younger := seedProfile(t, w.dir, profileStep, 1, 10<<20)
	baseline := seedProfile(t, w.dir, profileBaseline, 2, 20<<20)
	written := seedProfile(t, w.dir, profileStep, 3, 30<<20)
	if err := w.prune(written); err != nil {
		t.Fatal(err)
	}
	keptProfiles(t, w.dir, younger, baseline, written)
}

func TestProfilePruneCountsFreeBytes(t *testing.T) {
	w := newPruneWriter(t)
	seedProfile(t, w.dir, profileStep, 0, 40<<20) // over the count cap
	var steps []string
	for i := 1; i < profileKeepSteps; i++ {
		steps = append(steps, seedProfile(t, w.dir, profileStep, i, 1))
	}
	written := seedProfile(t, w.dir, profileStep, profileKeepSteps, 30<<20)
	if err := w.prune(written); err != nil {
		t.Fatal(err)
	}
	keptProfiles(t, w.dir, append(steps, written)...)
}

func TestProfilePruneClockMovedBack(t *testing.T) {
	w := newPruneWriter(t)
	var steps, baselines []string
	for i := 0; i < 12; i++ {
		steps = append(steps, seedProfile(t, w.dir, profileStep, 1000+i, 1))
	}
	for i := 0; i < 4; i++ {
		baselines = append(baselines, seedProfile(t, w.dir, profileBaseline, 1000+i, 1))
	}
	// Both new captures sort before every older one.
	job := testProfileJob(profileBaseline, 1)
	w.capture(job)
	baseline := job.stem()
	job = testProfileJob(profileStep, 2)
	w.capture(job)
	keptProfiles(t, w.dir, append(append([]string{baseline, job.stem()}, steps[1:]...), baselines[1:]...)...)

	// A later step over the byte cap still keeps this process's baseline, not
	// the one whose name sorts newest.
	w.writeHeap = func(out io.Writer) error {
		chunk := make([]byte, 1<<20)
		for range profileKeepBytes/len(chunk) + 1 {
			if _, err := out.Write(chunk); err != nil {
				return err
			}
		}
		return nil
	}
	job = testProfileJob(profileStep, 3)
	w.capture(job)
	keptProfiles(t, w.dir, baseline, job.stem())
}

func TestProfilePruneFailedBaselineIsNoComparisonBase(t *testing.T) {
	w := newPruneWriter(t)
	complete := seedProfile(t, w.dir, profileBaseline, 0, 40<<20)
	failed := seedProfile(t, w.dir, profileBaseline, 1, 1)
	if err := os.Remove(filepath.Join(w.dir, failed+profileHeapSuffix)); err != nil {
		t.Fatal(err)
	}
	written := seedProfile(t, w.dir, profileStep, 2, 40<<20)
	if err := w.prune(written); err != nil {
		t.Fatal(err)
	}
	keptProfiles(t, w.dir, complete, written)
}

func TestProfilePruneTouchesOnlyItsOwnFiles(t *testing.T) {
	w := newPruneWriter(t)
	written := seedProfile(t, w.dir, profileStep, 500, 70<<20) // over the byte cap
	old := testProfileJob(profileStep, 1)
	stem := old.stem()
	foreign := []string{"notes.txt", "x" + stem + profileHeapSuffix, stem + ".pb.gz.bak", stem + ".pb.gz.12a.tmp", stem + ".txt", "heap-1-2-step.pb.gz",
		strings.Replace(stem, "-step", "-manual", 1) + profileHeapSuffix, stem + ".pb.gz\n"}
	if runtime.GOOS == "windows" {
		foreign = foreign[:len(foreign)-1] // not a legal name there
	}
	for _, name := range foreign {
		writeFile(t, filepath.Join(w.dir, name), "foreign")
	}
	// A directory and a symlink with this writer's names.
	mine := testProfileJob(profileStep, 2)
	folder := mine.stem() + profileHeapSuffix
	if err := os.Mkdir(filepath.Join(w.dir, folder), 0o700); err != nil {
		t.Fatal(err)
	}
	foreign = append(foreign, folder)
	mine = testProfileJob(profileStep, 3)
	target := filepath.Join(t.TempDir(), "target")
	writeFile(t, target, "target")
	if link := mine.stem() + profileHeapSuffix; os.Symlink(target, filepath.Join(w.dir, link)) == nil {
		foreign = append(foreign, link)
	}
	leftovers := []string{stem + ".pb.gz.123.tmp", stem + ".meta.json.4567.tmp"}
	for _, name := range leftovers {
		writeFile(t, filepath.Join(w.dir, name), "leftover")
	}
	if err := w.prune(written); err != nil {
		t.Fatal(err)
	}
	for _, name := range foreign {
		if _, err := os.Lstat(filepath.Join(w.dir, name)); err != nil {
			t.Errorf("foreign %q: %v", name, err)
		}
	}
	for _, name := range leftovers {
		if _, err := os.Lstat(filepath.Join(w.dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("leftover %q: %v", name, err)
		}
	}
	if got, want := len(profileFiles(t, w.dir)), len(foreign)+2; got != want {
		t.Fatalf("files=%d want=%d", got, want)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "target" {
		t.Fatalf("symlink target=%q err=%v", data, err)
	}
}

var profileHeapSink [][]byte

func TestProfileWriterRealHeapProfile(t *testing.T) {
	for i := 0; i < 64; i++ {
		profileHeapSink = append(profileHeapSink, make([]byte, 1<<20))
	}
	t.Cleanup(func() { profileHeapSink = nil })
	runtime.GC() // publish the allocations above
	log := &syncBuffer{}
	w := newProfileWriter(filepath.Join(t.TempDir(), profilesDirName), writeHeapProfile, log)
	job := testProfileJob(profileStep, 1)
	w.capture(job)
	path := filepath.Join(w.dir, job.stem()+profileHeapSuffix)
	data, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(data, []byte{0x1f, 0x8b}) || log.String() != "" {
		t.Fatalf("profile: %d bytes err=%v log=%q", len(data), err, log.String())
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not on PATH")
	}
	out, err := exec.Command(goTool, "tool", "pprof", "-raw", path).CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("inuse_space")) || !bytes.Contains(out, []byte("TestProfileWriterRealHeapProfile")) {
		t.Fatalf("pprof: %v\n%.2000s", err, out)
	}
}

func TestProfileCaptureOffCreatesNothing(t *testing.T) {
	r := newProfileRig(t)
	r.m.capture = nil
	r.start(t)
	r.tick(t, 5*time.Second, profileTestBase, 1)
	r.tick(t, 5*time.Second, 3*profileTestBase, 1)
	r.tick(t, 10*time.Minute, profileTestBase, 2)
	r.stop()
	if got := profileFiles(t, r.dir); len(got) != 0 {
		t.Fatalf("files=%v", got)
	}
}

func TestProfileCaptureDaemonWiring(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(fmt.Sprintf("pprof=%v", on), func(t *testing.T) {
			f := startPageFixture(t, func(o *DaemonOptions) {
				o.Pprof, o.BuildTime = on, 5678
				o.ProfileCalls = func() ProfileCalls { return ProfileCalls{InFlight: []ProfileCall{{ToolName: "wired"}}} }
			})
			m := f.d.selfMetrics
			if (m.capture != nil) != on {
				t.Fatalf("capture=%v", m.capture)
			}
			if on {
				c := m.capture
				s := c.sidecar(profileRequest{Reason: profileBaseline}, profileTick{}, wsostelemetry.SelfRuntime{})
				if c.writer.dir != filepath.Join(f.dir, profilesDirName) || s.DaemonVersion != "1.0.0" || s.DaemonBuildTime != 5678 || s.PID != os.Getpid() || len(s.Calls.InFlight) != 1 ||
					s.DaemonStartedAt != selfMetricsAnswer(t, f.d, "").StartedAt {
					t.Fatalf("dir=%s sidecar=%+v", c.writer.dir, s)
				}
			}
			f.d.Close()
			wstestutil.WaitSignal(t, "daemon self metrics joined", m.done)
			if _, err := os.Lstat(filepath.Join(f.dir, profilesDirName)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("profiles directory: %v", err)
			}
		})
	}
}
