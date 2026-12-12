package wsinbox

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

type captureFixtures struct {
	Valid []struct {
		Name, Text string
		Capture    Capture
	}
	Malformed []struct{ Name, Text string }
	Documents []struct {
		Name, Text string
		Parts      []struct {
			Text  string
			Valid *int
		}
	}
	Escape      []struct{ Name, Raw, Text, Attr string }
	Projections []json.RawMessage
	Legacy      []json.RawMessage
	Fits        []json.RawMessage
}

func readCaptureFixtures(t *testing.T) captureFixtures {
	t.Helper()
	data, err := os.ReadFile("testdata/capture-envelope.json")
	if err != nil {
		t.Fatal(err)
	}
	var f captureFixtures
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestCaptureSharedFixtures(t *testing.T) {
	f := readCaptureFixtures(t)
	for _, v := range f.Valid {
		t.Run("valid/"+v.Name, func(t *testing.T) {
			block, err := CaptureBlock(v.Capture)
			if err != nil || block != v.Text {
				t.Fatalf("serialize: %v\n got %s\nwant %s", err, block, v.Text)
			}
			parts := ParseCaptures(v.Text)
			if len(parts) != 1 || parts[0].Text != v.Text || !reflect.DeepEqual(parts[0].Capture, &v.Capture) {
				t.Fatalf("parse: %+v; want %+v", parts, v.Capture)
			}
			round, err := CaptureBlock(*parts[0].Capture)
			if err != nil || round != v.Text {
				t.Fatalf("round trip: %v %q", err, round)
			}
			entry := Entry{Parts: []string{v.Text}}
			if !strings.Contains(entry.Text(), v.Text) {
				t.Fatal("Entry.Text rewrote capture")
			}
		})
	}
	for _, v := range f.Malformed {
		t.Run("malformed/"+v.Name, func(t *testing.T) {
			parts := ParseCaptures(v.Text)
			if len(parts) != 1 || parts[0].Text != v.Text || parts[0].Capture != nil {
				t.Fatalf("not literal: %+v", parts)
			}
		})
	}
	for _, v := range f.Documents {
		t.Run("document/"+v.Name, func(t *testing.T) {
			parts := ParseCaptures(v.Text)
			if len(parts) != len(v.Parts) {
				t.Fatalf("got %d parts, want %d: %+v", len(parts), len(v.Parts), parts)
			}
			for i, want := range v.Parts {
				var c *Capture
				if want.Valid != nil {
					c = &f.Valid[*want.Valid].Capture
				}
				if parts[i].Text != want.Text || !reflect.DeepEqual(parts[i].Capture, c) {
					t.Fatalf("part %d: %+v want %q %+v", i, parts[i], want.Text, c)
				}
			}
		})
	}
	for _, v := range f.Escape {
		t.Run("escape/"+v.Name, func(t *testing.T) {
			if got := captureEscape(v.Raw, false); got != v.Text {
				t.Fatalf("text: %q want %q", got, v.Text)
			}
			if got := captureEscape(v.Raw, true); got != v.Attr {
				t.Fatalf("attr: %q want %q", got, v.Attr)
			}
			for _, encoded := range []string{v.Text, v.Attr} {
				if got := captureDecode(encoded); got != v.Raw {
					t.Fatalf("decode: %q want %q", got, v.Raw)
				}
			}
		})
	}
	// Client-side algorithms share their expected canonical outputs with Go.
	for name, entries := range map[string][]json.RawMessage{"projections": f.Projections, "legacy": f.Legacy, "fits": f.Fits} {
		t.Run(name, func(t *testing.T) {
			for _, entry := range entries {
				var row struct {
					Name       string
					Projection *CaptureDOM
					Output     *CaptureDOM
				}
				if err := json.Unmarshal(entry, &row); err != nil {
					t.Fatal(err)
				}
				t.Run(row.Name, func(t *testing.T) {
					dom := row.Projection
					if name == "fits" {
						dom = row.Output
						if dom == nil {
							t.Fatal("fit output is null")
						}
					}
					if dom == nil {
						return
					}
					state := "ok"
					capture := Capture{Card: "frame", Path: "/fixture.html", Rect: CaptureRect{Width: 1, Height: 1},
						Raster: "unavailable", LineageState: &state, DOM: dom}
					block, err := CaptureBlock(capture)
					if err != nil {
						t.Fatalf("client output rejected: %v", err)
					}
					parts := ParseCaptures(block)
					if len(parts) != 1 || parts[0].Text != block || !reflect.DeepEqual(parts[0].Capture, &capture) {
						t.Fatalf("client output round trip: %+v; want %+v", parts, capture)
					}
					round, err := CaptureBlock(*parts[0].Capture)
					if err != nil || round != block {
						t.Fatalf("client output reserialization: %v %q; want %q", err, round, block)
					}
				})
			}
		})
	}
}

func TestCaptureRejectsEscapedDOMOverBudget(t *testing.T) {
	c := readCaptureFixtures(t).Valid[0].Capture
	c.DOM.Context = []string{strings.Repeat("&", 120), strings.Repeat("&", 120), strings.Repeat("&", 120), strings.Repeat("&", 120)}
	if _, err := CaptureBlock(c); err == nil {
		t.Fatal("accepted oversized DOM")
	}
	// All field limits still fit. Only the escaped DOM byte budget is exceeded.
	raw := strings.Replace(readCaptureFixtures(t).Valid[0].Text,
		"html &gt; body &gt; main#app &gt; ul.list",
		captureEscape(strings.Join(c.DOM.Context, " > "), false), 1)
	if got := ParseCaptures(raw); len(got) != 1 || got[0].Capture != nil || got[0].Text != raw {
		t.Fatalf("not literal: %+v", got)
	}
}

func TestCaptureLexerOpaqueBoundaries(t *testing.T) {
	valid := readCaptureFixtures(t).Valid[1].Text
	for _, text := range []string{
		"<!--\n" + valid + "\n-->",
		"<![CDATA[\n" + valid + "\n]]>",
		"<?opaque\n" + valid + "\n?>",
		"<thing a='\n" + valid + "\n'>",
		"<!DOCTYPE x>\n" + valid,
		"<ws:capture>\n<!-- </ws:capture> -->\n" + valid + "\n</ws:capture>",
		"<ws:capture attr='</ws:capture>'>\n" + valid + "\n</ws:capture>",
		"<ws:capture>\n<broken '\n</ws:capture>\n" + valid,
	} {
		parts := ParseCaptures(text)
		if len(parts) != 1 || parts[0].Text != text || parts[0].Capture != nil {
			t.Fatalf("exposed opaque group: %+v", parts)
		}
	}
	for _, prefix := range []string{"<ws:capture-extra>\n", "</ws:capture-extra>\n", "ordinary < value\n"} {
		parts := ParseCaptures(prefix + valid)
		if len(parts) != 2 || parts[1].Capture == nil {
			t.Fatalf("prefix swallowed independent capture: %+v", parts)
		}
	}
}

func TestCaptureSerializerRejectsInvalidFields(t *testing.T) {
	base := readCaptureFixtures(t).Valid[0].Capture
	for name, mutate := range map[string]func(*Capture){
		"path-relative":         func(c *Capture) { c.Path = "relative" },
		"path-too-long":         func(c *Capture) { c.Path = "/" + strings.Repeat("😀", 2048) },
		"path-control":          func(c *Capture) { c.Path += "\u0085" },
		"path-line-separator":   func(c *Capture) { c.Path += "\u2028" },
		"rect-negative":         func(c *Capture) { c.Rect.X = -1 },
		"rect-large":            func(c *Capture) { c.Rect.Height = 9007199254740992 },
		"rect-empty":            func(c *Capture) { c.Rect.Width = 0 },
		"card":                  func(c *Capture) { c.Card = "text" },
		"raster":                func(c *Capture) { c.Raster = "browser-fallback" },
		"image-missing":         func(c *Capture) { c.Image = nil },
		"image-unexpected":      func(c *Capture) { c.Raster = "unavailable" },
		"image-zero":            func(c *Capture) { n := 0; c.Image = &n },
		"image-large":           func(c *Capture) { n := 1000000; c.Image = &n },
		"state-missing":         func(c *Capture) { c.LineageState = nil },
		"state-unknown":         func(c *Capture) { s := "none"; c.LineageState = &s },
		"state-without-dom":     func(c *Capture) { c.DOM = nil },
		"state-not-ok":          func(c *Capture) { s := "empty"; c.LineageState = &s },
		"image-lineage":         func(c *Capture) { c.Card = "image" },
		"window-path":           func(c *Capture) { c.Card = "window" },
		"window-raster":         func(c *Capture) { c.Card = "window"; c.Path = ""; c.Raster = "capture-failed"; c.Image = nil },
		"note-cr":               func(c *Capture) { c.Note = "\r" },
		"invalid-utf8":          func(c *Capture) { c.Note = string([]byte{0xff}) },
		"method":                func(c *Capture) { c.DOM.Method = "grid" },
		"context-empty-segment": func(c *Capture) { c.DOM.Context = []string{"a", ""} },
		"context-space":         func(c *Capture) { c.DOM.Context = []string{"a b"} },
		"context-too-many":      func(c *Capture) { c.DOM.Context = make([]string, 7) },
		"selector-space":        func(c *Capture) { s := "a  > b"; c.DOM.Center = &s },
		"selector-length":       func(c *Capture) { s := strings.Repeat("😀", 61); c.DOM.Center = &s },
		"items-too-many":        func(c *Capture) { c.DOM.Items = make([]CaptureItem, 6) },
		"excerpt-length":        func(c *Capture) { c.DOM.Items = []CaptureItem{{Selector: "a", Text: strings.Repeat("😀", 41)}} },
		"excerpt-control":       func(c *Capture) { c.DOM.Items = []CaptureItem{{Selector: "a", Text: "a\nb"}} },
		"dom-empty":             func(c *Capture) { c.DOM.Items = nil; c.DOM.Center = nil },
	} {
		t.Run(name, func(t *testing.T) {
			c := base
			d := *base.DOM
			c.DOM = &d
			mutate(&c)
			if _, err := CaptureBlock(c); err == nil {
				t.Fatal("invalid input accepted")
			}
		})
	}
}
