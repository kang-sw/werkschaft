package wsdashboard

import (
	"context"
	"fmt"
	"html/template"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func assertStreamingReplySize(t *testing.T, c *entryCache, id string, want int) {
	t.Helper()
	entries, bytes := c.streamingSize(id)
	if entries != want || bytes < 0 || bytes > streamingReplyCacheBytes || (entries == 0) != (bytes == 0) {
		t.Fatalf("streaming size = (%d, %d), want %d entries within byte cap", entries, bytes, want)
	}
}

func TestStreamingReplyCacheHitsAndInputs(t *testing.T) {
	type input struct {
		text, salt, root, id string
		ctx                  streamingReplyContext
	}
	for _, tc := range []struct {
		name   string
		change func(*input)
	}{
		{"text", func(in *input) { in.text += " more" }},
		{"salt", func(in *input) { in.salt = "live:1" }},
		{"root", func(in *input) { in.root = "/other-project" }},
		{"reply-id", func(in *input) { in.id = "other-session" }},
		{"assets", func(in *input) { in.ctx.generation++ }},
		{"language", func(in *input) { in.ctx.lang = "ko" }},
		{"theme", func(in *input) { in.ctx.theme = "dark" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newEntryCache()
			in := input{"**partial** [file](docs/a.md)\n\n$x+y$", "live:0", "/project", "session", streamingReplyContext{cache: c, generation: 1, lang: "en", theme: "light"}}
			check := func(in input) template.HTML {
				t.Helper()
				got := pageReplyMarkdown(in.root, in.id, PageContent{}, in.ctx).streaming(in.text, in.salt)
				if want := pageReplyMarkdown(in.root, in.id, PageContent{}).streaming(in.text, in.salt); got == "" || got != want {
					t.Fatal("memoized streaming HTML differs from uncached renderer")
				}
				return got
			}
			first := check(in)
			for i := 0; i < 3; i++ {
				in.text, in.salt = strings.Clone(in.text), strings.Clone(in.salt)
				if check(in) != first || c.streamingBuildCount() != 1 {
					t.Fatal("identical source/salt rebuilt across renderer construction")
				}
			}
			tc.change(&in)
			check(in)
			if c.streamingBuildCount() != 2 {
				t.Fatalf("changed %s builds = %d, want 2", tc.name, c.streamingBuildCount())
			}
			check(in)
			if c.streamingBuildCount() != 2 {
				t.Fatal("changed input did not warm independently")
			}
		})
	}
}

func TestStreamingReplyCacheReferenceInvalidation(t *testing.T) {
	const source = `<ws:wref q="42"/> <ws:wref q="99"/> <ws:wref p="2"/> <ws:wref topic="plan"/> <ws:wref topic="plan" panel="state"/> <ws:wref e="9"/> <ws:wref e="999"/>`
	for _, projected := range []bool{false, true} {
		for _, tc := range []struct {
			name    string
			change  func(*wswhiteboard.State)
			changed bool
		}{
			{"create", func(s *wswhiteboard.State) { s.Items = append(s.Items, wswhiteboard.Item{ID: 99, Topic: "plan"}) }, true},
			{"delete", func(s *wswhiteboard.State) { s.Items = nil }, true},
			{"rename", func(s *wswhiteboard.State) { s.Topics[0].Entries[0].PanelName = "renamed" }, true},
			{"label", func(s *wswhiteboard.State) { s.Labels["plan"] = "Renamed plan" }, true},
			{"move", func(s *wswhiteboard.State) { s.Items[0].Topic = "moved"; s.Topics[0].Name = "moved" }, true},
			{"historical-create", func(s *wswhiteboard.State) {
				s.Topics = append(s.Topics, wswhiteboard.TopicDoc{Name: "archive", Entries: []wswhiteboard.Entry{{ID: "e999", Kind: wswhiteboard.EntryAgent, Text: "created"}}})
			}, true},
			{"historical-delete", func(s *wswhiteboard.State) {
				s.Topics[0].Entries = append(s.Topics[0].Entries[:1], s.Topics[0].Entries[2:]...)
			}, true},
			{"historical-move", func(s *wswhiteboard.State) {
				e := s.Topics[0].Entries[1]
				s.Topics[0].Entries = append(s.Topics[0].Entries[:1], s.Topics[0].Entries[2:]...)
				s.Topics = append(s.Topics, wswhiteboard.TopicDoc{Name: "archive", Entries: []wswhiteboard.Entry{e}})
			}, true},
			{"unrelated", func(s *wswhiteboard.State) {
				s.Items = append(s.Items, wswhiteboard.Item{ID: 100, Topic: "other"})
				s.Labels["other"] = "Other"
			}, false},
		} {
			t.Run(fmt.Sprintf("projected=%t/%s", projected, tc.name), func(t *testing.T) {
				s := wrefPlanHistoricalState()
				c := newEntryCache()
				ctx := streamingReplyContext{cache: c, lang: "en"}
				if _, retained := wrefPlanProjectedPage(s).References["e:e9"]; retained {
					t.Fatal("historical target unexpectedly in base references")
				}
				check := func() template.HTML {
					t.Helper()
					page := dashboardWrefPage(s)
					if projected {
						page = wrefPlanProjectedPage(s)
					}
					got := pageReplyMarkdown("", "session", page, ctx).streaming(source, "live:0")
					if want := pageReplyMarkdown("", "session", page).streaming(source, "live:0"); got != want {
						t.Fatal("reference invalidation differs from uncached HTML")
					}
					return got
				}
				first := check()
				if check() != first || c.streamingBuildCount() != 1 {
					t.Fatal("unchanged reference context missed")
				}
				tc.change(s)
				next := check()
				wantBuilds := 1
				if tc.changed {
					wantBuilds++
				}
				if c.streamingBuildCount() != wantBuilds || (next != first) != tc.changed {
					t.Fatalf("invalidation: builds=%d want=%d HTML-changed=%t", c.streamingBuildCount(), wantBuilds, next != first)
				}
				check()
				if c.streamingBuildCount() != wantBuilds {
					t.Fatal("updated reference context did not warm")
				}
			})
		}
	}
}

func TestStreamingReplyCacheCustomReferences(t *testing.T) {
	c := newEntryCache()
	var calls int
	state := dashboardWrefState()
	page := PageContent{ResolveReferences: func(s string) wswhiteboard.ReferenceLookup {
		calls++
		return wswhiteboard.NewReferenceLookup(state)
	}}
	ctx := streamingReplyContext{cache: c}
	const source = `<ws:wref topic="plan"/>`
	for i := 0; i < 3; i++ {
		state.Labels["plan"] = fmt.Sprintf("label %d", i)
		out := pageReplyMarkdown("", "custom", page, ctx).streaming(source, "live:0")
		if calls != i+1 || !strings.Contains(string(out), state.Labels["plan"]) {
			t.Fatalf("custom resolver calls=%d, want %d; output=%s", calls, i+1, out)
		}
		assertStreamingReplySize(t, c, "custom", 0)
	}
	if c.streamingBuildCount() != 0 {
		t.Fatal("custom reference resolver used memo")
	}
	for i := 0; i < 2; i++ {
		pageReplyMarkdown("", "custom", page, ctx).streaming("plain **text**", "live:0")
	}
	if calls != 3 || c.streamingBuildCount() != 1 {
		t.Fatal("token-free input called resolver or missed memo")
	}
	assertStreamingReplySize(t, c, "custom", 1)
}

func TestStreamingReplyCacheSessionViews(t *testing.T) {
	c := newEntryCache()
	ctx := streamingReplyContext{cache: c, lang: "en"}
	in := pageInputs{Session: liveSession("session", "/project", testNow), Now: testNow,
		Page: wrefPlanProjectedPage(wrefPlanHistoricalState()), streamingReplies: ctx,
		Snapshot: liveSnap(testNow, wslive.Lead{Reply: &wslive.Reply{Text: "**same**\n\n<ws:split/>\n\n**same**"}})}
	check := func(in pageInputs) regionSet {
		t.Helper()
		view := buildSessionView(in)
		got, err := renderSessionRegions(view, nil)
		if err != nil {
			t.Fatal(err)
		}
		in.streamingReplies.cache = nil
		want, err := renderSessionRegions(buildSessionView(in), nil)
		if err != nil || len(got) != len(want) {
			t.Fatalf("uncached session regions: %v", err)
		}
		for name, region := range got {
			if region.Hash != want[name].Hash || region.content() != want[name].content() {
				t.Fatalf("cached session region %s differs from uncached HTML", name)
			}
		}
		return got
	}
	first := check(in)
	for i := 0; i < 3; i++ {
		if got := check(in); got[regionConvLive].HTML != first[regionConvLive].HTML || c.streamingBuildCount() != 2 {
			t.Fatalf("repeated two-segment view builds = %d, want 2", c.streamingBuildCount())
		}
	}
	assertStreamingReplySize(t, c, "session", 2)
	in.Snapshot.Lead.Reply.Text += " more"
	changed := check(in)
	if c.streamingBuildCount() != 3 || changed[regionConvLive].Hash == first[regionConvLive].Hash || changed[regionEntries].Hash != first[regionEntries].Hash {
		t.Fatal("changed trailing segment did not invalidate only live content")
	}
	other := in
	other.Session = liveSession("other", "/project", testNow)
	check(other)
	if c.streamingBuildCount() != 5 {
		t.Fatal("session reused another session's streaming segments")
	}
	c.drop("session")
	assertStreamingReplySize(t, c, "session", 0)
	assertStreamingReplySize(t, c, "other", 2)
	check(other)
	if c.streamingBuildCount() != 5 {
		t.Fatal("drop invalidated another session")
	}
	check(in)
	if c.streamingBuildCount() != 7 {
		t.Fatal("dropped session reused retired segments")
	}
	// Both the finished live view and a view without a live snapshot retire
	// streaming state, while preserving finished reply sanitizer behavior.
	for _, snapshot := range []*wslive.Snapshot{liveSnap(testNow, wslive.Lead{}), nil} {
		check(in)
		ended := in
		ended.Snapshot = snapshot
		ended.Ring = []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingReply, Text: `<b>kept</b><script>attack()</script>`})}
		out := check(ended)
		if !strings.Contains(string(out[regionEntries].HTML), "<b>kept</b>") || strings.Contains(string(out[regionEntries].HTML), "<script>") {
			t.Fatal("finished view lost sanitizer behavior")
		}
		assertStreamingReplySize(t, c, "session", 0)
	}
}

func TestStreamingReplyCacheSanitizerParity(t *testing.T) {
	c := newEntryCache()
	page := wrefPlanProjectedPage(wrefPlanHistoricalState())
	ctx := streamingReplyContext{cache: c}
	for _, source := range []string{
		`<b>kept</b> <script>attack()</script> <img src=x onerror="attack()">`,
		`</div><svg viewBox="0 0 20 10"><rect width="8" height="8"/></svg>`,
		`[bad](javascript:attack()) [file](docs/a.md) ![image](img/a.png)`,
		"**partial**\n\n```mermaid\ngraph TD; A-->B\n```\n\n$x+y$",
		"`<ws:wref q=\"42\"/>` $<ws:wref e=\"9\"/>$\n\n<ws:wref e=\"9\"/> <b>half",
	} {
		cached := pageReplyMarkdown("/project", "session", page, ctx)
		uncached := pageReplyMarkdown("/project", "session", page)
		for i := 0; i < 2; i++ {
			if got := cached.streaming(source, "live:0"); got != uncached.streaming(source, "live:0") || strings.Contains(string(got), "<script>") || strings.Contains(string(got), "<b>") {
				t.Fatal("streaming HTML differs from escaped uncached output")
			}
		}
		builds := c.streamingBuildCount()
		for i := 0; i < 2; i++ {
			got := cached.finished(source, "entry:0", "view", "en")
			if got != uncached.finished(source, "entry:0", "view", "en") || strings.Contains(string(got), "<script>") || strings.Contains(string(got), "onerror=") || strings.Contains(string(got), "javascript:") {
				t.Fatal("finished HTML differs from sanitized uncached output")
			}
		}
		if c.streamingBuildCount() != builds {
			t.Fatal("finished renderer entered streaming memo")
		}
	}
}

func TestStreamingReplyCacheBounds(t *testing.T) {
	for _, tc := range []struct {
		name       string
		outputSize int
		retained   int
	}{
		{"entries", 1, streamingReplyCacheEntries},
		{"bytes", streamingReplyCacheBytes / 4, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newEntryCache()
			m := c.streamingSession("session")
			out := template.HTML(strings.Repeat("x", tc.outputSize))
			build := func() template.HTML { return out }
			key := func(i int) streamingReplyKey {
				return streamingReplyKey{text: fmt.Sprintf("key-%03d", i), replyID: "session"}
			}
			for i := 0; i < tc.retained; i++ {
				if c.renderStreaming(m, key(i), build) != out {
					t.Fatal("cache changed build output")
				}
			}
			assertStreamingReplySize(t, c, "session", tc.retained)
			// Touch the oldest, then force an eviction: key 1 must leave.
			c.renderStreaming(m, key(0), build)
			c.renderStreaming(m, key(tc.retained), build)
			assertStreamingReplySize(t, c, "session", tc.retained)
			builds := c.streamingBuildCount()
			c.renderStreaming(m, key(0), build)
			if c.streamingBuildCount() != builds {
				t.Fatal("recently touched entry was evicted")
			}
			c.renderStreaming(m, key(1), build)
			if c.streamingBuildCount() != builds+1 {
				t.Fatal("least recently used entry survived cap")
			}
			assertStreamingReplySize(t, c, "session", tc.retained)
		})
	}
	for _, oversizedKey := range []bool{false, true} {
		t.Run(fmt.Sprintf("oversized-key=%t", oversizedKey), func(t *testing.T) {
			c := newEntryCache()
			m := c.streamingSession("session")
			key := streamingReplyKey{text: "small", replyID: "session"}
			out := template.HTML("small")
			if oversizedKey {
				key.text = strings.Repeat("x", streamingReplyCacheBytes)
			} else {
				out = template.HTML(strings.Repeat("x", streamingReplyCacheBytes))
			}
			for i := 0; i < 2; i++ {
				if c.renderStreaming(m, key, func() template.HTML { return out }) != out {
					t.Fatal("oversize bypass changed output")
				}
				assertStreamingReplySize(t, c, "session", 0)
			}
			if c.streamingBuildCount() != 2 {
				t.Fatal("oversize value retained")
			}
		})
	}
}

func TestStreamingReplyCacheRetirement(t *testing.T) {
	for _, drop := range []bool{false, true} {
		t.Run(fmt.Sprintf("drop=%t", drop), func(t *testing.T) {
			c := newEntryCache()
			ctx := streamingReplyContext{cache: c}
			old := pageReplyMarkdown("", "session", PageContent{}, ctx)
			want := old.streaming("**text**", "live:0")
			m := c.streamingSession("session")
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			go func() {
				defer close(done)
				c.renderStreaming(m, streamingReplyKey{text: "in-flight", replyID: "session"}, func() template.HTML {
					close(entered)
					wstestutil.WaitSignal(t, "release retired streaming build", release)
					return "in-flight output"
				})
			}()
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "retired build joined on cleanup", done) })
			wstestutil.WaitSignal(t, "streaming build entered", entered)
			if drop {
				c.drop("session")
			} else {
				c.endStreaming("session")
			}
			assertStreamingReplySize(t, c, "session", 0)
			for i := 0; i < 2; i++ {
				before := c.streamingBuildCount()
				if old.streaming("**text**", "live:0") != want || c.streamingBuildCount() != before+1 {
					t.Fatal("old renderer hit retired state")
				}
				assertStreamingReplySize(t, c, "session", 0)
			}
			// Reuse the session ID before releasing the old build. It must not
			// insert into the new memo or keep its retired memo alive with data.
			fresh := pageReplyMarkdown("", "session", PageContent{}, ctx)
			fresh.streaming("**text**", "live:0")
			assertStreamingReplySize(t, c, "session", 1)
			unblock()
			wstestutil.WaitSignal(t, "retired streaming build joined", done)
			m.mu.Lock()
			retired, entries, bytes := m.retired, m.order.Len(), m.bytes
			m.mu.Unlock()
			if !retired || entries != 0 || bytes != 0 {
				t.Fatal("in-flight build repopulated retired memo")
			}
			builds := c.streamingBuildCount()
			fresh.streaming("**text**", "live:0")
			if c.streamingBuildCount() != builds {
				t.Fatal("retired build displaced fresh session value")
			}
			assertStreamingReplySize(t, c, "session", 1)
		})
	}
}

func TestStreamingReplyCacheConcurrent(t *testing.T) {
	c := newEntryCache()
	page := wrefPlanProjectedPage(wrefPlanHistoricalState())
	ctx := streamingReplyContext{cache: c}
	const source = `**partial** <ws:wref e="9"/> <b>escaped</b>`
	want := pageReplyMarkdown("", "session", page).streaming(source, "live:0")
	start, done := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wstestutil.WaitSignal(t, "start streaming readers", start)
			for j := 0; j < 4; j++ {
				if pageReplyMarkdown("", "session", page, ctx).streaming(source, "live:0") != want {
					t.Error("concurrent streaming output changed")
				}
			}
		}()
	}
	close(start)
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "streaming readers joined", done)
	// Misses build outside the lock and need not coalesce.
	builds := c.streamingBuildCount()
	if builds < 1 || builds > 16 {
		t.Fatalf("cold builds = %d, want 1..16", builds)
	}
	assertStreamingReplySize(t, c, "session", 1)
	if got := pageReplyMarkdown("", "session", page, ctx).streaming(source, "live:0"); got != want || c.streamingBuildCount() != builds {
		t.Fatal("concurrent cold inserts did not leave a warm value")
	}
}

func TestStreamingReplyCacheLiveProducers(t *testing.T) {
	now := time.Now()
	f := startStaticRefreshFixtureAt(t, now)
	f.src.putPage("livesession", wrefPlanProjectedPage(wrefPlanHistoricalState()))
	const source = `**partial** <ws:wref e="9"/>`
	writeSnapshot(t, f.dir, "livesession", liveSnap(now, wslive.Lead{Reply: &wslive.Reply{Text: source}}))
	// Startup read the original fixture snapshot. Clear its presentation TTL
	// so the stream reader and the fresh switch reader see identical input.
	f.d.snapshots.Invalidate(f.dir, "livesession")
	captured := wsdevassets.Embedded()
	builds := f.d.entries.streamingBuildCount()
	var first template.HTML
	for _, switchRead := range []bool{false, true, false, true} {
		pages := f.d.pagesIn("en")
		pages.now = func() time.Time { return now }
		src := f.d.sessionPageSourceForReader(captured, nil, "livesession", "dark", pages)
		if switchRead {
			src = f.d.switchReadSourceForReader(context.Background(), captured, nil, "livesession", "dark", nil, pages)
		}
		got := src.render(nil)
		if got.err != nil || got.assetErr != nil || !got.ok || got.regions[regionConvLive].HTML == "" {
			t.Fatalf("live producer: ok=%t err=%v assetErr=%v", got.ok, got.err, got.assetErr)
		}
		if got.view.Conversation.Reply == nil || got.view.Conversation.Reply.Text != source {
			t.Fatalf("switch=%t: producer did not read the current fixture snapshot", switchRead)
		}
		if first == "" {
			first = got.regions[regionConvLive].HTML
		}
		if got.regions[regionConvLive].HTML != first || f.d.entries.streamingBuildCount() != builds+1 {
			t.Fatalf("switch=%t: producer rebuilt unchanged streaming input: builds=%d want=%d", switchRead, f.d.entries.streamingBuildCount(), builds+1)
		}
	}
}

// Recompute owner retention from the actual IDs and immutable payloads, rather
// than trusting the counters or either production size helper.
func assertStreamingReplyOwner(t *testing.T, c *entryCache, wantOrder []string) {
	t.Helper()
	reportedCount, reportedIDs := c.streamingSessionSize()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.streaming) != len(wantOrder) || len(c.streamingOrder) != len(wantOrder) || reportedCount != len(wantOrder) {
		t.Fatalf("owner counts = map %d, order %d, reported %d; want %d", len(c.streaming), len(c.streamingOrder), reportedCount, len(wantOrder))
	}
	idBytes, payloadBytes := 0, 0
	seen := make(map[string]bool)
	for i, id := range c.streamingOrder {
		if id != wantOrder[i] || seen[id] {
			t.Fatalf("owner LRU mismatch or duplicate at position %d", i)
		}
		seen[id] = true
	}
	for id, m := range c.streaming {
		if !seen[id] {
			t.Fatal("retained memo missing from LRU")
		}
		idBytes += len(id)
		func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.retired || len(m.byKey) != m.order.Len() || m.order.Len() > streamingReplyCacheEntries {
				t.Fatal("invalid retained memo state")
			}
			bytes := 0
			for el := m.order.Front(); el != nil; el = el.Next() {
				e := el.Value.(*streamingReplyEntry)
				k := e.key
				size := streamingReplyEntryOverhead + len(k.text) + len(k.salt) + len(k.root) + len(k.replyID) + len(k.references) + len(k.lang) + len(k.theme) + len(k.policy) + len(e.html)
				if m.byKey[k] != el || k.replyID != id || e.html == "" || e.size != size {
					t.Fatal("retained payload/key or entry accounting mismatch")
				}
				bytes += size
			}
			if bytes != m.bytes || bytes > streamingReplyCacheBytes {
				t.Fatalf("memo bytes = %d, independently counted %d", m.bytes, bytes)
			}
			payloadBytes += bytes
		}()
	}
	if idBytes != reportedIDs || idBytes != c.streamingKeyBytes || idBytes > streamingReplyCacheSessionKeyBytes {
		t.Fatalf("owner ID bytes = %d, reported %d, independently counted %d", c.streamingKeyBytes, reportedIDs, idBytes)
	}
	// The aggregate payload bound follows from bounded cardinality times the
	// unchanged per-memo cap; no need to allocate eight full-sized memos.
	if len(c.streaming) > streamingReplyCacheSessions || payloadBytes+idBytes > streamingReplyCacheSessions*streamingReplyCacheBytes+streamingReplyCacheSessionKeyBytes {
		t.Fatal("aggregate retention exceeds payload plus ID budget")
	}
}

func assertStreamingReplyRetired(t *testing.T, m *streamingReplyMemo) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.retired || len(m.byKey) != 0 || m.order.Len() != 0 || m.bytes != 0 {
		t.Fatal("evicted memo retained or reacquired payloads")
	}
}

func TestStreamingReplyCacheSessionEviction(t *testing.T) {
	if streamingReplyCacheEntries != 32 || streamingReplyCacheBytes != 2<<20 {
		t.Fatal("aggregate limit changed the per-session limits")
	}
	for _, tc := range []struct {
		name, padding string
		capacity      int
	}{
		{"count", "", streamingReplyCacheSessions},
		{"ID-bytes", strings.Repeat("i", streamingReplyCacheSessionKeyBytes/3-1), 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newEntryCache()
			ctx := streamingReplyContext{cache: c, lang: "en"}
			const source = "**active** <script>attack()</script> [file](docs/a.md)"
			var ids, order []string
			memos := make(map[string]*streamingReplyMemo)
			render := func(id string) {
				t.Helper()
				got := pageReplyMarkdown("/project", id, PageContent{}, ctx).streaming(source, "live:0")
				want := pageReplyMarkdown("/project", id, PageContent{}).streaming(source, "live:0")
				if got == "" || got != want || strings.Contains(string(got), "<script>") {
					t.Fatal("owner eviction changed streaming HTML")
				}
			}
			// Leave every reply active while other registered IDs are admitted.
			for i := 0; i < tc.capacity; i++ {
				id := fmt.Sprintf("%d%s", i, tc.padding)
				ids = append(ids, id)
				render(id)
				memos[id] = c.streamingSession(id)
				order = append([]string{id}, order...)
				assertStreamingReplyOwner(t, c, order)
			}
			before := c.streamingBuildCount()
			render(ids[0])
			order = append([]string{ids[0]}, order[:len(order)-1]...)
			if c.streamingBuildCount() != before {
				t.Fatal("owner hit rebuilt a warm payload")
			}
			assertStreamingReplyOwner(t, c, order)

			// A single oversized ID bypasses retention without cooling any memo.
			oversized := strings.Repeat("o", streamingReplyCacheSessionKeyBytes+1)
			for i := 0; i < 2; i++ {
				render(oversized)
				assertStreamingReplyOwner(t, c, order)
			}
			if c.streamingBuildCount() != before+2 {
				t.Fatal("oversized session ID was memoized")
			}
			for _, id := range order {
				// Inspect without acquiring again, preserving the owner's LRU.
				want := pageReplyMarkdown("/project", id, PageContent{}).streaming(source, "live:0")
				m := memos[id]
				m.mu.Lock()
				if m.order.Len() != 1 || m.order.Front().Value.(*streamingReplyEntry).html != want {
					m.mu.Unlock()
					t.Fatal("oversized ID displaced a hot payload")
				}
				m.mu.Unlock()
			}

			newID := "n" + tc.padding
			render(newID)
			order = append([]string{newID}, order[:len(order)-1]...)
			assertStreamingReplyOwner(t, c, order)
			assertStreamingReplyRetired(t, memos[ids[1]])
			before = c.streamingBuildCount()
			render(ids[0])
			order[0], order[1] = order[1], order[0]
			if c.streamingBuildCount() != before {
				t.Fatal("recently touched session was evicted")
			}
			assertStreamingReplyOwner(t, c, order)
			c.drop(newID)
			order = append(order[:1], order[2:]...)
			assertStreamingReplyOwner(t, c, order)
			c.endStreaming(ids[0])
			order = order[1:]
			assertStreamingReplyOwner(t, c, order)
			for _, id := range order {
				c.endStreaming(id)
			}
			assertStreamingReplyOwner(t, c, nil)
		})
	}
}

func TestStreamingReplyCacheEvictedInFlight(t *testing.T) {
	for _, tc := range []struct {
		name, padding string
		capacity      int
	}{
		{"count", "", streamingReplyCacheSessions},
		{"ID-bytes", strings.Repeat("i", streamingReplyCacheSessionKeyBytes/3-1), 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newEntryCache()
			ctx := streamingReplyContext{cache: c}
			id := "s" + tc.padding
			const source = "**active** <b>escaped</b>"
			old := pageReplyMarkdown("", id, PageContent{}, ctx)
			want := pageReplyMarkdown("", id, PageContent{}).streaming(source, "live:0")
			if old.streaming(source, "live:0") != want {
				t.Fatal("initial streaming HTML differs")
			}
			m := c.streamingSession(id)
			key := streamingReplyKey{text: "in-flight", replyID: id}
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			result := make(chan template.HTML, 1)
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "evicted build cleanup joined", done) })
			go func() {
				defer close(done)
				result <- c.renderStreaming(m, key, func() template.HTML {
					close(entered)
					wstestutil.WaitSignal(t, "release evicted build", release)
					return "<p>old in-flight output</p>"
				})
			}()
			wstestutil.WaitSignal(t, "evicted build entered", entered)
			order := []string{id}
			for i := 0; i < tc.capacity; i++ {
				next := fmt.Sprintf("%d%s", i, tc.padding)
				got := pageReplyMarkdown("", next, PageContent{}, ctx).streaming(source, "live:0")
				if got != pageReplyMarkdown("", next, PageContent{}).streaming(source, "live:0") {
					t.Fatal("admitted session HTML differs")
				}
				order = append([]string{next}, order...)
				if len(order) > tc.capacity {
					order = order[:tc.capacity]
				}
				assertStreamingReplyOwner(t, c, order)
			}
			assertStreamingReplyRetired(t, m)
			for i := 0; i < 2; i++ {
				before := c.streamingBuildCount()
				if old.streaming(source, "live:0") != want || c.streamingBuildCount() != before+1 {
					t.Fatal("captured closure hit evicted memo")
				}
				assertStreamingReplyRetired(t, m)
				assertStreamingReplyOwner(t, c, order)
			}
			fresh := pageReplyMarkdown("", id, PageContent{}, ctx)
			replacement := c.streamingSession(id)
			if replacement == m || fresh.streaming(source, "live:0") != want {
				t.Fatal("fresh acquire did not create an independent memo")
			}
			order = append([]string{id}, order[:len(order)-1]...)
			assertStreamingReplyOwner(t, c, order)
			unblock()
			wstestutil.WaitSignal(t, "evicted build joined", done)
			if got := <-result; got != "<p>old in-flight output</p>" {
				t.Fatalf("in-flight result = %q", got)
			}
			assertStreamingReplyRetired(t, m)
			assertStreamingReplySize(t, c, id, 1)
			assertStreamingReplyOwner(t, c, order)
			before := c.streamingBuildCount()
			if fresh.streaming(source, "live:0") != want || c.streamingBuildCount() != before {
				t.Fatal("old completion displaced replacement payload")
			}
			if got := c.renderStreaming(replacement, key, func() template.HTML { return "fresh in-flight output" }); got != "fresh in-flight output" || c.streamingBuildCount() != before+1 {
				t.Fatal("old completion populated replacement miss")
			}
			before = c.streamingBuildCount()
			if old.streaming(source, "live:0") != want || c.streamingBuildCount() != before+1 {
				t.Fatal("old closure regained a hit after completion")
			}
			assertStreamingReplyRetired(t, m)
			assertStreamingReplySize(t, c, id, 2)
			assertStreamingReplyOwner(t, c, order)
		})
	}
}
