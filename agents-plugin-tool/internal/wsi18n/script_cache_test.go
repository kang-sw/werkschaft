package wsi18n

import (
	"fmt"
	"html/template"
	"strings"
	"sync"
	"testing"
)

// Keep cache state local to each test without racing concurrent requests.
// These tests deliberately do not run in parallel with table-mutating tests.
func resetScriptCache(t *testing.T) {
	t.Helper()
	reset := func() {
		fullScripts.Lock()
		defer fullScripts.Unlock()
		fullScripts.entries = make(map[string]template.JS)
	}
	reset()
	t.Cleanup(reset)
}

// uncachedScript is the pre-cache Script body for an effective language:
// the original result every cached call must reproduce byte for byte.
func uncachedScript(code string) template.JS {
	return script(code, ClientTable(code))
}

func effectiveScriptCode(lang string) string {
	if code := Pref(lang); code != "" {
		return code
	}
	return Default
}

func TestScriptCacheMatchesUncachedForAllLanguages(t *testing.T) {
	resetScriptCache(t)
	langs := []string{"", "zz", "KO", "zh-hant", "EN"}
	for _, l := range Languages() {
		langs = append(langs, l.Code)
	}
	for _, lang := range langs {
		want := uncachedScript(effectiveScriptCode(lang))
		for pass := 0; pass < 2; pass++ {
			if got := Script(lang); got != want {
				t.Fatalf("Script(%q), pass %d differs from the uncached result", lang, pass)
			}
		}
	}
	if len(fullScripts.entries) != len(Languages()) {
		t.Fatalf("cache holds %d entries, want one per language (%d)", len(fullScripts.entries), len(Languages()))
	}
}

func TestScriptCacheSharesNormalizedEntries(t *testing.T) {
	resetScriptCache(t)
	ko := Script("ko")
	for _, lang := range []string{"KO", "Ko", "ko"} {
		if got := Script(lang); got != ko {
			t.Fatalf("Script(%q) must share the normalized ko entry", lang)
		}
	}
	en := Script("en")
	for _, lang := range []string{"", "zz", "not-a-language"} {
		if got := Script(lang); got != en {
			t.Fatalf("unsupported %q must share the English entry", lang)
		}
	}
	if len(fullScripts.entries) != 2 {
		t.Fatalf("cache holds %d entries, want ko and en only", len(fullScripts.entries))
	}
	if allocs := testing.AllocsPerRun(100, func() { Script("ko") }); allocs != 0 {
		t.Fatalf("warm cache hit allocated %g times; must not rebuild the script", allocs)
	}
	// Unsupported caller strings never become keys: the cache stays
	// bounded by the language count however many variants arrive.
	for i := 0; i < 200; i++ {
		Script(fmt.Sprintf("unknown-%d", i))
	}
	if len(fullScripts.entries) != 2 {
		t.Fatalf("unsupported variants grew the cache to %d entries", len(fullScripts.entries))
	}
	if js := string(Script("ko")); !strings.Contains(js, `lang: "ko"`) || strings.Contains(js, "</script") {
		t.Fatalf("cached ko script lost its language or escaping: %.120s", js)
	}
}

func TestScriptCacheConcurrentColdStart(t *testing.T) {
	resetScriptCache(t)
	langs := []string{Default, "ko", "KO", "ja", "zh-Hant", "zh-hant", "zz", ""}
	wants := make(map[string]template.JS, len(langs))
	for _, lang := range langs {
		wants[lang] = uncachedScript(effectiveScriptCode(lang))
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for worker := 0; worker < 16; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for i := 0; i < 100; i++ {
				lang := langs[(worker+i)%len(langs)]
				if got := Script(lang); got != wants[lang] {
					t.Errorf("concurrent Script(%q) differs from the uncached result", lang)
					return
				}
			}
		}(worker)
	}
	close(start)
	wg.Wait()
	if len(fullScripts.entries) > len(Languages()) {
		t.Fatalf("cold-start cache holds %d entries, more than the %d languages", len(fullScripts.entries), len(Languages()))
	}
}
