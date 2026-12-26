package wsauditstore

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
)

// metaThresholdHeadroom is the room MaxSummaryMetaBytes leaves inside
// MetadataBound for the envelope fields, sibling meta keys and redactions.
const metaThresholdHeadroom = 16 << 10

// boundarySummary returns a summary whose Meta["compaction_summary"] encodes
// to exactly wscompact.MaxSummaryMetaBytes, mixing HTML-escaped characters.
func boundarySummary(t *testing.T) *wscompact.LeadSummary {
	t.Helper()
	s := &wscompact.LeadSummary{Prose: make([]string, len(wscompact.ProseFields())), Paths: []string{"docs/plan.md"}}
	s.Prose[0] = "prefers <detailed> continuity & exact anchors"
	s.Prose[6] = strings.TrimSpace(strings.Repeat("한국어 잔여 세부사항 <tag> ", 200))
	s.Prose[3] = "x"
	meta, ok := wscompact.EncodeCompactionSummaryMeta(s)
	if !ok {
		t.Fatal("seed summary rejected")
	}
	raw, _ := json.Marshal(meta)
	s.Prose[3] = strings.Repeat("x", 1+wscompact.MaxSummaryMetaBytes-len(raw))
	if meta, ok = wscompact.EncodeCompactionSummaryMeta(s); !ok {
		t.Fatal("boundary summary rejected")
	}
	if raw, _ = json.Marshal(meta); len(raw) != wscompact.MaxSummaryMetaBytes {
		t.Fatalf("boundary meta = %d bytes, want %d", len(raw), wscompact.MaxSummaryMetaBytes)
	}
	return s
}

// compactionEnvelope mirrors the hosted and Werk compaction writers: every
// sibling meta key they set beside the structured summary.
func compactionEnvelope(t *testing.T, session string, s *wscompact.LeadSummary) wsaudit.Envelope {
	t.Helper()
	ev, err := wsaudit.NewEnvelope(session, "claude", time.Now(), wsaudit.KindCompaction)
	if err != nil {
		t.Fatal(err)
	}
	ev.ID = session + "-compaction-0001"
	ev.Subkind = "auto"
	ev.Out = wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, Prose: s.Prose, Dialog: "recent dialog"})
	meta, ok := wscompact.EncodeCompactionSummaryMeta(s)
	if !ok {
		t.Fatal("summary meta omitted")
	}
	ev.Meta = map[string]any{
		"checkpoint_id":               "01HZXCHECKPOINTIDENTIFIER00",
		"mode":                        "ws",
		"trigger":                     "auto",
		"pre_tokens":                  int64(987654),
		"trigger_path":                "ws_compact",
		"from_backend":                "claude",
		"to_backend":                  "codex",
		"turn_rotations":              3,
		wsaudit.MetaCompactionSummary: meta,
	}
	return ev
}

func TestCompactionSummaryMetaThresholdFitsMetadataBound(t *testing.T) {
	t.Parallel()
	if int64(wscompact.MaxSummaryMetaBytes)+metaThresholdHeadroom > MetadataBound {
		t.Fatalf("MaxSummaryMetaBytes %d leaves less than %d bytes of headroom in MetadataBound %d", wscompact.MaxSummaryMetaBytes, metaThresholdHeadroom, MetadataBound)
	}
	s := boundarySummary(t)
	ev := compactionEnvelope(t, "lead-boundary", s)
	// Body secrets add per-span redaction entries the bound also counts.
	ev.Out += strings.Repeat("token ghp_abcdefghijklmnopqrstuvwxyz0123456789\n", 64)
	want := make(map[string]any, len(ev.Meta))
	for k, v := range ev.Meta {
		want[k] = v
	}

	got, err := prepare(ev, DefaultLimits(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Redactions) < 64 {
		t.Fatalf("redactions = %d, want the per-span entries kept", len(got.Redactions))
	}
	if !reflect.DeepEqual(got.Meta, want) {
		raw, _ := json.Marshal(got.Meta[MetaTruncated])
		t.Fatalf("prepare changed meta (marker %s): keys %d, want %d", raw, len(got.Meta), len(want))
	}
	size, err := metadataSize(got)
	if err != nil || size > int(MetadataBound) {
		t.Fatalf("metadata size = %d (%v)", size, err)
	}

	// Through the store: the structured summary decodes to the same prose.
	store, err := Open(Options{Root: filepath.Join(t.TempDir(), "audit"), SweepInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Append(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	view, err := store.View(context.Background(), "lead-boundary")
	if err != nil || len(view.Events) != 1 {
		t.Fatalf("view = (%d events, %v)", len(view.Events), err)
	}
	stored := view.Events[0].Meta
	for _, key := range []string{"checkpoint_id", "mode", "trigger", "pre_tokens", "trigger_path", "from_backend", "to_backend", "turn_rotations"} {
		if stored[key] == nil {
			t.Fatalf("sibling meta %q dropped: %v", key, stored[MetaTruncated])
		}
	}
	decoded, ok := wscompact.DecodeCompactionSummaryMeta(stored[wsaudit.MetaCompactionSummary])
	if !ok || !reflect.DeepEqual(decoded.Prose, s.Prose) || !reflect.DeepEqual(decoded.Paths, s.Paths) {
		t.Fatal("stored structured summary differs from the source summary")
	}

	// One byte more and the writer omits the key, leaving the checkpoint text.
	s.Prose[3] += "x"
	if _, ok := wscompact.EncodeCompactionSummaryMeta(s); ok {
		t.Fatal("a summary above MaxSummaryMetaBytes must omit the meta")
	}
}
