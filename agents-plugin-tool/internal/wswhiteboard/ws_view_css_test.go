package wswhiteboard

import (
	"bytes"
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func TestWsViewCamWorldDoesNotStaticallyPinTransform(t *testing.T) {
	css, err := whiteboardTestAsset("ws-view.css")
	if err != nil {
		t.Fatal(err)
	}

	block := regexp.MustCompile(`(?s)\.wsv-cam-world\s*\{([^}]*)\}`).FindStringSubmatch(string(css))
	if len(block) != 2 {
		t.Fatal(".wsv-cam-world rule missing from ws-view.css")
	}
	if strings.Contains(block[1], "will-change: transform") {
		t.Error(".wsv-cam-world must not statically declare will-change: transform")
	}
}

func TestWsViewKVRowsProtectScalarValuesInNarrowCards(t *testing.T) {
	css, err := whiteboardTestAsset("ws-view.css")
	if err != nil {
		t.Fatal(err)
	}

	source := string(css)
	if !strings.Contains(source, ".wsv-kv { display: flex; flex-wrap: wrap;") {
		t.Error(".wsv-kv rows must wrap when their key and value cannot share a readable line")
	}

	scalarKey := regexp.MustCompile(`(?s)\.wsv-kv:not\(\.wsv-kv-block\) \.wsv-kv-k\s*\{([^}]*)\}`).FindStringSubmatch(source)
	if len(scalarKey) != 2 {
		t.Fatal("scalar .wsv-kv key rule missing")
	}
	for _, declaration := range []string{
		`min-width:\s*min\(8rem,\s*100%\)`,
		`max-width:\s*min\(42%,\s*16rem\)`,
		`white-space:\s*normal`,
		`overflow-wrap:\s*anywhere`,
	} {
		if !regexp.MustCompile(declaration).MatchString(scalarKey[1]) {
			t.Errorf("scalar key rule must contain %s", declaration)
		}
	}

	scalarValue := regexp.MustCompile(`(?s)\.wsv-kv:not\(\.wsv-kv-block\) \.wsv-kv-v\s*\{([^}]*)\}`).FindStringSubmatch(source)
	if len(scalarValue) != 2 {
		t.Fatal("scalar .wsv-kv value rule missing")
	}
	for _, declaration := range []string{
		`flex:\s*1 1 min\(12rem,\s*58%\)`,
		`min-width:\s*min\(12rem,\s*58%\)`,
	} {
		if !regexp.MustCompile(declaration).MatchString(scalarValue[1]) {
			t.Errorf("scalar value rule must contain %s", declaration)
		}
	}

	if !regexp.MustCompile(`(?s)@container wsv \(max-width:\s*440px\)\s*\{.*?\.wsv-kv:not\(\.wsv-kv-block\) \.wsv-kv-k,\s*\.wsv-kv:not\(\.wsv-kv-block\) \.wsv-kv-v\s*\{[^}]*flex-basis:\s*100%[^}]*min-width:\s*0[^}]*max-width:\s*none`).MatchString(source) {
		t.Error("narrow scalar rows must stack key and value at full readable width")
	}

	if !regexp.MustCompile(`\.wsv-kv\.wsv-kv-block\s*\{\s*flex-wrap:\s*nowrap;\s*\}`).MatchString(source) {
		t.Error(".wsv-kv-block must retain its explicit non-wrapping column layout")
	}
}

func assertCompleteFragmentAssembly(t *testing.T, glob, assemblyName string, files []string) {
	t.Helper()
	matched, err := fs.Glob(assetFS, glob)
	if err != nil {
		t.Fatal(err)
	}
	included := make(map[string]bool, len(files))
	var want bytes.Buffer
	for _, name := range files {
		if included[name] {
			t.Errorf("%s includes %s more than once", assemblyName, name)
		}
		included[name] = true
		raw, err := embeddedAsset(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		want.Write(raw)
	}
	for _, path := range matched {
		name := strings.TrimPrefix(path, "assets/")
		if !included[name] {
			t.Errorf("embedded fragment %s is missing from %s manifest", path, assemblyName)
		}
	}
	got, err := readPageSource(embeddedAsset, assemblyName)
	if err != nil {
		t.Fatalf("readPageSource(%q): %v", assemblyName, err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Fatalf("readPageSource(%q) (%d bytes) differs from direct concatenation (%d bytes)", assemblyName, len(got), want.Len())
	}
}

func TestWsViewStyleIncludesAllEmbeddedPartialsAndAssemblesByteIdentically(t *testing.T) {
	assertCompleteFragmentAssembly(t, "assets/ws-view-*.css", "ws-view.css", wsViewStyleFiles)
}

func TestBoardPopupComposerIncludesAllEmbeddedFragmentsAndAssemblesByteIdentically(t *testing.T) {
	assertCompleteFragmentAssembly(t, "assets/board-popup-composer-*.js", "board-popup-composer.js", boardPopupComposerFiles)
}
