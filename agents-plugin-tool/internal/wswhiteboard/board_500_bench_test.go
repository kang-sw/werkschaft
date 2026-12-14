package wswhiteboard

import (
	"encoding/json"
	"fmt"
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

// benchBoard500 builds a deterministic 500-topic board with ~18 entries per
// topic, ~250 items across topics (open policy/check/ack and settled), and
// open implementing + waiting topics for PeekNotify benchmarks.
func benchBoard500() *State {
	const (
		numTopics        = 500
		entriesPerTopic  = 18
		numItems         = 250
	)
	baseAt := bench500BaseTime.Format(time.RFC3339)

	// Derive canonical topic_state and waiting_on payloads via Apply on a tiny
	// scratch board so machine records stay aligned with topic_state/waiting_on.
	scratch := &State{}
	_, _ = Apply(scratch, `<wb:topic name="impl"><wb:log>implementing</wb:log><wb:state value="implementing" owner="worker-1" eta_minutes="60"/></wb:topic>`, Env{Now: bench500BaseTime})
	_, _ = Apply(scratch, `<wb:topic name="wait"><wb:log>waiting</wb:log><wb:state value="waiting" on="ticket:261214-feat-dep"/></wb:topic>`, Env{Now: bench500BaseTime})
	implStateJSON := scratch.Topics[0].Entries[1].TopicState
	waitStateJSON := scratch.Topics[1].Entries[1].TopicState
	waitOnJSON := scratch.Topics[1].Entries[1].WaitingOn

	st := &State{
		Counter:      numItems,
		EntrySeq:     numTopics * entriesPerTopic,
		PanelCounter: numTopics * 2,
		Seq:          1200,
		SettleSeq:    300,
		AnswerSeq:    1100,
		CloseResults: map[string]string{},
		Labels:       map[string]string{},
		LoadedAt:     baseAt,
		Topics:       make([]TopicDoc, 0, numTopics),
	}

	classes := []string{ClassPolicy, ClassCheck, ClassTechnical, ClassAnnounced}
	for i := 0; i < numItems; i++ {
		topic := fmt.Sprintf("topic-%03d", (i*2)%numTopics)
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
			ChangedAt:      baseAt,
		}
		if cls == ClassPolicy {
			item.Options = []string{"option a", "option b", "option c"}
		}
		if i%4 == 3 {
			item.Status = StatusAnswered
			item.Answer = "a"
			item.AnswerQuote = "proceed with a"
			item.Settled = i + 1
		}
		st.Items = append(st.Items, item)
	}

	body := strings.Repeat("Topic overview paragraph describing active work and context.\n\n", 8)
	panelHTML := strings.Repeat("<p>Panel content line for 500-topic benchmark.</p>", 12)
	logText := strings.Repeat("Progress update log line. ", 4)
	digest := strings.Repeat("d", 64)
	sha := strings.Repeat("a", 64)

	seq := 0
	for i := 0; i < numTopics; i++ {
		name := fmt.Sprintf("topic-%03d", i)
		doc := TopicDoc{
			Name:          name,
			Body:          body,
			Changed:       i + 1,
			ChangedAt:     baseAt,
			Marks:         []BlockMark{{Block: 1, Kind: MarkMod}, {Block: 3, Kind: MarkNew}},
			BodyTimeProof: &BodyTimeProof{Version: 1, At: baseAt, Changed: i + 1, Digest: digest},
			Tickets:       []string{"261214-feat-alpha", "261214-bug-beta"},
			Entries:       make([]Entry, 0, entriesPerTopic),
		}
		for j := 0; j < entriesPerTopic; j++ {
			seq++
			e := Entry{
				ID:   fmt.Sprintf("e%d", seq),
				Kind: EntryAgent,
				Text: logText,
				At:   baseAt,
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
					e.TopicState = implStateJSON
				case i >= 4 && i <= 5:
					e.TopicState = waitStateJSON
					e.WaitingOn = waitOnJSON
				default:
					e.TopicState = json.RawMessage(`{"v":1,"op":"state","run":{"phase":"working","note":"active"}}`)
				}
			case 3:
				e.Kind = EntrySystem
				e.Text = "Lead notice sent"
				e.BoardNotice = json.RawMessage(`{"v":1,"reply_id":"lead-other","reasons":["stale"]}`)
				e.Inputs = json.RawMessage(`["i1","i2"]`)
			case 4:
				e.Inputs = json.RawMessage(`["i3"]`)
			}
			doc.Entries = append(doc.Entries, e)
		}
		st.Topics = append(st.Topics, doc)
		st.Labels[name] = "Label " + name
	}
	return st
}

func benchBoard500Dirs(st *State) map[string]string {
	dirs := make(map[string]string, len(st.Topics))
	for i, doc := range st.Topics {
		dirs[doc.Name] = fmt.Sprintf("t%d", i+1)
	}
	return dirs
}

func BenchmarkBoardDB500Clone(b *testing.B) {
	st := benchBoard500()
	b.Run("full_clone", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			got := st.clone()
			if got == nil || len(got.Topics) != 500 {
				b.Fatalf("unexpected clone topics: %v", got)
			}
		}
	})
	b.Run("cow_clone", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			got := st.cloneCoW()
			if got == nil || len(got.Topics) != 500 {
				b.Fatalf("unexpected cow clone topics: %v", got)
			}
		}
	})
}

func BenchmarkBoardDB500PeekNotify(b *testing.B) {
	now := bench500BaseTime.Add(10 * time.Minute)
	resolver := bench500Resolver()

	b.Run("cached_board_db", func(b *testing.B) {
		st := benchBoard500()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		// Warm stateEvents and planNotice caches on unchanged generation.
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

	b.Run("uncached_state", func(b *testing.B) {
		st := benchBoard500()
		dirs := benchBoard500Dirs(st)

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			p := st.planNotice("lead-1", dirs, now)
			if p.message != "" || !now.Before(p.next) {
				b.Fatalf("planNotice = (%+v)", p)
			}
			if u := st.planUnblocked("lead-1", dirs, resolver); len(u) != 0 {
				b.Fatalf("planUnblocked = %d, want 0", len(u))
			}
		}
	})
}

func BenchmarkBoardDB500SingleTopicUpdate(b *testing.B) {
	now := bench500BaseTime.Add(10 * time.Minute)
	resolver := bench500Resolver()
	cmd := `<wb:topic name="topic-000"><wb:log>single topic benchmark update</wb:log></wb:topic>`

	b.Run("update_only", func(b *testing.B) {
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
			if err := db.Update(func(s *State) error {
				out, problems := Apply(s, cmd, Env{Now: now})
				if len(problems) > 0 || out.Accepted == 0 {
					return fmt.Errorf("apply failed: accepted=%d problems=%v", out.Accepted, problems)
				}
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

		in := ViewInput{ReplyID: "lead-1", Tickets: resolver, Location: time.UTC}
		p, _, held := db.DisplayProjection()
		in.Held = held
		warm := BuildProjectedView(p, in)
		if len(warm.Topics) != 500 {
			b.Fatalf("warmup view topics = %d, want 500", len(warm.Topics))
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := db.Update(func(s *State) error {
				out, problems := Apply(s, cmd, Env{Now: now})
				if len(problems) > 0 || out.Accepted == 0 {
					return fmt.Errorf("apply failed: accepted=%d problems=%v", out.Accepted, problems)
				}
				return nil
			}); err != nil {
				b.Fatal(err)
			}
			p, _, held := db.DisplayProjection()
			in.Held = held
			v := BuildProjectedView(p, in)
			if len(v.Topics) != 500 {
				b.Fatalf("view topics = %d, want 500", len(v.Topics))
			}
		}
	})
}

func BenchmarkBoardDB500BuildView(b *testing.B) {
	resolver := bench500Resolver()

	b.Run("projected_cached", func(b *testing.B) {
		st := benchBoard500()
		dir := b.TempDir()
		db, err := CreateBoardDB(dir, st, BoardDBOptions{})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })

		in := ViewInput{ReplyID: "lead-1", Tickets: resolver, Location: time.UTC}
		p, _, held := db.DisplayProjection()
		in.Held = held
		warm := BuildProjectedView(p, in)
		if len(warm.Topics) != 500 {
			b.Fatalf("warmup view topics = %d, want 500", len(warm.Topics))
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			p, _, held := db.DisplayProjection()
			in.Held = held
			v := BuildProjectedView(p, in)
			if len(v.Topics) != 500 {
				b.Fatalf("view topics = %d, want 500", len(v.Topics))
			}
		}
	})

	b.Run("full_build_view", func(b *testing.B) {
		st := benchBoard500()
		in := ViewInput{ReplyID: "lead-1", Tickets: resolver, Location: time.UTC}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			v := BuildView(st, in)
			if len(v.Topics) != 500 {
				b.Fatalf("view topics = %d, want 500", len(v.Topics))
			}
		}
	})
}
