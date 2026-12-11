package wswhiteboard

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestBoardJSONMutationWorkIgnoresUntouchedTopics(t *testing.T) {
	work := func(untouched int) map[string]int {
		st := &State{}
		for i := 0; i <= untouched; i++ {
			mustApply(t, st, fmt.Sprintf("<wb:topic name=\"t%d\"><wb:log>retained %s</wb:log></wb:topic>", i, strings.Repeat("body ", 100)))
		}
		type memo struct {
			rev  string
			unit TopicProjectionUnit
		}
		cache := map[string]memo{}
		counts := map[string]int{}
		reuse := BoardJSONReuse{Topic: func(name, rev string, build func() (TopicProjectionUnit, error)) (TopicProjectionUnit, error) {
			if old, ok := cache[name]; ok && old.rev == rev {
				return old.unit, nil
			}
			unit, err := build()
			cache[name] = memo{rev, unit}
			return unit, err
		}}
		build := func() *BoardProjection {
			v := BuildView(st, ViewInput{ReplyID: "fixture", LazyHistory: true, Observe: func(stage string) { counts[stage]++ }})
			_, b, err := ProjectBoard(v, reuse)
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		prev := build()
		clear(counts)
		mustApply(t, st, "<wb:topic name=\"t0\"><wb:log>appended</wb:log></wb:topic>")
		next := build()
		delta, changed := next.DeltaFrom(prev)
		if !changed || len(delta.TopicUpserts) != 1 {
			t.Fatalf("unexpected delta: %+v", delta)
		}
		if counts["project/topic-digest"] != 1 {
			t.Fatalf("topic digest work: %v", counts)
		}
		if len(next.units) != untouched+1 {
			t.Fatal("unbounded/missing topic index")
		}
		return counts
	}
	small, large := work(5), work(50)
	for _, stage := range []string{"project/topic-digest", "project/fragment-copy", "render/node"} {
		if small[stage] == 0 || large[stage] > small[stage]+1 {
			t.Fatalf("%s grows with untouched topics: 5=%d 50=%d", stage, small[stage], large[stage])
		}
		t.Logf("%s: 5=%d 50=%d", stage, small[stage], large[stage])
	}
}

func TestBoardJSONShellCopyDoesNotMutateSharedUnits(t *testing.T) {
	st := sampleState()
	cache := map[string]TopicProjectionUnit{}
	reuse := BoardJSONReuse{Topic: func(name, rev string, build func() (TopicProjectionUnit, error)) (TopicProjectionUnit, error) {
		if u, ok := cache[name]; ok {
			return u, nil
		}
		u, err := build()
		cache[name] = u
		return u, err
	}}
	v := BuildView(st, ViewInput{ReplyID: "fixture", LazyHistory: true})
	_, first, err := ProjectBoard(v, reuse)
	if err != nil {
		t.Fatal(err)
	}
	before := first.Snapshot()
	shell, ok := first.Fragment(first.Shell.Ref)
	if !ok {
		t.Fatal("missing shell")
	}
	extended := first.WithShellHTML(shell.HTML + "<template data-history-images=\"new\"></template>")
	_, second, err := ProjectBoard(v, reuse)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, first.Snapshot()) || !reflect.DeepEqual(before, second.Snapshot()) {
		t.Fatal("shell extension leaked into original projection or cached topic")
	}
	if extended.Rev == first.Rev || extended.Shell.Ref == first.Shell.Ref || extended.AssembleBoardHTML() == first.AssembleBoardHTML() {
		t.Fatal("new projection did not retain its own shell")
	}
	flat := second.Fragments()
	clear(flat)
	if !reflect.DeepEqual(before, second.Snapshot()) {
		t.Fatal("flattened dictionary aliases shared fragments")
	}
}

type nodePieceWriter struct{ pieces []string }

func (w *nodePieceWriter) Write(raw []byte) (int, error) {
	w.pieces = append(w.pieces, string(raw))
	return len(raw), nil
}
func (w *nodePieceWriter) WriteString(raw string) (int, error) {
	w.pieces = append(w.pieces, raw)
	return len(raw), nil
}

func TestBoardJSONLegacyHashStreamsRichPieces(t *testing.T) {
	for _, size := range []int{1024, 1024 * 1024} {
		body := strings.Repeat("x", size)
		topic := TopicProjection{Root: "root", Nodes: map[string]NodeProjection{
			"root": {Ref: "root", Children: []string{"leaf"}},
			"leaf": {Ref: "leaf", Slots: []string{"body"}},
		}}
		dict := map[string]RenderedFragment{
			"root": {HTML: "<section>" + BoardJSONChildren + "</section>"},
			"leaf": {HTML: "<div>" + BoardJSONSlotOpen + "body" + BoardJSONSlotClose + "</div>"},
			"body": {HTML: body},
		}
		var writer nodePieceWriter
		writeNodeHTML(&writer, topic, dict, topic.Root)
		want := assembleNode(topic, dict, topic.Root)
		if got := strings.Join(writer.pieces, ""); got != want {
			t.Fatal("streaming bytes differ")
		}
		foundBody := false
		for _, piece := range writer.pieces {
			if piece == body {
				foundBody = true
			}
		}
		if !foundBody || len(writer.pieces) > 7 {
			t.Fatalf("rich body was materialized into a composite: %d pieces", len(writer.pieces))
		}
	}
}
