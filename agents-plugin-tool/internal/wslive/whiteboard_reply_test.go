package wslive_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslive"
	oldeffects "github.com/kang-sw/devenv/internal/wslive/testdata/pre_reply"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func replyEffect() wswhiteboard.Effect {
	return wswhiteboard.Effect{Kind: "log", Field: "text", Topic: "topic", EntryID: "e2", Role: "reply", About: "Why?", After: "Answer 雪\n\n- first\n- second"}
}

func TestWhiteboardReplyCarrierCutAtExactByteBoundary(t *testing.T) {
	for _, body := range []string{strings.Repeat("x", 4096), strings.Repeat("🙂", 1024), strings.Repeat("x", 4097), strings.Repeat("雪", 1366), strings.Repeat("🙂", 1025)} {
		effect := replyEffect()
		effect.After = body
		entry, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{effect})
		effects, ok := wslive.DecodeWhiteboardEffects(entry)
		if !ok || len(effects) != 1 {
			t.Fatal("cut carrier failed to decode")
		}
		text, cut := wslive.WhiteboardReplyCut(effects[0])
		wantCut := len(body) > 4096
		if cut != wantCut || entry.Truncated != wantCut || !utf8.ValidString(text) || len(effects[0].After) > 4096 || !strings.HasPrefix(body, text) {
			t.Fatalf("body=%d preview=%d cut=%v truncated=%v", len(body), len(text), cut, entry.Truncated)
		}
		if !cut && text != body {
			t.Fatal("exact limit changed")
		}
		if cut && len(text) > 4096-len(wslive.WhiteboardReplyCutMarker) {
			t.Fatal("marker overflows bound")
		}
	}
	e := replyEffect()
	e.Role = ""
	e.After = "literal" + wslive.WhiteboardReplyCutMarker
	if text, cut := wslive.WhiteboardReplyCut(e); cut || text != e.After {
		t.Fatal("log treated as cut reply")
	}
}

func TestWhiteboardReplyCarrierStrictMetadata(t *testing.T) {
	e := replyEffect()
	e.About = strings.Repeat("雪", 342)
	entry, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{e})
	effects, ok := wslive.DecodeWhiteboardEffects(entry)
	if !ok || len(effects[0].About) > 1024 || !utf8.ValidString(effects[0].About) || !entry.Truncated {
		t.Fatal("about crop failed")
	}
	e = replyEffect()
	e.About = strings.Repeat("x", 1024)
	entry, _ = wslive.NewWhiteboardEffects([]wswhiteboard.Effect{e})
	if _, ok := wslive.DecodeWhiteboardEffects(entry); !ok || entry.Truncated {
		t.Fatal("exact about cap refused")
	}
	// Serialize directly to test the decoder rather than the bounded writer.
	encode := func(es ...wswhiteboard.Effect) string {
		b, err := json.Marshal(map[string]any{"v": 1, "effects": es})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	valid := encode(replyEffect())
	var bad []string
	for _, change := range []func(*wswhiteboard.Effect){
		func(e *wswhiteboard.Effect) { e.Role = "future" },
		func(e *wswhiteboard.Effect) { e.Role = strings.Repeat("x", 33) },
		func(e *wswhiteboard.Effect) { e.Role = "" },
		func(e *wswhiteboard.Effect) { e.Kind = "topic"; e.Field = "body"; e.EntryID = "" },
		func(e *wswhiteboard.Effect) { e.Kind = "panel"; e.Field = "payload"; e.PanelID = "p1" },
		func(e *wswhiteboard.Effect) { e.Field = "recap" },
		func(e *wswhiteboard.Effect) { e.About = strings.Repeat("x", 1025) },
		func(e *wswhiteboard.Effect) { e.After = strings.Repeat("x", 4097) },
	} {
		e := replyEffect()
		change(&e)
		bad = append(bad, encode(wswhiteboard.Effect{Kind: "log", Field: "text", Topic: "topic", EntryID: "e1", After: "valid sibling"}, e))
	}
	bad = append(bad,
		strings.Replace(valid, `"role":"reply"`, `"role":null`, 1),
		strings.Replace(valid, `"role":"reply"`, `"role":"reply","role":"reply"`, 1),
		strings.Replace(valid, `"role":"reply"`, `"role":5`, 1),
		strings.Replace(valid, `"about":"Why?"`, `"about":null`, 1),
		strings.Replace(valid, `"about":"Why?"`, `"about":"Why?","about":"again"`, 1),
		strings.Replace(valid, `"role":"reply"`, `"ROLE":"reply"`, 1),
		strings.Replace(valid, `"v":1`, `"v":1,"role":"reply"`, 1),
		strings.Replace(valid, `"role":"reply"`, `"role":"reply","unknown":"x"`, 1),
		valid+`{}`, `{`,
	)
	for i, raw := range bad {
		entry := wslive.RingEntry{Kind: wslive.RingWhiteboardEffects, Text: raw}
		if effects, ok := wslive.DecodeWhiteboardEffects(entry); ok || effects != nil {
			t.Fatalf("accepted invalid metadata %d: %.200s", i, raw)
		}
	}
	// Writer crops arbitrary role input but decoder still rejects an unknown role.
	e = replyEffect()
	e.Role = strings.Repeat("r", 5000)
	entry, _ = wslive.NewWhiteboardEffects([]wswhiteboard.Effect{e})
	var env struct {
		Effects []wswhiteboard.Effect `json:"effects"`
	}
	if err := json.Unmarshal([]byte(entry.Text), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Effects[0].Role) != 32 || !entry.Truncated {
		t.Fatal("role not bounded by writer")
	}
	if _, ok := wslive.DecodeWhiteboardEffects(entry); ok {
		t.Fatal("unknown cropped role accepted")
	}
}

func TestWhiteboardReplyOldDecoderT1RetainedRingText(t *testing.T) {
	log := wswhiteboard.Effect{Kind: "log", Field: "text", Topic: "topic", EntryID: "e1", After: "status"}
	legacy, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{log})
	old := oldeffects.RingEntry{Kind: legacy.Kind, Text: legacy.Text, Caption: legacy.Caption}
	if _, ok := oldeffects.DecodeWhiteboardEffects(old); !ok {
		t.Fatal("old v1 log refused by old decoder")
	}
	if _, ok := wslive.DecodeWhiteboardEffects(legacy); !ok {
		t.Fatal("old v1 log refused by new decoder")
	}
	effects := []wswhiteboard.Effect{log, replyEffect(), log}
	entry, _ := wslive.NewWhiteboardEffects(effects)
	dir := t.TempDir()
	unpin := wslive.PinRing(dir)
	if err := wslive.AppendRing(dir, []wslive.RingEntry{entry}); err != nil {
		t.Fatal(err)
	}
	if err := unpin(); err != nil {
		t.Fatal(err)
	}
	rows, err := wslive.ReadRing(dir)
	if err != nil || len(rows) != 1 {
		t.Fatalf("ring: %v %v", rows, err)
	}
	retained := rows[0]
	old = oldeffects.RingEntry{Kind: retained.Kind, Text: retained.Text, Caption: retained.Caption}
	if got, ok := oldeffects.DecodeWhiteboardEffects(old); ok || got != nil {
		t.Fatal("old decoder partially interpreted mixed carrier")
	}
	if fallback := oldeffects.WhiteboardEffectsFallback(old); fallback == "" || len(fallback) > 4096 {
		t.Fatal("T1 raw fallback missing/unbounded")
	}
	// The old display path only reads Text. A new read of retained ring data
	// recovers the complete typed reply without any board lookup or rewriting.
	reopened, err := wslive.ReadRing(dir)
	if err != nil || len(reopened) != 1 || reopened[0].Text != retained.Text {
		t.Fatal("old display mutated ring text")
	}
	got, ok := wslive.DecodeWhiteboardEffects(reopened[0].RingEntry)
	if !ok || !reflect.DeepEqual(got, effects) {
		t.Fatalf("new decoder lost reply: %+v %v", got, ok)
	}
}
