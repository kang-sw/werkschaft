package wswhiteboard

import (
	"html/template"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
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
