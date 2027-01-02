package wswhiteboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func buildSkipDeferredParityFixture() *State {
	baseTime := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC)
	st := &State{
		Seq:          100,
		LoadedAt:     baseTime.Format(time.RFC3339Nano),
		CloseResults: map[string]string{},
		Labels:       map[string]string{},
	}
	const openCount = 5
	const closedCount = 40
	var deferredPanelRef string
	for i := 0; i < openCount+closedCount; i++ {
		name := fmt.Sprintf("t%03d", i)
		isClosed := i >= openCount
		t0 := baseTime.Add(time.Duration(i) * time.Minute)
		at0 := t0.Format(time.RFC3339Nano)
		at1 := t0.Add(10 * time.Second).Format(time.RFC3339Nano)
		at2 := t0.Add(20 * time.Second).Format(time.RFC3339Nano)
		st.PanelCounter++
		panelID := fmt.Sprintf("p%d", st.PanelCounter)
		if i == openCount {
			// Oldest closed topic -> definitely deferred (> ClosedCap).
			deferredPanelRef = panelID
		}

		st.EntrySeq++
		ePanelV1 := Entry{
			ID:        fmt.Sprintf("e%d", st.EntrySeq),
			Kind:      EntryPanel,
			PanelID:   panelID,
			PanelName: "spec",
			Text:      fmt.Sprintf("# Spec v1 for %s\n\nInitial details.", name),
			At:        at0,
			Seq:       i + 1,
		}
		st.EntrySeq++
		ePanelV2 := Entry{
			ID:        fmt.Sprintf("e%d", st.EntrySeq),
			Kind:      EntryPanel,
			PanelID:   panelID,
			PanelName: "spec",
			Text:      fmt.Sprintf("# Spec v2 for %s\n\nUpdated details with link to [%s](#%s).", name, panelID, panelID),
			At:        at1,
			Seq:       i + 1,
		}
		st.EntrySeq++
		logText := fmt.Sprintf("Progress on %s", name)
		if !isClosed && deferredPanelRef != "" {
			logText += fmt.Sprintf(" referencing deferred panel [%s](#%s)", deferredPanelRef, deferredPanelRef)
		}
		eLog := Entry{
			ID:   fmt.Sprintf("e%d", st.EntrySeq),
			Kind: EntryAgent,
			Text: logText,
			At:   at2,
			Seq:  i + 1,
		}
		doc := TopicDoc{
			Name:      name,
			Body:      fmt.Sprintf("Body for %s referencing [%s](#%s).", name, panelID, panelID),
			Changed:   i + 1,
			ChangedAt: at0,
			Entries:   []Entry{ePanelV1, ePanelV2, eLog},
		}
		if isClosed {
			st.EntrySeq++
			doc.Entries = append(doc.Entries, Entry{
				ID:   fmt.Sprintf("e%d", st.EntrySeq),
				Kind: EntrySystem,
				Text: "Topic closed: done",
				At:   t0.Add(30 * time.Second).Format(time.RFC3339Nano),
				Seq:  i + 1,
			})
			st.ClosedTopics = append(st.ClosedTopics, name)
			st.CloseResults[name] = "done"
		}
		st.Topics = append(st.Topics, doc)
		st.Labels[name] = "Topic " + name

		st.Counter++
		it := Item{
			ID:        st.Counter,
			Class:     ClassTechnical,
			Topic:     name,
			Title:     fmt.Sprintf("Item %d on %s", st.Counter, name),
			Rationale: "Fixture rationale",
			Links:     []string{fmt.Sprintf("[%s](#%s)", panelID, panelID)},
			Changed:   i + 1,
			ChangedAt: at1,
		}
		if isClosed {
			it.Status = StatusAnswered
			it.Answer = "ok"
			it.AnsweredAt = at2
			st.SettleSeq++
			it.Settled = st.SettleSeq
		} else {
			it.Status = StatusOpen
		}
		st.Items = append(st.Items, it)
	}

	// Add a legacy item-only closed deferred topic (no TopicDoc) at the oldest
	// close position so the legacy fallback loop guard is exercised too.
	const legacyName = "legacy-closed-deferred"
	st.Counter++
	st.SettleSeq++
	st.Items = append(st.Items, Item{
		ID:         st.Counter,
		Class:      ClassTechnical,
		Topic:      legacyName,
		Title:      "Legacy item-only closed topic",
		Status:     StatusAnswered,
		Answer:     "done",
		AnsweredAt: baseTime.Format(time.RFC3339Nano),
		Settled:    st.SettleSeq,
		Changed:    1,
		ChangedAt:  baseTime.Format(time.RFC3339Nano),
	})
	st.ClosedTopics = append([]string{legacyName}, st.ClosedTopics...)
	st.CloseResults[legacyName] = "done"

	// Link an open topic directly to the oldest deferred panel to verify
	// panelOnPage / projectionContext parity on cross-topic links.
	st.Items[0].Links = append(st.Items[0].Links, fmt.Sprintf("[%s](#%s)", deferredPanelRef, deferredPanelRef))
	return st
}

func TestBuildProjectedViewSkipDeferredParity(t *testing.T) {
	st := buildSkipDeferredParityFixture()
	dir := t.TempDir()
	db, err := CreateBoardDB(dir, st, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	p, _, held, err := db.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	snap := wsdevassets.Current()
	assets, err := loadAssetsFor(snap)
	if err != nil {
		t.Fatal(err)
	}

	baseIn := ViewInput{
		ReplyID:     "lead-parity",
		LazyHistory: true,
		Held:        held,
		Location:    time.UTC,
	}
	skipIn := baseIn
	skipIn.SkipDeferredContent = true

	fullView := BuildProjectedView(p, baseIn)
	skipView := BuildProjectedView(p, skipIn)

	if len(fullView.DeferredTopics) <= 5 || len(skipView.DeferredTopics) != len(fullView.DeferredTopics) {
		t.Fatalf("deferred count full=%d skip=%d, want equal > 5", len(fullView.DeferredTopics), len(skipView.DeferredTopics))
	}

	// Verify deferred topics actually skipped stream & timeline materialization
	// while retaining deferredPanelIDs for panelOnPage parity.
	sawDeferredPanel := false
	for _, dt := range skipView.DeferredTopics {
		if len(dt.Stream.Runs) != 0 || len(dt.Older) != 0 || len(dt.PanelRecaps) != 0 || len(dt.Timeline) != 0 || len(dt.Asks) != 0 {
			t.Fatalf("deferred topic %s unexpectedly materialized content: stream=%d older=%d panels=%d tl=%d asks=%d",
				dt.Name, len(dt.Stream.Runs), len(dt.Older), len(dt.PanelRecaps), len(dt.Timeline), len(dt.Asks))
		}
		if len(dt.deferredPanelIDs) > 0 {
			sawDeferredPanel = true
		}
	}
	if !sawDeferredPanel {
		t.Fatal("expected deferredPanelIDs to be populated on deferred topics with panels")
	}

	// Verify pageDataBase panelOnPage and projectionContext() hash parity.
	pdFull := pageDataBase(fullView, assets)
	pdSkip := pageDataBase(skipView, assets)
	if !maps.Equal(pdFull.panelOnPage, pdSkip.panelOnPage) {
		t.Fatalf("panelOnPage mismatch: full=%d skip=%d", len(pdFull.panelOnPage), len(pdSkip.panelOnPage))
	}
	if ctxFull, ctxSkip := pdFull.projectionContext(), pdSkip.projectionContext(); ctxFull != ctxSkip {
		t.Fatalf("projectionContext mismatch:\n full=%s\n skip=%s", ctxFull, ctxSkip)
	}

	// Verify RenderUnitsFor byte-for-byte parity.
	regFull, unitsFull, err := RenderUnitsFor(snap, fullView, nil)
	if err != nil {
		t.Fatal(err)
	}
	regSkip, unitsSkip, err := RenderUnitsFor(snap, skipView, nil)
	if err != nil {
		t.Fatal(err)
	}
	if regFull != regSkip {
		t.Fatalf("RenderUnitsFor Regions mismatch:\n full=%+v\n skip=%+v", regFull, regSkip)
	}
	if unitsFull.Shell != unitsSkip.Shell {
		t.Fatalf("RenderUnitsFor Shell mismatch (len full=%d skip=%d)", len(unitsFull.Shell), len(unitsSkip.Shell))
	}
	if len(unitsFull.Topics) != len(unitsSkip.Topics) {
		t.Fatalf("RenderUnitsFor topic count full=%d skip=%d", len(unitsFull.Topics), len(unitsSkip.Topics))
	}
	for i := range unitsFull.Topics {
		if unitsFull.Topics[i] != unitsSkip.Topics[i] {
			t.Fatalf("RenderUnitsFor topic[%d] (%s) mismatch", i, unitsFull.Topics[i].ID)
		}
	}

	// Verify ProjectBoardFor Rev and Snapshot() byte-for-byte parity.
	pRegFull, projFull, err := ProjectBoardFor(snap, fullView, BoardJSONReuse{})
	if err != nil {
		t.Fatal(err)
	}
	pRegSkip, projSkip, err := ProjectBoardFor(snap, skipView, BoardJSONReuse{})
	if err != nil {
		t.Fatal(err)
	}
	if pRegFull != pRegSkip {
		t.Fatalf("ProjectBoardFor Regions mismatch:\n full=%+v\n skip=%+v", pRegFull, pRegSkip)
	}
	if projFull.Rev != projSkip.Rev {
		t.Fatalf("ProjectBoardFor Rev mismatch: full=%s skip=%s", projFull.Rev, projSkip.Rev)
	}
	snapFullJSON, err := json.Marshal(projFull.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	snapSkipJSON, err := json.Marshal(projSkip.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(snapFullJSON, snapSkipJSON) {
		t.Fatalf("ProjectBoardFor Snapshot JSON mismatch (len full=%d skip=%d)", len(snapFullJSON), len(snapSkipJSON))
	}

	// Verify ReadClosedTopics-style ClosedWindow with SkipDeferredContent.
	for _, win := range []ClosedWindow{{From: 0, N: 10}, {From: 10, N: 10}} {
		cFullIn := ViewInput{ReplyID: "lead-parity", LazyHistory: true, Closed: &win, Held: held, Location: time.UTC}
		cSkipIn := cFullIn
		cSkipIn.SkipDeferredContent = true

		htmlFull, err := RenderClosedTopicsFor(snap, BuildProjectedView(p, cFullIn))
		if err != nil {
			t.Fatal(err)
		}
		htmlSkip, err := RenderClosedTopicsFor(snap, BuildProjectedView(p, cSkipIn))
		if err != nil {
			t.Fatal(err)
		}
		if htmlFull != htmlSkip {
			t.Fatalf("RenderClosedTopics mismatch for window %+v (len full=%d skip=%d)", win, len(htmlFull), len(htmlSkip))
		}
	}

	// Safety guard: LazyHistory: false with SkipDeferredContent: true MUST still
	// populate deferred topics so non-lazy board renders and RenderTopicFragments stay intact.
	nonLazyFull := BuildView(st, ViewInput{ReplyID: "lead-parity", LazyHistory: false, Location: time.UTC})
	nonLazySkip := BuildView(st, ViewInput{ReplyID: "lead-parity", LazyHistory: false, SkipDeferredContent: true, Location: time.UTC})
	if len(nonLazySkip.DeferredTopics) != len(nonLazyFull.DeferredTopics) {
		t.Fatalf("non-lazy deferred count full=%d skip=%d", len(nonLazyFull.DeferredTopics), len(nonLazySkip.DeferredTopics))
	}
	for i, dt := range nonLazySkip.DeferredTopics {
		if dt.Name == "legacy-closed-deferred" {
			continue
		}
		if len(dt.PanelRecaps) == 0 || len(dt.Stream.Runs) == 0 || len(dt.Timeline) == 0 {
			t.Fatalf("non-lazy deferred topic %s lost content despite LazyHistory=false", dt.Name)
		}
		if len(dt.PanelRecaps) != len(nonLazyFull.DeferredTopics[i].PanelRecaps) {
			t.Fatalf("non-lazy deferred topic %s PanelRecaps mismatch", dt.Name)
		}
	}
	_, uNonLazyFull, err := RenderUnitsFor(snap, nonLazyFull, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, uNonLazySkip, err := RenderUnitsFor(snap, nonLazySkip, nil)
	if err != nil {
		t.Fatal(err)
	}
	if uNonLazyFull.Shell != uNonLazySkip.Shell {
		t.Fatal("non-lazy RenderUnitsFor shell mismatch when SkipDeferredContent=true")
	}
}

func TestEstimateStreamBytesNoPanelRecapDoubleCount(t *testing.T) {
	at := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	oldText := strings.Repeat("old panel body line\n", 1500) // ~30 KiB
	newText := strings.Repeat("new panel body line\n", 2000) // ~40 KiB
	olderPanelText := strings.Repeat("older page panel text\n", 1200)

	curPanel := EntryView{
		Entry: Entry{ID: "e2", Kind: EntryPanel, PanelID: "p1", Text: newText, At: at},
		Diff:  diffPanel(oldText, newText),
	}
	olderPanel := EntryView{
		Entry: Entry{ID: "e1", Kind: EntryPanel, PanelID: "p2", Text: olderPanelText, At: at},
	}

	latest := []EntryView{curPanel, olderPanel}
	stream := EntryPage{Count: 1, Runs: []EntryRun{{Entry: curPanel}}}
	older := []EntryPage{{Count: 1, Runs: []EntryRun{{Entry: olderPanel}}}}

	withLatest := estimateStreamBytes(latest, stream, older)
	withoutLatest := estimateStreamBytes(nil, stream, older)

	// PanelRecaps shares string payloads with stream/older, so latest should
	// add only fixed per-element struct/slice overhead, never full text+diff bytes.
	delta := withLatest - withoutLatest
	wantDelta := len(latest) * 256
	if delta != wantDelta {
		t.Fatalf("latest overhead delta = %d, want %d (withLatest=%d withoutLatest=%d)", delta, wantDelta, withLatest, withoutLatest)
	}
	// Verify total estimate is strictly below what double-counting payloads would yield.
	singlePayload := len(newText) + len(oldText) + len(olderPanelText)
	if withLatest >= 2*singlePayload {
		t.Fatalf("estimateStreamBytes(%d) looks double-counted against payload size %d", withLatest, singlePayload)
	}
}

func TestTimelineCacheConcurrentEvictionRace(t *testing.T) {
	// Build a compact board with > maxCachedTimelineEntries (148) open topics
	// whose combined byte size stays well under the 4 MiB byte cap, so a full
	// 128-entry base projection hits the exact entry ceiling and evicts base
	// entries under concurrent readers, warmers, filterTopics, and harvest.
	const totalTopics = maxCachedTimelineEntries + 20
	at := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	st := &State{
		Seq:          1,
		LoadedAt:     at,
		CloseResults: map[string]string{},
		Labels:       map[string]string{},
		Topics:       make([]TopicDoc, 0, totalTopics),
	}
	for i := 0; i < totalTopics; i++ {
		name := fmt.Sprintf("topic-%03d", i)
		st.EntrySeq++
		st.Topics = append(st.Topics, TopicDoc{
			Name: name,
			Entries: []Entry{{
				ID:   fmt.Sprintf("e%d", st.EntrySeq),
				Kind: EntryAgent,
				Text: "active update " + name,
				At:   at,
				Seq:  1,
			}},
		})
	}
	dir := t.TempDir()
	db, err := CreateBoardDB(dir, st, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	p0, _, held, err := db.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}

	// Populate p with a full 128-entry seeded base (topic-000..topic-127)
	// directly in p.warm.warmSnap so the snapshot starts at exact capacity.
	baseSet := newTimelineCacheSet()
	for i := 0; i < maxCachedTimelineEntries; i++ {
		name := fmt.Sprintf("topic-%03d", i)
		rev := p0.topicRevs[name]
		v := &cachedTimelineView{
			entryRev: rev.entryRev,
			itemsRev: rev.itemsRev,
			holdRev:  p0.holdRev,
			estBytes: 1024,
			admitSeq: timelineAdmitSeq.Add(1),
		}
		baseSet.add(timelineTopicLocKey{topic: name, loc: time.UTC}, v)
	}
	p := &BoardDisplayProjection{
		board:           p0.board,
		topics:          p0.topics,
		references:      p0.references,
		lookup:          p0.lookup,
		priorLookup:     p0.priorLookup,
		priorMetaLookup: p0.priorMetaLookup,
		held:            p0.held,
		tail:            p0.tail,
		imagePaths:      p0.imagePaths,
		topicRevs:       p0.topicRevs,
		holdRev:         p0.holdRev,
		epoch:           projectionEpochSeq.Add(1),
		warm:            &timelineWarmCache{},
	}
	p.setTimelineBase(baseSet, time.UTC)
	priorSnap := p.loadWarmSnapshot()
	priorBefore := maps.Clone(priorSnap.entries)

	const workers = 8
	const iters = 6
	start := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, workers)

	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for it := 0; it < iters; it++ {
				switch w % 4 {
				case 0:
					v := BuildProjectedView(p, ViewInput{
						ReplyID:             "lead-race",
						LazyHistory:         true,
						SkipDeferredContent: true,
						Held:                held,
						Location:            time.UTC,
					})
					if len(v.Topics) != totalTopics {
						errCh <- fmt.Errorf("worker %d iter %d: topics=%d want %d", w, it, len(v.Topics), totalTopics)
						return
					}
				case 1:
					// Filter subset spanning both old base entries and newly admitted entries.
					sub := p.filterTopics([]string{"topic-000", fmt.Sprintf("topic-%03d", maxCachedTimelineEntries+it%15)})
					if u := timelineUsageOf(timelineCacheResidency(sub)); u.entries > maxCachedTimelineEntries || u.closed > maxCachedClosedTimelineEntries || u.bytes > maxCachedTimelineBytes {
						errCh <- fmt.Errorf("worker %d iter %d: filterTopics exceeded budget %+v", w, it, u)
						return
					}
				case 2:
					nextSet, _ := harvestTimelineCache(p, &p.board, p.topicRevs, p.holdRev)
					if nextSet != nil && (nextSet.usage.entries > maxCachedTimelineEntries || nextSet.usage.closed > maxCachedClosedTimelineEntries || nextSet.usage.bytes > maxCachedTimelineBytes) {
						errCh <- fmt.Errorf("worker %d iter %d: harvest exceeded budget %+v", w, it, nextSet.usage)
						return
					}
				case 3:
					// Direct concurrent warmer + lookup across entries beyond base capacity.
					target := fmt.Sprintf("topic-%03d", maxCachedTimelineEntries+(w+it)%20)
					rev := p.topicRevs[target]
					p.storeWarmedTimeline(time.UTC, []timelineAdmission{{
						topic: target,
						view: &cachedTimelineView{
							entryRev: rev.entryRev,
							itemsRev: rev.itemsRev,
							holdRev:  p.holdRev,
							estBytes: 1024,
						},
					}})
					warm := p.loadWarmSnapshot()
					_, _ = p.lookupTimelineCached(warm, target, time.UTC, rev)
					_, _ = p.lookupTimelineCached(warm, "topic-000", time.UTC, p.topicRevs["topic-000"])
				}
			}
		}()
	}

	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	// Previously published snapshot must NEVER be mutated while readers hold it.
	if !maps.Equal(priorSnap.entries, priorBefore) {
		t.Fatal("previously published warmSnap was mutated under concurrent eviction")
	}
	if p.loadWarmSnapshot() == priorSnap {
		t.Fatal("expected replacement warmSnap after concurrent evictions")
	}

	// Final combined residency must respect every hard ceiling and have admitted
	// topics beyond the original 128 base.
	res := assertTimelineCacheBudget(t, p)
	if len(res) != maxCachedTimelineEntries {
		t.Fatalf("final residency = %d, want %d", len(res), maxCachedTimelineEntries)
	}
	admittedNew := 0
	for i := maxCachedTimelineEntries; i < totalTopics; i++ {
		name := fmt.Sprintf("topic-%03d", i)
		if res[timelineTopicLocKey{topic: name, loc: time.UTC}] != nil {
			admittedNew++
		}
	}
	if admittedNew == 0 {
		t.Fatal("no topics beyond the 128 base were admitted under combined-cache eviction")
	}
	// Every evicted base entry must stay absent across lookup, harvest, and filterTopics.
	evictedBase := ""
	for i := 0; i < maxCachedTimelineEntries; i++ {
		name := fmt.Sprintf("topic-%03d", i)
		if res[timelineTopicLocKey{topic: name, loc: time.UTC}] == nil {
			evictedBase = name
			break
		}
	}
	if evictedBase == "" {
		t.Fatal("expected at least one original base entry to be evicted")
	}
	evictedKey := timelineTopicLocKey{topic: evictedBase, loc: time.UTC}
	if _, ok := p.lookupTimelineCached(p.loadWarmSnapshot(), evictedBase, time.UTC, p.topicRevs[evictedBase]); ok {
		t.Fatalf("lookupTimelineCached resurrected evicted base entry %s", evictedBase)
	}
	harvested, _ := harvestTimelineCache(p, &p.board, p.topicRevs, p.holdRev)
	if harvested.entries[evictedKey] != nil {
		t.Fatalf("harvestTimelineCache resurrected evicted base entry %s", evictedBase)
	}
	filtered := p.filterTopics([]string{evictedBase})
	if timelineCacheResidency(filtered)[evictedKey] != nil {
		t.Fatalf("filterTopics resurrected evicted base entry %s", evictedBase)
	}
	if !slices.Contains(p.loadWarmSnapshot().locs, time.UTC) {
		t.Fatal("warm snapshot lost time.UTC location")
	}
}

func TestTimelineCacheActiveSaturatedSkipsClosedIdleCloneAndRepublish(t *testing.T) {
	at := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)

	t.Run("entry_saturated_active_floor", func(t *testing.T) {
		const activeCount = maxCachedTimelineEntries
		const closedCount = 12
		st := &State{
			Seq:          1,
			LoadedAt:     at,
			CloseResults: map[string]string{},
			Labels:       map[string]string{},
		}
		for i := 0; i < activeCount; i++ {
			name := fmt.Sprintf("open-%03d", i)
			st.EntrySeq++
			st.Topics = append(st.Topics, TopicDoc{
				Name: name,
				Entries: []Entry{{
					ID: fmt.Sprintf("e%d", st.EntrySeq), Kind: EntryAgent, Text: "active " + name, At: at, Seq: 1,
				}},
			})
		}
		for i := 0; i < closedCount; i++ {
			name := fmt.Sprintf("closed-%02d", i)
			st.EntrySeq++
			st.Topics = append(st.Topics, TopicDoc{
				Name: name,
				Entries: []Entry{{
					ID: fmt.Sprintf("e%d", st.EntrySeq), Kind: EntryAgent, Text: "closed body " + name, At: at, Seq: 1,
				}},
			})
			st.ClosedTopics = append(st.ClosedTopics, name)
			st.CloseResults[name] = "done"
		}

		db, err := CreateBoardDB(t.TempDir(), st, BoardDBOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })

		p, _, held, err := db.DisplayProjectionErr()
		if err != nil {
			t.Fatal(err)
		}

		// Warm all 128 active topics; shown closedIdle topics cannot survive.
		in := ViewInput{ReplyID: "lead", LazyHistory: true, SkipDeferredContent: true, Held: held, Location: time.UTC}
		v1 := BuildProjectedView(p, in)
		if len(v1.Topics) != activeCount+closedCount {
			t.Fatalf("v1 topics=%d, want %d", len(v1.Topics), activeCount+closedCount)
		}
		snapAfterWarm := p.loadWarmSnapshot()
		if snapAfterWarm == nil {
			t.Fatal("expected warm snapshot after first render")
		}
		if got := snapAfterWarm.usage.activeEntries(); got != maxCachedTimelineEntries {
			t.Fatalf("activeEntries=%d, want %d", got, maxCachedTimelineEntries)
		}
		if got := snapAfterWarm.usage.closed; got != 0 {
			t.Fatalf("closed=%d, want 0 on active-saturated board", got)
		}
		if got := snapAfterWarm.usage.closedBytes; got != 0 {
			t.Fatalf("closedBytes=%d, want 0 on active-saturated board", got)
		}

		// Tracker must immediately reject closedIdle entries before cloning.
		tracker := newTimelineAdmissionTracker(time.UTC, snapAfterWarm.usage.activeEntries(), snapAfterWarm.usage.activeBytes())
		if tracker.fits(64, true) {
			t.Fatal("tracker.fits(closedIdle=true) returned true on entry-saturated active board")
		}
		tracker.admit("closed-00", &cachedTimelineView{entryRev: 1, itemsRev: 1, estBytes: 64, closedIdle: true})
		if got := tracker.survivors(); len(got) != 0 {
			t.Fatalf("tracker buffered %d un-admittable closedIdle survivors", len(got))
		}

		// Repeated BuildProjectedView and ClosedWindow (ReadClosedTopics) renders
		// must NOT publish a new warmSnap pointer.
		for i := 0; i < 3; i++ {
			_ = BuildProjectedView(p, in)
			if p.loadWarmSnapshot() != snapAfterWarm {
				t.Fatalf("iter %d: BuildProjectedView published a redundant warmSnap on active-saturated board", i)
			}
			closedIn := ViewInput{
				ReplyID:             "lead",
				LazyHistory:         true,
				SkipDeferredContent: true,
				Closed:              &ClosedWindow{From: 0, N: closedCount},
				Held:                held,
				Location:            time.UTC,
			}
			cv := BuildProjectedView(p, closedIn)
			if len(cv.Topics) != closedCount {
				t.Fatalf("iter %d: closed window topics=%d, want %d", i, len(cv.Topics), closedCount)
			}
			if p.loadWarmSnapshot() != snapAfterWarm {
				t.Fatalf("iter %d: ReadClosedTopics view published a redundant warmSnap on active-saturated board", i)
			}
		}

		// Direct storeWarmedTimeline with only un-admittable closedIdle candidates
		// must also skip publishing a new snapshot pointer.
		rev := p.topicRevs["closed-00"]
		p.storeWarmedTimeline(time.UTC, []timelineAdmission{{
			topic: "closed-00",
			view: &cachedTimelineView{
				entryRev:   rev.entryRev,
				itemsRev:   rev.itemsRev,
				holdRev:    p.holdRev,
				estBytes:   256,
				closedIdle: true,
			},
		}})
		if p.loadWarmSnapshot() != snapAfterWarm {
			t.Fatal("storeWarmedTimeline published a redundant warmSnap for un-admittable closedIdle entry")
		}
	})

	t.Run("byte_saturated_active_floor", func(t *testing.T) {
		st := &State{
			Seq:          1,
			LoadedAt:     at,
			CloseResults: map[string]string{},
			Labels:       map[string]string{},
		}
		for i := 0; i < 4; i++ {
			name := fmt.Sprintf("open-big-%d", i)
			st.EntrySeq++
			st.Topics = append(st.Topics, TopicDoc{
				Name: name,
				Entries: []Entry{{
					ID: fmt.Sprintf("e%d", st.EntrySeq), Kind: EntryAgent, Text: "active " + name, At: at, Seq: 1,
				}},
			})
		}
		for i := 0; i < 5; i++ {
			name := fmt.Sprintf("closed-small-%d", i)
			st.EntrySeq++
			st.Topics = append(st.Topics, TopicDoc{
				Name: name,
				Entries: []Entry{{
					ID: fmt.Sprintf("e%d", st.EntrySeq), Kind: EntryAgent, Text: strings.Repeat("closed detail ", 32), At: at, Seq: 1,
				}},
			})
			st.ClosedTopics = append(st.ClosedTopics, name)
			st.CloseResults[name] = "done"
		}

		db, err := CreateBoardDB(t.TempDir(), st, BoardDBOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })

		p, _, held, err := db.DisplayProjectionErr()
		if err != nil {
			t.Fatal(err)
		}

		// Seed resident active entries occupying nearly the entire 4 MiB byte cap
		// (only 128 bytes left, smaller than any closedIdle timeline estimate).
		base := newTimelineCacheSet()
		perActive := (maxCachedTimelineBytes - 128) / 4
		for i := 0; i < 4; i++ {
			name := fmt.Sprintf("open-big-%d", i)
			rev := p.topicRevs[name]
			base.add(timelineTopicLocKey{topic: name, loc: time.UTC}, &cachedTimelineView{
				entryRev: rev.entryRev,
				itemsRev: rev.itemsRev,
				holdRev:  p.holdRev,
				estBytes: perActive,
				admitSeq: timelineAdmitSeq.Add(1),
			})
		}
		p.setTimelineBase(base, time.UTC)
		snapBefore := p.loadWarmSnapshot()

		in := ViewInput{ReplyID: "lead", LazyHistory: true, SkipDeferredContent: true, Held: held, Location: time.UTC}
		_ = BuildProjectedView(p, in)
		if p.loadWarmSnapshot() != snapBefore {
			t.Fatal("BuildProjectedView published a redundant warmSnap on byte-saturated active board")
		}
		closedIn := ViewInput{
			ReplyID:             "lead",
			LazyHistory:         true,
			SkipDeferredContent: true,
			Closed:              &ClosedWindow{From: 0, N: 5},
			Held:                held,
			Location:            time.UTC,
		}
		_ = BuildProjectedView(p, closedIn)
		if p.loadWarmSnapshot() != snapBefore {
			t.Fatal("ReadClosedTopics view published a redundant warmSnap on byte-saturated active board")
		}

		// Tracker and storeWarmedTimeline must skip closedIdle candidates that
		// exceed remaining active byte headroom.
		tracker := newTimelineAdmissionTracker(time.UTC, snapBefore.usage.activeEntries(), snapBefore.usage.activeBytes())
		if tracker.fits(512, true) {
			t.Fatal("tracker.fits(512, closedIdle=true) returned true past 4 MiB active floor")
		}
		rev := p.topicRevs["closed-small-0"]
		p.storeWarmedTimeline(time.UTC, []timelineAdmission{{
			topic: "closed-small-0",
			view: &cachedTimelineView{
				entryRev:   rev.entryRev,
				itemsRev:   rev.itemsRev,
				holdRev:    p.holdRev,
				estBytes:   512,
				closedIdle: true,
			},
		}})
		if p.loadWarmSnapshot() != snapBefore {
			t.Fatal("storeWarmedTimeline published a redundant warmSnap on byte-saturated active board")
		}
	})

	t.Run("closed_bytes_accounting_when_headroom_exists", func(t *testing.T) {
		p := &BoardDisplayProjection{warm: &timelineWarmCache{}}
		p.storeWarmedTimeline(time.UTC, []timelineAdmission{
			{topic: "active-1", view: &cachedTimelineView{entryRev: 1, itemsRev: 1, estBytes: 1000, closedIdle: false}},
			{topic: "closed-1", view: &cachedTimelineView{entryRev: 1, itemsRev: 1, estBytes: 400, closedIdle: true}},
			{topic: "closed-2", view: &cachedTimelineView{entryRev: 1, itemsRev: 1, estBytes: 600, closedIdle: true}},
		})
		snap := p.loadWarmSnapshot()
		if snap == nil {
			t.Fatal("expected warm snapshot")
		}
		want := timelineCacheUsage{entries: 3, closed: 2, bytes: 2000, closedBytes: 1000}
		if snap.usage != want {
			t.Fatalf("usage = %+v, want %+v", snap.usage, want)
		}
		if snap.usage.activeEntries() != 1 || snap.usage.activeBytes() != 1000 {
			t.Fatalf("active floor = (%d, %d), want (1, 1000)", snap.usage.activeEntries(), snap.usage.activeBytes())
		}
		if got := timelineUsageOf(snap.entries); got != snap.usage {
			t.Fatalf("timelineUsageOf = %+v != snap.usage %+v", got, snap.usage)
		}

		// Admitting a large active entry evicts closedIdle entries first and
		// decrements closedBytes to 0.
		p.storeWarmedTimeline(time.UTC, []timelineAdmission{
			{topic: "active-big", view: &cachedTimelineView{entryRev: 1, itemsRev: 1, estBytes: maxCachedTimelineBytes - 1100, closedIdle: false}},
		})
		snap2 := p.loadWarmSnapshot()
		if snap2.usage.closed != 0 || snap2.usage.closedBytes != 0 {
			t.Fatalf("after active eviction: closed=%d closedBytes=%d, want 0/0", snap2.usage.closed, snap2.usage.closedBytes)
		}
		if got := timelineUsageOf(snap2.entries); got != snap2.usage {
			t.Fatalf("after active eviction: timelineUsageOf = %+v != snap2.usage %+v", got, snap2.usage)
		}
	})
}

func TestTimelineCacheSeededBaseSingleRetentionBound(t *testing.T) {
	// Seed a projection at exact capacity (128 entries, ~4 MiB) directly into
	// warmSnap via setTimelineBase, then replace all 128 entries on the same
	// zero-commit projection. Verify strictly 1x retention (no separate pinned
	// base snapshot remaining on p).
	const entrySize = maxCachedTimelineBytes / maxCachedTimelineEntries
	base := newTimelineCacheSet()
	for i := 0; i < maxCachedTimelineEntries; i++ {
		base.add(timelineTopicLocKey{topic: fmt.Sprintf("old-%03d", i), loc: time.UTC}, &cachedTimelineView{
			entryRev: 1,
			itemsRev: 1,
			estBytes: entrySize,
			admitSeq: uint64(i + 1),
		})
	}
	p := &BoardDisplayProjection{warm: &timelineWarmCache{}}
	p.setTimelineBase(base, time.UTC)

	seededSnap := p.loadWarmSnapshot()
	if seededSnap == nil || len(seededSnap.entries) != maxCachedTimelineEntries {
		t.Fatalf("seeded warmSnap = %v, want %d entries", seededSnap, maxCachedTimelineEntries)
	}
	if seededSnap.usage != timelineUsageOf(seededSnap.entries) {
		t.Fatalf("seeded usage %+v != recounted %+v", seededSnap.usage, timelineUsageOf(seededSnap.entries))
	}

	admissions := make([]timelineAdmission, 0, maxCachedTimelineEntries)
	for i := 0; i < maxCachedTimelineEntries; i++ {
		admissions = append(admissions, timelineAdmission{
			topic: fmt.Sprintf("new-%03d", i),
			view: &cachedTimelineView{
				entryRev: 1,
				itemsRev: 1,
				estBytes: entrySize,
			},
		})
	}
	p.storeWarmedTimeline(time.UTC, admissions)

	finalSnap := p.loadWarmSnapshot()
	if finalSnap == nil || finalSnap == seededSnap {
		t.Fatal("expected replacement warmSnap after admitting new entries")
	}
	if len(finalSnap.entries) != maxCachedTimelineEntries || finalSnap.usage.bytes > maxCachedTimelineBytes {
		t.Fatalf("final residency %+v exceeds 1x cap", finalSnap.usage)
	}
	for i := 0; i < maxCachedTimelineEntries; i++ {
		if finalSnap.entries[timelineTopicLocKey{topic: fmt.Sprintf("old-%03d", i), loc: time.UTC}] != nil {
			t.Fatalf("old-%03d survived complete replacement", i)
		}
		if finalSnap.entries[timelineTopicLocKey{topic: fmt.Sprintf("new-%03d", i), loc: time.UTC}] == nil {
			t.Fatalf("new-%03d missing after replacement", i)
		}
	}
}

func BenchmarkBuildProjectedView500SkipDeferred(b *testing.B) {
	resolver := bench500Resolver()
	st := benchBoard500()
	dir := b.TempDir()
	db, err := CreateBoardDB(dir, st, BoardDBOptions{})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })

	in := ViewInput{
		ReplyID:             "lead-1",
		Tickets:             resolver,
		LazyHistory:         true,
		SkipDeferredContent: true,
		Location:            time.UTC,
	}
	p, _, held := db.DisplayProjection()
	in.Held = held
	warm := BuildProjectedView(p, in)
	if len(warm.Topics) != 50+ClosedCap || len(warm.DeferredTopics) != 450-ClosedCap {
		b.Fatalf("warmup view topics=%d deferred=%d, want %d/%d", len(warm.Topics), len(warm.DeferredTopics), 50+ClosedCap, 450-ClosedCap)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, _, held := db.DisplayProjection()
		in.Held = held
		v := BuildProjectedView(p, in)
		if len(v.Topics) != 50+ClosedCap {
			b.Fatalf("view topics = %d, want %d", len(v.Topics), 50+ClosedCap)
		}
	}
}
