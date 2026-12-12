package wswhiteboard

import (
	"strings"
	"testing"
)

func TestTopicReplyBarOpenVsClosed(t *testing.T) {
	st := &State{}
	mustApply(t, st,
		`<wb:topic name="alpha" label="Alpha Topic"><wb:log>Open work</wb:log></wb:topic>`+
			`<wb:topic name="beta" label="Beta Topic"><wb:log>Finished work</wb:log><wb:close/></wb:topic>`,
	)
	view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})
	out := render(t, view)

	alphaIdx := strings.Index(out, `data-topic="alpha"`)
	betaIdx := strings.Index(out, `data-topic="beta"`)
	if alphaIdx < 0 || betaIdx < 0 {
		t.Fatalf("expected both alpha and beta topics in rendered board")
	}
	alphaEnd := strings.Index(out[alphaIdx:], `</section>`)
	betaEnd := strings.Index(out[betaIdx:], `</section>`)
	alphaHTML := out[alphaIdx : alphaIdx+alphaEnd]
	betaHTML := out[betaIdx : betaIdx+betaEnd]

	wantAll(t, alphaHTML,
		`class="wb-treply"`,
		`data-treply-topic="alpha"`,
		`data-treply-label="Alpha Topic"`,
		`class="wb-treply-trigger"`,
		`class="wb-treply-mention"`,
		`data-wb-mention-topic="alpha"`,
		`data-wb-mention-label="Alpha Topic"`,
	)
	wantNone(t, alphaHTML, `<textarea`)

	// Closed topics do not render the bottom bar, while retaining top .tnote-toggle.
	wantNone(t, betaHTML, `class="wb-treply"`, `class="wb-treply-trigger"`, `class="wb-treply-mention"`)
	wantAll(t, betaHTML, `class="btn mini tnote-toggle"`, `data-bpc-key="topic:beta"`)
}

func TestTopicReplyBarBoardJSONProjectionAndStability(t *testing.T) {
	st := &State{}
	mustApply(t, st,
		`<wb:topic name="alpha" label="Alpha Topic"><wb:log>First line</wb:log></wb:topic>`+
			`<wb:topic name="beta" label="Beta Topic"><wb:log>Done line</wb:log><wb:close/></wb:topic>`,
	)
	v1 := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})
	b1 := assertBoardParity(t, v1, BoardJSONReuse{})

	alpha1, ok := b1.Topics["alpha"]
	if !ok {
		t.Fatalf("missing alpha topic projection")
	}
	treply1, ok := alpha1.Nodes["treply"]
	if !ok {
		t.Fatalf("expected open topic alpha to emit treply node")
	}
	if treply1.Kind != NodeStatic || treply1.Match != ".wb-treply" {
		t.Fatalf("unexpected treply node identity: %+v", treply1)
	}
	beta1, ok := b1.Topics["beta"]
	if !ok {
		t.Fatalf("missing beta topic projection")
	}
	if _, hasTreply := beta1.Nodes["treply"]; hasTreply {
		t.Fatalf("closed topic beta must not emit treply node")
	}

	// Appending new logs/asks must not change treply's content hash.
	mustApply(t, st, `<wb:topic name="alpha"><wb:log>Second line</wb:log></wb:topic>`)
	v2 := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})
	b2 := assertBoardParity(t, v2, BoardJSONReuse{})
	treply2, ok := b2.Topics["alpha"].Nodes["treply"]
	if !ok {
		t.Fatalf("missing treply after log append")
	}
	if treply2.Ref != treply1.Ref {
		t.Fatalf("treply ref changed across routine log append: %q -> %q", treply1.Ref, treply2.Ref)
	}
}
