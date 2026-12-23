package wswhiteboard

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yuin/goldmark/text"
)

func churnDiffCounts(d *panelDiff) [3]int {
	if d == nil {
		return [3]int{}
	}
	return [3]int{d.Added, d.Modified, d.Removed}
}

// (6858): the LRU evicts by entries (get promotes) and by accounted bytes,
// both texts are fingerprinted and counted even when the entry IDs are
// reused, nil diffs are retained, oversized/disabled entries never are,
// and stored/returned diffs are clones in both directions.
func TestPanelDiffCacheLRUEvictionBytesAndFingerprints(t *testing.T) {
	mk := func(priorID, curID string) (panelDiffCacheKey, string, string, *panelDiff) {
		priorText, curText := "old text for "+priorID, "new text for "+curID
		d := &panelDiff{old: priorText, edits: []blockEdit{{BlockMark{Block: 0, Kind: MarkMod}, 0, 1}}}
		return panelDiffCacheKeyFor(priorID, curID, priorText, curText), priorText, curText, d
	}

	c := newPanelDiffCache(2, 1<<20)
	k1, p1, c1, d1 := mk("p1", "c1")
	k2, p2, c2, _ := mk("p2", "c2")
	k3, p3, c3, _ := mk("p3", "c3")
	c.put(k1, p1, c1, d1)
	c.put(k2, p2, c2, nil)
	if got, ok := c.get(k2, p2, c2); !ok || got != nil {
		t.Fatalf("nil diff not retained as a hit: %v %v", got, ok)
	}
	// Clone isolation in both directions.
	d1.edits[0].Kind = "MUTATED"
	got1, ok := c.get(k1, p1, c1)
	if !ok || got1 == nil || got1.edits[0].Kind != MarkMod || got1.old != p1 {
		t.Fatalf("stored diff aliased the caller's copy: %+v ok=%v", got1, ok)
	}
	got1.edits[0].Kind = "MUTATED"
	if again, _ := c.get(k1, p1, c1); again == nil || again.edits[0].Kind != MarkMod {
		t.Fatalf("returned diff aliased the retained copy: %+v", again)
	}
	// k1 was just promoted; inserting k3 evicts the LRU entry k2.
	c.put(k3, p3, c3, nil)
	if _, ok := c.get(k2, p2, c2); ok {
		t.Fatal("least-recently-used entry survived entry-cap eviction")
	}
	if _, ok := c.get(k1, p1, c1); !ok {
		t.Fatal("promoted entry was evicted")
	}
	if entries, bytes := c.size(); entries != 2 || bytes != panelDiffCacheCost(k1, p1, c1, d1)+panelDiffCacheCost(k3, p3, c3, nil) {
		t.Fatalf("size after eviction = %d/%d", entries, bytes)
	}

	// Byte cap: each entry costs overhead + both IDs + both texts (+ edits),
	// so two of these fit one byte short of their combined cost only as one.
	priorText, curText := strings.Repeat("a", 100), strings.Repeat("b", 100)
	keyA := panelDiffCacheKeyFor("pa", "ca", priorText, curText)
	keyB := panelDiffCacheKeyFor("pb", "cb", priorText, curText)
	one := panelDiffCacheCost(keyA, priorText, curText, nil)
	bounded := newPanelDiffCache(10, 2*one-1)
	bounded.put(keyA, priorText, curText, nil)
	bounded.put(keyB, priorText, curText, nil)
	if entries, bytes := bounded.size(); entries != 1 || bytes != one {
		t.Fatalf("byte-cap eviction kept %d entries/%d bytes, want 1/%d", entries, bytes, one)
	}
	// Both texts count: a long prior alone, or a long current alone, busts.
	short := strings.Repeat("s", 10)
	fit := panelDiffCacheCost(panelDiffCacheKeyFor("p", "c", short, short), short, short, nil)
	for name, texts := range map[string][2]string{
		"long prior": {strings.Repeat("L", 500), short},
		"long cur":   {short, strings.Repeat("L", 500)},
	} {
		small := newPanelDiffCache(10, fit)
		k := panelDiffCacheKeyFor("p", "c", texts[0], texts[1])
		small.put(k, texts[0], texts[1], nil)
		if entries, _ := small.size(); entries != 0 {
			t.Fatalf("%s: oversized entry retained (%d entries, cost %d over cap %d)",
				name, entries, panelDiffCacheCost(k, texts[0], texts[1], nil), fit)
		}
	}
	if entries, _ := newPanelDiffCache(0, 0).size(); entries != 0 {
		t.Fatal("disabled cache has size")
	}
	disabled := newPanelDiffCache(0, 1<<20)
	disabled.put(keyA, priorText, curText, nil)
	if _, ok := disabled.get(keyA, priorText, curText); ok {
		t.Fatal("zero-entry cache retained an entry")
	}

	// Reused IDs with modified text fingerprint differently and miss, even
	// when the caller presents the old key with the new texts.
	kOld := panelDiffCacheKeyFor("same-p", "same-c", "old one", "new one")
	kNew := panelDiffCacheKeyFor("same-p", "same-c", "old two", "new two")
	if kOld == kNew {
		t.Fatal("modified texts produced the same cache key")
	}
	c2cache := newPanelDiffCache(10, 1<<20)
	dOld := &panelDiff{old: "old one", Added: 1, edits: []blockEdit{{BlockMark{Block: 0, Kind: MarkNew}, 0, 0}}}
	c2cache.put(kOld, "old one", "new one", dOld)
	if _, ok := c2cache.get(kNew, "old two", "new two"); ok {
		t.Fatal("same IDs with modified texts hit the stale entry")
	}
	if _, ok := c2cache.get(kOld, "old two", "new two"); ok {
		t.Fatal("exact-text check passed for mismatched texts")
	}
	dNew := &panelDiff{old: "old two", Removed: 2, edits: []blockEdit{{BlockMark{Block: 0, Kind: MarkDel}, 0, 2}}}
	c2cache.put(kNew, "old two", "new two", dNew)
	// Replacing under one key keeps size/bytes at the latest cost only.
	c2cache.put(kOld, "old one", "new one", &panelDiff{old: "old one"})
	if entries, bytes := c2cache.size(); entries != 2 || bytes != panelDiffCacheCost(kNew, "old two", "new two", dNew)+panelDiffCacheCost(kOld, "old one", "new one", &panelDiff{old: "old one"}) {
		t.Fatalf("replacement size = %d/%d", entries, bytes)
	}
	if got, ok := c2cache.get(kNew, "old two", "new two"); !ok || got == nil || got.Removed != 2 || got.old != "old two" {
		t.Fatalf("modified-text entry not served: %+v ok=%v", got, ok)
	}
	// The key fingerprints both texts individually.
	base := panelDiffCacheKeyFor("p", "c", "prior", "cur")
	if panelDiffCacheKeyFor("p", "c", "prior!", "cur") == base || panelDiffCacheKeyFor("p", "c", "prior", "cur!") == base {
		t.Fatal("one text changed without changing the key")
	}
}

// (6858): the memoized wrapper serves clones for an identical pair and
// recomputes (never serves stale) when a reused ID carries modified text.
func TestPanelDiffCacheMemoizedSameIDsModifiedText(t *testing.T) {
	prior := Entry{ID: "churn-memo-prior", Kind: EntryPanel, Text: "alpha one\n\nshared tail"}
	cur := Entry{ID: "churn-memo-cur", Kind: EntryPanel, Text: "alpha two\n\nshared tail"}
	d1 := diffPanelMemoized(prior, cur)
	want := diffPanel(prior.Text, cur.Text)
	if churnDiffCounts(d1) != churnDiffCounts(want) || !reflect.DeepEqual(d1.edits, want.edits) {
		t.Fatalf("memoized diff differs from direct diff:\n%+v\n%+v", d1, want)
	}
	if len(d1.edits) > 0 {
		d1.edits[0].Kind = "MUTATED"
	}
	if d2 := diffPanelMemoized(prior, cur); !reflect.DeepEqual(d2.edits, want.edits) {
		t.Fatalf("caller mutation reached the memoized copy: %+v", d2)
	}
	curChanged := cur
	curChanged.Text = "alpha three\n\nshared tail\n\nextra block"
	d3 := diffPanelMemoized(prior, curChanged)
	want3 := diffPanel(prior.Text, curChanged.Text)
	if churnDiffCounts(d3) != churnDiffCounts(want3) || !reflect.DeepEqual(d3.edits, want3.edits) {
		t.Fatalf("same-ID modified text served a stale diff:\n%+v\n%+v", d3, want3)
	}
}

// (6876): the shared parse-only panelDiffParser produces the same body
// units (kind + normalized key) as the legacy page-bound
// (&pageData{}).panelMarkdown() parser across the panel grammar, and
// diffPanel reproduces the legacy-keyed pairing exactly.
func TestPanelDiffCacheParserParityLegacyVsShared(t *testing.T) {
	bodies := []string{
		"# Title\n\npara *emph* [link](x.md) `code` and $math$\n",
		"- a\n- b\n  - nested\n\n1. one\n2. two\n",
		"> quote\n\n```go\nfmt.Println(1)\n```\n",
		"| A | B |\n|---|---|\n| 1 | 2 |\n",
		"inline $$x+1$$ math\n\n$$\ny=2\n$$\n",
		"footnote[^a] here\n\n[^a]: note text\n",
		"<div>\nraw *html*\n</div>\n\ntext <b>bold</b> ~~strike~~\n",
		"<ws:view><v:card title=\"T\"><p>body</p></v:card></ws:view>\n",
		"CJK **太字** 와 *기울임* 그리고 ~~취소~~\n",
		"- [ ] todo\n- [x] done\n\n    indented code line\n",
		"---\n\nthematic break above\n",
	}
	legacy := (&pageData{}).panelMarkdown().Parser()
	keysOf := func(body string, useLegacy bool) ([]string, []string) {
		src := []byte(body)
		parser := panelDiffParser
		if useLegacy {
			parser = legacy
		}
		us := bodyUnits(parser.Parse(text.NewReader(src)), src)
		keys := make([]string, len(us))
		kinds := make([]string, len(us))
		for i, u := range us {
			keys[i], kinds[i] = u.key, u.node.Kind().String()
		}
		return keys, kinds
	}
	for i, body := range bodies {
		wantKeys, wantKinds := keysOf(body, true)
		gotKeys, gotKinds := keysOf(body, false)
		if !reflect.DeepEqual(gotKeys, wantKeys) || !reflect.DeepEqual(gotKinds, wantKinds) {
			t.Fatalf("body %d grammar parity differs:\nlegacy %v %v\nshared %v %v", i, wantKinds, wantKeys, gotKinds, gotKeys)
		}
	}
	pairs := [][2]string{
		{"# T\n\none\n\n- alpha\n", "# T\n\none changed\n\n- alpha\n- beta added\n"},
		{bodies[1], "- a changed\n- b\n  - nested\n\n1. one\n"},
		{bodies[7], "<ws:view><v:card title=\"T\"><p>changed</p></v:card></ws:view>\n"},
		{bodies[5], "footnote[^a] changed\n\n[^a]: other note\n"},
	}
	for i, pair := range pairs {
		wantKeys, _ := keysOf(pair[0], true)
		wantCur, _ := keysOf(pair[1], true)
		want := pairBlocks(wantKeys, wantCur)
		got := diffPanel(pair[0], pair[1])
		var gotEdits []blockEdit
		if got != nil {
			gotEdits = got.edits
		}
		if !reflect.DeepEqual(gotEdits, want) {
			t.Fatalf("pair %d: diffPanel edits differ from legacy pairing:\n%+v\n%+v", i, gotEdits, want)
		}
	}
}

// Concurrent diffPanel/memoized use over shared pairs matches the
// sequential oracle for every goroutine (run under -race in verification).
func TestPanelDiffCacheConcurrentUse(t *testing.T) {
	pairs := [][2]string{
		{"one\n\ntwo", "one\n\ntwo changed\n\nthree"},
		{"- alpha beta\n- fixed\n", "- alpha gamma\n- fixed\n- added block\n"},
		{"# Head\n\nbody text here\n", "# Head\n\nbody text there\n"},
		{"", "from empty"},
		{"removed entirely\n\nsecond block\n", ""},
	}
	oracles := make([]*panelDiff, len(pairs))
	for i, pair := range pairs {
		oracles[i] = diffPanel(pair[0], pair[1])
	}
	local := newPanelDiffCache(8, 1<<20)

	var wg sync.WaitGroup
	var failures atomic.Int32
	for g := 0; g < 12; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for n := 0; n < 30; n++ {
				i := (g + n) % len(pairs)
				prior := Entry{ID: fmt.Sprintf("churn-conc-%d-prior", i), Text: pairs[i][0]}
				cur := Entry{ID: fmt.Sprintf("churn-conc-%d-cur", i), Text: pairs[i][1]}
				for _, d := range []*panelDiff{diffPanel(pairs[i][0], pairs[i][1]), diffPanelMemoized(prior, cur)} {
					if churnDiffCounts(d) != churnDiffCounts(oracles[i]) || !reflect.DeepEqual(editsOf(d), editsOf(oracles[i])) {
						failures.Add(1)
						return
					}
					if d != nil && len(d.edits) > 0 {
						d.edits[0].Kind = "MUTATED"
					}
				}
				key := panelDiffCacheKeyFor(prior.ID, cur.ID, prior.Text, cur.Text)
				local.put(key, prior.Text, cur.Text, oracles[i])
				if got, ok := local.get(key, prior.Text, cur.Text); !ok || churnDiffCounts(got) != churnDiffCounts(oracles[i]) {
					failures.Add(1)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	if failures.Load() != 0 {
		t.Fatal("concurrent diffPanel/memoized diverged from the sequential oracle")
	}
}

func editsOf(d *panelDiff) []blockEdit {
	if d == nil {
		return nil
	}
	return d.edits
}

// (6858): the Historical/Mockup predicates run before the cache lookup, so
// a primed global entry never surfaces a Diff for a mockup panel (current
// or prior), while the plain pair keeps its diff.
func TestPanelDiffCacheMockupGuardPrecedesCache(t *testing.T) {
	at := "2026-11-16T09:55:00Z"
	prior := Entry{ID: "churn-mock-prior", Kind: EntryPanel, PanelID: "p1", Text: "mock alpha one", At: at}
	cur := Entry{ID: "churn-mock-cur", Kind: EntryPanel, PanelID: "p1", Text: "mock alpha two", At: at}
	if diffPanelMemoized(prior, cur) == nil {
		t.Fatal("fixture pair produced no diff to prime the cache")
	}
	diffOf := func(entries ...Entry) *panelDiff {
		st := &State{EntrySeq: len(entries), PanelCounter: 1, Topics: []TopicDoc{{Name: "t", Entries: entries}}}
		tv := churnTopic(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"}), "t")
		d := churnStreamEntry(t, tv, "churn-mock-cur").Diff
		for _, recap := range tv.PanelRecaps {
			if recap.ID == "churn-mock-cur" && recap.Diff != d {
				t.Fatalf("stream and recap disagree on mockup guard: %v vs %v", d, recap.Diff)
			}
		}
		return d
	}
	if diffOf(prior, cur) == nil {
		t.Fatal("plain pair lost its diff")
	}
	curMock := cur
	curMock.Mockup = &MockupMeta{Root: "index.html", SHA256: "abc"}
	if d := diffOf(prior, curMock); d != nil {
		t.Fatalf("mockup current panel served a cached diff: %+v", d)
	}
	priorMock := prior
	priorMock.Mockup = &MockupMeta{Root: "index.html", SHA256: "abc"}
	if d := diffOf(priorMock, cur); d != nil {
		t.Fatalf("mockup prior panel served a cached diff: %+v", d)
	}
}

// unitKey collapses every Unicode space run (and keeps invalid bytes
// verbatim); pairGap's empty-sided gaps and tie priorities are exact, and
// the pre-parsed similarity matches the legacy direct computation.
func TestPanelDiffCacheUnitKeyUnicodeAndPairGapTies(t *testing.T) {
	keysOf := func(body string) []string {
		src := []byte(body)
		us := bodyUnits(panelDiffParser.Parse(text.NewReader(src)), src)
		out := make([]string, len(us))
		for i, u := range us {
			out[i] = u.key
		}
		return out
	}
	unicodeSpaces := keysOf("alpha\u2003beta\u3000gamma\u00a0delta")
	plainSpaces := keysOf("alpha beta gamma delta")
	if !reflect.DeepEqual(unicodeSpaces, plainSpaces) {
		t.Fatalf("unicode space normalization differs:\n%q\n%q", unicodeSpaces, plainSpaces)
	}
	invalid := keysOf("```\n\xff\xfe token\n```")
	if !reflect.DeepEqual(invalid, keysOf("```\n\xff\xfe token\n```")) || reflect.DeepEqual(invalid, keysOf("```\n\xff\xfd token\n```")) {
		t.Fatalf("invalid UTF-8 bytes not kept verbatim/distinct: %q", invalid)
	}
	if a, b := keysOf("  spaced   out  "), keysOf("spaced out"); !reflect.DeepEqual(a, b) {
		t.Fatalf("space-run normalization differs: %q vs %q", a, b)
	}

	for _, pair := range [][2]string{
		{"Paragraph alpha beta", "Paragraph alpha gamma"},
		{"Paragraph 로그 시각 패널", "Paragraph 로그 패널 시각"},
		{"Heading one two", "Paragraph one two"},
		{"Paragraph", "Paragraph"},
		{"Paragraph 타입", "ListItem 타입 타입"},
	} {
		if got, want := similarity(pair[0], pair[1]), similarityParsed(parseBlockKey(pair[0]), parseBlockKey(pair[1])); got != want {
			t.Fatalf("similarity(%q,%q) = %v, parsed = %v", pair[0], pair[1], got, want)
		}
	}
	if similarity("Paragraph", "Paragraph") != 1 || similarity("Paragraph a", "Heading a") != 0 {
		t.Fatal("empty-text / cross-kind similarity contract broken")
	}

	if got := pairGap(nil, nil, 3, 7); got != nil {
		t.Fatalf("empty gap = %+v, want nil", got)
	}
	adds := pairGap(nil, []string{"Paragraph a", "Paragraph b"}, 3, 7)
	if len(adds) != 2 || adds[0] != (blockEdit{BlockMark{Block: 7, Kind: MarkNew}, 3, 3}) || adds[1] != (blockEdit{BlockMark{Block: 8, Kind: MarkNew}, 3, 3}) {
		t.Fatalf("empty-old gap = %+v", adds)
	}
	dels := pairGap([]string{"Paragraph a", "Paragraph b", "Paragraph c"}, nil, 3, 7)
	if len(dels) != 1 || dels[0] != (blockEdit{BlockMark{Block: 7, Kind: MarkDel}, 3, 6}) {
		t.Fatalf("empty-cur gap = %+v", dels)
	}
	// Tie between pairing the first duplicated current block vs the second:
	// the pair move wins, the duplicate is added after it.
	dup := pairGap([]string{"Paragraph alpha beta"}, []string{"Paragraph alpha beta", "Paragraph alpha beta"}, 3, 7)
	wantDup := []blockEdit{
		{BlockMark{Block: 7, Kind: MarkMod}, 3, 4},
		{BlockMark{Block: 8, Kind: MarkNew}, 4, 4},
	}
	if !reflect.DeepEqual(dup, wantDup) {
		t.Fatalf("duplicate-current tie = %+v, want %+v", dup, wantDup)
	}
	dupOld := pairGap([]string{"Paragraph alpha beta", "Paragraph alpha beta"}, []string{"Paragraph alpha beta"}, 3, 7)
	wantDupOld := []blockEdit{
		{BlockMark{Block: 7, Kind: MarkMod}, 3, 4},
		{BlockMark{Block: 8, Kind: MarkDel}, 4, 5},
	}
	if !reflect.DeepEqual(dupOld, wantDupOld) {
		t.Fatalf("duplicate-old tie = %+v, want %+v", dupOld, wantDupOld)
	}
	// A dissimilar, kind-mismatched gap is a deletion plus additions, never
	// a modification.
	gap := pairGap([]string{"Paragraph alpha beta"}, []string{"Heading gamma delta", "Paragraph zeta omega"}, 0, 0)
	for _, e := range gap {
		if e.Kind == MarkMod {
			t.Fatalf("dissimilar gap paired as a modification: %+v", gap)
		}
	}
	if len(gap) == 0 {
		t.Fatal("dissimilar gap produced no marks")
	}
}
