package wsdashboard

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime/pprof"
	"sort"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	profilesDirName = "profiles"

	profileKeepSteps     = 12 // steps and follow-ups together
	profileKeepBaselines = 4
	profileKeepBytes     = 64 << 20

	profileHeapSuffix = ".pb.gz"
	profileMetaSuffix = ".meta.json"
	// profileTimeLayout is fixed-width, so names sort by age, and has no
	// character Windows rejects.
	profileTimeLayout = "20060102T150405.000Z"
)

// profileFileName matches only what profileWriter creates: a capture's stem
// (1), its reason (2) and, for an unfinished file, the temporary suffix (3).
var profileFileName = regexp.MustCompile(`^(heap-[0-9]{8}T[0-9]{6}\.[0-9]{3}Z-[0-9]+-(step|followup|baseline))\.(?:pb\.gz|meta\.json)(\.[0-9]+\.tmp)?$`)

// profileSidecar is a capture's .meta.json. It must never hold a path, URL,
// argument, environment value or session key.
type profileSidecar struct {
	Reason           profileReason `json:"reason"`
	CapturedAtUnixMS int64         `json:"captured_at_unix_ms"`
	// The trigger fields are the step's; a baseline omits them.
	TriggerAtUnixMS      *int64            `json:"trigger_at_unix_ms,omitempty"`
	TriggerGCCyclesTotal *uint64           `json:"trigger_gc_cycles_total,omitempty"`
	PID                  int               `json:"pid"`
	DaemonStartedAt      string            `json:"daemon_started_at"`
	DaemonVersion        string            `json:"daemon_version"`
	DaemonBuildTime      int64             `json:"daemon_build_time"`
	DroppedTriggers      uint64            `json:"dropped_triggers"`
	RSSBytes             uint64            `json:"rss_bytes"`
	RSSWindow            []profileRSSPoint `json:"rss_window"`
	RSSDeltaBytes        int64             `json:"rss_delta_bytes"`
	GCCyclesTotal        uint64            `json:"gc_cycles_total"`
	GCHeapGoalBytes      uint64            `json:"gc_heap_goal_bytes"`
	GCHeapLiveBytes      uint64            `json:"gc_heap_live_bytes"`
	AllocBytesTotal      uint64            `json:"alloc_bytes_total"`
	Calls                ProfileCalls      `json:"calls"`
}

func (s *profileSidecar) stem() string {
	return fmt.Sprintf("heap-%s-%d-%s", time.UnixMilli(s.CapturedAtUnixMS).UTC().Format(profileTimeLayout), s.PID, s.Reason)
}

// profileProcess identifies the daemon process: profiles of two processes
// cannot be compared.
type profileProcess struct {
	pid                int
	startedAt, version string
	buildTime          int64
}

// selfMetricsCapture turns self-metrics ticks into heap captures. Everything
// but the writer runs on the sampling goroutine.
type selfMetricsCapture struct {
	detector *profileDetector
	writer   *profileWriter
	calls    func() ProfileCalls
	process  profileProcess
}

func newSelfMetricsCapture(m *selfMetricsManager, dir, version string, buildTime int64, calls func() ProfileCalls, log io.Writer) *selfMetricsCapture {
	return &selfMetricsCapture{
		detector: newProfileDetector(m.startedAt),
		writer:   newProfileWriter(filepath.Join(dir, profilesDirName), writeHeapProfile, log),
		calls:    calls,
		process:  profileProcess{pid: m.pid, startedAt: m.startedAt.UTC().Format(time.RFC3339), version: version, buildTime: buildTime},
	}
}

// start runs the writer goroutine. The returned stop finishes an accepted
// capture and joins it.
func (c *selfMetricsCapture) start() (stop func()) {
	go c.writer.run()
	return c.writer.close
}

func (c *selfMetricsCapture) tick(sampler *wsostelemetry.SelfSampler, s wsostelemetry.SelfSample) {
	_, rt, _ := sampler.LatestWithRuntime()
	t := profileTick{TS: s.TS, RSSBytes: s.RSSBytes, RSSValid: s.RSSBytes != 0 && sampler.Capabilities().RSS, GCCyclesTotal: rt.GCCyclesTotal}
	c.detector.tick(t, func(req profileRequest) bool {
		accepted := c.writer.offer(func() profileSidecar { return c.sidecar(req, t, rt) })
		if !accepted && req.Reason == profileStep {
			c.writer.noteDrop()
		}
		return accepted
	})
}

func (c *selfMetricsCapture) sidecar(req profileRequest, t profileTick, rt wsostelemetry.SelfRuntime) profileSidecar {
	out := profileSidecar{
		Reason: req.Reason, CapturedAtUnixMS: t.TS,
		PID: c.process.pid, DaemonStartedAt: c.process.startedAt, DaemonVersion: c.process.version, DaemonBuildTime: c.process.buildTime,
		DroppedTriggers: req.DroppedTriggers,
		RSSBytes:        t.RSSBytes, RSSWindow: req.RSSWindow, RSSDeltaBytes: req.RSSDeltaBytes,
		GCCyclesTotal: rt.GCCyclesTotal, GCHeapGoalBytes: rt.GCHeapGoalBytes, GCHeapLiveBytes: rt.GCHeapLiveBytes, AllocBytesTotal: rt.AllocBytesTotal,
	}
	if req.Reason != profileBaseline {
		out.TriggerAtUnixMS, out.TriggerGCCyclesTotal = &req.TriggerTS, &req.TriggerGCCycles
	}
	if c.calls != nil {
		out.Calls = c.calls()
	}
	if out.Calls.InFlight == nil {
		out.Calls.InFlight = []ProfileCall{}
	}
	if out.Calls.Completed == nil {
		out.Calls.Completed = []ProfileCall{}
	}
	return out
}

// writeHeapProfile uses debug level 0 only: any other level stops the world.
// The buffer matters: the gzip writer inside emits a few hundred bytes at a time.
func writeHeapProfile(w io.Writer) error {
	b := bufio.NewWriterSize(w, 64<<10)
	if err := pprof.Lookup("heap").WriteTo(b, 0); err != nil {
		return err
	}
	return b.Flush()
}

// profileWriter owns the profiles directory. One goroutine does all file and
// log work; offer and noteDrop never block.
type profileWriter struct {
	dir       string
	writeHeap func(io.Writer) error
	log       io.Writer

	// busy is the single slot: claimed by offer, cleared by the goroutine once
	// the capture, the pruning and the log lines are done. jobs is therefore
	// always empty for the claimer.
	busy  atomic.Bool
	jobs  chan profileSidecar
	drops atomic.Uint64
	wake  chan struct{}
	done  chan struct{}

	// lastBaseline is the newest complete baseline this process wrote. A wall
	// clock that moved backwards can sort it before older ones.
	lastBaseline string
}

func newProfileWriter(dir string, writeHeap func(io.Writer) error, log io.Writer) *profileWriter {
	return &profileWriter{dir: dir, writeHeap: writeHeap, log: log, jobs: make(chan profileSidecar, 1), wake: make(chan struct{}, 1), done: make(chan struct{})}
}

// offer hands build's capture over unless one is still being written. build
// runs only once the slot is claimed.
func (w *profileWriter) offer(build func() profileSidecar) bool {
	if !w.busy.CompareAndSwap(false, true) {
		return false
	}
	w.jobs <- build()
	return true
}

// noteDrop counts a refused step for the goroutine to log.
func (w *profileWriter) noteDrop() {
	w.drops.Add(1)
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// close is called once, by the goroutine that offers.
func (w *profileWriter) close() {
	close(w.jobs)
	<-w.done
}

func (w *profileWriter) run() {
	defer close(w.done)
	for {
		select {
		case job, ok := <-w.jobs:
			if !ok {
				w.logDrops()
				return
			}
			w.capture(job)
		case <-w.wake:
			w.logDrops()
		}
	}
}

func (w *profileWriter) capture(job profileSidecar) {
	defer w.busy.Store(false)
	stem := job.stem()
	w.guard("write "+stem, func() error { return w.write(stem, job) })
	w.guard("prune", func() error { return w.prune(stem) })
	w.logDrops()
}

// guard logs f's error or panic: a diagnostic must not take the daemon down.
func (w *profileWriter) guard(step string, f func() error) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(w.log, "dashboard: heap capture: %s: panic: %v\n", step, r)
		}
	}()
	if err := f(); err != nil {
		fmt.Fprintf(w.log, "dashboard: heap capture: %s: %v\n", step, err)
	}
}

func (w *profileWriter) logDrops() {
	if n := w.drops.Swap(0); n > 0 {
		fmt.Fprintf(w.log, "dashboard: heap capture: dropped %d RSS step trigger(s) while the writer was busy\n", n)
	}
}

// write saves the sidecar first, so the call list and the numbers survive when
// the process dies during the burst or the profile fails.
func (w *profileWriter) write(stem string, job profileSidecar) error {
	if err := w.ensureDir(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(job, "", "  ")
	if err == nil {
		err = writePrivateFile(w.dir, stem+profileMetaSuffix, append(raw, '\n'))
	}
	if heapErr := writePrivateFileStream(w.dir, stem+profileHeapSuffix, w.writeHeap, nil); heapErr != nil {
		return errors.Join(err, heapErr)
	}
	if job.Reason == profileBaseline {
		w.lastBaseline = stem
	}
	return err
}

func (w *profileWriter) ensureDir() error {
	if err := os.Mkdir(w.dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	st, err := wsstate.Lstat(w.dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a directory", w.dir)
	}
	return wscred.RestrictPrivateDir(w.dir)
}

// profileCaptureFiles is one capture on disk: a pair, or what is left of one.
type profileCaptureFiles struct {
	stem     string
	baseline bool
	heap     bool
	files    []string
	bytes    int64
}

// prune removes leftover temporary files and the oldest captures over the caps.
// It never removes the capture just written or the newest baseline, and never
// touches a name it did not create or anything but a regular file.
func (w *profileWriter) prune(written string) error {
	captures, err := w.scan()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	kept := map[string]bool{written: true, w.newestBaseline(captures): true}
	var errs []error
	remove := func(c *profileCaptureFiles) {
		for _, name := range c.files {
			if err := wsstate.RemoveFile(filepath.Join(w.dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		// Not retried on a younger capture: a file that cannot be removed now
		// must not cost more evidence.
		c.files = nil
	}
	steps, baselines, total := -profileKeepSteps, -profileKeepBaselines, int64(0)
	for _, c := range captures {
		total += c.bytes
		if c.baseline {
			baselines++
		} else {
			steps++
		}
	}
	for _, c := range captures { // oldest first
		excess := &steps
		if c.baseline {
			excess = &baselines
		}
		if *excess > 0 && !kept[c.stem] {
			remove(c)
			*excess--
			total -= c.bytes
		}
	}
	for _, c := range captures {
		if total <= profileKeepBytes {
			break
		}
		if c.files != nil && !kept[c.stem] {
			remove(c)
			total -= c.bytes
		}
	}
	return errors.Join(errs...)
}

// newestBaseline prefers one that has its profile: a lone sidecar is no use as
// a comparison base.
func (w *profileWriter) newestBaseline(captures []*profileCaptureFiles) string {
	newest, complete := "", ""
	for _, c := range captures {
		if !c.baseline {
			continue
		}
		newest = c.stem
		if c.heap {
			complete = c.stem
			if c.stem == w.lastBaseline {
				return c.stem
			}
		}
	}
	if complete != "" {
		return complete
	}
	return newest
}

// scan lists the captures oldest first by the time in their names and removes
// leftover temporary files: only this goroutine writes here, and the daemon
// lock admits one daemon per directory, so every one found is dead.
func (w *profileWriter) scan() ([]*profileCaptureFiles, error) {
	entries, err := wsstate.ReadDir(w.dir)
	if err != nil {
		return nil, err
	}
	byStem := map[string]*profileCaptureFiles{}
	var captures []*profileCaptureFiles
	for _, e := range entries {
		name := e.Name()
		match := profileFileName.FindStringSubmatch(name)
		if match == nil {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if match[3] != "" {
			_ = wsstate.RemoveFile(filepath.Join(w.dir, name))
			continue
		}
		c := byStem[match[1]]
		if c == nil {
			c = &profileCaptureFiles{stem: match[1], baseline: match[2] == string(profileBaseline)}
			byStem[c.stem] = c
			captures = append(captures, c)
		}
		c.files = append(c.files, name)
		c.bytes += info.Size()
		c.heap = c.heap || name == c.stem+profileHeapSuffix
	}
	sort.Slice(captures, func(i, j int) bool { return captures[i].stem < captures[j].stem })
	return captures, nil
}
