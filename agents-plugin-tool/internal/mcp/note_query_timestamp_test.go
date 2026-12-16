package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsnote"
)

func TestNoteQueryKeepsTimestamp(t *testing.T) {
	t.Parallel()

	const stamp = "2026-12-09T01:02:03Z"
	rec := wsnote.Record{Key: "rule", Value: "body", Priority: 3, WrittenAt: stamp}
	for _, text := range []string{
		formatNoteSearch([]wsnote.Record{rec}),
		formatNoteSearchTagged([]taggedNoteRecord{{Record: rec, Layer: wsnote.LayerRepo}}),
	} {
		if !strings.Contains(text, stamp) {
			t.Fatalf("query lost timestamp: %q", text)
		}
	}
}
