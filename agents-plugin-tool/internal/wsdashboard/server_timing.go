package wsdashboard

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ServerTiming is request-local, memory-only instrumentation. A nil collector
// performs no clock reads or allocations. Never retain it in a shared render.
type ServerTiming struct {
	metrics []timingMetric
	fixed   bool
}
type timingMetric struct {
	name     string
	duration time.Duration
	desc     string
	// spans counts accumulated spans, so a closed span shorter than a coarse
	// clock tick (about 15.6ms on Windows) differs from one never closed.
	spans int
}
type timingKey struct{}

func requestTiming(r *http.Request) *ServerTiming {
	t, _ := r.Context().Value(timingKey{}).(*ServerTiming)
	return t
}

const (
	fragmentServerTimingNames    = "lock flight cadence stamp meta contacts mailbox board conv regions tree split theme window envelope rbytes jbytes rcount compress body_write render total"
	boardTopicsServerTimingNames = "lock flight cadence stamp meta contacts mailbox board conv regions tree split theme select compress body_write render total"
)

const fsListServerTimingNames = "readdir gitallow gitmarks gitignore links total"
const closedServerTimingNames = "source write total"

func (t *ServerTiming) Start() time.Time {
	if t == nil {
		return time.Time{}
	}
	return time.Now()
}
func (t *ServerTiming) End(name string, start time.Time, desc string) {
	if t != nil && !start.IsZero() {
		t.Add(name, time.Since(start), desc)
	}
}
func (t *ServerTiming) Add(name string, dur time.Duration, desc string) {
	if t == nil {
		return
	}
	for i := range t.metrics {
		if t.metrics[i].name == name {
			t.metrics[i].duration += dur
			t.metrics[i].spans++
			if desc != "" {
				t.metrics[i].desc = desc
			}
			return
		}
	}
	if !t.fixed {
		t.metrics = append(t.metrics, timingMetric{name, dur, desc, 1})
	}
}
func (t *ServerTiming) header() string {
	var b strings.Builder
	for i, m := range t.metrics {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s;dur=%.2f", m.name, max(0, float64(m.duration)/float64(time.Millisecond)))
		if m.desc != "" {
			b.WriteString(`;desc="`)
			for _, c := range m.desc {
				if c < 32 || c > 126 {
					c = ' '
				}
				if c == '"' || c == '\\' {
					b.WriteByte('\\')
				}
				b.WriteRune(c)
			}
			b.WriteByte('"')
		}
	}
	return b.String()
}

// timingBodyWriter separates buffered body copies from gzip work. Its write
// duration is subtracted from the enclosing compression span, so the leaves
// remain exclusive even when gzip flushes several chunks.
type timingBodyWriter struct {
	writer  io.Writer
	timing  *ServerTiming
	written time.Duration
}

func (w *timingBodyWriter) Write(p []byte) (int, error) {
	if w.timing == nil {
		return w.writer.Write(p)
	}
	started := w.timing.Start()
	n, err := w.writer.Write(p)
	elapsed := time.Since(started)
	w.written += elapsed
	w.timing.Add("body_write", elapsed, "")
	return n, err
}

func (w *timingBodyWriter) endCompression(started time.Time) {
	if w.timing != nil && !started.IsZero() {
		w.timing.Add("compress", max(0, time.Since(started)-w.written), "")
	}
}

// Buffer only these JSON endpoints so timings, including gzip Close,
// are available before the first response byte. total excludes socket delivery.
type timingResponse struct {
	http.ResponseWriter
	body   bytes.Buffer
	status int
}

func (w *timingResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *timingResponse) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	return w.body.Write(p)
}
func beginServerTiming(w http.ResponseWriter, r *http.Request, names string) (*timingResponse, *http.Request, func()) {
	fields := strings.Fields(names)
	t := &ServerTiming{metrics: make([]timingMetric, len(fields)), fixed: true}
	for i, name := range fields {
		t.metrics[i].name = name // declared with no span yet
	}
	start := t.Start()
	out := &timingResponse{ResponseWriter: w}
	return out, r.WithContext(context.WithValue(r.Context(), timingKey{}, t)), func() {
		t.End("total", start, "")
		w.Header().Set("Server-Timing", t.header())
		if out.status == 0 {
			out.status = 200
		}
		// HTTP requires headers before response bytes: final socket delivery
		// necessarily follows Server-Timing header finalization. total and
		// body_write cover handler preparation, excluding this socket write.
		w.WriteHeader(out.status)
		_, _ = w.Write(out.body.Bytes())
	}
}

// String returns the Server-Timing field value.
func (t *ServerTiming) String() string {
	if t == nil {
		return ""
	}
	return t.header()
}
