package wsagent

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wslive"
)

// stripMediaBlob returns a non-periodic standard-base64 payload (>= 1024 B).
func stripMediaBlob() string {
	raw := make([]byte, 1800)
	for i := range raw {
		raw[i] = byte(i*131 + i/7 + 17)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func TestCompactionFlattenRotationAuditStripsMedia(t *testing.T) {
	at := time.Unix(100, 0)
	blob := stripMediaBlob()
	audit := rotationCaptureFixture(nil,
		wsaudit.Envelope{ID: "a-res", Seq: 1, At: at.Add(time.Second), Kind: wsaudit.KindToolResult, Subkind: "read", CallID: "c1", Out: "img " + blob + " end"},
	)
	ring := []wslive.RingRecord{
		{Name: "r-mail.json", At: at.Add(2 * time.Second), RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Peer: "lead", Text: "mail " + blob}},
	}
	events := flattenRotationAudit(audit, ring, "secret-key-123456").Events()
	if len(events) != 2 {
		t.Fatalf("events=%d, want 2", len(events))
	}
	for _, ev := range events {
		if !strings.Contains(ev.Text, "[binary/media omitted: ~") || strings.Contains(ev.Text, blob[:400]) {
			t.Errorf("%s not stripped: %.200q", ev.ID, ev.Text)
		}
	}
}

// werkSummarySpan must strip media from the window events it renders.
func TestWerkSummarySpanSetsStripMedia(t *testing.T) {
	t.Parallel()
	at := time.Now()
	blob := stripMediaBlob()
	prior := wsaudit.Envelope{ID: "cut-prev", Seq: 1, Kind: wsaudit.KindCompaction, At: at, Out: "prior cut output"}
	fixture := &slowAuditWindow{
		window: wsauditstore.CompactionWindow{Available: true, Compaction: &prior, Events: []wsaudit.Envelope{
			{ID: "e2", Seq: 2, Kind: wsaudit.KindToolResult, At: at.Add(time.Second), Out: "img " + blob + " end"},
		}},
	}
	r := NewRunner(Options{AuditWindow: fixture})
	flush := func(context.Context) error { return nil }
	span := r.werkSummarySpan(context.Background(), Record{ReplyID: "werk", WSKey: "secret"}, "", flush)
	stream, _ := span.Render(1)
	if !strings.Contains(stream, "[binary/media omitted: ~") || strings.Contains(stream, blob[:400]) {
		t.Fatalf("werk span not media-stripped: %.300q", stream)
	}
}
