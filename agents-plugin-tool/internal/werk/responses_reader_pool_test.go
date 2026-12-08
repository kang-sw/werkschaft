package werk

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReadStreamPooledReaderKeepsOversizedLinesAndResets(t *testing.T) {
	completed := sse(ev("response.completed", `{"response":{"id":"fresh","output":[]}}`))
	stale := sse(ev("response.completed", `{"response":{"id":"stale","output":[]}}`))
	largeDelta := strings.Repeat("x", 130<<10)
	long := sse(ev("response.output_text.delta", `{"item_id":"i","delta":"`+largeDelta+`"}`)) + completed
	for _, tc := range []struct {
		name      string
		wire      io.Reader
		limit     int
		wantErr   error
		wantDelta string
	}{
		{"completed-with-unread-tail", strings.NewReader(completed + stale), 1 << 20, nil, ""},
		{"line-over-64KiB", strings.NewReader(long), 1 << 20, nil, largeDelta},
		{"oversized-line", strings.NewReader(long), 64 << 10, errResponseTooLarge, ""},
		{"failed-with-unread-tail", strings.NewReader(sse(ev("response.failed", `{"response":{"error":{"code":"failed","message":"stop"}}}`)) + stale), 1 << 20, nil, ""},
		{"cut", strings.NewReader("data: {"), 1 << 20, ErrStreamCut, ""},
		{"read-error", iotest.ErrReader(io.ErrUnexpectedEOF), 1 << 20, ErrStreamCut, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var delta strings.Builder
			resp, err := readStream(tc.wire, StreamHandler{TextDelta: func(_ string, text string) { delta.WriteString(text) }}, func() {}, tc.limit, 2<<20)
			if tc.name == "failed-with-unread-tail" {
				var failed *FailedError
				if resp != nil || !errors.As(err, &failed) || failed.Code != "failed" {
					t.Fatalf("failed stream: %v, %v", resp, err)
				}
			} else if tc.wantErr != nil {
				if resp != nil || !errors.Is(err, tc.wantErr) {
					t.Fatalf("stream: %v, %v; want %v", resp, err, tc.wantErr)
				}
			} else if err != nil || resp == nil || resp.ID != "fresh" {
				t.Fatalf("completed stream: %v, %v", resp, err)
			}
			if delta.String() != tc.wantDelta {
				t.Fatalf("delta length=%d, want %d", delta.Len(), len(tc.wantDelta))
			}

			// Exercise a new borrow after each terminal/error path without
			// assuming sync.Pool retains or returns a particular instance.
			resp, err = readStream(strings.NewReader(completed), StreamHandler{}, func() {}, 1<<20, 2<<20)
			if err != nil || resp == nil || resp.ID != "fresh" {
				t.Fatalf("next stream: %v, %v", resp, err)
			}
		})
	}
}
