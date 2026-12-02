//go:build timing

package wsdashboard

import (
	"strings"
	"testing"
	"time"
)

// auditScanTime amortizes coarse platform clock ticks over a measurable batch.
// Take the best of three batches to limit scheduler noise in the ratio checks.
func auditScanTime(run func()) time.Duration {
	best := time.Duration(1<<63 - 1)
	for range 3 {
		n := 1
		for {
			started := time.Now()
			for range n {
				run()
			}
			elapsed := time.Since(started)
			if elapsed >= 50*time.Millisecond {
				best = min(best, elapsed/time.Duration(n))
				break
			}
			n *= 2
		}
	}
	return best
}

// TestAuditSpanScanWork checks the full scan below and above the response cap.
// In each case a more preferred branch looks far ahead before losing to ".".
func TestAuditSpanScanWork(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated wall-clock audit scan benchmark")
	}

	for _, tc := range []struct {
		pattern string
		seamed  bool
	}{
		{"\\w+\\b|.", true},
		{"\\B\\w+\\b|.", true},
		{"a+z\\b|.", false},
		{"a+z|.", false},
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			s, err := newAuditSearch(tc.pattern, true, true, nil, "", 1)
			if err != nil {
				t.Fatal(err)
			}
			run := func(n int) time.Duration {
				line, seam := strings.Repeat("a", n+1), -1
				if tc.seamed {
					seam = n
				}
				return auditScanTime(func() {
					count := 0
					s.eachLineMatch(line, seam, func(start, end int) bool {
						if start != count || end != count+1 {
							t.Fatalf("match %d = [%d,%d)", count, start, end)
						}
						count++
						return false
					})
					if count != len(line) {
						t.Fatalf("got %d matches, want %d", count, len(line))
					}
				})
			}
			// A 4x size gap separates linear (4x) from quadratic (16x) growth
			// while keeping enough look-ahead work to expose a superlinear scan.
			small, large := run(4000), run(16000)
			t.Logf("4k: %v, 16k: %v", small, large)
			if float64(large) > 8*float64(small) {
				t.Errorf("quadrupling the line grew scan time from %v to %v", small, large)
			}
		})
	}
}

func TestAuditSpanScanStopsAtResponseCap(t *testing.T) {
	s, err := newAuditSearch(".", true, true, nil, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	run := func(n int) time.Duration {
		line := strings.Repeat("a", n)
		return auditScanTime(func() {
			got := s.bodySpans(line, -1, len(line))
			if !got.Capped || len(got.Spans) != auditSpansMax || got.Spans[auditSpansMax-1] != (auditSpan{1, auditSpansMax - 1, auditSpansMax}) {
				t.Fatalf("size %d: got %d spans, capped %v", n, len(got.Spans), got.Capped)
			}
		})
	}
	short, long := run(auditSpansMax+1), run(100*auditSpansMax)
	t.Logf("near cap: %v, 1M: %v", short, long)
	if long > 5*short {
		t.Errorf("lengthening the unseen suffix grew scan time from %v to %v", short, long)
	}
}
