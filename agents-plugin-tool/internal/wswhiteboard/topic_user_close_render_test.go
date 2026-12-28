package wswhiteboard

import (
	"html/template"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
	xhtml "golang.org/x/net/html"
)

func TestTopicUserCloseHeaderAndAskCount(t *testing.T) {
	view := View{Layout: LayoutFull, Topics: []TopicView{{
		Name: "open", Label: "Open",
		Policy: []ItemView{{Held: true}, {}},
		Checks: []ItemView{{Status: StatusOpen}, {Status: StatusAssumed}},
		Acks:   []ItemView{{}},
	}}}
	out := render(t, view)
	wantAll(t, out, `class="btn mini wb-topic-close" data-open-ask-count="3"`, `aria-haspopup="dialog" aria-expanded="false"`)
	note := strings.Index(out, `class="btn mini tnote-toggle"`)
	close := strings.Index(out, `class="btn mini wb-topic-close"`)
	barEnd := strings.Index(out[close:], "</button></span></div>")
	if note < 0 || close <= note || barEnd < 0 {
		t.Fatal("direct close must be the last topic-bar control after the note")
	}
	wantNone(t, out, "t-close-request", "wb-topic-audit", "t-raise", "t-fold")
	wantAll(t, out, `class="topic-state wb-topic-fold" aria-expanded="true"`)

	view.Topics[0].Closed = true
	wantNone(t, render(t, view), `class="btn mini wb-topic-close"`)
	view.Topics[0].Closed = false
	view.Topics[0].Policy, view.Topics[0].Checks = nil, nil
	wantAll(t, render(t, view), `class="btn mini wb-topic-close" data-open-ask-count="0"`)
}

func TestTopicUserCloseLocalizedAssets(t *testing.T) {
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, string(assets.FormScript), `d._wbTopicClose`, `"/board/close"`)
	for _, lang := range wsi18n.Languages() {
		t.Run(lang.Code, func(t *testing.T) {
			view := View{Layout: LayoutFull, Lang: lang.Code, Topics: []TopicView{{Name: "open", Label: "Open"}}}
			out := render(t, view)
			label := template.HTMLEscapeString(wsi18n.T(lang.Code, "js.wb.topic.close.label"))
			wantAll(t, out, `title="`+label+`" aria-label="`+label+`"`)
			script, _, ok := FrameAsset(a.frameI18nFiles[lang.Code].name)
			if !ok {
				t.Fatal("localized frame dictionary unavailable")
			}
			for _, key := range []string{"js.wb.topic.close.label", "js.wb.topic.close.question", "js.wb.topic.close.message", "js.wb.topic.close.asks", "js.wb.topic.close.cancel", "js.wb.topic.close.confirm", "js.wb.topic.close.error"} {
				if !strings.Contains(string(script), key) || wsi18n.Table(lang.Code)[key] == "" {
					t.Errorf("localized frame/table lacks %s", key)
				}
			}
		})
	}
	if got := wsi18n.T("ko", "js.wb.topic.close.message"); got != "이 토픽을 닫을까요? 에이전트에게는 다음 턴에 전달됩니다" {
		t.Fatalf("Korean close copy = %q", got)
	}
	if got := wsi18n.T("en", "js.wb.topic.close.message"); got != "Close this topic? The agent will be notified on the next turn." {
		t.Fatalf("English close copy = %q", got)
	}
}

func TestTopicRubberStampHeader(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		openAsk, committed, closed bool
	}{
		{"open", true, false, false},
		{"zero", false, false, false},
		{"committed", true, true, false},
		{"committedZero", false, true, false},
		{"closed", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			topic := TopicView{Name: "topic", Label: "Design & code", RubberStamp: tc.committed, Closed: tc.closed}
			if tc.openAsk {
				topic.Policy = []ItemView{{}}
			}
			out := render(t, View{Layout: LayoutFull, Lang: "ko", Topics: []TopicView{topic}})
			doc, err := xhtml.Parse(strings.NewReader(out))
			if err != nil {
				t.Fatal(err)
			}
			buttons := askViewByClass(doc, "wb-topic-rubber-stamp")
			pills := askViewByClass(doc, "wb-stamp-active")
			if tc.closed {
				if len(buttons)+len(pills) != 0 {
					t.Fatal("closed topic exposed a stamp")
				}
				return
			}
			if len(buttons) != 1 || len(pills) != 1 {
				t.Fatalf("got %d buttons, %d pills", len(buttons), len(pills))
			}
			b, pill := buttons[0], pills[0]
			has := func(n *xhtml.Node, attr string) bool {
				return slices.ContainsFunc(n.Attr, func(a xhtml.Attribute) bool { return a.Key == attr })
			}
			if b.Data != "button" || elementAttr(b, "type") != "button" || !has(b, "hidden") || has(b, "disabled") || has(b, "data-stamp-pending") {
				t.Fatalf("expected a hidden, enabled native button without a pending action: %v", b.Attr)
			}
			if !askViewClass(b.Parent, "wb-tbar-actions") || b.PrevSibling == nil || !askViewClass(b.PrevSibling, "tnote-toggle") ||
				b.NextSibling == nil || !askViewClass(b.NextSibling, "wb-topic-hold") {
				t.Fatal("stamp must sit between note and hold")
			}
			state, title := "off", wsi18n.T("ko", "js.wb.stamp.enable")
			if tc.committed {
				state, title = "on", wsi18n.T("ko", "js.wb.stamp.disable")
			}
			if elementAttr(b, "data-stamp-committed") != state || elementAttr(b, "aria-pressed") != strconv.FormatBool(tc.committed) ||
				elementAttr(b, "title") != title || elementAttr(b, "aria-label") != title {
				t.Fatalf("wrong stamp state or label: %v", b.Attr)
			}
			if has(pill, "hidden") == tc.committed || askViewText(pill) != wsi18n.T("ko", "js.wb.stamp.active") {
				t.Fatalf("wrong committed indicator: %v", pill.Attr)
			}
		})
	}
}

func TestTopicHoldHeaderStates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		items  []ItemView
		state  string
		closed bool
	}{
		{"empty", nil, `aria-pressed="false" disabled`, false},
		{"open", []ItemView{{}}, `data-hold-action="hold"`, false},
		{"held", []ItemView{{Held: true}}, `data-hold-action="resume"`, false},
		{"mixed", []ItemView{{Held: true}, {}}, `aria-pressed="false"`, false},
		{"closed", []ItemView{{Held: true}}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := render(t, View{Layout: LayoutFull, Lang: "en", Topics: []TopicView{{Name: "topic", Label: "Topic", Policy: tc.items, Closed: tc.closed}}})
			if tc.closed {
				wantNone(t, out, `wb-topic-hold`)
			} else {
				wantAll(t, out, `class="btn wb-topic-hold`, tc.state, `class="wb-hold-pause"`, `href="#i-pause"`, `class="wb-hold-play"`, `href="#i-play"`)
				start := strings.Index(out, `class="btn wb-topic-hold`)
				button := out[start : start+strings.Index(out[start:], "</button>")]
				wantNone(t, button, " hidden", ">Hold<", ">Resume<")
				if tc.name == "held" {
					wantAll(t, button, "wb-hold-held", `aria-pressed="true"`)
				}
				if tc.name == "empty" {
					wantAll(t, button, "wb-hold-empty", `data-hold-action="empty"`)
				}
			}
		})
	}
}
