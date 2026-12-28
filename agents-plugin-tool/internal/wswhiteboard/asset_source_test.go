package wswhiteboard

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
)

func whiteboardTestAsset(name string) ([]byte, error) {
	name = strings.TrimPrefix(name, "assets/")
	asset, err := readPageSource(embeddedAsset, name)
	if err != nil || name != "stream.js" {
		return asset, err
	}
	// History fixtures need the same scheduler installed by the page before
	// the stream. Do not make production scheduling conditional on a test stub.
	scheduler, err := embeddedAsset("layout-phase.js")
	if err != nil {
		return nil, err
	}
	return append(append(scheduler, '\n'), asset...), nil
}

// Every embedded stylesheet fragment must participate in the served assembly.
// Otherwise adding a page-*.css file silently leaves its styles out of pages.
func TestPageSourceIncludesAllEmbeddedStyles(t *testing.T) {
	files, err := fs.Glob(assetFS, "assets/page-*.css")
	if err != nil {
		t.Fatal(err)
	}
	included := make(map[string]bool, len(pageStyleFiles))
	for _, name := range pageStyleFiles {
		if included[name] {
			t.Errorf("stylesheet %s is included more than once", name)
		}
		included[name] = true
	}
	for _, name := range files {
		if !included[strings.TrimPrefix(name, "assets/")] {
			t.Errorf("embedded stylesheet %s is missing from pageStyleFiles", name)
		}
	}
}

// Every embedded stream fragment must participate in the served assembly.
func TestPageSourceIncludesAllEmbeddedStreamScripts(t *testing.T) {
	files, err := fs.Glob(assetFS, "assets/stream-*.js")
	if err != nil {
		t.Fatal(err)
	}
	included := make(map[string]bool, len(pageStreamFiles))
	for _, name := range pageStreamFiles {
		if included[name] {
			t.Errorf("stream script %s is included more than once", name)
		}
		included[name] = true
	}
	for _, name := range files {
		if !included[strings.TrimPrefix(name, "assets/")] {
			t.Errorf("embedded stream script %s is missing from pageStreamFiles", name)
		}
	}
}

// Every embedded pill fragment must participate in the served assembly.
func TestPageSourceIncludesAllEmbeddedPillScripts(t *testing.T) {
	files, err := fs.Glob(assetFS, "assets/pill-*.js")
	if err != nil {
		t.Fatal(err)
	}
	included := make(map[string]bool, len(pillFiles))
	for _, name := range pillFiles {
		if included[name] {
			t.Errorf("pill script %s is included more than once", name)
		}
		included[name] = true
	}
	for _, name := range files {
		if !included[strings.TrimPrefix(name, "assets/")] {
			t.Errorf("embedded pill script %s is missing from pillFiles", name)
		}
	}
}

func TestPageSourceAssembly(t *testing.T) {
	files := []string{"page.css", "page-items.css", "page-items-status.css", "page-stream.css", "page-stream-paired.css", "page-panel-diff.css", "page-panels.css", "page-sticky.css", "viewer.css", "page-bpc.css", "page-fold.css", "page-code.css"}
	var calls []string
	raw, err := readPageSource(func(name string) ([]byte, error) {
		calls = append(calls, name)
		return []byte("<" + name + ">"), nil
	}, "page.css")
	want := "<" + strings.Join(files, "><") + ">"
	if err != nil || string(raw) != want || strings.Join(calls, ",") != strings.Join(files, ",") {
		t.Fatalf("assembly = %q, %v, reads %v; want %q, reads %v", raw, err, calls, want, files)
	}
	for _, missing := range files {
		failure := errors.New("missing " + missing)
		_, err := readPageSource(func(name string) ([]byte, error) {
			if name == missing {
				return nil, failure
			}
			return []byte(name), nil
		}, "page.css")
		if !errors.Is(err, failure) {
			t.Errorf("missing %s: got %v", missing, err)
		}
	}
	streamFiles := []string{"stream.js", "stream-payload.js", "stream-lazy.js", "stream-hydrate.js", "stream-navigation.js", "stream-navigation-init.js", "stream-range-read.js", "stream-range.js", "stream-view.js", "stream-view-owner.js", "stream-hold.js", "stream-panels.js", "stream-events.js"}
	calls = nil
	raw, err = readPageSource(func(name string) ([]byte, error) {
		calls = append(calls, name)
		return []byte("<" + name + ">"), nil
	}, "stream.js")
	want = "<" + strings.Join(streamFiles, "><") + ">"
	if err != nil || string(raw) != want || strings.Join(calls, ",") != strings.Join(streamFiles, ",") {
		t.Fatalf("stream assembly = %q, %v, reads %v; want %q, reads %v", raw, err, calls, want, streamFiles)
	}
	for _, missing := range streamFiles {
		failure := errors.New("missing " + missing)
		_, err := readPageSource(func(name string) ([]byte, error) {
			if name == missing {
				return nil, failure
			}
			return []byte(name), nil
		}, "stream.js")
		if !errors.Is(err, failure) {
			t.Errorf("missing %s: got %v", missing, err)
		}
	}
	wantPillFiles := []string{"pill.js", "pill-ui.js", "pill-pager.js"}
	calls = nil
	raw, err = readPageSource(func(name string) ([]byte, error) {
		calls = append(calls, name)
		return []byte("<" + name + ">"), nil
	}, "pill.js")
	want = "<" + strings.Join(wantPillFiles, "><") + ">"
	if err != nil || string(raw) != want || strings.Join(calls, ",") != strings.Join(wantPillFiles, ",") {
		t.Fatalf("pill assembly = %q, %v, reads %v; want %q, reads %v", raw, err, calls, want, wantPillFiles)
	}
	for _, missing := range wantPillFiles {
		failure := errors.New("missing " + missing)
		_, err := readPageSource(func(name string) ([]byte, error) {
			if name == missing {
				return nil, failure
			}
			return []byte(name), nil
		}, "pill.js")
		if !errors.Is(err, failure) {
			t.Errorf("missing %s: got %v", missing, err)
		}
	}
}

func TestAskRowsIsolateStickyTopicHeaderControls(t *testing.T) {
	items, err := embeddedAsset("page-items.css")
	if err != nil {
		t.Fatal(err)
	}
	sticky, err := embeddedAsset("page-sticky.css")
	if err != nil {
		t.Fatal(err)
	}

	row := embeddedCSSRuleBody(t, string(items), `.wb-asks :is(.arow, .ckrow)[id^="item-"]`)
	if !strings.Contains(row, "position: relative;") || !strings.Contains(row, "z-index: 0;") {
		t.Fatalf("ask-row rule does not isolate its stacking context: %q", row)
	}
	header := embeddedCSSRuleBody(t, string(sticky), ".wb-rail .topic > .tophead")
	if !strings.Contains(header, "position: sticky;") || !strings.Contains(header, "z-index: 2;") {
		t.Fatalf("sticky topic header rule changed stacking contract: %q", header)
	}
}

func embeddedCSSRuleBody(t *testing.T, css, selector string) string {
	t.Helper()
	start := strings.Index(css, selector+" {")
	if start < 0 {
		t.Fatalf("CSS selector %q not found", selector)
	}
	open := strings.Index(css[start:], "{")
	if open < 0 {
		t.Fatalf("CSS selector %q has no rule body", selector)
	}
	open += start
	close := strings.Index(css[open+1:], "}")
	if close < 0 {
		t.Fatalf("CSS selector %q has an unterminated rule body", selector)
	}
	return css[open+1 : open+1+close]
}
