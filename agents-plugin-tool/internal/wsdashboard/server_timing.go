package wsdashboard

import (
	"bytes"
	"context"
	"fmt"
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
}
type timingKey struct{}

func requestTiming(r *http.Request) *ServerTiming {
	t, _ := r.Context().Value(timingKey{}).(*ServerTiming)
	return t
}
const (
	fragmentServerTimingNames    = "lock flight cadence stamp meta contacts mailbox board conv regions tree split theme window envelope compress render total"
	boardTopicsServerTimingNames = "lock flight cadence stamp meta contacts mailbox board conv regions tree split theme select compress render total"
)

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
			if desc != "" {
				t.metrics[i].desc = desc
			}
			return
		}
	}
	if !t.fixed {
		t.metrics = append(t.metrics, timingMetric{name, dur, desc})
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
	t := &ServerTiming{}
	for _, name := range strings.Fields(names) {
		t.Add(name, 0, "")
	}
	t.fixed = true
	start := t.Start()
	out := &timingResponse{ResponseWriter: w}
	return out, r.WithContext(context.WithValue(r.Context(), timingKey{}, t)), func() {
		t.End("total", start, "")
		w.Header().Set("Server-Timing", t.header())
		if out.status == 0 {
			out.status = 200
		}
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
