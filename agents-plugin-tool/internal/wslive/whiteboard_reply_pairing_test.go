package wslive_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslive"
	oldeffects "github.com/kang-sw/devenv/internal/wslive/testdata/pre_pairing"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func pairedReplyEffect() wswhiteboard.Effect {
	e := replyEffect()
	e.ForPanel, e.ForEntry = "p1", "e1"
	return e
}

func TestWhiteboardReplyPairingCarrierStrictMetadata(t *testing.T) {
	encode := func(effects ...wswhiteboard.Effect) string {
		b, err := json.Marshal(map[string]any{"v": 1, "effects": effects})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for name, fields := range map[string][2]string{
		"resolved": {"p1", "e1"}, "dangling": {"analysis", ""},
		"exact stem cap":  {strings.Repeat("雪", 42) + "xx", ""},
		"exact entry cap": {"p1", "e" + strings.Repeat("9", 31)},
	} {
		t.Run(name, func(t *testing.T) {
			e := replyEffect()
			e.ForPanel, e.ForEntry = fields[0], fields[1]
			entry := wslive.RingEntry{Kind: wslive.RingWhiteboardEffects, Text: encode(e)}
			got, ok := wslive.DecodeWhiteboardEffects(entry)
			if !ok || !reflect.DeepEqual(got, []wswhiteboard.Effect{e}) {
				t.Fatalf("valid pairing: %+v %v", got, ok)
			}
		})
	}
	log := wswhiteboard.Effect{Kind: "log", Field: "text", Topic: "topic", EntryID: "e5", After: "valid sibling"}
	for name, change := range map[string]func(*wswhiteboard.Effect){
		"log role": func(e *wswhiteboard.Effect) { e.Role = ""; e.About = "" },
		"panel role": func(e *wswhiteboard.Effect) {
			e.Kind = "panel"
			e.Field = "payload"
			e.PanelID = "p1"
			e.Role = ""
			e.About = ""
		},
		"topic role": func(e *wswhiteboard.Effect) {
			e.Kind = "topic"
			e.Field = "body"
			e.EntryID = ""
			e.Role = ""
			e.About = ""
		},
		"entry without panel":           func(e *wswhiteboard.Effect) { e.ForPanel = "" },
		"entry with stem":               func(e *wswhiteboard.Effect) { e.ForPanel = "analysis" },
		"entry zero":                    func(e *wswhiteboard.Effect) { e.ForEntry = "e0" },
		"entry leading zero":            func(e *wswhiteboard.Effect) { e.ForEntry = "e01" },
		"entry wrong prefix":            func(e *wswhiteboard.Effect) { e.ForEntry = "p1" },
		"entry suffix":                  func(e *wswhiteboard.Effect) { e.ForEntry = "e1x" },
		"panel leading zero with entry": func(e *wswhiteboard.Effect) { e.ForPanel = "p01" },
		"entry overflow":                func(e *wswhiteboard.Effect) { e.ForEntry = "e" + strings.Repeat("9", 32) },
		"panel overflow":                func(e *wswhiteboard.Effect) { e.ForPanel = strings.Repeat("x", 129) },
		"panel byte overflow":           func(e *wswhiteboard.Effect) { e.ForPanel = strings.Repeat("雪", 43); e.ForEntry = "" },
		"panel whitespace":              func(e *wswhiteboard.Effect) { e.ForPanel = " "; e.ForEntry = "" },
		"panel newline":                 func(e *wswhiteboard.Effect) { e.ForPanel = "x\ny"; e.ForEntry = "" },
	} {
		t.Run(name, func(t *testing.T) {
			e := pairedReplyEffect()
			change(&e)
			got, ok := wslive.DecodeWhiteboardEffects(wslive.RingEntry{Kind: wslive.RingWhiteboardEffects, Text: encode(log, e)})
			if ok || got != nil {
				t.Fatalf("partially accepted invalid carrier: %+v", got)
			}
		})
	}
	valid := encode(log, pairedReplyEffect())
	for _, key := range []string{"forPanel", "forEntry"} {
		value := map[string]string{"forPanel": "p1", "forEntry": "e1"}[key]
		token := `"` + key + `":"` + value + `"`
		for name, replacement := range map[string]string{
			"null":       `"` + key + `":null`,
			"duplicate":  token + "," + token,
			"wrong case": `"` + strings.ToUpper(key) + `":"` + value + `"`,
			"wrong type": `"` + key + `":3`,
		} {
			t.Run(key+"/"+name, func(t *testing.T) {
				raw := strings.Replace(valid, token, replacement, 1)
				got, ok := wslive.DecodeWhiteboardEffects(wslive.RingEntry{Kind: wslive.RingWhiteboardEffects, Text: raw})
				if ok || got != nil {
					t.Fatalf("accepted %s: %s", name, raw)
				}
			})
		}
	}
	invalidUTF8 := strings.Replace(valid, `"forPanel":"p1"`, `"forPanel":"`+string([]byte{255})+`"`, 1)
	if _, ok := wslive.DecodeWhiteboardEffects(wslive.RingEntry{Kind: wslive.RingWhiteboardEffects, Text: invalidUTF8}); ok {
		t.Fatal("invalid UTF-8 accepted")
	}
}

func TestWhiteboardReplyPairingCarrierCrop(t *testing.T) {
	for name, fields := range map[string][2]string{
		"ASCII":        {strings.Repeat("x", 129), "e" + strings.Repeat("9", 32)},
		"UTF8":         {strings.Repeat("雪", 43), "e" + strings.Repeat("9", 32)},
		"invalid UTF8": {strings.Repeat("x", 127) + string([]byte{255}), "e" + strings.Repeat("9", 32)},
	} {
		t.Run(name, func(t *testing.T) {
			effect := pairedReplyEffect()
			effect.ForPanel, effect.ForEntry = fields[0], fields[1]
			entry, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{effect})
			var env struct {
				Effects []wswhiteboard.Effect `json:"effects"`
			}
			if !ok || !entry.Truncated || json.Unmarshal([]byte(entry.Text), &env) != nil || len(env.Effects) != 1 {
				t.Fatalf("carrier: %+v", entry)
			}
			got := env.Effects[0]
			if len(got.ForPanel) > 128 || !utf8.ValidString(got.ForPanel) || len(got.ForEntry) != 32 || !utf8.ValidString(got.ForEntry) {
				t.Fatalf("crop bounds: %+v", got)
			}
		})
	}
	effect := pairedReplyEffect()
	effect.ForPanel = strings.Repeat("雪", 42) + "xx"
	effect.ForEntry = ""
	entry, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{effect})
	got, ok := wslive.DecodeWhiteboardEffects(entry)
	if !ok || entry.Truncated || !reflect.DeepEqual(got, []wswhiteboard.Effect{effect}) {
		t.Fatal("in-bounds pairing changed")
	}
}

func TestWhiteboardReplyPairingOldDecoderT1RetainedRingText(t *testing.T) {
	// This fixture knows role/about, proving that only the new keys degrade.
	legacy, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{replyEffect()})
	old := oldeffects.RingEntry{Kind: legacy.Kind, Text: legacy.Text, Caption: legacy.Caption}
	if _, ok := oldeffects.DecodeWhiteboardEffects(old); !ok {
		t.Fatal("pre-pairing reply refused")
	}
	effects := []wswhiteboard.Effect{replyEffect(), pairedReplyEffect()}
	entry, _ := wslive.NewWhiteboardEffects(effects)
	dir := t.TempDir()
	unpin := wslive.PinRing(dir)
	if err := wslive.AppendRing(dir, []wslive.RingEntry{entry}); err != nil {
		_ = unpin()
		t.Fatal(err)
	}
	if err := unpin(); err != nil {
		t.Fatal(err)
	}
	rows, err := wslive.ReadRing(dir)
	if err != nil || len(rows) != 1 {
		t.Fatalf("ring read: %+v %v", rows, err)
	}
	retained := rows[0]
	old = oldeffects.RingEntry{Kind: retained.Kind, Text: retained.Text, Caption: retained.Caption}
	if got, ok := oldeffects.DecodeWhiteboardEffects(old); ok || got != nil {
		t.Fatal("old decoder partially accepted new carrier")
	}
	if got := oldeffects.WhiteboardEffectsFallback(old); got != retained.Text || got != wslive.WhiteboardEffectsFallback(retained.RingEntry) {
		t.Fatal("old fallback lost retained text")
	}
	reopened, err := wslive.ReadRing(dir)
	if err != nil || len(reopened) != 1 || reopened[0].Text != retained.Text {
		t.Fatal("downgrade rewrote ring Text")
	}
	got, ok := wslive.DecodeWhiteboardEffects(reopened[0].RingEntry)
	if !ok || !reflect.DeepEqual(got, effects) {
		t.Fatalf("new reader failed to recover pairing: %+v %v", got, ok)
	}
}
