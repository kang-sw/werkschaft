package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

var bench500BaseTime = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func bench500Resolver() TicketResolver {
	return stubTicketResolver{
		"261214-feat-dep":   TicketReady,
		"261214-feat-alpha": TicketReady,
		"261214-bug-beta":   TicketTodo,
		"261214-chore-done": TicketDone,
	}
}

func mustMarshalBenchJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("bench fixture marshal failed: %v", err))
	}
	return data
}

// buildBenchBoard builds a deterministic board with openTopics open topics and
// closedTopics closed topics (~18 entries per topic, items across open & closed
// topics with no open asks on closed topics, valid TopicState, BoardNotice,
// WaitingOn, and []inputHeader payloads).
func buildBenchBoard(openTopics, closedTopics int) *State {
	numTopics := openTopics + closedTopics
	const entriesPerTopic = 18
	numItems := numTopics / 2
	baseAtNano := bench500BaseTime.UTC().Format(time.RFC3339Nano)
	implEpochID := fmt.Sprintf("e%d", 1*entriesPerTopic+3) // topic-001, j=2

	waitStateJSON := mustMarshalBenchJSON(topicStateRecord{
		V:     1,
		Op:    "set",
		Value: StateWaiting,
	})
	waitOnJSON := waitingPayload([]string{"ticket:261214-feat-dep"})
	researchStateJSON := mustMarshalBenchJSON(topicStateRecord{
		V:          1,
		Op:         "set",
		Value:      StateResearching,
		Owner:      "worker-2",
		ETAMinutes: 30,
	})
	noticeJSON := mustMarshalBenchJSON(boardNotice{
		V:           1,
		ReplyID:     "lead-other",
		SentAt:      baseAtNano,
		Reasons:     []string{"hourly"},
		HourlyEpoch: implEpochID,
		Revision:    "rev-0",
		Covered:     []noticeCoverage{},
	})

	st := &State{
		Counter:      numItems,
		EntrySeq:     numTopics * entriesPerTopic,
		PanelCounter: numTopics * 2,
		Seq:          numTopics*2 + 200,
		SettleSeq:    numItems,
		AnswerSeq:    numTopics*2 + 100,
		CloseResults: map[string]string{},
		Labels:       map[string]string{},
		LoadedAt:     baseAtNano,
		Topics:       make([]TopicDoc, 0, numTopics),
	}

	classes := []string{ClassPolicy, ClassCheck, ClassTechnical, ClassAnnounced}
	for i := 0; i < numItems; i++ {
		topicIdx := (i * 2) % numTopics
		topic := fmt.Sprintf("topic-%03d", topicIdx)
		cls := classes[i%len(classes)]
		item := Item{
			ID:             i + 1,
			Class:          cls,
			Topic:          topic,
			Title:          fmt.Sprintf("Item %d for %s", i+1, topic),
			Recommendation: "a: proceed",
			Rationale:      "Deterministic benchmark rationale for item evaluation.",
			Status:         StatusOpen,
			Links:          []string{"{{1}}"},
			Changed:        i + 1,
			ChangedAt:      baseAtNano,
		}
		if cls == ClassPolicy {
			item.Options = []string{"option a", "option b", "option c"}
		}
		if topicIdx >= openTopics || i%4 == 3 {
			item.Status = StatusAnswered
			item.Answer = "a"
			item.AnswerQuote = "proceed with a"
			item.AnsweredAt = baseAtNano
			item.Settled = i + 1
		}
		st.Items = append(st.Items, item)
	}

	body := strings.Repeat("Topic overview paragraph describing active work and context.\n\n", 8)
	panelHTML := strings.Repeat("<p>Panel content line for 500-topic benchmark.</p>", 12)
	logText := strings.Repeat("Progress update log line. ", 4)
	digest := strings.Repeat("d", 64)
	sha := strings.Repeat("a", 64)
	sentAtMs := bench500BaseTime.UnixMilli()

	seq := 0
	for i := 0; i < numTopics; i++ {
		name := fmt.Sprintf("topic-%03d", i)
		doc := TopicDoc{
			Name:          name,
			Body:          body,
			Changed:       i + 1,
			ChangedAt:     baseAtNano,
			Marks:         []BlockMark{{Block: 1, Kind: MarkMod}, {Block: 3, Kind: MarkNew}},
			BodyTimeProof: &BodyTimeProof{Version: 1, At: baseAtNano, Changed: i + 1, Digest: digest},
			Tickets:       []string{"261214-feat-alpha", "261214-bug-beta"},
			Entries:       make([]Entry, 0, entriesPerTopic),
		}
		for j := 0; j < entriesPerTopic; j++ {
			seq++
			e := Entry{
				ID:   fmt.Sprintf("e%d", seq),
				Kind: EntryAgent,
				Text: logText,
				At:   baseAtNano,
				Seq:  i*2 + j/9 + 1,
			}
			switch j {
			case 0:
				// Match doc.Body with an already-migrated legacy content panel so
				// Apply does not rewrite all 500 topics via migrateLegacyContent.
				e.Kind = EntryPanel
				e.PanelID = fmt.Sprintf("p%d", i*2+1)
				e.LegacyContent = true
				e.Recap = legacyContentRecap
				e.Text = body
			case 1:
				e.Kind = EntryPanel
				e.PanelID = fmt.Sprintf("p%d", i*2+2)
				e.PanelName = "main"
				e.Text = panelHTML
				e.Mockup = &MockupMeta{Root: "index.html", SHA256: sha}
			case 2:
				e.Kind = EntrySystem
				e.Text = "Topic state updated"
				switch {
				case i >= 1 && i <= 3:
					e.TopicState = mustMarshalBenchJSON(topicStateRecord{
						V:     1,
						Op:    "set",
						Value: StateImplementing,
						Run: &TopicRun{
							ID:                e.ID,
							StartedAt:         baseAtNano,
							Owner:             "worker-1",
							InitialETAMinutes: 60,
							ETAMinutes:        60,
						},
					})
				case i >= 4 && i <= 5:
					e.TopicState = waitStateJSON
					e.WaitingOn = waitOnJSON
				default:
					e.TopicState = researchStateJSON
				}
			case 3:
				e.Kind = EntrySystem
				e.Text = "Lead notice sent"
				e.BoardNotice = noticeJSON
				e.Inputs = mustMarshalBenchJSON([]inputHeader{{
					InboxID: fmt.Sprintf("in-%03d-3", i),
					SentAt:  sentAtMs,
					Excerpt: "owner prompt excerpt",
				}})
			case 4:
				e.Inputs = mustMarshalBenchJSON([]inputHeader{{
					InboxID: fmt.Sprintf("in-%03d-4", i),
					SentAt:  sentAtMs,
					Excerpt: "owner prompt excerpt",
				}})
			case entriesPerTopic - 1:
				if i >= openTopics {
					e.Kind = EntrySystem
					e.Text = "Topic closed: done"
				}
			}
			doc.Entries = append(doc.Entries, e)
		}
		st.Topics = append(st.Topics, doc)
		st.Labels[name] = "Label " + name
		if i >= openTopics {
			st.ClosedTopics = append(st.ClosedTopics, name)
			st.CloseResults[name] = "done"
		}
	}
	return st
}

// benchBoard500 builds a realistic 500-topic board (50 open topics + 450 closed
// topics with no open asks on closed topics) for BoardDB benchmarks.
func benchBoard500() *State {
	return buildBenchBoard(50, 450)
}

// benchBoard100Open builds a 100-open-topic board fitting completely inside the
// 128-entry timeline cache budget.
func benchBoard100Open() *State {
	return buildBenchBoard(100, 0)
}

func benchStampInputJSON(iter int, now time.Time) json.RawMessage {
	return mustMarshalBenchJSON([]inputHeader{{
		InboxID: fmt.Sprintf("in-bench-%d", iter),
		SentAt:  now.UnixMilli(),
		Excerpt: "benchmark owner prompt",
	}})
}

func benchStampAppended(s *State, beforeEntry, iter int, now time.Time) {
	inputs := benchStampInputJSON(iter, now)
	stampedFirst := false
	for ti := range s.Topics {
		entries := s.Topics[ti].Entries
		for ei := len(entries) - 1; ei >= 0; ei-- {
			num, err := strconv.Atoi(strings.TrimPrefix(entries[ei].ID, "e"))
			if err != nil || num <= beforeEntry {
				break
			}
			entries[ei].Seq = s.Seq
			if !stampedFirst {
				entries[ei].Inputs = inputs
				stampedFirst = true
			}
		}
	}
}

func TestBenchBoard500FixtureValid(t *testing.T) {
	st := benchBoard500()
	if len(st.Topics) != 500 {
		t.Fatalf("len(st.Topics) = %d, want 500", len(st.Topics))
	}
	if len(st.ClosedTopics) != 450 {
		t.Fatalf("len(st.ClosedTopics) = %d, want 450", len(st.ClosedTopics))
	}
	if openCount := len(st.Topics) - len(st.ClosedTopics); openCount != 50 {
		t.Fatalf("open topics = %d, want 50", openCount)
	}

	states := st.TopicStates()
	for topic, v := range states {
		if v.Diagnostic != nil {
			t.Fatalf("topic %s has TopicState diagnostic %+v", topic, v.Diagnostic)
		}
	}
	for i := 1; i <= 3; i++ {
		name := fmt.Sprintf("topic-%03d", i)
		v := states[name]
		if v.State == nil || v.State.Value != StateImplementing || v.State.Run == nil {
			t.Fatalf("%s state = %+v, want implementing with Run", name, v.State)
		}
		wantEntryID := st.Topics[i].Entries[2].ID
		if v.State.Run.ID != wantEntryID || v.State.Entry != wantEntryID {
			t.Fatalf("%s Run.ID=%q Entry=%q, want %q", name, v.State.Run.ID, v.State.Entry, wantEntryID)
		}
	}
	waiting := st.WaitingTopics(bench500Resolver())
	for i := 4; i <= 5; i++ {
		name := fmt.Sprintf("topic-%03d", i)
		v := states[name]
		if v.State == nil || v.State.Value != StateWaiting {
			t.Fatalf("%s state = %+v, want waiting", name, v.State)
		}
		w, ok := waiting[name]
		if !ok || len(w.Targets) != 1 || w.Targets[0].Token != "ticket:261214-feat-dep" || w.Ready {
			t.Fatalf("%s waiting = %+v, want unresolved ticket:261214-feat-dep", name, w)
		}
	}

	inputs := boardInputs(st)
	if len(inputs) == 0 {
		t.Fatal("boardInputs returned empty map")
	}
	for seq, headers := range inputs {
		if len(headers) == 0 || headers[0].InboxID == "" || headers[0].Excerpt == "" {
			t.Fatalf("boardInputs[%d] = %+v, want non-empty valid inputHeader", seq, headers)
		}
	}

	dir := t.TempDir()
	db, err := CreateBoardDB(dir, st, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	now := bench500BaseTime.Add(10 * time.Minute)
	next, due, err := db.PeekNotify("lead-1", now, bench500Resolver())
	wantNext := bench500BaseTime.Add(60 * time.Minute)
	if err != nil || due || !next.Equal(wantNext) {
		t.Fatalf("PeekNotify = (%v, %v, %v), want (%v, false, nil)", next, due, err, wantNext)
	}

	p, _, held := db.DisplayProjection()
	v := BuildProjectedView(p, ViewInput{ReplyID: "lead-1", Tickets: bench500Resolver(), Held: held, LazyHistory: true, Location: time.UTC})
	if len(v.Topics) != 50+ClosedCap || len(v.DeferredTopics) != 450-ClosedCap {
		t.Fatalf("BuildProjectedView shown=%d deferred=%d, want shown=%d deferred=%d", len(v.Topics), len(v.DeferredTopics), 50+ClosedCap, 450-ClosedCap)
	}
}

func BenchmarkBoardDB500PeekNotify(b *testing.B) {
	now := bench500BaseTime.Add(10 * time.Minute)
	resolver := bench500Resolver()

	b.Run("warm_board_db", func(b *testing.B) {
		st := benchBoard500()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		next, due, err := db.PeekNotify("lead-1", now, resolver)
		if err != nil || due || !now.Before(next) {
			b.Fatalf("warmup PeekNotify = (%v, %v, %v), want future non-due deadline", next, due, err)
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			n, d, err := db.PeekNotify("lead-1", now, resolver)
			if err != nil || d || !now.Before(n) {
				b.Fatalf("PeekNotify = (%v, %v, %v)", n, d, err)
			}
		}
	})
}

func BenchmarkBoardDB500SingleTopicUpdate(b *testing.B) {
	now := bench500BaseTime.Add(10 * time.Minute)
	resolver := bench500Resolver()
	cmd := `<wb:topic name="topic-000"><wb:log>single topic benchmark update</wb:log></wb:topic>`

	b.Run("update_stamped", func(b *testing.B) {
		st := benchBoard500()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		db.DisplayProjection()

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			iter := i
			if err := db.Update(func(s *State) error {
				beforeEntry := s.EntrySeq
				out, problems := Apply(s, cmd, Env{Now: now})
				if len(problems) > 0 || out.Accepted == 0 {
					return fmt.Errorf("apply failed: accepted=%d problems=%v", out.Accepted, problems)
				}
				benchStampAppended(s, beforeEntry, iter, now)
				return nil
			}); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("update_and_projected_view", func(b *testing.B) {
		st := benchBoard500()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		in := ViewInput{ReplyID: "lead-1", Tickets: resolver, LazyHistory: true, Location: time.UTC}
		p, _, held := db.DisplayProjection()
		in.Held = held
		warm := BuildProjectedView(p, in)
		if len(warm.Topics) != 50+ClosedCap || len(warm.DeferredTopics) != 450-ClosedCap {
			b.Fatalf("warmup view topics=%d deferred=%d", len(warm.Topics), len(warm.DeferredTopics))
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			iter := i
			if err := db.Update(func(s *State) error {
				beforeEntry := s.EntrySeq
				out, problems := Apply(s, cmd, Env{Now: now})
				if len(problems) > 0 || out.Accepted == 0 {
					return fmt.Errorf("apply failed: accepted=%d problems=%v", out.Accepted, problems)
				}
				benchStampAppended(s, beforeEntry, iter, now)
				return nil
			}); err != nil {
				b.Fatal(err)
			}
			p, _, held := db.DisplayProjection()
			in.Held = held
			v := BuildProjectedView(p, in)
			if len(v.Topics) != 50+ClosedCap {
				b.Fatalf("view topics = %d, want %d", len(v.Topics), 50+ClosedCap)
			}
		}
	})

	b.Run("update_and_display_topics", func(b *testing.B) {
		st := benchBoard500()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		targets := []string{"topic-000", "topic-001"}
		in := ViewInput{ReplyID: "lead-1", Tickets: resolver, LazyHistory: true, Location: time.UTC}
		p, _, held, err := db.DisplayTopics(targets)
		if err != nil {
			b.Fatal(err)
		}
		in.Held = held
		warm := BuildProjectedView(p, in)
		if len(p.topics) != 2 || len(warm.Topics) < 2 {
			b.Fatalf("warmup display topics = %d, view = %d", len(p.topics), len(warm.Topics))
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			iter := i
			if err := db.Update(func(s *State) error {
				beforeEntry := s.EntrySeq
				out, problems := Apply(s, cmd, Env{Now: now})
				if len(problems) > 0 || out.Accepted == 0 {
					return fmt.Errorf("apply failed: accepted=%d problems=%v", out.Accepted, problems)
				}
				benchStampAppended(s, beforeEntry, iter, now)
				return nil
			}); err != nil {
				b.Fatal(err)
			}
			p, _, held, err := db.DisplayTopics(targets)
			if err != nil {
				b.Fatal(err)
			}
			in.Held = held
			v := BuildProjectedView(p, in)
			if len(p.topics) != 2 || len(v.Topics) < 2 {
				b.Fatalf("display topics = %d, view = %d", len(p.topics), len(v.Topics))
			}
		}
	})
}

func BenchmarkBoardDB500BuildView(b *testing.B) {
	resolver := bench500Resolver()

	b.Run("projected_warm_500", func(b *testing.B) {
		st := benchBoard500()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		in := ViewInput{ReplyID: "lead-1", Tickets: resolver, LazyHistory: true, Location: time.UTC}
		p, _, held := db.DisplayProjection()
		in.Held = held
		warm := BuildProjectedView(p, in)
		if len(warm.Topics) != 50+ClosedCap || len(warm.DeferredTopics) != 450-ClosedCap {
			b.Fatalf("warmup view topics=%d deferred=%d", len(warm.Topics), len(warm.DeferredTopics))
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
	})

	b.Run("projected_warm_100_open", func(b *testing.B) {
		st := benchBoard100Open()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		in := ViewInput{ReplyID: "lead-1", Tickets: resolver, LazyHistory: true, Location: time.UTC}
		p, _, held := db.DisplayProjection()
		in.Held = held
		warm := BuildProjectedView(p, in)
		if len(warm.Topics) != 100 || len(warm.DeferredTopics) != 0 {
			b.Fatalf("warmup view topics=%d deferred=%d", len(warm.Topics), len(warm.DeferredTopics))
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			p, _, held := db.DisplayProjection()
			in.Held = held
			v := BuildProjectedView(p, in)
			if len(v.Topics) != 100 {
				b.Fatalf("view topics = %d, want 100", len(v.Topics))
			}
		}
	})

	b.Run("display_topics_warm", func(b *testing.B) {
		st := benchBoard500()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		targets := []string{"topic-000", "topic-001", "topic-002"}
		in := ViewInput{ReplyID: "lead-1", Tickets: resolver, LazyHistory: true, Location: time.UTC}
		p, _, held, err := db.DisplayTopics(targets)
		if err != nil {
			b.Fatal(err)
		}
		in.Held = held
		warm := BuildProjectedView(p, in)
		if len(p.topics) != 3 || len(warm.Topics) < 3 {
			b.Fatalf("warmup display topics = %d, view = %d", len(p.topics), len(warm.Topics))
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			p, _, held, err := db.DisplayTopics(targets)
			if err != nil {
				b.Fatal(err)
			}
			in.Held = held
			v := BuildProjectedView(p, in)
			if len(p.topics) != 3 || len(v.Topics) < 3 {
				b.Fatalf("display topics = %d, view = %d", len(p.topics), len(v.Topics))
			}
		}
	})
}

func BenchmarkBoardDB500TopicAppend(b *testing.B) {
	now := bench500BaseTime.Add(10 * time.Minute)

	b.Run("add_topic", func(b *testing.B) {
		st := benchBoard500()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		db.DisplayProjection()

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			iter := i
			cmd := fmt.Sprintf(`<wb:topic name="added-%d"><wb:log>independent new topic</wb:log></wb:topic>`, iter)
			if err := db.Update(func(s *State) error {
				beforeEntry := s.EntrySeq
				out, problems := Apply(s, cmd, Env{Now: now})
				if len(problems) > 0 || out.Accepted == 0 {
					return fmt.Errorf("apply failed: accepted=%d problems=%v", out.Accepted, problems)
				}
				benchStampAppended(s, beforeEntry, iter, now)
				return nil
			}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// benchChurnPanelPair returns a representative prior/current panel version
// pair: mostly-shared markdown blocks with a few modified blocks, so
// diffPanel does real parse + block-pairing work instead of returning nil
// for identical text or trivially disjoint text.
func benchChurnPanelPair(topic string) (string, string) {
	old := "# Panel status\n\n" +
		"Overview for " + topic + ": progress is on track and the next milestone is ready for review.\n\n" +
		"- Milestone alpha shipped\n" +
		"- Milestone beta pending\n" +
		"- Risk review scheduled\n\n" +
		"| Item | State |\n| --- | --- |\n| alpha | done |\n| beta | open |\n\n" +
		"Closing note: the board stays focused on the current milestone.\n"
	cur := "# Panel status\n\n" +
		"Overview for " + topic + ": progress slipped by two days and the next milestone needs re-planning.\n\n" +
		"- Milestone alpha shipped\n" +
		"- Milestone beta in progress\n" +
		"- Risk review scheduled\n\n" +
		"| Item | State |\n| --- | --- |\n| alpha | done |\n| beta | in progress |\n\n" +
		"Closing note: the board shifts focus to unblocking beta.\n\n" +
		"Next update lands after the risk review.\n"
	return old, cur
}

// benchBoard500ChurnFixture returns the 500-topic fixture with a real
// prior/current version pair for the "main" panel of every topic: the
// fixture's mockup entry stays the historical first version, and the two
// following plain log slots become the prior and current non-mockup
// versions that streamViewFacts diffs. Setup-only; nothing here runs in a
// benchmark loop.
func benchBoard500ChurnFixture() *State {
	st := benchBoard500()
	for i := range st.Topics {
		doc := &st.Topics[i]
		old, cur := benchChurnPanelPair(doc.Name)
		panelID := doc.Entries[1].PanelID
		prior := &doc.Entries[4]
		prior.Kind = EntryPanel
		prior.PanelID = panelID
		prior.PanelName = "main"
		prior.Inputs = nil
		prior.Mockup = nil
		prior.Text = old
		current := &doc.Entries[5]
		current.Kind = EntryPanel
		current.PanelID = panelID
		current.PanelName = "main"
		current.Inputs = nil
		current.Mockup = nil
		current.Text = cur
	}
	return st
}

// benchChurnDiffCount counts entries carrying a panel diff across the
// shown topics' stream and older pages.
func benchChurnDiffCount(v View) int {
	n := 0
	countPage := func(p EntryPage) {
		for _, run := range p.Runs {
			if run.Entry.Diff != nil {
				n++
			}
			for _, s := range run.Systems {
				if s.Diff != nil {
					n++
				}
			}
		}
	}
	for _, topic := range v.Topics {
		countPage(topic.Stream)
		for _, p := range topic.Older {
			countPage(p)
		}
	}
	return n
}

// BenchmarkBoard500Churn measures the idle view/revision churn surfaces on
// the 500-topic fixture: projected view builds over diffable panel pairs,
// direct panel diffs, full-board revision hashing, and BoardDB apply +
// notify peeks. All fixture and database setup stays outside the timed
// loops; every sub-benchmark asserts its real result each iteration.
func BenchmarkBoard500Churn(b *testing.B) {
	resolver := bench500Resolver()
	now := bench500BaseTime.Add(10 * time.Minute)

	b.Run("BuildProjectedView", func(b *testing.B) {
		st := benchBoard500ChurnFixture()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		in := ViewInput{ReplyID: "lead-1", Tickets: resolver, LazyHistory: true, Location: time.UTC}
		p, _, held := db.DisplayProjection()
		in.Held = held
		warm := BuildProjectedView(p, in)
		if len(warm.Topics) != 50+ClosedCap || len(warm.DeferredTopics) != 450-ClosedCap {
			b.Fatalf("warmup view topics=%d deferred=%d, want %d/%d", len(warm.Topics), len(warm.DeferredTopics), 50+ClosedCap, 450-ClosedCap)
		}
		if n := benchChurnDiffCount(warm); n != len(warm.Topics) {
			b.Fatalf("warmup diffs=%d, want one per shown topic (%d)", n, len(warm.Topics))
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			p, _, held := db.DisplayProjection()
			in.Held = held
			v := BuildProjectedView(p, in)
			if len(v.Topics) != 50+ClosedCap {
				b.Fatalf("view topics=%d, want %d", len(v.Topics), 50+ClosedCap)
			}
		}
	})

	b.Run("DiffPanel", func(b *testing.B) {
		// Direct calls bypass every projection cache. On the baseline
		// diffPanel has no memoization, so each iteration re-parses both
		// texts and re-pairs their blocks: the uncached microbenchmark.
		old, cur := benchChurnPanelPair("topic-000")
		if d := diffPanel(old, cur); d == nil || d.Added+d.Modified+d.Removed == 0 {
			b.Fatalf("warmup diffPanel = %+v, want non-empty diff", d)
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if d := diffPanel(old, cur); d == nil {
				b.Fatal("diffPanel returned nil")
			}
		}
	})

	b.Run("BoardRevision", func(b *testing.B) {
		st := benchBoard500()

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if rev := st.boardRevision(); len(rev) != 64 {
				b.Fatalf("boardRevision = %q (len %d), want 64-char hex digest", rev, len(rev))
			}
		}
	})

	b.Run("ApplyPeekNotify", func(b *testing.B) {
		st := benchBoard500()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		db.DisplayProjection()
		cmd := `<wb:topic name="topic-000"><wb:log>churn benchmark update</wb:log></wb:topic>`
		apply := func(iter int) error {
			return db.Update(func(s *State) error {
				beforeEntry := s.EntrySeq
				out, problems := Apply(s, cmd, Env{Now: now})
				if len(problems) > 0 || out.Accepted == 0 {
					return fmt.Errorf("apply failed: accepted=%d problems=%v", out.Accepted, problems)
				}
				benchStampAppended(s, beforeEntry, iter, now)
				return nil
			})
		}
		peek := func() (time.Time, bool, error) {
			return db.PeekNotify("lead-1", now, resolver)
		}
		if err := apply(0); err != nil {
			b.Fatal(err)
		}
		if n, d, err := peek(); err != nil || d || !now.Before(n) {
			b.Fatalf("warmup PeekNotify = (%v, %v, %v), want future non-due deadline", n, d, err)
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := apply(i + 1); err != nil {
				b.Fatal(err)
			}
			n, d, err := peek()
			if err != nil || d || !now.Before(n) {
				b.Fatalf("PeekNotify = (%v, %v, %v), want future non-due deadline", n, d, err)
			}
		}
	})
}
