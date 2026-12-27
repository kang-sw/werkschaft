package wswhiteboard

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// replyPairBrowserIDs names the fixture entries the browser script drives.
type replyPairBrowserIDs struct {
	Notes   string `json:"notes"`
	V1      string `json:"v1"`
	V2      string `json:"v2"`
	Panel   string `json:"panel"`
	R1      string `json:"r1"`
	R2      string `json:"r2"`
	Second  string `json:"second"`
	ToNotes string `json:"toNotes"`
	Ghost   string `json:"ghost"`
	Msg     string `json:"msg"`
}

// replyPairBrowserState is one topic whose early unpaired "notes" panel and
// paired analysis v1 sit in history behind forty log batches, and whose
// latest batch holds the paired analysis v2 (with a diff), a second reply
// chip to v2, a later-turn chip to notes, and a dangling reply whose chip
// stays pending.
func replyPairBrowserState(t *testing.T) (*State, replyPairBrowserIDs) {
	t.Helper()
	st := &State{}
	day := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	steps := []string{
		`<wb:topic name="pair" label="응답 짝 패널"><wb:log>작업 시작</wb:log>` +
			`<wb:panel name="notes" title="작업 노트">` + "### 작업 노트\n\n- notes-body-marker\n" + `</wb:panel></wb:topic>`,
		`<wb:topic name="pair"><wb:panel name="analysis" title="분석 v1">` + "### 분석\n\n- 단계 1: 대기\n- analysis-v1-marker\n" + `</wb:panel>` +
			`<wb:reply panel="analysis" about="왜 패널과 응답을 한 카드로 묶어야 하나요? 질문이 길어도 줄바꿈되어 끝까지 보여야 합니다.">첫 분석 결과를 **패널**로 정리했습니다.</wb:reply></wb:topic>`,
	}
	for i := 1; i <= 40; i++ {
		steps = append(steps, logXML("pair", fmt.Sprintf("진행 로그 %02d", i)))
	}
	steps = append(steps, `<wb:topic name="pair"><wb:panel name="analysis" title="분석 v2">`+"### 분석\n\n- 단계 1: 완료\n- 단계 2: 진행\n- analysis-v2-marker\n"+`</wb:panel>`+
		`<wb:reply panel="analysis" about="이번 버전에서 무엇이 바뀌었나요?">단계 1을 마쳤고 단계 2를 진행합니다.</wb:reply>`+
		`<wb:reply panel="analysis">같은 패널에 대한 두 번째 응답입니다.</wb:reply>`+
		`<wb:reply panel="notes">이전 노트를 다시 참고하세요.</wb:reply>`+
		`<wb:panel name="msgonly" title="메시지 전용 짝 패널 제목입니다"></wb:panel>`+
		`<wb:reply panel="msgonly">본문 없는 짝 패널 응답입니다.</wb:reply>`+
		`<wb:log>마지막 로그</wb:log></wb:topic>`)
	var at time.Time
	for i, commands := range steps {
		env := testEnv()
		at = day.Add(time.Duration(i) * time.Minute)
		env.Now = at
		if _, problems := Apply(st, commands, env); len(problems) > 0 {
			t.Fatalf("Apply(%s): %v", commands, problems)
		}
	}
	// A reply naming a panel never posted keeps a pending chip; Apply would
	// report the dangling selector, so append it as stored history.
	topic := &st.Topics[len(st.Topics)-1]
	if topic.Name != "pair" {
		t.Fatalf("fixture topic %q", topic.Name)
	}
	st.EntrySeq++
	topic.Entries = append(topic.Entries, Entry{ID: fmt.Sprintf("e%d", st.EntrySeq), Kind: EntryAgent, Role: EntryRoleReply, ForPanel: "ghost", Seq: st.Seq, At: at.Format(time.RFC3339Nano), Text: "아직 올라오지 않은 패널에 대한 응답입니다."})
	var ids replyPairBrowserIDs
	for _, e := range topic.Entries {
		switch {
		case e.Kind == EntryPanel && strings.Contains(e.Text, "notes-body-marker"):
			ids.Notes = e.ID
		case e.Kind == EntryPanel && strings.Contains(e.Text, "analysis-v1-marker"):
			ids.V1 = e.ID
		case e.Kind == EntryPanel && strings.Contains(e.Text, "analysis-v2-marker"):
			ids.V2, ids.Panel = e.ID, e.PanelID
		case e.IsReply() && strings.HasPrefix(e.Text, "첫 분석"):
			ids.R1 = e.ID
		case e.IsReply() && strings.HasPrefix(e.Text, "단계 1을"):
			ids.R2 = e.ID
		case e.IsReply() && strings.HasPrefix(e.Text, "같은 패널"):
			ids.Second = e.ID
		case e.IsReply() && strings.HasPrefix(e.Text, "이전 노트"):
			ids.ToNotes = e.ID
		case e.IsReply() && e.ForPanel == "ghost":
			ids.Ghost = e.ID
		case e.Kind == EntryPanel && e.PanelName == "msgonly":
			ids.Msg = e.ID
		}
	}
	for name, id := range map[string]string{"notes": ids.Notes, "v1": ids.V1, "v2": ids.V2, "panel": ids.Panel, "r1": ids.R1, "r2": ids.R2, "second": ids.Second, "toNotes": ids.ToNotes, "ghost": ids.Ghost, "msg": ids.Msg} {
		if id == "" {
			t.Fatalf("fixture lacks %s: %+v", name, ids)
		}
	}
	return st, ids
}

func replyPairBrowserView(st *State, lazy bool) View {
	view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "reply-pair", Location: time.UTC, LazyHistory: lazy})
	view.Lang = "ko"
	return view
}

// A reply band's eR resolves to its topic, and the complete topic fragment a
// lazy page fetches for target=eR carries the band anchor the served board
// left out with its gap.
func TestReplyPairLazyTargetFragment(t *testing.T) {
	st, ids := replyPairBrowserState(t)
	if name, ok := st.TargetTopic(ids.R1); !ok || name != "pair" {
		t.Fatalf("TargetTopic(%s) = %q, %v", ids.R1, name, ok)
	}
	view := replyPairBrowserView(st, true)
	regions, _, err := RenderRegionsWithTopics(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	band := `class="wb-pair-reply" data-entry="` + ids.R1 + `" id="` + ids.R1 + `"`
	if strings.Contains(string(regions.Board), band) {
		t.Fatal("the lazy board must leave the historical pair in its gap")
	}
	frags, err := RenderTopicFragments(view, []string{"pair"})
	if err != nil {
		t.Fatal(err)
	}
	if len(frags) != 1 || !strings.Contains(string(frags[0].HTML), band) {
		t.Fatalf("target fragment lacks the reply band %s", ids.R1)
	}
}
