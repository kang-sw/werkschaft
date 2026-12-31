package wswhiteboard

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

type wrefPlanCountingParser struct {
	parser.Parser
	calls int
}

func (p *wrefPlanCountingParser) Parse(r text.Reader, opts ...parser.ParseOption) ast.Node {
	p.calls++
	return p.Parser.Parse(r, opts...)
}

func assertWrefPlanText(t *testing.T, got, want ReferenceText) {
	t.Helper()
	if !reflect.DeepEqual(got, want) || got.Plain() != want.Plain() || got.Key() != want.Key() ||
		got.HTML(got.Source) != want.HTML(want.Source) || got.RetainMarkers(got.Source) != want.RetainMarkers(want.Source) {
		t.Fatal("reference plan differs from uncached preparation")
	}
}

func TestWrefPlanVariantIsolation(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	for _, publicFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("public-first=%t", publicFirst), func(t *testing.T) {
			source := t.Name() + "\n\n" + `<ws:wref q="123"/> <ws:wref topic="plan">WSWREF&#84;OKEN1END &amp; label</ws:wref>` +
				"\n\n`<ws:wref p=\"3\"/>`\n\n```xml\n<ws:wref e=\"12\"/>\n```\n\n$<ws:wref q=\"123\"/>$\n\n    <ws:wref e=\"12\"/>\n\n" +
				`<pre><ws:wref p="3"/></pre> <ws:wref q="invalid"/> <ws:wref e="12">nested <ws:wref> label</ws:wref>`
			start := strings.Index(source, `<ws:wref q="123"/>`)
			protected := []text.Segment{text.NewSegment(start, start+len(`<ws:wref q="123"/>`))}
			article := (&pageData{}).viewArticleMarkdown().Parser()
			publicWant := prepareReferenceText(source, lookup, nil)
			protectedWant := prepareReferenceText(source, lookup, append([]text.Segment(nil), protected...))
			articleWant := prepareReferenceText(source, lookup, nil, article)
			alternate := goldmark.New().Parser()
			alternateWant := prepareReferenceText(source, lookup, nil, alternate)
			if publicWant.Plain() == protectedWant.Plain() {
				t.Fatal("fixture does not distinguish protected and public variants")
			}
			if publicWant.Plain() == alternateWant.Plain() {
				t.Fatal("fixture does not distinguish alternate and public parsers")
			}
			private := func() {
				assertWrefPlanText(t, prepareReferenceText(source, lookup, append([]text.Segment(nil), protected...)), protectedWant)
				counted := &wrefPlanCountingParser{Parser: article}
				for i := 0; i < 2; i++ {
					assertWrefPlanText(t, prepareReferenceText(source, lookup, nil, counted), articleWant)
				}
				if counted.calls != 2 {
					t.Fatalf("private article parses = %d, want 2", counted.calls)
				}
				assertWrefPlanText(t, prepareReferenceText(source, lookup, nil, alternate), alternateWant)
			}
			public := func() { assertWrefPlanText(t, PrepareReferenceText(source, lookup), publicWant) }
			if publicFirst {
				public()
				private()
			} else {
				private()
				public()
			}
			public()
			private()
		})
	}
}

func TestWrefPlanCacheBounds(t *testing.T) {
	const a = `<ws:wref q="123"/> a`
	const b = `<ws:wref q="123"/> b`
	const d = `<ws:wref q="123"/> c`
	lookup := NewReferenceLookup(wrefState())
	t.Run("entry-lru", func(t *testing.T) {
		c := newReferencePlanCache(2, 1<<20, 1<<20)
		first := c.get(a)
		c.get(b)
		if c.get(a) != first {
			t.Fatal("warm plan not reused")
		}
		c.get(d)
		if c.entries[b] != nil || c.entries[a] == nil || c.entries[d] == nil {
			t.Fatal("least recently used plan not evicted")
		}
		assertWrefPlanText(t, c.get(b).resolve(lookup), prepareReferenceText(b, lookup, nil))
		s := c.stats()
		if s.Entries != 2 || s.Hits != 1 || s.Misses != 4 || s.Parses != 4 || s.Evictions != 2 || s.Bytes > c.maxBytes {
			t.Fatalf("entry bounds: %+v", s)
		}
	})
	plan := buildReferencePlan(a, nil)
	cost := plan.retainedBytes(a)
	t.Run("byte-eviction", func(t *testing.T) {
		c := newReferencePlanCache(10, 2*cost-1, len(a))
		c.get(a)
		c.get(b)
		s := c.stats()
		if s.Entries != 1 || s.Bytes != cost || s.Evictions != 1 || c.entries[a] != nil {
			t.Fatalf("byte bounds: %+v", s)
		}
	})
	for _, tc := range []struct {
		name                   string
		entries, bytes, source int
	}{
		{"source-oversize", 2, 1 << 20, len(a) - 1},
		{"retained-oversize", 2, cost - 1, len(a)},
		{"entries-disabled", 0, 1 << 20, len(a)},
		{"bytes-disabled", 2, 0, len(a)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newReferencePlanCache(tc.entries, tc.bytes, tc.source)
			for i := 0; i < 2; i++ {
				assertWrefPlanText(t, c.get(a).resolve(lookup), prepareReferenceText(a, lookup, nil))
			}
			if s := c.stats(); s.Entries != 0 || s.Bytes != 0 || s.Skipped != 2 || s.Parses != 2 || s.Hits != 0 {
				t.Fatalf("uncacheable source retained: %+v", s)
			}
		})
	}
	t.Run("exact-limits", func(t *testing.T) {
		c := newReferencePlanCache(1, cost, len(a))
		c.get(a)
		c.get(a)
		if s := c.stats(); s.Entries != 1 || s.Bytes != cost || s.Hits != 1 || s.Skipped != 0 {
			t.Fatalf("exact bounds: %+v", s)
		}
	})
}

func TestWrefPlanImmutableConcurrentReads(t *testing.T) {
	const source = `<ws:wref q="123"/> <ws:wref topic="plan">custom &amp; label</ws:wref> <code><ws:wref e="12"/></code>`
	c := newReferencePlanCache(2, 1<<20, 1<<20)
	plan := c.get(source)
	tokens := append([]referencePlanToken(nil), plan.tokens...)
	a := NewReferenceLookup(wrefState())
	b := NewReferenceLookup(wrefState())
	r := b["topic:plan"]
	r.Label = "Another board"
	b["topic:plan"] = r
	wants := []ReferenceText{prepareReferenceText(source, a, nil), prepareReferenceText(source, b, nil)}
	changed := plan.resolve(a)
	changed.refs[0].Label = "caller mutation"
	assertWrefPlanText(t, plan.resolve(a), wants[0])
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			lookup := []ReferenceLookup{a, b}[i%2]
			for j := 0; j < 8; j++ {
				got := c.get(source).resolve(lookup)
				if !reflect.DeepEqual(got, wants[i%2]) || got.Key() != wants[i%2].Key() || got.HTML(got.Source) != wants[i%2].HTML(wants[i%2].Source) {
					t.Error("concurrent resolution changed output")
				}
				got.refs[0].Label = "private result"
			}
		}(i)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "reference readers joined", done)
	if !reflect.DeepEqual(plan.tokens, tokens) {
		t.Fatal("resolution mutated plan tokens")
	}
	if s := c.stats(); s.Parses != 1 || s.Misses != 1 || s.Hits != 128 {
		t.Fatalf("warm concurrent reads: %+v", s)
	}
}

func TestWrefPlanConcurrentEviction(t *testing.T) {
	const workers = 16
	sources := make([]string, workers)
	wants := make([]ReferenceText, workers)
	lookup := NewReferenceLookup(wrefState())
	for i := range sources {
		sources[i] = fmt.Sprintf(`source %02d <ws:wref q="123"/> <ws:wref topic="plan">custom &amp; label</ws:wref>`, i)
		wants[i] = prepareReferenceText(sources[i], lookup, nil)
	}
	p := buildReferencePlan(sources[0], nil)
	cost := p.retainedBytes(sources[0])
	for _, tc := range []struct {
		name           string
		entries, bytes int
	}{
		{"entries", 3, 16 * cost},
		{"bytes", 16, 3*cost - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newReferencePlanCache(tc.entries, tc.bytes, 1<<20)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range sources {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					wstestutil.WaitSignal(t, "start cold reference readers", start)
					// Keep the returned plan while peers insert and evict other
					// sources. Eviction must not change an outstanding result.
					plan := c.get(sources[i])
					tokens := append([]referencePlanToken(nil), plan.tokens...)
					for j := 0; j < 8; j++ {
						next := (i + j) % workers
						got := c.get(sources[next]).resolve(lookup)
						if !reflect.DeepEqual(got, wants[next]) || got.HTML(got.Source) != wants[next].HTML(wants[next].Source) || got.Key() != wants[next].Key() {
							t.Error("concurrent cold resolution changed output")
							return
						}
						got = plan.resolve(lookup)
						if !reflect.DeepEqual(got, wants[i]) || got.HTML(got.Source) != wants[i].HTML(wants[i].Source) || got.Key() != wants[i].Key() {
							t.Error("eviction changed an outstanding plan")
							return
						}
						got.refs[0].Label = "private result"
					}
					if !reflect.DeepEqual(plan.tokens, tokens) {
						t.Error("eviction or resolution mutated a retained plan")
					}
				}(i)
			}
			close(start)
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			wstestutil.WaitSignal(t, "cold reference readers joined", done)
			s := c.stats()
			if s.Entries == 0 || s.Bytes == 0 || s.Entries > tc.entries || s.Bytes > tc.bytes || s.Evictions == 0 || s.Skipped != 0 {
				t.Fatalf("concurrent eviction bounds: %+v", s)
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			bytes := 0
			for key, el := range c.entries {
				entry := el.Value.(*referencePlanEntry)
				bytes += entry.bytes
				assertWrefPlanText(t, entry.plan.resolve(lookup), prepareReferenceText(key, lookup, nil))
			}
			if s.Entries != len(c.entries) || s.Entries != c.queue.Len() || s.Bytes != bytes {
				t.Fatalf("accounting differs from retained entries: stats=%+v entries=%d bytes=%d", s, len(c.entries), bytes)
			}
		})
	}
}

func TestWrefPlanDependencyKeyHits(t *testing.T) {
	s := wrefState()
	s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: "e13", Kind: EntryAgent,
		Text: `<div>Historical <b>markup</b> &amp; &#169; <ws:wref q="123"/></div>`})
	for i := 14; i < 40; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: "later"})
	}
	p := ProjectState(*s, 3)
	if _, ok := p.references["e:e13"]; ok {
		t.Fatal("historical target retained in base references")
	}
	// The public cache survives -count repetitions in this process. Give each
	// invocation a cold source without clearing or replacing shared state.
	source := filepath.Base(filepath.Dir(t.TempDir())) + "\n\n" + strings.Repeat("## Section\n\n**Text** &amp; `code`\n\n"+
		`<div><ws:wref q="123"/> <ws:wref p="3"/> <ws:wref topic="plan"/> <ws:wref e="13"/></div>`+"\n\n", 32)
	refs := p.ReferencesFor(source)
	if got := refs["e:e13"].Summary; got != "Historical markup & © (123)" {
		t.Fatalf("historical summary = %q", got)
	}
	want := prepareReferenceText(source, refs, nil).Key()
	page := &pageData{View: View{References: refs}}
	builder := &projectionBuilder{context: "reference-plan-test"}
	wantBoard := projectionHash(struct {
		Context, Kind string
		Data          any
		References    []string
	}{builder.context, "entry", "unchanged", []string{want}})
	before := referencePlans.stats()
	summaries := referenceSummaries.stats()
	if got := p.ReferenceDependencyKey(source); got != want {
		t.Fatal("projection key differs from uncached display key")
	}
	warm := referencePlans.stats()
	if warm.Parses-before.Parses != 1 || warm.Misses-before.Misses != 1 {
		t.Fatalf("cold source parse delta = %d, misses = %d", warm.Parses-before.Parses, warm.Misses-before.Misses)
	}
	for i := 0; i < 8; i++ {
		if p.ReferenceDependencyKey(source) != want || builder.dependencyKey(page, "entry", "unchanged", []string{source}) != wantBoard {
			t.Fatal("warm dependency key changed")
		}
	}
	after := referencePlans.stats()
	// Even a summary cache hit would be unnecessary work on the key path.
	if after.Parses != warm.Parses || after.Misses != warm.Misses || after.Hits-warm.Hits != 16 {
		t.Fatalf("key hits performed extra plan work: warm=%+v after=%+v", warm, after)
	}
	if got := referenceSummaries.stats(); got != summaries {
		t.Fatalf("key lookup touched summaries: before=%+v after=%+v", summaries, got)
	}
	if got := p.ReferencesFor(source)["e:e13"].Summary; got != refs["e:e13"].Summary {
		t.Fatal("display summary changed after key hits")
	}
	if got := referenceSummaries.stats(); got.Hits != summaries.Hits+1 || referencePlans.stats() != after {
		t.Fatalf("display did not reuse the historical summary: before=%+v after=%+v", summaries, got)
	}
}

func TestWrefPlanDependencyInvalidation(t *testing.T) {
	const source = `<ws:wref q="123"/> <ws:wref q="999"/> <ws:wref p="3"/> <ws:wref topic="plan">custom</ws:wref> <ws:wref topic="plan" panel="state"/> <ws:wref e="12"/>`
	for _, tc := range []struct {
		name    string
		change  func(*State)
		changed bool
	}{
		{"create", func(s *State) { s.Items = append(s.Items, Item{ID: 999, Topic: "plan"}) }, true},
		{"delete", func(s *State) { s.Items = nil }, true},
		{"rename", func(s *State) { s.Topics[0].Entries[0].PanelName = "renamed" }, true},
		{"label", func(s *State) { s.Labels["plan"] = "New label" }, true},
		{"move", func(s *State) { s.Items[0].Topic = "moved"; s.Topics[0].Name = "moved" }, true},
		{"unrelated", func(s *State) { s.Items = append(s.Items, Item{ID: 998, Topic: "other"}); s.Labels["other"] = "Other" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := wrefState()
			s.Topics[0].Entries[0].PanelName = "state"
			builder := &projectionBuilder{context: "invalidation"}
			key := func() string {
				refs := NewReferenceLookup(s)
				uncached := prepareReferenceText(source, refs, nil)
				assertWrefPlanText(t, PrepareReferenceText(source, refs), uncached)
				if referenceDependencyKey(source, refs) != uncached.Key() || ProjectState(*s, 3).ReferenceDependencyKey(source) != uncached.Key() {
					t.Fatal("cached dependency key differs from uncached parsing")
				}
				return builder.dependencyKey(&pageData{View: View{References: refs}}, "entry", "stable", []string{source})
			}
			before := key()
			tc.change(s)
			if changed := key() != before; changed != tc.changed {
				t.Fatalf("key changed = %t, want %t", changed, tc.changed)
			}
		})
	}
}
