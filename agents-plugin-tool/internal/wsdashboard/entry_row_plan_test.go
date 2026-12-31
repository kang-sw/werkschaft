package wsdashboard

import (
	"context"
	"fmt"
	"html/template"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func assertEntryPlanParity(t *testing.T, plan *entryRowPlan, raw string) *keyedRows {
	t.Helper()
	got, want := plan.build(raw), splitEntryRows(raw)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan/tokenizer differ: got=%#v want=%#v", got, want)
	}
	if got != nil {
		if rebuilt := entryRowsRebuild(got); rebuilt != raw || newRegion(rebuilt).Hash != newRegion(raw).Hash {
			t.Fatal("shell and fragments did not reconstruct canonical HTML/hash")
		}
		for key, row := range got.rows {
			if row.Key != key || row.Hash != newRegion(row.HTML).Hash {
				t.Fatalf("incomplete row/hash for %q", key)
			}
		}
	}
	return got
}

func TestEntryRowPlanDefaultTemplateReuse(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: "question <escaped>"}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingReply, Text: "**answer** &amp; details"}),
		ringRecord(3, wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "id:fixture", HistoryKey: "h1", Title: "mail"}),
	}
	for _, lang := range []string{"en", "ko"} {
		t.Run(lang, func(t *testing.T) {
			cache := newEntryCache()
			view := historyView(ring, "", PageContent{MailBodies: map[string]string{"h1": "body"}}, sessionLookup{})
			view.Lang = lang
			for i := range view.Conversation.Entries {
				// Explicit stable identities isolate the default entry template proof.
				view.Conversation.Entries[i].Key = fmt.Sprintf("row-%d", i)
			}
			render := func(view SessionView) (regionSet, *entryRowPlan) {
				t.Helper()
				regions, _, plan, err := renderSessionRegionsWithEntryPlan(a, view, cache, nil)
				if err != nil || plan == nil || len(plan.rows) != len(view.Conversation.Entries) {
					t.Fatalf("default plan: %v %v", plan, err)
				}
				return regions, plan
			}
			regions, first := render(view)
			for _, input := range first.rows {
				if input.fragment.validations.Load() != 0 {
					t.Fatal("fragment validated before demand")
				}
			}
			rows := assertEntryPlanParity(t, first, string(regions[regionEntries].HTML))
			for _, input := range first.rows {
				if input.fragment.validations.Load() != 1 {
					t.Fatal("default plan did not validate each fragment directly")
				}
			}
			if rows == nil || len(rows.order) != len(ring) {
				t.Fatal("default templates did not split")
			}
			builds := cache.buildCount()
			_, second := render(view)
			for i, input := range first.rows {
				row, safe := input.fragment.keyed()
				if !safe || row.Key != input.key || input.fragment.validations.Load() != 1 || second.rows[i].fragment != input.fragment {
					t.Fatalf("default row %d was unsafe or revalidated", i)
				}
			}
			assertEntryPlanParity(t, second, string(regions[regionEntries].HTML))
			if cache.buildCount() != builds {
				t.Fatal("unchanged render rebuilt entry fragments")
			}
			previous := (pageRender{regions: regions}).withEntrySplit(first.build)
			if _, err := previous.keyedRows(context.Background(), regionEntries, nil); err != nil {
				t.Fatal(err)
			}
			freshRegions, _, fresh, err := renderSessionRegionsWithEntryPlan(a, view, newEntryCache(), nil)
			if err != nil || fresh == nil {
				t.Fatalf("fresh plan: %v", err)
			}
			reused := (pageRender{regions: freshRegions}).withEntrySplit(fresh.build).withSessionSplits(previous)
			if got, err := reused.keyedRows(context.Background(), regionEntries, nil); err != nil || got != previous.splits.entries.value || reused.splits.entries != previous.splits.entries {
				t.Fatal("equal HTML/hash did not discard the fresh plan")
			}
			for _, input := range fresh.rows {
				if input.fragment.validations.Load() != 0 {
					t.Fatal("discarded fresh plan validated fragments")
				}
			}
			// Every old fragment remains validated once across a new publication.
			view.Conversation.Entries = append(append([]ConvEntry(nil), view.Conversation.Entries...), ConvEntry{
				Key: "appended", RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Text: "later reply"},
			})
			for _, transition := range []string{"append", "reorder", "window"} {
				switch transition {
				case "reorder":
					view.Conversation.Entries[0], view.Conversation.Entries[1] = view.Conversation.Entries[1], view.Conversation.Entries[0]
				case "window":
					view.Conversation.Entries = view.Conversation.Entries[1:]
				}
				next, plan := render(view)
				assertEntryPlanParity(t, plan, string(next[regionEntries].HTML))
				// A stale plan must also fall back correctly for changed boundaries/order.
				assertEntryPlanParity(t, first, string(next[regionEntries].HTML))
			}
			for _, input := range first.rows {
				if input.fragment.validations.Load() != 1 {
					t.Fatal("unchanged fragment was tokenized again")
				}
			}
			if entryRowsRebuild(rows) != string(regions[regionEntries].HTML) {
				t.Fatal("later plans mutated held rows")
			}
		})
	}
}

func TestEntryRowPlanFallbackParity(t *testing.T) {
	const prefix = `<div class="thead">title</div><div class="conv centries" data-wb-init="1">`
	const suffix = `</div>`
	for _, tc := range []struct {
		name, fragment, key string
		safe                bool
	}{
		{"entity-key", `<div data-entry="a&amp;b"><img src="x"><br>text</div>`, "a&b", true},
		{"mismatched-key", `<div data-entry="a">text</div>`, "other", true},
		{"missing-key", `<div>text</div>`, "a", false},
		{"malformed", `<div data-entry="a"><b>text</div></b>`, "a", false},
		{"nested-container", `<div data-entry="a"><div class="centries"></div></div>`, "a", false},
		{"outside-bytes", ` <div data-entry="a">text</div>`, "a", false},
		{"raw-text", `<script data-entry="a">unterminated`, "a", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fragment := &entryRowFragment{html: template.HTML(tc.fragment)}
			plan := &entryRowPlan{shell: prefix + suffix, prefixLen: len(prefix), rows: []entryRowInput{{key: tc.key, fragment: fragment}}}
			for i := 0; i < 2; i++ {
				assertEntryPlanParity(t, plan, prefix+tc.fragment+suffix)
			}
			_, safe := fragment.keyed()
			if safe != tc.safe || fragment.validations.Load() != 1 {
				t.Fatalf("fragment validation safe=%v count=%d", safe, fragment.validations.Load())
			}
			assertEntryPlanParity(t, plan, strings.Replace(prefix, "title", "changed shell", 1)+tc.fragment+suffix)
		})
	}
	duplicate := &entryRowFragment{html: `<div data-entry="a">text</div>`}
	plan := &entryRowPlan{shell: prefix + suffix, prefixLen: len(prefix), rows: []entryRowInput{{key: "a", fragment: duplicate}, {key: "a", fragment: duplicate}}}
	if got := assertEntryPlanParity(t, plan, prefix+string(duplicate.html)+string(duplicate.html)+suffix); got != nil || duplicate.validations.Load() != 1 {
		t.Fatal("duplicate-key fallback failed")
	}
	// A real unfamiliar template must be rejected at plan creation and still
	// provide the existing tokenizer result through the publication's fallback.
	tmpl := template.Must(template.New("custom").Parse(`{{define "r-entries"}}<header>custom</header><div class="centries">{{range .Conversation.Entries}}{{.Rendered}}{{end}}</div>{{end}}`))
	view := SessionView{Conversation: ConversationView{Entries: []ConvEntry{{Key: "a", Rendered: duplicate.html}}}}
	unknown := newEntryRowPlan(tmpl, view, []*entryRowFragment{duplicate})
	if unknown != nil {
		t.Fatal("unfamiliar shell admitted a direct plan")
	}
	var raw strings.Builder
	if err := tmpl.ExecuteTemplate(&raw, "r-entries", view); err != nil {
		t.Fatal(err)
	}
	if assertEntryPlanParity(t, unknown, raw.String()) == nil {
		t.Fatal("unfamiliar template lost valid tokenizer decomposition")
	}
}

func TestEntryRowFragmentConcurrentOnce(t *testing.T) {
	for _, raw := range []string{`<div data-entry="a">safe</div>`, `<div>unsafe</div>`} {
		fragment := &entryRowFragment{html: template.HTML(raw)}
		start, done := make(chan struct{}), make(chan struct{})
		results := make(chan bool, 16)
		want, safe := validateEntryRow(raw)
		for i := 0; i < cap(results); i++ {
			go func() {
				<-start
				got, ok := fragment.keyed()
				results <- got == want && ok == safe
			}()
		}
		close(start)
		go func() {
			defer close(done)
			for i := 0; i < cap(results); i++ {
				if !<-results {
					t.Error("concurrent fragment result differs")
				}
			}
		}()
		wstestutil.WaitSignal(t, "fragment validations completed", done)
		if fragment.validations.Load() != 1 {
			t.Fatal("fragment validation ran more than once")
		}
	}
}

func TestEntryRowPlanBounds(t *testing.T) {
	tmpl := template.Must(template.New("bounded").Parse(`{{define "r-entries"}}<div class="thead"></div><div class="conv centries" data-wb-init="1"></div>{{end}}`))
	fragment := &entryRowFragment{html: `<div data-entry="a"></div>`}
	view := SessionView{Conversation: ConversationView{Entries: make([]ConvEntry, entryRowPlanCap)}}
	fragments := make([]*entryRowFragment, entryRowPlanCap)
	for i := range fragments {
		view.Conversation.Entries[i].Key = fmt.Sprint(i)
		fragments[i] = fragment
	}
	if newEntryRowPlan(tmpl, view, fragments) == nil {
		t.Fatal("count cap itself should be admitted")
	}
	view.Conversation.Entries = append(view.Conversation.Entries, ConvEntry{Key: "overflow"})
	if newEntryRowPlan(tmpl, view, append(fragments, fragment)) != nil {
		t.Fatal("plan exceeded count cap")
	}
	view.Conversation.Entries = []ConvEntry{{Key: "a"}}
	// Include shell and metadata in the byte boundary, rather than HTML alone.
	empty := newEntryRowPlan(tmpl, SessionView{}, []*entryRowFragment{})
	available := entryRowPlanBytes - len(empty.shell) - fragment.byteCharge("a")
	boundary := &entryRowFragment{html: template.HTML(string(fragment.html) + strings.Repeat("x", available/2))}
	if newEntryRowPlan(tmpl, view, []*entryRowFragment{boundary}) == nil {
		t.Fatal("plan below byte cap rejected")
	}
	boundary.html += "x"
	if newEntryRowPlan(tmpl, view, []*entryRowFragment{boundary}) != nil {
		t.Fatal("plan exceeded byte cap")
	}
	if newEntryRowPlan(tmpl, view, nil) != nil {
		t.Fatal("missing fragment list admitted")
	}
}

func TestEntryRowCacheBoundsAfterValidation(t *testing.T) {
	for _, mode := range []string{"bytes", "count", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			cache := newEntryCache()
			raw := `<div data-entry="a">` + strings.Repeat("x", 1<<20) + `</div>`
			count := entryCacheBytes/(2*len(raw)) + 2
			if mode == "count" {
				raw, count = `<div data-entry="a">small</div>`, entryCacheCap+2
			} else if mode == "oversized" {
				raw, count = `<div data-entry="a">`+strings.Repeat("x", entryCacheBytes/2)+`</div>`, 2
			}
			var held *entryRowFragment
			for i := 0; i < count; i++ {
				key := fmt.Sprint(i)
				if mode == "oversized" {
					key = "same"
				}
				fragment, err := cache.renderFragmentFor(1, "bounded", ConvEntry{Key: key}, func() (template.HTML, error) { return template.HTML(raw), nil })
				if err != nil {
					t.Fatal(err)
				}
				if i == 0 {
					held = fragment
				}
				if _, safe := fragment.keyed(); !safe {
					t.Fatal("cache fixture fragment unsafe")
				}
				cache.mu.Lock()
				s := cache.sessions["bounded"]
				if s != nil {
					charge := 0
					for _, element := range s.byKey {
						entry := element.Value.(*cachedEntry)
						if entry.bytes != entry.fragment.byteCharge(entry.key) {
							t.Error("cached byte charge changed after validation")
						}
						charge += entry.bytes
					}
					if charge != s.bytes || charge > entryCacheBytes || s.order.Len() > entryCacheCap || len(s.byKey) != s.order.Len() {
						t.Errorf("invalid cache accounting: bytes=%d sum=%d count=%d", s.bytes, charge, s.order.Len())
					}
				}
				cache.mu.Unlock()
			}
			if mode == "oversized" {
				if cache.size("bounded") != 0 || cache.buildCount() != count {
					t.Fatal("oversized entries were admitted")
				}
			} else {
				if cache.size("bounded") >= count {
					t.Fatal("cache did not evict")
				}
				cache.mu.Lock()
				for _, element := range cache.sessions["bounded"].byKey {
					if element.Value.(*cachedEntry).fragment == held {
						t.Error("least recently used fragment retained")
					}
				}
				cache.mu.Unlock()
			}
			if row, safe := held.keyed(); !safe || row.HTML != raw || held.validations.Load() != 1 {
				t.Fatal("eviction invalidated an immutable held fragment")
			}
		})
	}
}
