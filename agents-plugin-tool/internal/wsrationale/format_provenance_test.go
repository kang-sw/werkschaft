package wsrationale

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsprovenance"
	"strings"
	"testing"
)

func TestFormatProvenanceBounded(t *testing.T) {
	p := &wsprovenance.Provenance{Harness: "codex", Model: strings.Repeat("model", 100), ReplyID: "local", Kind: "commit"}
	res := Result{Threads: []Thread{{Records: []Record{{Kind: "commit", Hash: "abc", Text: "decision", Provenance: p}, {Kind: "ticket", Text: "ticket", Provenance: p}}}}}
	// Compact (the default) never renders provenance.
	if strings.Contains(FormatText(res), "provenance") || strings.Contains(FormatJSONBounded(res, 8192), "provenance") {
		t.Fatal("compact rendered provenance")
	}
	res.detail = DetailFull
	text := FormatTextBounded(res, 8192)
	if strings.Count(text, "provenance:") != 1 {
		t.Fatal(text)
	}
	full := FormatJSONBounded(res, 8192)
	if strings.Count(full, "\"provenance\"") != 1 || !strings.Contains(full, "\"reply_id\":\"local\"") {
		t.Fatal(full)
	}
	for _, budget := range []int{32, 128, 512, 1024} {
		j := FormatJSONBounded(res, budget)
		if len(j) > budget || !json.Valid([]byte(j)) {
			t.Fatalf("budget %d: %s", budget, j)
		}
		if text := FormatTextBounded(res, budget); len(text) > budget {
			t.Fatalf("text budget %d: %s", budget, text)
		}
	}
	res.Threads[0].Records[0].Provenance = nil
	if strings.Contains(FormatText(res), "provenance") || strings.Contains(FormatJSONBounded(res, 8192), "provenance") {
		t.Fatal("absent provenance rendered")
	}
}
