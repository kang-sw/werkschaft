package wsdashboard

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestSplitReplyLiveReplayAndCopy(t *testing.T) {
	const reply = "**first**\n<ws:split/>\n**second**"
	const first = "<strong>first</strong>"
	const second = "<strong>second</strong>"
	live := leadMarkdownView(t, nil, reply)
	for _, part := range []string{`data-live-seg="0"`, `class="msg fromlead streaming is-cont" data-live-seg="1"`, first, second} {
		if !strings.Contains(live, part) {
			t.Fatalf("live reply lacks %q: %s", part, live)
		}
	}
	if strings.Count(live, `class="caret"`) != 1 || strings.Index(live, `class="caret"`) < strings.Index(live, second) {
		t.Fatalf("last live bubble should own the caret: %s", live)
	}
	partial := leadMarkdownView(t, nil, "**first**\n<ws:spl")
	if strings.Contains(partial, "ws:spl") || strings.Count(partial, "data-live-seg=") != 1 {
		t.Fatalf("partial tag reached the live bubble: %s", partial)
	}

	f := startPageFixture(t)
	dir := wslive.RingDir(SessionDir(f.dir, "livesession"))
	if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingReply, Text: reply, Truncated: true}}); err != nil {
		t.Fatal(err)
	}
	names, err := wslive.RingNames(dir)
	if err != nil || len(names) == 0 {
		t.Fatalf("ring names = %v, %v", names, err)
	}
	key := names[len(names)-1]
	stored, ok := wslive.ReadRingEntry(dir, key)
	if !ok || stored.Text != reply {
		t.Fatalf("stored reply = %+v, found %v", stored, ok)
	}
	base := f.base + "/s/livesession"
	ans := getEntryText(t, base+"/entry?key="+key)
	if !slices.Equal(ans.Blocks, []string{"**first**", "**second**"}) || !ans.Truncated {
		t.Fatalf("Copy = %+v", ans)
	}
	batch := `<div class="reply-batch" data-entry="` + key + `"`
	for _, query := range []string{"?frame=1", "?frame=1&compact=1"} {
		code, page := get(t, base+query)
		if code != http.StatusOK {
			t.Fatalf("session%s status = %d", query, code)
		}
		begin := strings.Index(page, batch)
		if begin < 0 {
			t.Fatalf("session%s missing %s", query, batch)
		}
		tail := page[begin:]
		for _, part := range []string{first + "</div>", `class="msg fromlead is-cont"`, second + " …</div>"} {
			if !strings.Contains(tail, part) {
				t.Errorf("replay%s lacks %q", query, part)
			}
		}
		if strings.Count(page, `data-entry="`+key+`"`) != 1 {
			t.Errorf("replay%s duplicated the reply key %q", query, key)
		}
	}
}
