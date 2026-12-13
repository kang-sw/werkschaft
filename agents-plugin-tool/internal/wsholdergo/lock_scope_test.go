package wsholdergo

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type marshalProbe func() ([]byte, error)

func (f marshalProbe) MarshalJSON() ([]byte, error) { return f() }

func TestReplyMarshalingOutsideServiceLock(t *testing.T) {
	for _, deferred := range []bool{false, true} {
		name := "send"
		if deferred {
			name = "atomic_queue"
		}
		t.Run(name, func(t *testing.T) {
			s, err := NewService(Options{Endpoint: endpoint()})
			if err != nil {
				t.Fatal(err)
			}
			a, b := net.Pipe()
			c := newServerConn(s, a)
			defer b.Close()
			defer c.close()
			probe := marshalProbe(func() ([]byte, error) {
				if !s.mu.TryLock() {
					t.Error("marshaling held Service.mu")
				} else {
					s.mu.Unlock()
				}
				return []byte(`{"checked":true}`), nil
			})
			if deferred {
				s.mu.Lock()
				c.enqueueReplyLocked(1, probe, nil, nil)
				s.mu.Unlock()
			} else {
				c.send(1, probe, nil, nil)
			}
			done := make(chan struct{})
			go func() { c.writer(); close(done) }()
			var r reply
			if err := readFrame(bufio.NewReader(b), &r); err != nil {
				t.Fatal(err)
			}
			if r.RequestID != 1 || string(r.Result) != `{"checked":true}` {
				t.Fatalf("reply=%+v", r)
			}
			c.close()
			wstestutil.WaitSignal(t, "writer joined", done)
		})
	}
}

func TestFilterMatchingLeavesServiceLockFree(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once, enterOnce sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	filtered := &child{id: "filtered", skip: regexp.MustCompile("skip"), ring: outputRing{next: 1, limit: 1 << 20}}
	filtered.beforeSkipMatch = func() {
		if !s.mu.TryLock() {
			t.Error("matching held Service.mu")
		} else {
			s.mu.Unlock()
		}
		enterOnce.Do(func() { close(entered); <-release })
	}
	go func() {
		s.readOutput(filtered, &scriptedPipe{chunks: [][]byte{[]byte("skip\nkept")}}, "stdout")
		close(finished)
	}()
	wstestutil.WaitSignal(t, "filter entered", entered)
	other := &child{id: "other", ring: outputRing{next: 1, limit: 1 << 20}}
	ingested := make(chan struct{})
	go func() {
		s.mu.Lock()
		s.appendOutputLocked(other, "stdout", []byte("unrelated\n"), false)
		s.mu.Unlock()
		close(ingested)
	}()
	wstestutil.WaitSignal(t, "unrelated child ingested while matching blocked", ingested)
	unblock()
	wstestutil.WaitSignal(t, "filter reader joined", finished)
	if len(filtered.ring.records) != 1 || string(filtered.ring.records[0].event.Data) != "kept" {
		t.Fatal("filter result changed")
	}
}

func TestDeferredReplyControlPriorityAndActivation(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	c := newServerConn(s, a)
	defer b.Close()
	defer c.close()
	ch := &child{id: "child", state: "running", ring: outputRing{next: 1, limit: 1 << 20}}
	s.mu.Lock()
	s.appendOutputLocked(ch, "stdout", []byte("output"), false)
	sub := s.attachLocked(c, ch, 1)
	c.enqueueReplyLocked(1, Fence{AttachmentEpoch: sub.epoch}, nil, c.activate(sub))
	// Another control is queued before any output can activate.
	c.enqueueLocked(Event{Op: "detached", ChildID: "old"}, nil)
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { c.writer(); close(done) }()
	reader := bufio.NewReader(b)
	var r reply
	if err := readFrame(reader, &r); err != nil || r.RequestID != 1 {
		t.Fatalf("first reply=%+v err=%v", r, err)
	}
	var e Event
	if err := readFrame(reader, &e); err != nil || e.Op != "detached" {
		t.Fatalf("control priority: %+v %v", e, err)
	}
	if err := readFrame(reader, &e); err != nil || e.Op != "output" || string(e.Data) != "output" {
		t.Fatalf("activation output: %+v %v", e, err)
	}
	c.close()
	wstestutil.WaitSignal(t, "activated writer joined", done)
}

func TestSelectedCoalescedPayloadIsImmutable(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	c := newServerConn(s, nil)
	ch := &child{id: "child", coalesce: true, ring: outputRing{next: 1, limit: 1 << 20}}
	s.mu.Lock()
	s.appendOutputLocked(ch, "stdout", []byte("first"), true)
	sub := s.attachLocked(c, ch, 1)
	sub.ready = true
	frame, ok := c.nextLocked()
	// Detach/reattach resets the cursor but must not reopen coalescing on the snapshot.
	s.attachLocked(c, ch, 1)
	s.appendOutputLocked(ch, "stdout", []byte("second"), false)
	s.mu.Unlock()
	if !ok {
		t.Fatal("missing selected frame")
	}
	data, err := frame.encode()
	if err != nil {
		t.Fatal(err)
	}
	var e Event
	if err := json.Unmarshal(data, &e); err != nil {
		t.Fatal(err)
	}
	if string(e.Data) != "first" || len(ch.ring.records) != 2 {
		t.Fatalf("selected payload changed: %s", data)
	}
}

func TestDeferredEncodingFailureSkipsFrame(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	c := newServerConn(s, a)
	defer b.Close()
	defer c.close()
	skipped := make(chan struct{})
	s.mu.Lock()
	c.enqueueLocked(marshalProbe(func() ([]byte, error) {
		if !s.mu.TryLock() {
			t.Error("frame encoding held Service.mu")
		} else {
			s.mu.Unlock()
		}
		return nil, errors.New("unencodable frame")
	}), func() { close(skipped) })
	c.enqueueReplyLocked(2, "next", nil, nil)
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { c.writer(); close(done) }()
	var r reply
	if err := readFrame(bufio.NewReader(b), &r); err != nil || r.RequestID != 2 {
		t.Fatalf("next frame=%+v err=%v", r, err)
	}
	wstestutil.WaitSignal(t, "failed frame callback released", skipped)
	c.close()
	wstestutil.WaitSignal(t, "skip writer joined", done)
}

func TestDeferredCloseCallbacksOutsideServiceLock(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer b.Close()
	c := newServerConn(s, a)
	called := false
	s.mu.Lock()
	c.enqueueLocked(Event{Op: "detached"}, func() {
		if !s.mu.TryLock() {
			t.Error("close callback held Service.mu")
		} else {
			s.mu.Unlock()
		}
		called = true
	})
	s.mu.Unlock()
	c.close()
	if !called {
		t.Fatal("pending callback was lost")
	}
}
