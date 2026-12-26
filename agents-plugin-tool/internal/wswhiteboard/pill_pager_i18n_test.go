package wswhiteboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// pill-pager.js carries an English fallback for pages without window.wsT.
// It must say exactly what the English table says for every js.pill.dock key.
func TestPillPagerEnglishFallbackMatchesTable(t *testing.T) {
	src, err := whiteboardTestAsset("pill-pager.js")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)var EN = \{(.*?)\};`).FindSubmatch(src)
	if block == nil {
		t.Fatal("pill-pager.js: no EN fallback table")
	}
	fallback := map[string]string{}
	for _, m := range regexp.MustCompile(`"(js\.pill\.dock\.[^"]+)":\s*"((?:[^"\\]|\\.)*)"`).FindAllSubmatch(block[1], -1) {
		fallback[string(m[1])] = string(m[2])
	}
	raw, err := os.ReadFile(filepath.Join("..", "wsi18n", "tables", "en.json"))
	if err != nil {
		t.Fatal(err)
	}
	var table map[string]string
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for k, v := range table {
		if strings.HasPrefix(k, "js.pill.dock.") {
			want[k] = v
		}
	}
	if len(want) == 0 {
		t.Fatal("en.json: no js.pill.dock.* keys")
	}
	for k, v := range want {
		got, ok := fallback[k]
		if !ok {
			t.Errorf("pill-pager.js EN fallback lacks %s", k)
		} else if got != v {
			t.Errorf("pill-pager.js EN %s = %q, en.json = %q", k, got, v)
		}
	}
	for k := range fallback {
		if _, ok := want[k]; !ok {
			t.Errorf("pill-pager.js EN fallback has %s, which en.json lacks", k)
		}
	}
}
