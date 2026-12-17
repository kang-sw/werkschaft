package wswhiteboard

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

var renderFeedbackTestSessionSeq uint64

func uniqueRenderFeedbackSession(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("%s-%d", t.Name(), atomic.AddUint64(&renderFeedbackTestSessionSeq, 1))
}

func testRenderKey(session, panel, entry, kind string, view, chart int) feedbackKey {
	return feedbackKey{
		feedbackQueue: feedbackQueue{session: session},
		panel:         panel,
		entry:         entry,
		kind:          kind,
		view:          view,
		chart:         chart,
	}
}

func TestRenderFeedbackStoreDistinctDedupAndWarnings(t *testing.T) {
	var s mermaidFeedbackStore
	now := time.Unix(1000, 0)
	const session, panel, entry = "render-session", "p7", "e9"
	s.add(testRenderKey(session, panel, entry, "view", 1, 0), "shared reason", now)
	s.add(testRenderKey(session, panel, entry, "chart", 1, 1), "shared reason", now)
	s.add(testRenderKey(session, panel, entry, "chart", 1, 2), "shared reason", now)
	// Repeating an identical report before delivery deduplicates it.
	s.add(testRenderKey(session, panel, entry, "chart", 1, 2), "shared reason", now)
	got := s.drain(session, now, true)
	want := []string{
		`p7 (e9), view 1 failed in the browser: shared reason. Correct the <ws:view> markup in a new panel version.`,
		`p7 (e9), view 1, chart 1 failed in the browser: shared reason. Correct the <v:chart> Vega-Lite specification in a new panel version.`,
		`p7 (e9), view 1, chart 2 failed in the browser: shared reason. Correct the <v:chart> Vega-Lite specification in a new panel version.`,
	}
	if len(got) != len(want) {
		t.Fatalf("drain = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("warning %d = %q, want %q", i, got[i], want[i])
		}
	}
	// The same failures remain deduplicated after delivery.
	s.add(testRenderKey(session, panel, entry, "chart", 1, 2), "shared reason", now)
	s.add(testRenderKey(session, panel, entry, "view", 1, 0), "shared reason", now)
	if again := s.drain(session, now, true); len(again) != 0 {
		t.Fatalf("repeat after drain = %v", again)
	}
	// A distinct error at the same location is a distinct failure, not a duplicate.
	s.add(testRenderKey(session, panel, entry, "chart", 1, 2), "different reason", now)
	got = s.drain(session, now, true)
	if len(got) != 1 || !strings.Contains(got[0], "different reason") {
		t.Fatalf("distinct cause = %v", got)
	}
}

func TestRenderFeedbackLocationValidation(t *testing.T) {
	for _, tc := range []struct {
		name, kind  string
		view, chart int
		want        bool
	}{
		{"view minimum", "view", 1, 0, true},
		{"view maximum", "view", 1_000_000, 0, true},
		{"view zero", "view", 0, 0, false},
		{"view negative", "view", -1, 0, false},
		{"view above maximum", "view", 1_000_001, 0, false},
		{"view with chart", "view", 1, 1, false},
		{"chart minimum", "chart", 1, 1, true},
		{"chart maximum", "chart", 1_000_000, 1_000_000, true},
		{"chart missing ordinals", "chart", 1, 0, false},
		{"chart negative", "chart", 1, -1, false},
		{"chart above maximum", "chart", 1, 1_000_001, false},
		{"chart view zero", "chart", 0, 1, false},
		{"chart view above maximum", "chart", 1_000_001, 1, false},
		{"unknown kind", "other", 1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidRenderLocation(tc.kind, tc.view, tc.chart); got != tc.want {
				t.Errorf("ValidRenderLocation(%q, %d, %d) = %v, want %v", tc.kind, tc.view, tc.chart, got, tc.want)
			}
		})
	}
}

func TestRenderFeedbackBoundedSingleLine(t *testing.T) {
	var s mermaidFeedbackStore
	now := time.Unix(0, 0)
	const session = "bounded-session"
	s.add(testRenderKey(session, "p1", "e1", "chart", 1, 1), "line one\twith\x00control\nline two stack: secret", now)
	got := s.drain(session, now, true)
	if len(got) != 1 {
		t.Fatalf("drain = %v", got)
	}
	if strings.Contains(got[0], "\n") || strings.Contains(got[0], "\r") ||
		strings.Contains(got[0], "line two") || strings.Contains(got[0], "secret") {
		t.Fatalf("diagnostic forwarded extra lines or control text: %q", got[0])
	}
	if !strings.Contains(got[0], "failed in the browser: line one with control. Correct") {
		t.Fatalf("bounded warning = %q", got[0])
	}
	if got := conciseMermaidError(strings.Repeat("x", 500)); len(got) != 240 {
		t.Errorf("ASCII bound = %d bytes, want 240", len(got))
	}
	if got := conciseMermaidError(strings.Repeat("é", 121)); len(got) != 240 || !utf8.ValidString(got) {
		t.Errorf("multibyte bound = %d bytes valid=%v, want 240 valid UTF-8", len(got), utf8.ValidString(got))
	}
	straddle := strings.Repeat("a", 238) + "€tail"
	if got := conciseMermaidError(straddle); len(got) != 238 || !utf8.ValidString(got) {
		t.Errorf("rune-straddling bound = %d bytes valid=%v, want 238 valid UTF-8", len(got), utf8.ValidString(got))
	}
}

func TestRenderFeedbackTTLAndCaps(t *testing.T) {
	t.Run("TTL", func(t *testing.T) {
		var s mermaidFeedbackStore
		base := time.Unix(100, 0)
		const session = "ttl-session"
		s.record(session, "p1", "e1", "old", base)
		if got := s.take(session, base.Add(mermaidFeedbackTTL-time.Second)); len(got) != 1 {
			t.Fatalf("before TTL = %v", got)
		}
		s.record(session, "p1", "e1", "old", base.Add(time.Minute))
		if got := s.take(session, base.Add(2*time.Minute)); len(got) != 0 {
			t.Fatalf("dedup before TTL = %v", got)
		}
		expired := base.Add(mermaidFeedbackTTL)
		if got := s.take(session, expired); len(got) != 0 || len(s.entries) != 0 {
			t.Fatalf("at TTL: reports=%v entries=%d", got, len(s.entries))
		}
		s.record(session, "p1", "e1", "old", expired)
		if got := s.take(session, expired); len(got) != 1 {
			t.Fatalf("after TTL re-record = %v", got)
		}
	})

	t.Run("session cap", func(t *testing.T) {
		var s mermaidFeedbackStore
		base := time.Unix(0, 0)
		const session = "session-cap"
		for i := 1; i <= renderFeedbackSessionCap; i++ {
			s.add(testRenderKey(session, "p1", "e1", "chart", 1, i), "same reason", base)
		}
		s.add(testRenderKey(session, "p1", "e1", "chart", 1, renderFeedbackSessionCap+1), "same reason", base)
		joined := strings.Join(s.drain(session, base, true), "\n")
		if strings.Contains(joined, ", chart 1 failed") || !strings.Contains(joined, ", chart 2 failed") ||
			!strings.Contains(joined, fmt.Sprintf(", chart %d failed", renderFeedbackSessionCap+1)) {
			t.Fatalf("session cap did not evict oldest:\n%s", joined)
		}
		s.add(testRenderKey(session, "p1", "e1", "chart", 1, 1), "same reason", base)
		got := s.drain(session, base, true)
		if len(got) != 1 || !strings.Contains(got[0], ", chart 1 failed") {
			t.Fatalf("evicted key was not forgotten: %v", got)
		}
	})

	t.Run("global cap", func(t *testing.T) {
		var s mermaidFeedbackStore
		base := time.Unix(0, 0)
		const session = "global-cap"
		for i := 1; i <= mermaidFeedbackCap; i++ {
			s.record(session, "p1", fmt.Sprintf("e%d", i), "same reason", base)
		}
		s.record(session, "p1", fmt.Sprintf("e%d", mermaidFeedbackCap+1), "same reason", base)
		got := s.take(session, base)
		if len(got) != mermaidFeedbackCap {
			t.Fatalf("global cap drained %d, want %d", len(got), mermaidFeedbackCap)
		}
		joined := strings.Join(got, "\n")
		if strings.Contains(joined, "Mermaid p1 (e1) failed") || !strings.Contains(joined, "Mermaid p1 (e2) failed") ||
			!strings.Contains(joined, fmt.Sprintf("Mermaid p1 (e%d) failed", mermaidFeedbackCap+1)) {
			t.Fatalf("global cap did not evict oldest:\n%s", joined)
		}
	})
}

func TestRenderFeedbackExportedWrappers(t *testing.T) {
	session := uniqueRenderFeedbackSession(t)
	t.Cleanup(func() { _ = TakeRenderErrors(session) })
	RecordRenderError(session, "p1", "e2", "chart", 1, 2, "boom")
	RecordRenderError(session, "p1", "e2", "chart", 1, 2, "boom")
	RecordRenderError(session, "p1", "e2", "view", 1, 0, "view boom")
	RecordRenderError(session, "p1", "e2", "chart", 0, 2, "invalid ignored")
	RecordRenderError(session, "p1", "e2", "chart", 1, 1_000_001, "invalid ignored")
	got := TakeRenderErrors(session)
	if len(got) != 2 ||
		!strings.Contains(got[0], "p1 (e2), view 1, chart 2 failed in the browser: boom.") ||
		!strings.Contains(got[1], "p1 (e2), view 1 failed in the browser: view boom.") {
		t.Fatalf("drain = %v", got)
	}
	if again := TakeRenderErrors(session); len(again) != 0 {
		t.Fatalf("second drain = %v", again)
	}
}

func TestMermaidFeedbackExportedCompatibility(t *testing.T) {
	session := uniqueRenderFeedbackSession(t)
	t.Cleanup(func() { _ = TakeRenderErrors(session) })
	RecordRenderError(session, "p1", "e2", "view", 1, 0, "render only")
	if got := TakeMermaidErrors(session); len(got) != 0 {
		t.Fatalf("Mermaid drain included render diagnostics: %v", got)
	}
	RecordMermaidError(session, "p1", "e2", "syntax error\nprivate long stack")
	RecordMermaidError(session, "p1", "e2", "duplicate diagram text")
	got := TakeMermaidErrors(session)
	want := `Mermaid p1 (e2) failed in the browser: syntax error; correct the diagram in a new panel version.`
	if len(got) != 1 || got[0] != want {
		t.Fatalf("Mermaid warnings = %v, want %q", got, want)
	}
	render := TakeRenderErrors(session)
	if len(render) != 1 || !strings.Contains(render[0], "view 1 failed in the browser: render only.") {
		t.Fatalf("render drain = %v", render)
	}
	RecordMermaidError(session, "p1", "e2", "repeat after delivery")
	if got := TakeMermaidErrors(session); len(got) != 0 {
		t.Fatalf("Mermaid repeat after drain = %v", got)
	}
	RecordRenderError(session, "p1", "e2", "view", 1, 0, "render only")
	if got := TakeRenderErrors(session); len(got) != 0 {
		t.Fatalf("render repeat after drain = %v", got)
	}
}
