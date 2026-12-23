package wsi18n

import (
	"fmt"
	"html/template"
	"strings"
	"sync"
	"testing"
)

// resetScriptCache isolates cache-state tests; they never run in parallel.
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

// uncachedScript is the pre-cache Script body: an exact table code scripts
// as itself, every other string as English. It is the oracle every cached
// call must reproduce byte for byte.
func uncachedScript(lang string) template.JS {
	if !Supported(lang) {
		lang = Default
	}
	return script(lang, ClientTable(lang))
}

func TestScriptCacheMatchesUncachedForAllLanguages(t *testing.T) {
	resetScriptCache(t)
	langs := []string{"", "zz", "KO", "zh-hant", "EN", "pt-br"}
	for _, l := range Languages() {
		langs = append(langs, l.Code)
	}
	for _, lang := range langs {
		want := uncachedScript(lang)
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

func TestScriptCacheSharesExactEntries(t *testing.T) {
	resetScriptCache(t)
	en := Script(Default)
	// Unsupported and mixed-case strings script as English, never as the
	// language a case-insensitive match would name.
	for _, lang := range []string{"", "zz", "KO", "Ko", "zh-hant", "EN", "pt-br", "not-a-language"} {
		if got := Script(lang); got != en {
			t.Fatalf("Script(%q) must share the English entry", lang)
		}
	}
	ko := Script("ko")
	if Script("KO") == ko || uncachedScript("KO") != en {
		t.Fatal("mixed-case KO must not share the ko entry")
	}
	// A code sliced out of a large caller buffer hits the same entry.
	big := strings.Repeat("x", 4096) + "ko" + strings.Repeat("y", 4096)
	if got := Script(big[4096:4098]); got != ko {
		t.Fatal("buffer-sliced ko must share the ko entry")
	}
	if zhHant := Script("zh-Hant"); zhHant == en {
		t.Fatal("exact zh-Hant must script as itself, not English")
	}
	if len(fullScripts.entries) != 3 {
		t.Fatalf("cache holds %d entries, want en, ko and zh-Hant only", len(fullScripts.entries))
	}
	if allocs := testing.AllocsPerRun(100, func() { Script("ko") }); allocs != 0 {
		t.Fatalf("warm cache hit allocated %g times; must not rebuild the script", allocs)
	}
	for i := 0; i < 200; i++ {
		Script(fmt.Sprintf("unknown-%d", i))
	}
	if len(fullScripts.entries) != 3 {
		t.Fatalf("unsupported variants grew the cache to %d entries", len(fullScripts.entries))
	}
}

func TestScriptCacheConcurrentColdStart(t *testing.T) {
	resetScriptCache(t)
	langs := []string{Default, "ko", "KO", "ja", "zh-Hant", "zh-hant", "zz", ""}
	wants := make(map[string]template.JS, len(langs))
	for _, lang := range langs {
		wants[lang] = uncachedScript(lang)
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
