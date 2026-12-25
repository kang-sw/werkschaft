package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
)

func TestCompactionSummarySandwichAnchorMatchesSchemaKeys(t *testing.T) {
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	stage, err := PackagedCompactionSummaryStage()
	if err != nil {
		t.Fatalf("PackagedCompactionSummaryStage: %v", err)
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(stage.Schema, &schema); err != nil {
		t.Fatalf("unmarshal stage schema: %v", err)
	}
	schemaKeys := make(map[string]bool, len(schema.Properties))
	for k := range schema.Properties {
		if k == "reread" {
			continue
		}
		schemaKeys[k] = true
	}
	fields := wscompact.ProseFields()
	proseKeys := make(map[string]bool, len(fields))
	for _, f := range fields {
		proseKeys[f.Key] = true
	}
	if !reflect.DeepEqual(proseKeys, schemaKeys) {
		t.Fatalf("wscompact.ProseFields() keys = %v, want non-reread schema properties %v", proseKeys, schemaKeys)
	}

	hintedSection := wscompact.HintSection("keep key context", "wsk_test_0123456789")
	const wantEnglishRule = "Write every summary field strictly in English regardless of transcript language; keep non-English text only for short exact quotes of the user's verbatim input embedded in otherwise-English prose."
	for _, tc := range []struct {
		name     string
		hint     string
		wantHint bool
	}{
		{name: "no-hint", hint: "", wantHint: false},
		{name: "with-hint", hint: hintedSection, wantHint: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prompt := wscompact.SummaryInput(map[string]string{"k": "v"}, tc.hint, "stream\n")
			_, tail, ok := strings.Cut(prompt, "</transcript>\n")
			if !ok {
				t.Fatalf("missing </transcript>\\n in prompt:\n%s", prompt)
			}
			anchor := tail
			if tc.wantHint {
				if !strings.HasPrefix(tail, tc.hint) {
					t.Fatalf("hint missing after </transcript>\\n:\n%s", tail)
				}
				var hasHintClose bool
				_, anchor, hasHintClose = strings.Cut(tail, "</hint>\n")
				if !hasHintClose {
					t.Fatalf("missing </hint>\\n in tail:\n%s", tail)
				}
			}
			if !strings.HasPrefix(anchor, "Closing reminder: ") {
				t.Fatalf("closing anchor missing:\n%s", anchor)
			}
			if !strings.Contains(anchor, wantEnglishRule) {
				t.Fatalf("closing anchor missing English-only summary rule:\n%s", anchor)
			}
			if gotHintGuide := strings.Contains(anchor, "The <hint> block"); gotHintGuide != tc.wantHint {
				t.Fatalf("anchor <hint> guidance = %v, want %v:\n%s", gotHintGuide, tc.wantHint, anchor)
			}
			for _, f := range fields {
				if !strings.Contains(anchor, f.Key) {
					t.Fatalf("closing anchor missing prose field %q:\n%s", f.Key, anchor)
				}
			}
		})
	}
}
