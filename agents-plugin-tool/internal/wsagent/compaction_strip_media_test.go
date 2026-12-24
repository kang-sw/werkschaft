package wsagent

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestCompactionFlattenRotationAuditStripsMedia(t *testing.T) {
	at := time.Unix(100, 0)
	blob := strings.Repeat("aB1/", 600) // 2400 B base64-looking run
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

// werkSummarySpan needs a live Runner audit window; pin the literal instead.
func TestWerkSummarySpanSetsStripMedia(t *testing.T) {
	src, err := os.ReadFile("werk_compaction_summary.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "StripMedia: true") {
		t.Fatal("werkSummarySpan FlattenInput must set StripMedia: true")
	}
}
