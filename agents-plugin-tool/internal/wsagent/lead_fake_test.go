package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wspackage"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fakeStream is one holder connection: what it carries (the holder's
// records and its answers to calls) arrives in order, one item after the
// other, as the real client's single reader delivers it. An answer
// therefore waits behind every record sent before it.
type fakeStream struct {
	t    testing.TB
	mu   sync.Mutex
	cond *sync.Cond
	q    []func()
	dead bool
	// done is closed when the stream's goroutine returns.
	done chan struct{}
}

func newFakeStream(t testing.TB) *fakeStream {
	s := &fakeStream{t: t, done: make(chan struct{})}
	s.cond = sync.NewCond(&s.mu)
	go func() {
		defer close(s.done)
		for {
			s.mu.Lock()
			for len(s.q) == 0 && !s.dead {
				s.cond.Wait()
			}
			if s.dead {
				s.mu.Unlock()
				return
			}
			fn := s.q[0]
			s.q = s.q[1:]
			s.mu.Unlock()
			fn()
		}
	}()
	return s
}

func (s *fakeStream) push(fn func()) {
	s.mu.Lock()
	if !s.dead {
		s.q = append(s.q, fn)
	}
	s.mu.Unlock()
	s.cond.Signal()
}

// drain waits until every record pushed before it has been delivered, or,
// for a killed stream, until its goroutine has returned, so nothing of a
// finished test is still running on this stream (and the test's own
// goroutine is ordered after what it did).
func (s *fakeStream) drain() {
	sent := make(chan struct{})
	s.push(func() { close(sent) })
	wstestutil.Wait(s.t, "fake holder stream to drain", func() (bool, string) {
		select {
		case <-sent:
			return true, "records delivered"
		case <-s.done:
			return true, "stream stopped"
		default:
			return false, "delivery pending"
		}
	})
}

func (s *fakeStream) kill() {
	s.mu.Lock()
	s.dead, s.q = true, nil
	s.mu.Unlock()
	s.cond.Broadcast()
}

type fakeHolder struct {
	id      string
	pid     int
	session json.RawMessage
	spec    *wsholder.SpawnSpec
	// ring is every record the holder was given; a record's sequence is
	// its index plus one. first is how many of them have left the ring
	// (trim): a replay and the status begin after them. lostFrom..lostTo-1
	// are the records the next replay reports as a gap (gapOnReplay).
	ring             []wsholder.Event
	first            int
	lostFrom, lostTo uint64
	// holdFrom delays replay from this sequence until releaseHeld (0 is off).
	holdFrom  uint64
	ringBytes int
	ringSkip  string
	inputs    []string
	notes     []string
	attached  bool
	exited    bool
	stream    *fakeStream
	// known is whether the running daemon's manager lists the holder: one
	// an earlier daemon left is listed from the first scan on, as the real
	// manager learns its holders by scanning.
	known bool
}

// fakeHolders is a HolderHost with no process behind it. Holders outlive
// the runner that started them: restart() is the daemon ending, after
// which a new runner's Scan attaches again and each holder replays its
// whole ring.
type fakeHolders struct {
	t       testing.TB
	mu      sync.Mutex
	sinks   []wsholder.Sink
	holders map[string]*fakeHolder
	stopped map[string]bool
	order   []string
	// streams is every delivery stream made, for drain.
	streams []*fakeStream
	// ops lists the launches, spawns, and stops asked for, in order
	// ("launch h1", "spawn h1", "stop h1").
	ops  []string
	next int
	// callTimeout bounds a call's wait for its answer; timeouts counts the
	// calls that ran into it.
	callTimeout  time.Duration
	callScale    time.Duration
	callDeadline time.Time
	timeouts     int
	// spawnErr fails Spawn and stopErr Stop (the holder stays); statusErr
	// fails Status, so a rejoin's replay never learns where it ends.
	spawnErr, stopErr, statusErr error
	// wedged holders cannot be ended: the child ignores an input EOF and a
	// Stop of the holder fails with the error (the holder stays).
	wedged map[string]error
	// captureHook, when set, runs as each CaptureNote begins (and may
	// block it); captureCalls counts the CaptureNote calls begun.
	captureHook  func()
	captureCalls int
	// refuse answers a control request of a subtype with an error; any
	// other control request written to a child is answered with success,
	// as a harness answers it.
	refuse map[string]string
	// bodies is the response payload a success answer to a control request
	// of a subtype carries (raw JSON); setControl changes both while a
	// runner runs.
	bodies map[string]string
	// controlReplyHook runs on the stream before an answer, without the holders lock.
	controlReplyHook func(string)
	// scanHook, when set, runs at the start of each Scan, before it takes
	// the lock (gateScan).
	scanHook func()
	// listHook, when set, runs at the start of each List outside the lock.
	listHook func()
	// incomplete is the listing's Incomplete: the last scan could not read
	// every holder's registration.
	incomplete bool
	// failInput fails the next n inputs whose first line has a type (a
	// negative n fails every one), as a write to a gone child does; the
	// failed input reaches no child.
	failInput map[string]int
	// acp answers an ACP request (a JSON-RPC line with a method and an
	// id) written to holder id's child: result is the raw JSON result, or
	// errMsg an error answer; ok false leaves it unanswered. It runs
	// without the lock held, so it may call into the runner.
	acp func(id, method string, params json.RawMessage) (result, errMsg string, ok bool)
	// onSpawn runs after a child spawned and onInput after an input was
	// written to a child (the input is also recorded as usual), both without
	// the lock held: a test that runs a child in-process (the werk loop)
	// starts it from the first and feeds it from the second.
	onSpawn func(id string, spec wsholder.SpawnSpec)
	onInput func(id string, data []byte, eof bool)
}

func newFakeHolders(t testing.TB) *fakeHolders {
	// Capture test metadata here: call runs on runner goroutines.
	scale := time.Duration(1)
	switch strings.ToLower(os.Getenv("CI")) {
	case "", "false", "0":
	default:
		scale = 3
	}
	var deadline time.Time
	if dt, ok := t.(interface{ Deadline() (time.Time, bool) }); ok {
		if d, available := dt.Deadline(); available {
			deadline = d.Add(-100 * time.Millisecond)
		}
	}
	return &fakeHolders{callScale: scale, callDeadline: deadline, t: t, holders: map[string]*fakeHolder{}, stopped: map[string]bool{}, callTimeout: 5 * time.Second, refuse: map[string]string{}, bodies: map[string]string{}, failInput: map[string]int{}}
}

// failInputs makes the next n inputs of type kind fail (failInput).
func (f *fakeHolders) failInputs(kind string, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failInput[kind] = n
}

// setControl sets how the children answer control requests of subtype: an
// error answer with refuse when it is not "", else success with body (raw
// JSON; "" for none).
func (f *fakeHolders) setControl(subtype, refuse, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.refuse, subtype)
	delete(f.bodies, subtype)
	if refuse != "" {
		f.refuse[subtype] = refuse
	}
	if body != "" {
		f.bodies[subtype] = body
	}
}

func (f *fakeHolders) AddSink(sink wsholder.Sink) {
	f.mu.Lock()
	f.sinks = append(f.sinks, sink)
	f.mu.Unlock()
}

// deliverLocked queues a record on an attached holder's connection.
func (f *fakeHolders) deliverLocked(h *fakeHolder, ev wsholder.Event) {
	if !h.attached {
		return
	}
	id := h.id
	h.stream.push(func() {
		f.mu.Lock()
		sinks := slices.Clone(f.sinks)
		f.mu.Unlock()
		for _, sink := range sinks {
			sink.HolderEvent(id, ev)
		}
	})
}

func (f *fakeHolders) appendLocked(h *fakeHolder, ev wsholder.Event) {
	ev.Seq = uint64(len(h.ring) + 1)
	h.ring = append(h.ring, ev)
	f.deliverLocked(h, ev)
}

func (f *fakeHolders) Scan() {
	f.mu.Lock()
	hook := f.scanHook
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range f.order {
		h := f.holders[id]
		if h == nil {
			continue
		}
		h.known = true
		if h.attached {
			continue
		}
		h.attached, h.stream = true, f.newStreamLocked()
		for _, ev := range h.ring[h.first:] {
			if h.holdFrom != 0 && ev.Seq >= h.holdFrom {
				continue
			}
			if ev.Seq >= h.lostFrom && ev.Seq < h.lostTo {
				if ev.Seq == h.lostFrom {
					f.deliverLocked(h, wsholder.Event{Event: "gap", From: h.lostFrom, To: h.lostTo})
				}
				continue
			}
			f.deliverLocked(h, ev)
		}
		h.lostFrom, h.lostTo = 0, 0
	}
}

// releaseHeld delivers the delayed replay tail on the holder's current stream.
func (f *fakeHolders) releaseHeld(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.holders[id]
	if h.holdFrom == 0 {
		return
	}
	for _, ev := range h.ring[h.first:] {
		if ev.Seq >= h.holdFrom {
			f.deliverLocked(h, ev)
		}
	}
	h.holdFrom = 0
}

func (f *fakeHolders) List() wsholder.Listing {
	f.mu.Lock()
	hook := f.listHook
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := wsholder.Listing{Incomplete: f.incomplete}
	for _, id := range f.order {
		h := f.holders[id]
		if h == nil || !h.known {
			continue
		}
		info := wsholder.Info{ID: h.id, PID: 9000 + h.pid, Attached: h.attached, Session: h.session}
		if h.attached {
			info.Child = &wsholder.ChildStatus{State: "running", PID: h.pid}
			if h.exited {
				info.Child.State = "exited"
			}
		}
		out.Holders = append(out.Holders, info)
	}
	return out
}

// add makes a holder as an earlier daemon left it: running, not attached.
func (f *fakeHolders) add(session any) string {
	raw, _ := json.Marshal(session)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.newLocked(raw, false).id
}

func (f *fakeHolders) newLocked(session json.RawMessage, attached bool) *fakeHolder {
	f.next++
	h := &fakeHolder{id: fmt.Sprintf("h%d", f.next), pid: 4000 + f.next, session: session, attached: attached, known: attached}
	if attached {
		h.stream = f.newStreamLocked()
	}
	f.holders[h.id] = h
	delete(f.stopped, h.id)
	f.order = append(f.order, h.id)
	return h
}

func (f *fakeHolders) LaunchWith(spec wsholder.LaunchSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.newLocked(slices.Clone(spec.Session), true)
	h.ringBytes = spec.RingBytes
	h.ringSkip = spec.RingSkip
	f.ops = append(f.ops, "launch "+h.id)
	return h.id, nil
}

// call waits for the holder's answer, which arrives after every record
// queued before it.
func (f *fakeHolders) call(id, name string) error {
	f.mu.Lock()
	h := f.holders[id]
	if h == nil || !h.attached {
		f.mu.Unlock()
		return wsholder.ErrDetached
	}
	done := make(chan struct{})
	stream := h.stream
	stream.push(func() { close(done) })
	wait := f.callTimeout
	if wait <= 0 {
		wait = 5 * time.Second
	}
	wait *= f.callScale
	if !f.callDeadline.IsZero() {
		wait = min(wait, time.Until(f.callDeadline))
	}
	f.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-stream.done:
		// Stop discards queued callbacks, including this acknowledgement.
		// A disconnected holder answers with an error, never a timeout.
		return wsholder.ErrDetached
	case <-timer.C:
		f.mu.Lock()
		f.timeouts++
		f.mu.Unlock()
		return fmt.Errorf("holder: %s was not answered within %s", name, wait)
	}
}

// A dead stream drops queued acknowledgements. Calls must observe its closure
// even when Stop wins before the acknowledgement can be queued.
func TestFakeHolderCallOnStoppedStream(t *testing.T) {
	t.Parallel()
	stream := newFakeStream(t)
	t.Cleanup(func() { stream.kill(); <-stream.done })
	stream.kill()
	wstestutil.WaitSignal(t, "fake holder stream stopped", stream.done)
	f := &fakeHolders{holders: map[string]*fakeHolder{
		"stopped": {attached: true, stream: stream},
	}, callScale: 1}
	result := make(chan error, 1)
	go func() { result <- f.call("stopped", "input") }()
	wstestutil.Wait(t, "stopped holder call returns detached", func() (bool, string) {
		select {
		case err := <-result:
			if !errors.Is(err, wsholder.ErrDetached) {
				t.Fatalf("stopped holder call: %v", err)
			}
			return true, "detached"
		default:
			return false, "acknowledgement discarded; waiting for stream closure"
		}
	})
}

func (f *fakeHolders) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	f.mu.Lock()
	h := f.holders[id]
	if h == nil {
		f.mu.Unlock()
		return wsholder.ChildStatus{}, wsholder.ErrDetached
	}
	f.ops = append(f.ops, "spawn "+id)
	if err := f.spawnErr; err != nil {
		f.mu.Unlock()
		return wsholder.ChildStatus{}, err
	}
	h.spec = &spec
	pid := h.pid
	onSpawn := f.onSpawn
	f.mu.Unlock()
	if err := f.call(id, "spawn"); err != nil {
		return wsholder.ChildStatus{}, err
	}
	if onSpawn != nil {
		onSpawn(id, spec)
	}
	return wsholder.ChildStatus{State: "running", PID: pid, Mode: spec.Mode}, nil
}

func (f *fakeHolders) Input(id string, data []byte, eof bool) error {
	f.mu.Lock()
	h := f.holders[id]
	if h == nil || !h.attached {
		f.mu.Unlock()
		return wsholder.ErrDetached
	}
	var first struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(bytes.SplitN(bytes.TrimSpace(data), []byte("\n"), 2)[0], &first) == nil && f.failInput[first.Type] != 0 {
		if f.failInput[first.Type] > 0 {
			f.failInput[first.Type]--
		}
		f.mu.Unlock()
		return errors.New("holder: write to the child: broken pipe")
	}
	type acpRequest struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	var acpRequests []acpRequest
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		h.inputs = append(h.inputs, string(line))
		var r acpRequest
		if f.acp != nil && json.Unmarshal(line, &r) == nil && r.Method != "" && len(r.ID) > 0 {
			acpRequests = append(acpRequests, r)
		}
		var d struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
		}
		if json.Unmarshal(line, &d) == nil && d.Type == "control_request" {
			response := map[string]any{"subtype": "success", "request_id": d.RequestID}
			if body, ok := f.bodies[d.Request.Subtype]; ok {
				response["response"] = json.RawMessage(body)
			}
			if msg, ok := f.refuse[d.Request.Subtype]; ok {
				response = map[string]any{"subtype": "error", "request_id": d.RequestID, "error": msg}
			}
			if hook := f.controlReplyHook; hook != nil {
				subtype := d.Request.Subtype
				h.stream.push(func() { hook(subtype) })
			}
			answer, _ := json.Marshal(map[string]any{"type": "control_response", "response": response})
			f.appendLocked(h, wsholder.Event{Event: "output", Stream: "stdout", Data: append(answer, '\n')})
		}
	}
	if len(acpRequests) > 0 {
		acp := f.acp
		f.mu.Unlock()
		var answers [][]byte
		for _, r := range acpRequests {
			result, errMsg, ok := acp(id, r.Method, r.Params)
			if !ok {
				continue
			}
			answer := map[string]any{"jsonrpc": "2.0", "id": r.ID, "result": json.RawMessage(result)}
			if errMsg != "" {
				answer = map[string]any{"jsonrpc": "2.0", "id": r.ID, "error": map[string]any{"code": -32603, "message": errMsg}}
			}
			raw, _ := json.Marshal(answer)
			answers = append(answers, append(raw, '\n'))
		}
		f.mu.Lock()
		for _, raw := range answers {
			f.appendLocked(h, wsholder.Event{Event: "output", Stream: "stdout", Data: raw})
		}
	}
	if eof && !h.exited && f.wedged[id] == nil {
		// A harness ends when its input does.
		h.exited = true
		code := 0
		f.appendLocked(h, wsholder.Event{Event: "exit", ExitCode: &code})
	}
	onInput := f.onInput
	f.mu.Unlock()
	if onInput != nil {
		onInput(id, data, eof)
	}
	return f.call(id, "input")
}

// CaptureNote is the holder's capture_note operation: a holder whose child
// was spawned with a frame capture takes the note, any other answers false.
func (f *fakeHolders) CaptureNote(id, text string) (bool, error) {
	f.mu.Lock()
	f.captureCalls++
	hook := f.captureHook
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err := f.call(id, "capture_note"); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.holders[id]
	if h == nil {
		return false, wsholder.ErrDetached
	}
	if h.spec == nil || h.spec.HTTP2Capture == nil {
		return false, nil
	}
	h.notes = append(h.notes, text)
	return true, nil
}

// captureCallCount is the number of CaptureNote calls begun.
func (f *fakeHolders) captureCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.captureCalls
}

// captureNotes are the capture notes holder id took.
func (f *fakeHolders) captureNotes(id string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if h := f.holders[id]; h != nil {
		return slices.Clone(h.notes)
	}
	return nil
}

func (f *fakeHolders) Status(id string) (wsholder.AttachInfo, error) {
	if err := f.call(id, "status"); err != nil {
		return wsholder.AttachInfo{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusErr != nil {
		return wsholder.AttachInfo{}, f.statusErr
	}
	h := f.holders[id]
	if h == nil {
		return wsholder.AttachInfo{}, wsholder.ErrDetached
	}
	return wsholder.AttachInfo{Protocol: 1, Child: wsholder.ChildStatus{State: "running", PID: h.pid}, FirstSeq: uint64(h.first + 1), NextSeq: uint64(len(h.ring) + 1)}, nil
}

func (f *fakeHolders) Stop(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.holders[id]
	if h == nil {
		return wsholder.ErrUnknownHolder
	}
	f.ops = append(f.ops, "stop "+id)
	if f.stopErr != nil {
		return f.stopErr
	}
	if err := f.wedged[id]; err != nil {
		return err
	}
	if h.stream != nil {
		h.stream.kill()
	}
	delete(f.holders, id)
	f.stopped[id] = true
	return nil
}

// out is one line the holder's child wrote to its output.
func (f *fakeHolders) out(id string, lines ...string) {
	f.mu.Lock()
	h := f.holders[id]
	if h == nil {
		stopped := f.stopped[id]
		f.mu.Unlock()
		if stopped {
			return
		}
		f.t.Errorf("fakeHolders.out: unknown holder %q (never created)", id)
		return
	}
	defer f.mu.Unlock()
	for _, line := range lines {
		f.appendLocked(h, wsholder.Event{Event: "output", Stream: "stdout", Data: []byte(line + "\n")})
	}
}

// outRaw is a record of the child's output as the holder read it: data
// with no line end is a partial record, the rest of its line follows.
func (f *fakeHolders) outRaw(id, data string, partial bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.appendLocked(f.holders[id], wsholder.Event{Event: "output", Stream: "stdout", Data: []byte(data), Partial: partial})
}

// trim drops the holder's records up to sequence upto from its ring, as
// the ring's byte budget does.
func (f *fakeHolders) trim(id string, upto int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holders[id].first = upto
}

// gapOnReplay makes the next replay report the records from..to-1 as a
// gap, as when they leave the ring while the replay streams.
func (f *fakeHolders) gapOnReplay(id string, from, to uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.holders[id]
	h.lostFrom, h.lostTo = from, to
}

// launchRing is the ring size the holder was launched with (0: the
// manager's default).
func (f *fakeHolders) launchRing(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.holders[id].ringBytes
}

func (f *fakeHolders) launchSkip(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.holders[id].ringSkip
}

// exit ends the holder's child from its side.
func (f *fakeHolders) exit(id string, code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.holders[id]
	h.exited = true
	f.appendLocked(h, wsholder.Event{Event: "exit", ExitCode: &code})
}

// restart is the daemon's end: every connection closes, and the holders
// run on for the next daemon to find.
// newStreamLocked makes a holder's delivery stream and remembers it for
// drain, killed or not.
func (f *fakeHolders) newStreamLocked() *fakeStream {
	s := newFakeStream(f.t)
	f.streams = append(f.streams, s)
	return s
}

// drain waits for every stream the holders ever had to deliver what it was
// given (or, if killed, to stop).
func (f *fakeHolders) drain() {
	f.mu.Lock()
	streams := slices.Clone(f.streams)
	f.mu.Unlock()
	for _, s := range streams {
		s.drain()
	}
}

func (f *fakeHolders) restart() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sinks = nil
	for _, h := range f.holders {
		if h.stream != nil {
			h.stream.kill()
		}
		h.attached, h.stream, h.known = false, nil, false
	}
}

// vanish removes a holder as if it ended while no daemon ran.
func (f *fakeHolders) vanish(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if h := f.holders[id]; h != nil && h.stream != nil {
		h.stream.kill()
	}
	delete(f.holders, id)
}

func (f *fakeHolders) opList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ops)
}

func (f *fakeHolders) opCount(prefix string) int {
	n := 0
	for _, op := range f.opList() {
		if strings.HasPrefix(op, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeHolders) timedOut() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.timeouts
}

func (f *fakeHolders) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// inputs lists the lines written to the holder's child whose "type" is
// kind (every line for an empty kind), oldest first.
//
// Every writable turn carries the HTTP hint. It is dropped here so that
// exact-input tests keep stating only their own subject; rawInputs keeps it.
func (f *fakeHolders) inputs(id, kind string) []string {
	out := f.rawInputs(id, kind)
	for i := range out {
		out[i] = withoutCurlAmbient(out[i])
	}
	return out
}

func (f *fakeHolders) rawInputs(id, kind string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.holders[id]
	if h == nil {
		return nil
	}
	var out []string
	for _, line := range h.inputs {
		var d struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(line), &d)
		if kind == "" || d.Type == kind {
			out = append(out, line)
		}
	}
	return out
}

// withoutCurlAmbient removes the per-turn HTTP hint from turn text, plain or
// inside a JSON line, and the ambient block when the hint was all it held.
func withoutCurlAmbient(text string) string {
	for _, hint := range []string{curlLeadAmbient, curlChildAmbient} {
		for _, part := range []string{"\n\n" + ambientBlock(hint), ambientBlock(hint), "\n" + hint} {
			var plain bytes.Buffer
			enc := json.NewEncoder(&plain)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(part)
			for _, form := range []string{part, strings.Trim(jsonLine(part), `"`), strings.Trim(strings.TrimSpace(plain.String()), `"`)} {
				text = strings.ReplaceAll(text, form, "")
			}
		}
	}
	return text
}

// acpInputs are the params of the ACP lines of method written to the
// holder's child, oldest first.
func (f *fakeHolders) acpInputs(id, method string) []json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.holders[id]
	if h == nil {
		return nil
	}
	var out []json.RawMessage
	for _, line := range h.inputs {
		var d struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal([]byte(withoutCurlAmbient(line)), &d) == nil && d.Method == method {
			out = append(out, d.Params)
		}
	}
	return out
}

func (f *fakeHolders) spawned(id string) wsholder.SpawnSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	if h := f.holders[id]; h != nil && h.spec != nil {
		return *h.spec
	}
	return wsholder.SpawnSpec{}
}

func (f *fakeHolders) records(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if h := f.holders[id]; h != nil {
		return len(h.ring)
	}
	return 0
}

type fakeLeadKeys struct {
	mu      sync.Mutex
	n       int
	ensured []string
	rootErr error
	// sessions are the terminal lead sessions LeadSession finds, by
	// reply-id.
	sessions map[string]LeadSession
}

func (k *fakeLeadKeys) LeadSession(root, replyID string) (LeadSession, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	ls, ok := k.sessions[replyID]
	if !ok || ls.Root != root {
		return LeadSession{}, false
	}
	return ls, true
}

func (k *fakeLeadKeys) LeadRoot(root string) (string, error) {
	if k.rootErr != nil {
		return "", k.rootErr
	}
	return root, nil
}

func (k *fakeLeadKeys) MintLead(string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.n++
	return fmt.Sprintf("lead-key-%d", k.n), nil
}

func (k *fakeLeadKeys) EnsureLead(_, key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.ensured = append(k.ensured, key)
	return nil
}

// fakeMail is a LeadMail a test delivers into. A drained message whose
// sender relates to the session (Drain's relation) reads "(<relation>) "
// before its text.
type fakeParkedWatch struct {
	changed func()
	stopped bool
	fired   bool
}

type fakeMail struct {
	mu      sync.Mutex
	watches map[string]func()
	parked  map[string][]*fakeParkedWatch
	queued  map[string][]ClaimedMail
	stops   int
	// drains counts Drain calls.
	drains int
}

func newFakeMail() *fakeMail {
	return &fakeMail{
		watches: map[string]func(){},
		parked:  map[string][]*fakeParkedWatch{},
		queued:  map[string][]ClaimedMail{},
	}
}

func (m *fakeMail) Watch(_, key string, changed func()) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.watches[key] = changed
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.stops++
		delete(m.watches, key)
	}
}

func (m *fakeMail) registerParked(key string, changed func(), extraPending bool) (*fakeParkedWatch, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if extraPending || len(m.queued[key]) > 0 {
		return nil, true
	}
	if m.parked == nil {
		m.parked = map[string][]*fakeParkedWatch{}
	}
	w := &fakeParkedWatch{changed: changed}
	m.parked[key] = append(m.parked[key], w)
	return w, false
}

func (m *fakeMail) stopParked(key string, w *fakeParkedWatch) {
	if w == nil {
		return
	}
	m.mu.Lock()
	w.stopped = true
	list := m.parked[key]
	for i, item := range list {
		if item == w {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(m.parked, key)
	} else {
		m.parked[key] = list
	}
	m.mu.Unlock()
}

func (m *fakeMail) takeParkedLocked(key string) []func() {
	list := m.parked[key]
	if len(list) == 0 {
		return nil
	}
	delete(m.parked, key)
	var out []func()
	for _, w := range list {
		if w.stopped || w.fired || w.changed == nil {
			continue
		}
		w.fired = true
		out = append(out, w.changed)
	}
	return out
}

// WatchParked implements ParkedMailWatcher per runner_park.go: it tracks parked
// watches separately from resident Watch, fires once immediately outside locks
// if key already holds mail, fires once outside locks on delivery, and honors
// stop without affecting resident watch or stop counts.
func (m *fakeMail) WatchParked(_, key string, changed func()) func() {
	w, fireNow := m.registerParked(key, changed, false)
	if fireNow {
		if changed != nil {
			changed()
		}
		return func() {}
	}
	return func() {
		m.stopParked(key, w)
	}
}

func (m *fakeMail) Drain(_, key string, relation func(string) string) ([]ClaimedMail, error) {
	m.mu.Lock()
	m.drains++
	out := m.queued[key]
	delete(m.queued, key)
	m.mu.Unlock()
	for i := range out {
		if relation == nil {
			continue
		}
		if rel := relation(out[i].Sender); rel != "" {
			out[i].Text = "(" + rel + ") " + out[i].Text
		}
	}
	return out, nil
}

// Return puts claimed mail back at the head of key's mailbox.
func (m *fakeMail) Return(_, key string, texts []string) error {
	m.mu.Lock()
	back := make([]ClaimedMail, 0, len(texts))
	for _, text := range texts {
		back = append(back, ClaimedMail{Text: text})
	}
	m.queued[key] = append(back, m.queued[key]...)
	var parked []func()
	if len(m.queued[key]) > 0 {
		parked = m.takeParkedLocked(key)
	}
	m.mu.Unlock()
	for _, fn := range parked {
		fn()
	}
	return nil
}

// waiting is key's mailbox as a claim would find it; watched whether a
// watch runs for key; drains how many claims were made.
func (m *fakeMail) waiting(key string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, cm := range m.queued[key] {
		out = append(out, cm.Text)
	}
	return out
}

func (m *fakeMail) watched(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.watches[key] != nil
}

func (m *fakeMail) drainCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.drains
}

// deliver puts mail with no sender in key's mailbox and tells its watcher,
// if any.
func (m *fakeMail) deliver(key string, texts ...string) {
	for _, text := range texts {
		m.deliverFrom(key, "", text)
	}
}

// deliverFrom puts mail from sender (a reply-id) in key's mailbox and
// tells its watcher, if any.
func (m *fakeMail) deliverFrom(key, sender, text string) {
	m.mu.Lock()
	m.queued[key] = append(m.queued[key], ClaimedMail{Text: text, Sender: sender})
	changed := m.watches[key]
	parked := m.takeParkedLocked(key)
	m.mu.Unlock()
	if changed != nil {
		changed()
	}
	for _, fn := range parked {
		fn()
	}
}

// deliverBatch puts mail in key's mailbox and tells its watcher once, so
// one claim takes it all.
func (m *fakeMail) deliverBatch(key string, mail ...ClaimedMail) {
	m.mu.Lock()
	m.queued[key] = append(m.queued[key], mail...)
	changed := m.watches[key]
	var parked []func()
	if len(m.queued[key]) > 0 {
		parked = m.takeParkedLocked(key)
	}
	m.mu.Unlock()
	if changed != nil {
		changed()
	}
	for _, fn := range parked {
		fn()
	}
}

func (m *fakeMail) stopped() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stops
}

// peekingMail is a fakeMail that is also a MailPeeker, so the runner
// debounces child-only mail through it; plain fakeMail is never debounced.
// It counts the peeks per key: a peek is the fixture event proving that
// mailChanged ran its debounce gate.
type peekingMail struct {
	*fakeMail
	peekMu sync.Mutex
	peeks  map[string]int
}

func newPeekingMail() *peekingMail {
	return &peekingMail{fakeMail: newFakeMail(), peeks: map[string]int{}}
}

// PeekMailSenders is key's queued senders, oldest first, as Drain would
// claim them.
func (m *peekingMail) PeekMailSenders(_, key string) ([]string, error) {
	m.mu.Lock()
	var senders []string
	for _, cm := range m.queued[key] {
		senders = append(senders, cm.Sender)
	}
	m.mu.Unlock()
	m.peekMu.Lock()
	m.peeks[key]++
	m.peekMu.Unlock()
	return senders, nil
}

// peekCount is how often key's mailbox was peeked.
func (m *peekingMail) peekCount(key string) int {
	m.peekMu.Lock()
	defer m.peekMu.Unlock()
	return m.peeks[key]
}

func TestFakeMailWatchParked(t *testing.T) {
	t.Parallel()
	var _ ParkedMailWatcher = newFakeMail()
	var _ ParkedMailWatcher = newPeekingMail()

	t.Run("queued_on_registration_fires_once_outside_lock", func(t *testing.T) {
		t.Parallel()
		m := newFakeMail()
		m.deliver("k1", "already queued")
		var calls int
		var drained []ClaimedMail
		stop := m.WatchParked("", "k1", func() {
			calls++
			var err error
			drained, err = m.Drain("", "k1", nil)
			if err != nil {
				t.Fatalf("Drain inside WatchParked: %v", err)
			}
		})
		if calls != 1 {
			t.Fatalf("calls = %d, want 1", calls)
		}
		if len(drained) != 1 || drained[0].Text != "already queued" {
			t.Fatalf("drained = %+v, want already queued", drained)
		}
		if m.watched("k1") {
			t.Fatal("WatchParked marked resident watched true")
		}
		stop()
		if m.stopped() != 0 {
			t.Fatalf("stopped = %d, want 0", m.stopped())
		}
		m.deliver("k1", "later")
		if calls != 1 {
			t.Fatalf("calls after later delivery = %d, want 1", calls)
		}
	})

	t.Run("separate_from_resident_watch_and_honors_once_and_stop", func(t *testing.T) {
		t.Parallel()
		pm := newPeekingMail()
		var residentCalls, parkedCalls int
		stopResident := pm.Watch("", "k1", func() { residentCalls++ })
		if !pm.watched("k1") {
			t.Fatal("resident Watch not recorded")
		}
		stopParked := pm.WatchParked("", "k1", func() {
			parkedCalls++
			// Lock must be released before parked callback runs.
			_ = pm.waiting("k1")
		})
		if parkedCalls != 0 {
			t.Fatalf("parkedCalls before delivery = %d, want 0", parkedCalls)
		}
		stopResident()
		if pm.watched("k1") || pm.stopped() != 1 {
			t.Fatalf("resident watch state after stop: watched=%v stops=%d", pm.watched("k1"), pm.stopped())
		}
		pm.deliverFrom("k1", "child", "one")
		pm.deliverBatch("k1", ClaimedMail{Text: "two"})
		if parkedCalls != 1 || residentCalls != 0 {
			t.Fatalf("parkedCalls=%d residentCalls=%d, want 1 and 0", parkedCalls, residentCalls)
		}
		stopParked()
		stopParked()
		if pm.stopped() != 1 {
			t.Fatalf("parked stop incremented resident stops: %d", pm.stopped())
		}

		// Stopped before delivery never fires.
		var stoppedCalls int
		stopBefore := pm.WatchParked("", "k2", func() { stoppedCalls++ })
		stopBefore()
		pm.deliver("k2", "after stop")
		if stoppedCalls != 0 {
			t.Fatalf("stoppedCalls = %d, want 0", stoppedCalls)
		}
	})
}

// logBuffer is a daemon log several goroutines write.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// leadHarness runs lead conversations through the real backends over a
// fake holder host: nothing is executed, and the test writes the harness's
// output lines itself.
type leadHarness struct {
	// whiteboardDefault keeps the production default (new leads start in
	// whiteboard-only mode) instead of the harness' mode-off default.
	whiteboardDefault bool
	endpoint          string
	// execJobs, when set, is bound as the hosted exec jobs of every runner
	// the harness starts.
	execJobs ExecJobs
	t        *testing.T
	dir      string
	root     string
	opts     Options
	holders  *fakeHolders
	keys     *fakeLeadKeys
	mail     *fakeMail
	log      *logBuffer
	runner   *Runner
	syncs    int
	// notes counts the runner's page notifications.
	notes atomic.Int64
	// onScanned, when set, becomes the onScanned hook of every runner the
	// harness starts (see gateScanned).
	onScanned func()
}

// leadDaemonEnv is the daemon's own environment in a lead test: a harness
// session's, with a mailbox identity and hosted-session variables of its
// own that no spawned session may inherit.
var leadDaemonEnv = []string{
	"PATH=/bin", "HOME=/h", "CLAUDECODE=1", "CLAUDE_CONFIG_DIR=/claude",
	"WS_MAILBOX=lead@elsewhere", "WS_MAILBOX_AUTO=1", "WS_MCP_ROOT=/elsewhere", "WS_RSRC=/rsrc",
	"WS_HOSTED_SESSION=1", "WS_HOSTED_SESSION_KEY=the-daemons-own", "WS_HOSTED_SESSION_ROW=/elsewhere/row.json",
	"WS_PI_ROLE=parent",
}

func newLeadHarness(t *testing.T) *leadHarness {
	t.Helper()
	h := &leadHarness{t: t, dir: t.TempDir(), root: t.TempDir(), holders: newFakeHolders(t), keys: &fakeLeadKeys{}, mail: newFakeMail(), log: &logBuffer{}}
	// The backends' commands name no real file. On Windows harnessCommand
	// resolves even a set command through lookPath (to find a .cmd shim to
	// unwrap), which a missing file fails; the holders are fakes, so
	// nothing ever runs the command.
	lookup := func(file string) (string, error) { return file, nil }
	// Every send and restart in this harness shares the same envelope time.
	now := time.Now()
	h.opts = Options{
		environ:        func() []string { return slices.Clone(leadDaemonEnv) },
		lookPath:       lookup,
		binaryResolver: stubHarnessResolver(lookup),
		DaemonVersion:  hostedPluginTestVersion,
		Now:            func() time.Time { return now },
		Dir:            h.dir,
		Backends:       map[string]BackendRegistration{BackendClaude: {Backend: ClaudeBackend{Command: fakeHarness("claude")}, Permission: builtinPermission(BackendClaude), Lifecycle: builtinLifecycle(BackendClaude), LeadProfile: LeadProfileClaude, PermissionModes: LeadPermissionModes, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendClaude), WorkerHTTPMCP: true}},
		Keys:           &fakeKeys{},
		Config:         testConfig(t),
		Log:            h.log,
		Holders:        h.holders,
		LeadKeys:       h.keys,
		Mail:           h.mail,
		// A Claude lead runs the daemon's ws-mcp as its ws server and is
		// refused a start without one.
		WSMCP:     hostedLeadLauncher(hostedPluginTestVersion),
		heartbeat: 50 * time.Millisecond,
	}
	// Every harness PID a test writes (4002, 9001, ...) is dead unless the
	// test marks it alive: the real process table of a CI runner can hold
	// any of them.
	h.opts.Alive = (&processTable{}).check
	return h
}

// fakeHarness is the command the lead harnesses register for harness name:
// a path no file answers to, because the fake holder never runs it. The
// path must be absolute on the host: harnessBinaryOf fingerprints a program
// only when filepath.IsAbs holds, and "/opt/harness/x" has no drive letter,
// so on Windows it is rooted but not absolute, fingerprints as unresolved
// and the exec cutover's version gate (execCutoverFor) refuses every start.
func fakeHarness(name string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(`C:\opt\harness`, name)
	}
	return "/opt/harness/" + name
}

// hostedLeadLauncher stands in for the daemon's ws-mcp command
// (agentMCPCommand in cmd/ws-mcp): the selected package staged from build inputs
// at each process start, its launcher and its selection warning.
// The command names no real file; the holders are fakes.
func hostedLeadLauncher(version string) func(string) (MCPCommand, error) {
	return func(root string) (MCPCommand, error) {
		name, warning, err := ResolveHostedPackage()
		if err != nil {
			return MCPCommand{}, err
		}
		stateDir, err := wsdashboard.Dir("")
		if err != nil {
			return MCPCommand{}, err
		}
		plugin, err := wspackage.StageHosted(name, stateDir)
		if err != nil {
			return MCPCommand{}, err
		}
		return MCPCommand{Command: "/opt/harness/python3", Args: []string{filepath.Join(plugin, "bin", "ws-mcp-launcher.py"), "serve", "--stdio"},
			Plugin: plugin, PluginWarning: warning, Env: map[string]string{"WS_RSRC_ROOT": filepath.Join(plugin, "rsrc"), "WS_MCP_PROJECT_ROOT": root}}, nil
	}
}

// leadMCPServer is the ws server entry of a Claude lead's --mcp-config.
func leadMCPServer(t *testing.T, argv []string) map[string]any {
	t.Helper()
	raw, ok := flagValue(argv, "--mcp-config")
	if !ok {
		t.Fatalf("a Claude lead's launch carries no --mcp-config: %v", argv)
	}
	if !strings.HasPrefix(strings.TrimSpace(raw), "{") {
		data, err := os.ReadFile(raw)
		if err != nil {
			t.Fatal(err)
		}
		raw = string(data)
	}
	var cfg struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.MCPServers) != 1 || cfg.MCPServers[ReservedMCPServer] == nil {
		t.Fatalf("--mcp-config must hold the ws server alone: %s", raw)
	}
	return cfg.MCPServers[ReservedMCPServer]
}

// leadLauncherPlugin is the hosted package whose launcher a Claude lead's
// stdio ws server runs (hostedLeadLauncher).
func leadLauncherPlugin(t *testing.T, argv []string) string {
	t.Helper()
	server := leadMCPServer(t, argv)
	args, _ := server["args"].([]any)
	if server["type"] != "stdio" || len(args) == 0 {
		t.Fatalf("the lead's ws server is not the stdio launcher: %v", server)
	}
	launcher, _ := args[0].(string)
	return filepath.Dir(filepath.Dir(launcher))
}

// start starts a runner over the harness's directory and holders, as a
// daemon start does.
func (h *leadHarness) start() *leadHarness {
	h.runner = NewRunner(h.opts)
	h.runner.onScanned = h.onScanned
	if h.endpoint != "" {
		h.runner.SetEndpoint(h.endpoint)
	}
	h.runner.Start(func(string, string) { h.notes.Add(1) })
	if h.execJobs != nil {
		h.runner.BindExecJobs(h.execJobs)
	}
	h.t.Cleanup(h.runner.Close)
	// Runs before Close: the holders' streams deliver on goroutines of their
	// own, and what they still have to deliver must not outlive the test (it
	// would race with the package-global changes of the next one).
	h.t.Cleanup(h.holders.drain)
	return h
}

// gateScan holds the next runner's first holder scan until release is
// called; entered is closed once the scan waits. A test defers release, so
// a failure before it does not leave the runner's Close waiting on the
// scan.
func (h *leadHarness) gateScan() (entered <-chan struct{}, release func()) {
	in, gate := make(chan struct{}), make(chan struct{})
	var first, released sync.Once
	h.holders.set(func() {
		h.holders.scanHook = func() { first.Do(func() { close(in); <-gate }) }
	})
	return in, func() { released.Do(func() { close(gate) }) }
}

// gateScanned holds the next runner's startup goroutine right after
// markScanned, before the startup scan's reconcile pass and its
// processless kicks, until release is called; entered is closed once it
// waits. Call it before the harness starts the runner. A test defers
// release, so a failure before it does not leave the runner's Close
// waiting on the startup goroutine.
func (h *leadHarness) gateScanned() (entered <-chan struct{}, release func()) {
	in, gate := make(chan struct{}), make(chan struct{})
	var first, released sync.Once
	h.onScanned = func() { first.Do(func() { close(in); <-gate }) }
	return in, func() { released.Do(func() { close(gate) }) }
}

// wait fails the test unless ch is closed within a few seconds.
func wait(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	wstestutil.WaitSignal(t, what, ch)
}

// restart ends the daemon (its conversations' processes run on under
// their holders) and starts the next one.
func (h *leadHarness) restart() {
	h.runner.Close()
	h.holders.restart()
	h.start()
}

func (h *leadHarness) lead(backend string, opts LeadOptions) State {
	h.t.Helper()
	if opts.WhiteboardFirst == nil && !opts.WhiteboardSidecar && !h.whiteboardDefault {
		// Whiteboard-only mode now changes only through the explicit toggle,
		// so tests that expect plain turn input start with the mode off; those
		// exercising the mode pass WhiteboardFirst explicitly.
		off := false
		opts.WhiteboardFirst = &off
	}
	st, err := h.runner.CreateLead(backend, h.root, opts)
	if err != nil {
		h.t.Fatalf("CreateLead(%s): %v", backend, err)
	}
	return st
}

func (h *leadHarness) state(id string) State {
	h.t.Helper()
	st, err := h.runner.Get(id)
	if err != nil {
		h.t.Fatalf("Get: %v", err)
	}
	return st
}

func (h *leadHarness) send(id, text string) {
	h.t.Helper()
	if _, err := h.runner.Send(id, text); err != nil {
		h.t.Fatalf("Send: %v", err)
	}
	// Send returns before the loop takes the message; the loop takes an
	// inbox change before the next request, so once a request ran, the
	// message was submitted or held. A harness line the test writes next
	// would otherwise race the message: an idle line handled first ends
	// no turn, and the message's turn then never ends.
	h.quiesce(id)
}

func (h *leadHarness) readRecord(id string) (Record, error) {
	if h.runner != nil && h.runner.meta != nil {
		snap, err := h.runner.meta.Load(context.Background())
		if err == nil {
			if ar, ok := snap.Records[id]; ok {
				var rec Record
				if err := json.Unmarshal(ar.JSON, &rec); err != nil {
					return Record{}, err
				}
				return rec, nil
			}
			return Record{}, os.ErrNotExist
		}
	}
	return readRecord(wsdashboard.SessionDir(h.dir, id))
}

func (h *leadHarness) record(id string) Record {
	h.t.Helper()
	return readEventually(h.t, "read the record", func() (Record, error) { return h.readRecord(id) })
}

// quiesce waits until the conversation's loop finished the step it is in.
// A step writes the record, the row, the ring, and the snapshot one after
// the other, and sends to the process in between, so what a test saw of
// one (a record naming the holder, a turn's input, an idle state) does not
// mean the rest is written yet; on Windows, where each replace is slower,
// a read in that gap is common.
func (h *leadHarness) quiesce(id string) {
	h.t.Helper()
	c := h.runner.conv(id)
	if c == nil {
		return
	}
	done := make(chan struct{})
	go func() { c.do(func() {}); close(done) }()
	wait(h.t, "the conversation's loop to finish its step", done)
}

// holder waits for the conversation to run under a holder and returns its
// id.
func (h *leadHarness) holder(id string) string {
	h.t.Helper()
	var holder string
	wstestutil.Wait(h.t, "a process under a holder", func() (bool, string) {
		rec, err := h.readRecord(id)
		holder = rec.HolderID
		lastError := ""
		if c := h.runner.resident(id); c != nil {
			lastError = c.lastError()
		}
		return err == nil && holder != "" && rec.HostPID != 0,
			fmt.Sprintf("holder=%q pid=%d read=%v start error=%q log=%s", holder, rec.HostPID, err, lastError, h.log.String())
	})
	h.quiesce(id)
	return holder
}

// mailSettled waits until no mail check of the conversation is pending.
// A delivery can cause two: the conversation's first check (startConv) may
// meet it, and the delivery's own signal then checks again, kicking a
// start for the claimed, undelivered mail. Both signals are sent before
// deliver returns, so once none is pending no check, and no start for that
// mail, comes before the next signal. A test that makes a start fail and
// then clears the failure waits for this first, or the second check may
// start a process it did not expect.
func (h *leadHarness) mailSettled(id string) {
	h.t.Helper()
	c := h.runner.conv(id)
	eventually(h.t, "the mail checks to settle", func() bool {
		pending := true
		c.do(func() { pending = len(c.mailC) > 0 })
		return !pending
	})
}

// ring is the conversation's ring file, oldest entry first.
func (h *leadHarness) ring(id string) []wslive.RingEntry {
	h.t.Helper()
	h.quiesce(id)
	recs := readEventually(h.t, "read the ring", func() ([]wslive.RingRecord, error) {
		return wslive.ReadRing(wslive.RingDir(wsdashboard.SessionDir(h.dir, id)))
	})
	var out []wslive.RingEntry
	for _, rec := range recs {
		out = append(out, rec.RingEntry)
	}
	return out
}

func (h *leadHarness) snapshot(id string) wslive.Snapshot {
	h.t.Helper()
	h.quiesce(id)
	return readEventually(h.t, "read the snapshot", func() (wslive.Snapshot, error) {
		return wslive.ReadSnapshot(wslive.SnapshotPath(wsdashboard.SessionDir(h.dir, id)))
	})
}

// sync waits until the runner applied every line written to the holder so
// far: it writes a background task count no other line carries, waits for
// the state to show it, and takes it back. A holder's replay does not
// satisfy it, since each call's count is its own.
func (h *leadHarness) sync(id, holder string) {
	h.t.Helper()
	h.syncs++
	n := 100 + h.syncs
	h.holders.out(holder, tasksLine(n))
	eventually(h.t, "the stream to be applied", func() bool { return h.state(id).BackgroundTasks == n })
	h.holders.out(holder, tasksLine(0))
	eventually(h.t, "the stream to be applied", func() bool { return h.state(id).BackgroundTasks == 0 })
}

// userInputs are the texts of the user turns written to the holder's child.
func (h *leadHarness) userInputs(holder string) []string {
	var out []string
	for _, line := range h.holders.inputs(holder, "user") {
		var d struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		_ = json.Unmarshal([]byte(line), &d)
		out = append(out, d.Message.Content)
	}
	return out
}

func jsonLine(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// Lines a claude lead's harness writes, in the shapes the recordings show.
func stateLine(state string) string {
	return jsonLine(map[string]any{"type": "system", "subtype": "session_state_changed", "state": state})
}

func initLine(session, mode string) string {
	return jsonLine(map[string]any{"type": "system", "subtype": "init", "session_id": session, "permissionMode": mode})
}

func statusModeLine(mode string) string {
	return jsonLine(map[string]any{"type": "system", "subtype": "status", "status": nil, "permissionMode": mode})
}

func replyLine(uuid, text string) string {
	return jsonLine(map[string]any{"type": "assistant", "uuid": uuid, "message": map[string]any{"id": "msg-" + uuid, "content": []map[string]any{{"type": "text", "text": text}}}})
}

func toolUseLine(uuid, toolUse string) string {
	return jsonLine(map[string]any{"type": "assistant", "uuid": uuid, "message": map[string]any{"id": "msg-" + uuid, "content": []map[string]any{{"type": "tool_use", "id": toolUse, "name": "Bash", "input": map[string]any{"command": "echo hi"}}}}})
}

func canUseToolLine(request, toolUse string) string {
	return jsonLine(map[string]any{"type": "control_request", "request_id": request, "request": map[string]any{"subtype": "can_use_tool", "tool_name": "Bash", "input": map[string]any{"command": "echo hi"}, "description": "Print hi", "tool_use_id": toolUse}})
}

func toolResultLine(toolUse string) string {
	return jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []map[string]any{{"type": "tool_result", "tool_use_id": toolUse, "content": "hi"}}}})
}

func resultLine() string {
	return jsonLine(map[string]any{"type": "result", "subtype": "success", "is_error": false, "num_turns": 1})
}

func tasksLine(n int) string {
	tasks := make([]map[string]any, n)
	for i := range tasks {
		tasks[i] = map[string]any{"id": fmt.Sprintf("task-%d", i)}
	}
	return jsonLine(map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": tasks})
}

// turn is a whole turn's output on a harness that emits session states.
func turnLines(session, uuid, text string) []string {
	return []string{stateLine(HarnessRunning), initLine(session, "auto"), replyLine(uuid, text), resultLine(), stateLine(HarnessIdle)}
}

// runLead creates a claude lead, sends its first message, and returns the
// conversation and the holder its process runs under once the message is
// written: the holder is recorded before the message is taken from the
// inbox, so a message sent before then would join the first turn.
func (h *leadHarness) runLead(text string) (id, holder string) {
	h.t.Helper()
	id = h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, text)
	holder = h.holder(id)
	want := h.envelopes(text)
	if h.whiteboardDefault && len(want) == 1 {
		want = []string{want[0] + "\n\n" + ambientBlock(whiteboardFirstDirective)}
	}
	eventually(h.t, "the first message", func() bool { return slices.Equal(h.userInputs(holder), want) })
	return id, holder
}

// globalProfile writes a profile into the user's (global) config.
func (h *leadHarness) globalProfile(name, raw string) {
	h.t.Helper()
	writeStructured(h.t, filepath.Join(h.opts.Config.ConfigHome, "config.json"), map[string]string{ProfilePrefix + name: raw})
}

func isConflict(err error) bool {
	var re *requestError
	return errors.As(err, &re) && re.status == 409
}

type recordedReplies struct {
	answers []string
	sent    []map[string]any
}

func (r *recordedReplies) answer(id string, _ controlAnswer) { r.answers = append(r.answers, id) }
func (r *recordedReplies) send(v any) {
	raw, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	r.sent = append(r.sent, m)
}
