package wswhiteboard

import (
	"fmt"
	"testing"
)

func TestClosedWindowProjectionDifferential(t *testing.T) {
	s := historyContextFixture()
	s.ClosedTopics = nil
	for _, doc := range s.Topics {
		s.ClosedTopics = append(s.ClosedTopics, doc.Name)
	}
	// Open items keep their topics on the live board, even when marked closed.
	dir := createDisplayDB(t, s)
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	for _, window := range []ClosedWindow{{0, 1}, {1, 2}, {100, 3}, {0, 0}} {
		t.Run(fmt.Sprint(window), func(t *testing.T) {
			p, _, _, err := b.ClosedTopicsProjection(window.From, window.N)
			if err != nil {
				t.Fatal(err)
			}
			in := historyInput()
			in.Closed = &window
			oracle := BuildView(&s, in)
			built := 0
			in.Observe = func(stage string) {
				if stage == "build-topic-view" {
					built++
				}
			}
			view := BuildProjectedView(p, in)
			want, err := RenderClosedTopics(oracle)
			if err != nil {
				t.Fatal(err)
			}
			got, err := RenderClosedTopics(view)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("closed HTML differs: want %s\ngot %s", want, got)
			}
			if built != len(p.topics) {
				t.Fatalf("built %d views for %d selected topics", built, len(p.topics))
			}
			if b.full {
				t.Fatal("loaded full board")
			}
		})
	}
}
