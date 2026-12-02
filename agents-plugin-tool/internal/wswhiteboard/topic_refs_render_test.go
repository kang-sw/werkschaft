package wswhiteboard

import (
	"fmt"
	"strings"
	"testing"
)

func TestTopicReferencesCompactPopover(t *testing.T) {
	for _, count := range []int{0, 1, 3} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			st := &State{}
			mustApply(t, st, `<wb:topic name="source"><wb:log>Source</wb:log></wb:topic>`)
			for i := 0; i < count; i++ {
				mustApply(t, st, fmt.Sprintf(`<wb:topic name="source"><wb:relate topic="target-%d" role="context"/></wb:topic>`, i))
			}
			view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})
			// Full page and SSE regions share the topic template.
			regions, _, err := RenderRegionsWithTopics(view, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, html := range []string{render(t, view), string(regions.Board)} {
				has := strings.Contains(html, `class="dw wb-topic-refs"`)
				if has != (count > 0) {
					t.Fatalf("count %d: compact control presence = %v", count, has)
				}
				if strings.Contains(html, `<a class="chip"`) {
					t.Fatal("raw related-topic chip remains")
				}
				if count == 0 {
					continue
				}
				start := strings.Index(html, `class="dw wb-topic-refs"`)
				button := html[start : start+strings.Index(html[start:], "</button>")]
				if strings.Contains(button, `class="bd r"`) != (count >= 2) {
					t.Fatal("incorrect badge threshold")
				}
				if !strings.Contains(button, fmt.Sprintf("Related topics: %d", count)) {
					t.Fatal("missing accessible count summary")
				}
				for i := 0; i < count; i++ {
					want := fmt.Sprintf(`<a class="row link" href="#%s"><span class="nm">target-%d</span><span class="st wb-topic-ref-role">context</span></a>`, topicAnchor(fmt.Sprintf("target-%d", i)), i)
					if !strings.Contains(html, want) {
						t.Fatalf("missing reference row: %s", want)
					}
				}
			}
		})
	}
}
