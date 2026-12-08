package wsauditstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// eventIndex retains no body, Meta map, redaction list or decoded envelope.
// Keys allow point/call queries to read only their matching records.
type eventIndex struct {
	segment    uint64
	offset     int64
	size       int
	ID, CallID string
	Kind       wsaudit.Kind
	manualCut  bool
}

var errRingUnloaded = errors.New("audit ring unloaded during lookup")

// segmentReader owns one held read handle. A snapshot borrows it while under
// view, then does its I/O without any writer lock. Retirement releases only
// the ring's reference; readers already in flight may finish after deletion.
type segmentReader struct {
	mu   sync.Mutex
	file *os.File
	refs int
}

func (r *segmentReader) retain() { r.mu.Lock(); r.refs++; r.mu.Unlock() }
func (r *segmentReader) release() {
	r.mu.Lock()
	r.refs--
	last := r.refs == 0
	r.mu.Unlock()
	if last {
		_ = closeFile(r.file)
	}
}

var readRecord = func(f *os.File, p []byte, offset int64) (int, error) {
	wsstate.CountFileIO("read")
	return f.ReadAt(p, offset)
}

// readEvents snapshots compact entries and borrows their segment handles.
// Even a pinned capture retains zero payload bytes between queries.
func (r *ring) readEvents(ctx context.Context, match func(eventIndex, *wsaudit.SourceID) bool) (View, error) {
	r.view.RLock()
	if r.unloaded {
		r.view.RUnlock()
		return View{}, errRingUnloaded
	}
	var entries []eventIndex
	if match == nil {
		entries = make([]eventIndex, 0, len(r.events))
	}
	readers := map[uint64]*segmentReader{}
	for i, e := range r.events {
		if match != nil && !match(e, r.ids[i]) {
			continue
		}
		entries = append(entries, e)
		if readers[e.segment] == nil {
			rd := r.readers[e.segment]
			if rd == nil {
				r.view.RUnlock()
				for _, rd := range readers {
					rd.release()
				}
				return View{}, fmt.Errorf("audit segment %d has no reader", e.segment)
			}
			rd.retain()
			readers[e.segment] = rd
		}
	}
	cut := r.cut
	r.view.RUnlock()
	defer func() {
		for _, rd := range readers {
			rd.release()
		}
	}()
	out := View{Cut: cut, Events: make([]wsaudit.Envelope, 0, len(entries))}
	var raw []byte
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return View{}, err
		}
		if cap(raw) < e.size {
			raw = make([]byte, e.size)
		} else {
			raw = raw[:e.size]
		}
		n, err := readRecord(readers[e.segment].file, raw, e.offset)
		if err != nil {
			return View{}, err
		}
		if n != len(raw) {
			return View{}, io.ErrUnexpectedEOF
		}
		var ln line
		if err := json.Unmarshal(raw, &ln); err != nil {
			return View{}, err
		}
		if ln.Event == nil {
			return View{}, fmt.Errorf("audit segment %d offset %d is not an event", e.segment, e.offset)
		}
		out.Events = append(out.Events, *ln.Event)
	}
	return out, nil
}
