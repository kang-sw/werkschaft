package wsdashboard

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// Matched allocation benchmarks for the audit_search compile dedup. Every
// entrypoint used here already existed before the change under test, so the
// same file measures before and after via -overlay.

var churnBenchSink any

func BenchmarkChurnAuditSearchCompileRegex(b *testing.B) {
	b.ReportAllocs()
	const pattern = `error|timeout|retry.*failed`
	if _, err := newAuditSearch(pattern, true, false, nil, "", 20); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, err := newAuditSearch(pattern, true, false, nil, "", 20)
		if err != nil {
			b.Fatal(err)
		}
		churnBenchSink = s.query
	}
}

// The literal, case-insensitive path: QuoteMeta plus the (?i) prefix still
// compile a regexp and a syntax program per request before the change.
func BenchmarkChurnAuditSearchCompileLiteralInsensitive(b *testing.B) {
	b.ReportAllocs()
	const literal = "needle (alpha+b)? [v2]"
	if _, err := newAuditSearch(literal, false, false, nil, "", 20); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, err := newAuditSearch(literal, false, false, nil, "", 20)
		if err != nil {
			b.Fatal(err)
		}
		churnBenchSink = s.query
	}
}

// BenchmarkChurnAuditSearchScan runs one compiled search over a stable
// envelope set whose lines repeat across events: hits are sparse and sit in
// the oldest events, so every run scans nearly the whole set (misses
// included) before it can stop. Compiled once outside the timer; this is
// the per-line match runtime the dedup must not regress.
func BenchmarkChurnAuditSearchScan(b *testing.B) {
	b.ReportAllocs()
	s, err := newAuditSearch(`error[- ]?retry.*timeout`, true, false, nil, "", 8)
	if err != nil {
		b.Fatal(err)
	}
	filler := []string{
		"INFO worker heartbeat ok request completed in 12ms",
		"DEBUG cache lookup hit for session record alpha",
		"INFO heartbeat ok request completed in 9ms status=ok",
		"TRACE scheduler tick echoed payload bytes=512",
		"INFO request completed in 21ms status=ok route=/audit",
		"DEBUG cache lookup miss for session record beta",
	}
	hitLine := "ERROR retry timeout after 30s while connecting to the daemon"
	const events = 240
	evs := make([]wsaudit.Envelope, events)
	for i := 0; i < events; i++ {
		inLines := make([]string, 0, len(filler))
		outLines := make([]string, 0, len(filler)+1)
		for _, ln := range filler {
			inLines = append(inLines, ln)
			outLines = append(outLines, ln)
		}
		if i < 24 {
			outLines = append(outLines, hitLine)
		}
		evs[i] = wsaudit.Envelope{
			V:         1,
			ID:        fmt.Sprintf("e%d", i+1),
			Seq:       uint64(i + 1),
			Session:   "sess",
			Harness:   "claude",
			Kind:      wsaudit.KindToolCall,
			ModelSeen: true,
			In:        strings.Join(inLines, "\n"),
			Out:       strings.Join(outLines, "\n"),
		}
	}
	probe, err := s.run(evs, nil, func() bool { return false })
	if err != nil || len(probe.Hits) == 0 {
		b.Fatalf("fixture scan: hits=%d err=%v", len(probe.Hits), err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ans, err := s.run(evs, nil, func() bool { return false })
		if err != nil {
			b.Fatal(err)
		}
		churnBenchSink = len(ans.Hits)
	}
}

// BenchmarkChurnAuditSearchAnchoredMiss measures the anchored early
// rejection: a ^ERROR search compiled once must reject a 256 KiB payload
// line that never starts a line with ERROR without walking every rune
// as a futile attempt. It uses only newAuditSearch and s.match, so the
// same benchmark runs against the pre-change tree via -overlay.
func BenchmarkChurnAuditSearchAnchoredMiss(b *testing.B) {
	b.ReportAllocs()
	s, err := newAuditSearch(`^ERROR`, true, true, nil, "", 20)
	if err != nil {
		b.Fatal(err)
	}
	filler := `{"level":"info","message":"request completed ok","bytes":512} `
	line := strings.Repeat(filler, (256<<10)/len(filler)+1)[:256<<10]
	if _, _, ok := s.match(line); ok {
		b.Fatal("^ERROR matched the no-match fixture")
	}
	b.SetBytes(int64(len(line)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, ok := s.match(line)
		churnBenchSink = ok
	}
}
