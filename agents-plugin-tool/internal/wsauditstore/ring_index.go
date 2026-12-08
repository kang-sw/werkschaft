package wsauditstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// eventIndex retains no body, Meta map, redaction list or decoded envelope.
// Keys allow point/call queries to read only their matching records.
type eventIndex struct {
	Seq                    uint64
	segment                uint64
	offset                 int64
	size                   int
	ID, CallID             string
	ParentID               string
	At                     time.Time
	Kind                   wsaudit.Kind
	Subkind                string
	RequestID, RequestPrev string
	RequestCtx             *int64
	manualCut              bool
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
// Small full snapshots are memoized until the index changes.
func (r *ring) readEvents(ctx context.Context, match func(eventIndex, *wsaudit.SourceID) bool) (View, error) {
	if err := ctx.Err(); err != nil {
		return View{}, err
	}
	r.view.RLock()
	if r.unloaded {
		r.view.RUnlock()
		return View{}, errRingUnloaded
	}
	if match == nil && r.cached != nil {
		v := cloneView(*r.cached)
		r.view.RUnlock()
		return v, nil
	}
	revision := r.revision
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

	const chunkBytes = 2 << 20
	var raw []byte
	encodedBytes := 0
	for start := 0; start < len(entries); {
		e := entries[start]
		end := start + 1
		limit := e.offset + int64(e.size)
		for end < len(entries) {
			next := entries[end]
			if next.segment != e.segment || next.offset < limit || next.offset-limit > 4096 || next.offset+int64(next.size)-e.offset > chunkBytes {
				break
			}
			limit = next.offset + int64(next.size)
			end++
		}
		if err := ctx.Err(); err != nil {
			return View{}, err
		}
		size := int(limit - e.offset)
		if cap(raw) < size {
			raw = make([]byte, size)
		} else {
			raw = raw[:size]
		}
		n, err := readRecord(readers[e.segment].file, raw, e.offset)
		if err != nil {
			return View{}, err
		}
		if n != len(raw) {
			return View{}, io.ErrUnexpectedEOF
		}
		for _, entry := range entries[start:end] {
			encodedBytes += entry.size
			var ln line
			off := int(entry.offset - e.offset)
			if err := json.Unmarshal(raw[off:off+entry.size], &ln); err != nil {
				return View{}, err
			}
			if ln.Event == nil {
				return View{}, fmt.Errorf("audit segment %d offset %d is not an event", entry.segment, entry.offset)
			}
			out.Events = append(out.Events, *ln.Event)
		}
		start = end
	}
	if match == nil && encodedBytes <= coldViewBytes {
		r.view.Lock()
		if !r.unloaded && r.revision == revision && r.cached == nil && r.reserveViewSlot() {
			v := cloneView(out)
			r.cached = &v
		}
		r.view.Unlock()
	}

	return out, nil
}
