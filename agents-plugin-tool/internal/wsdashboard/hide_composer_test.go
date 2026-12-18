package wsdashboard

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func parseHTMLDoc(t *testing.T, body string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatalf("parse HTML: %v", err)
	}
	return doc
}

func findHTMLNode(n *html.Node, match func(*html.Node) bool) *html.Node {
	if n == nil {
		return nil
	}
	if match(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if got := findHTMLNode(c, match); got != nil {
			return got
		}
	}
	return nil
}

func htmlAttr(n *html.Node, key string) (string, bool) {
	if n == nil {
		return "", false
	}
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func findByTag(doc *html.Node, tag string) *html.Node {
	return findHTMLNode(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == tag
	})
}

func findByID(doc *html.Node, id string) *html.Node {
	return findHTMLNode(doc, func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return false
		}
		v, ok := htmlAttr(n, "id")
		return ok && v == id
	})
}

func hasClass(n *html.Node, cls string) bool {
	v, ok := htmlAttr(n, "class")
	if !ok {
		return false
	}
	for _, f := range strings.Fields(v) {
		if f == cls {
			return true
		}
	}
	return false
}

func findByClass(doc *html.Node, cls string) *html.Node {
	return findHTMLNode(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && hasClass(n, cls)
	})
}

// TestHideComposerFlagT0 pins the additive hide_composer=1 framed session flag:
//   - ?frame=1&compact=1&hide_composer=1 sets data-compact="1" and
//     data-hide-composer="1" on <html>, omits data-has-composer on #grid,
//     omits #composer and all inner composer controls entirely, and renders
//     only a minimal hidden #r-ctx carrier alongside the live feed.
//   - ?frame=1&hide_composer=1 without compact=1 is a no-op: standard framed
//     layout with #composer and data-has-composer intact and no
//     data-hide-composer attribute on <html>.
//   - Absent hide_composer (?frame=1&compact=1 and ?frame=1) preserves the
//     existing compact and full framed layouts unchanged (T0).
//   - Non-framed ?compact=1&hide_composer=1 still serves the shell page without
//     data-hide-composer on <html>.
func TestHideComposerFlagT0(t *testing.T) {
	f := frameWindowFixture(t)

	// 1. Framed compact with hide_composer=1 omits #composer and all composer
	// controls while keeping the conversation feed and #r-ctx mounted.
	code, hiddenPage := get(t, f.base+"/s/livesession?frame=1&compact=1&hide_composer=1")
	if code != http.StatusOK {
		t.Fatalf("framed compact hide_composer = %d", code)
	}
	hiddenDoc := parseHTMLDoc(t, hiddenPage)
	hiddenHTML := findByTag(hiddenDoc, "html")
	for k, want := range map[string]string{
		"data-frame":         "1",
		"data-compact":       "1",
		"data-hide-composer": "1",
	} {
		if got, ok := htmlAttr(hiddenHTML, k); !ok || got != want {
			t.Errorf("hide_composer=1 <html> attr %s = %q (ok=%v), want %q", k, got, ok, want)
		}
	}
	if grid := findByID(hiddenDoc, "grid"); grid == nil {
		t.Error("hide_composer=1 page missing #grid")
	} else if _, has := htmlAttr(grid, "data-has-composer"); has {
		t.Error("hide_composer=1 page must omit data-has-composer on #grid")
	}
	ctxHost := findByClass(hiddenDoc, "mini-ctx-host")
	if ctxHost == nil {
		t.Error("hide_composer=1 page missing .mini-ctx-host")
	} else {
		if _, ok := htmlAttr(ctxHost, "hidden"); !ok {
			t.Error(".mini-ctx-host must carry hidden attribute")
		}
		if got, _ := htmlAttr(ctxHost, "aria-hidden"); got != "true" {
			t.Errorf(".mini-ctx-host aria-hidden = %q, want true", got)
		}
		if findByID(ctxHost, "r-ctx") == nil {
			t.Error(".mini-ctx-host must contain #r-ctx")
		}
	}
	for _, wantID := range []string{"convo", "r-entries", "r-convlive", "r-ctx"} {
		if findByID(hiddenDoc, wantID) == nil {
			t.Errorf("hide_composer=1 page missing #%s", wantID)
		}
	}
	for _, forbidID := range []string{
		"composer", "ctext", "csend", "cchips", "cimgs",
		"cfile", "cattach", "composer-harness", "ibadge", "cvox", "wbonly", "session-controls-trigger", "heldacts",
	} {
		if findByID(hiddenDoc, forbidID) != nil {
			t.Errorf("hide_composer=1 page must omit #%s", forbidID)
		}
	}

	// 2. Framed hide_composer=1 without compact=1 is a no-op.
	code, nonCompactPage := get(t, f.base+"/s/livesession?frame=1&hide_composer=1")
	if code != http.StatusOK {
		t.Fatalf("framed hide_composer without compact = %d", code)
	}
	nonCompactDoc := parseHTMLDoc(t, nonCompactPage)
	nonCompactHTML := findByTag(nonCompactDoc, "html")
	if _, has := htmlAttr(nonCompactHTML, "data-hide-composer"); has {
		t.Error("frame=1&hide_composer=1 without compact=1 must not emit data-hide-composer on <html>")
	}
	if _, has := htmlAttr(nonCompactHTML, "data-compact"); has {
		t.Error("frame=1&hide_composer=1 without compact=1 must not emit data-compact on <html>")
	}
	if grid := findByID(nonCompactDoc, "grid"); grid == nil {
		t.Error("frame=1&hide_composer=1 missing #grid")
	} else if _, has := htmlAttr(grid, "data-has-composer"); !has {
		t.Error("frame=1&hide_composer=1 without compact=1 must retain data-has-composer")
	}
	if findByID(nonCompactDoc, "composer") == nil || findByID(nonCompactDoc, "ctext") == nil || findByID(nonCompactDoc, "csend") == nil {
		t.Error("frame=1&hide_composer=1 without compact=1 must retain #composer, #ctext, and #csend")
	}
	if findByClass(nonCompactDoc, "mini-ctx-host") != nil {
		t.Error("frame=1&hide_composer=1 without compact=1 must not emit .mini-ctx-host")
	}

	// 3. Absent hide_composer (?frame=1&compact=1) preserves compact composer (T0).
	code, compactPage := get(t, f.base+"/s/livesession?frame=1&compact=1")
	if code != http.StatusOK {
		t.Fatalf("framed compact = %d", code)
	}
	compactDoc := parseHTMLDoc(t, compactPage)
	compactHTML := findByTag(compactDoc, "html")
	if got, _ := htmlAttr(compactHTML, "data-compact"); got != "1" {
		t.Errorf("compact page data-compact = %q, want 1", got)
	}
	if _, has := htmlAttr(compactHTML, "data-hide-composer"); has {
		t.Error("compact page without flag must not emit data-hide-composer on <html>")
	}
	if grid := findByID(compactDoc, "grid"); grid == nil {
		t.Error("compact page missing #grid")
	} else if _, has := htmlAttr(grid, "data-has-composer"); !has {
		t.Error("compact page without flag must retain data-has-composer")
	}
	for _, wantID := range []string{"composer", "ctext", "csend"} {
		if findByID(compactDoc, wantID) == nil {
			t.Errorf("compact page without flag missing #%s", wantID)
		}
	}
	if findByClass(compactDoc, "mini-ctx-host") != nil {
		t.Error("compact page without flag must not emit .mini-ctx-host")
	}

	// 4. Standard framed page (?frame=1) without compact or hide_composer is unchanged.
	code, normalPage := get(t, f.base+"/s/livesession?frame=1")
	if code != http.StatusOK {
		t.Fatalf("framed normal = %d", code)
	}
	normalDoc := parseHTMLDoc(t, normalPage)
	normalHTML := findByTag(normalDoc, "html")
	if _, has := htmlAttr(normalHTML, "data-hide-composer"); has {
		t.Error("normal framed page must not emit data-hide-composer on <html>")
	}
	if findByClass(normalDoc, "mini-ctx-host") != nil {
		t.Error("normal framed page must not emit .mini-ctx-host")
	}
	if grid := findByID(normalDoc, "grid"); grid == nil {
		t.Error("normal framed page missing #grid")
	} else if _, has := htmlAttr(grid, "data-has-composer"); !has {
		t.Error("normal framed page must retain data-has-composer")
	}
	if findByID(normalDoc, "composer") == nil {
		t.Error("normal framed page must retain #composer")
	}
	// Non-compact hide_composer=1 must share the exact same frameKind as plain ?frame=1.
	normalKind, _ := htmlAttr(normalHTML, "data-kind")
	nonCompactKind, _ := htmlAttr(nonCompactHTML, "data-kind")
	if normalKind == "" || normalKind != nonCompactKind {
		t.Errorf("frame=1&hide_composer=1 kind = %q, want normal kind %q", nonCompactKind, normalKind)
	}

	// 5. Non-framed request with hide_composer=1 serves the shell without data-hide-composer on <html>.
	code, shellPage := get(t, f.base+"/s/livesession?compact=1&hide_composer=1")
	if code != http.StatusOK {
		t.Fatalf("non-framed shell = %d", code)
	}
	shellDoc := parseHTMLDoc(t, shellPage)
	shellHTML := findByTag(shellDoc, "html")
	if got, _ := htmlAttr(shellHTML, "data-shell"); got != "1" {
		t.Errorf("non-framed request <html> data-shell = %q, want 1", got)
	}
	if _, has := htmlAttr(shellHTML, "data-hide-composer"); has {
		t.Error("shell page must not emit data-hide-composer on <html>")
	}
}

// TestHideComposerFrameKindAndFragmentConflict pins that HideComposer participates
// in frameKind so in-place fragment swaps never mix hidden-composer and visible-composer
// layouts.
func TestHideComposerFrameKindAndFragmentConflict(t *testing.T) {
	base := sessionPageData{
		SessionView: SessionView{ReplyID: "minichat01", Adapter: true, Lang: "en"},
		Frame:       true,
		Compact:     true,
	}
	hidden := base
	hidden.HideComposer = true
	if frameKind(base) == frameKind(hidden) {
		t.Fatal("HideComposer did not change frameKind")
	}

	f := frameWindowFixture(t)
	code, _, compactBody := fetchFragment(t, http.MethodGet, f.base+"/s/livesession/fragment?compact=1")
	if code != http.StatusOK {
		t.Fatalf("compact fragment = %d: %s", code, compactBody)
	}
	var compactFrag fragmentAnswer
	if err := json.Unmarshal([]byte(compactBody), &compactFrag); err != nil {
		t.Fatal(err)
	}

	code, _, hiddenBody := fetchFragment(t, http.MethodGet, f.base+"/s/livesession/fragment?compact=1&hide_composer=1")
	if code != http.StatusOK {
		t.Fatalf("hidden fragment = %d: %s", code, hiddenBody)
	}
	var hiddenFrag fragmentAnswer
	if err := json.Unmarshal([]byte(hiddenBody), &hiddenFrag); err != nil {
		t.Fatal(err)
	}
	if hiddenFrag.Kind == compactFrag.Kind {
		t.Fatalf("fragment kind matched despite hide_composer=1 (%q)", hiddenFrag.Kind)
	}
	if hiddenFrag.Boot.Root["data-hide-composer"] != "1" {
		t.Errorf("fragment boot.root[data-hide-composer] = %q, want 1", hiddenFrag.Boot.Root["data-hide-composer"])
	}
	if compactFrag.Boot.Root["data-hide-composer"] != "" {
		t.Errorf("compact fragment unexpectedly set data-hide-composer=%q", compactFrag.Boot.Root["data-hide-composer"])
	}
	if _, hasComposerSlot := hiddenFrag.Slots["composer-harness"]; hasComposerSlot {
		t.Error("hide_composer=1 fragment must not carry composer-harness slot")
	}

	// Passing compact-only kind to hide_composer=1 fragment must return 409 with hidden kind.
	code, h, conflict := fetchFragment(t, http.MethodGet, f.base+"/s/livesession/fragment?compact=1&hide_composer=1&kind="+compactFrag.Kind)
	var k struct {
		Kind string `json:"kind"`
	}
	if code != http.StatusConflict || json.Unmarshal([]byte(conflict), &k) != nil || k.Kind != hiddenFrag.Kind || h.Get("Cache-Control") != "no-store" {
		t.Errorf("hide_composer kind mismatch = %d %q (want 409 with kind %q)", code, conflict, hiddenFrag.Kind)
	}
}
