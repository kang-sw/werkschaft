package wswhiteboard

import (
	"testing"
	"time"
)

func BenchmarkBoardDB500ApplyCoW(b *testing.B) {
	now := bench500BaseTime.Add(10 * time.Minute)
	resolver := bench500Resolver()
	cmd := `<wb:topic name="topic-000"><wb:log>single topic benchmark update</wb:log></wb:topic>`

	stamp := func(iter int) func(ApplyInputContext, []Entry) error {
		inputs := benchStampInputJSON(iter, now)
		return func(ctx ApplyInputContext, fresh []Entry) error {
			for k := range fresh {
				fresh[k].Seq = ctx.Seq
			}
			if len(fresh) > 0 {
				fresh[0].Inputs = inputs
			}
			return nil
		}
	}

	b.Run("apply_stamped", func(b *testing.B) {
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
			out, problems, committed, err := db.Apply(cmd, Env{Now: now}, stamp(i))
			if err != nil || !committed || len(problems) > 0 || out.Accepted == 0 {
				b.Fatalf("Apply = (accepted=%d problems=%v committed=%v err=%v)", out.Accepted, problems, committed, err)
			}
		}
	})

	b.Run("apply_and_projected_view", func(b *testing.B) {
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
			out, problems, committed, err := db.Apply(cmd, Env{Now: now}, stamp(i))
			if err != nil || !committed || len(problems) > 0 || out.Accepted == 0 {
				b.Fatalf("Apply = (accepted=%d problems=%v committed=%v err=%v)", out.Accepted, problems, committed, err)
			}
			p, _, held := db.DisplayProjection()
			in.Held = held
			v := BuildProjectedView(p, in)
			if len(v.Topics) != 50+ClosedCap {
				b.Fatalf("view topics = %d, want %d", len(v.Topics), 50+ClosedCap)
			}
		}
	})

	b.Run("apply_and_display_topics", func(b *testing.B) {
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
			out, problems, committed, err := db.Apply(cmd, Env{Now: now}, stamp(i))
			if err != nil || !committed || len(problems) > 0 || out.Accepted == 0 {
				b.Fatalf("Apply = (accepted=%d problems=%v committed=%v err=%v)", out.Accepted, problems, committed, err)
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

func BenchmarkBoardDB500HelperClone(b *testing.B) {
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
