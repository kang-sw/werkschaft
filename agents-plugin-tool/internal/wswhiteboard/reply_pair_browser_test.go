//go:build browser

package wswhiteboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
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
			`<wb:panel name="notes" recap="작업 노트">` + "### 작업 노트\n\n- notes-body-marker\n" + `</wb:panel></wb:topic>`,
		`<wb:topic name="pair"><wb:panel name="analysis" recap="분석 v1">` + "### 분석\n\n- 단계 1: 대기\n- analysis-v1-marker\n" + `</wb:panel>` +
			`<wb:reply panel="analysis" about="왜 패널과 응답을 한 카드로 묶어야 하나요? 질문이 길어도 줄바꿈되어 끝까지 보여야 합니다.">첫 분석 결과를 **패널**로 정리했습니다.</wb:reply></wb:topic>`,
	}
	for i := 1; i <= 40; i++ {
		steps = append(steps, logXML("pair", fmt.Sprintf("진행 로그 %02d", i)))
	}
	steps = append(steps, `<wb:topic name="pair"><wb:panel name="analysis" recap="분석 v2">`+"### 분석\n\n- 단계 1: 완료\n- 단계 2: 진행\n- analysis-v2-marker\n"+`</wb:panel>`+
		`<wb:reply panel="analysis" about="이번 버전에서 무엇이 바뀌었나요?">단계 1을 마쳤고 단계 2를 진행합니다.</wb:reply>`+
		`<wb:reply panel="analysis">같은 패널에 대한 두 번째 응답입니다.</wb:reply>`+
		`<wb:reply panel="notes">이전 노트를 다시 참고하세요.</wb:reply>`+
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
		}
	}
	for name, id := range map[string]string{"notes": ids.Notes, "v1": ids.V1, "v2": ids.V2, "panel": ids.Panel, "r1": ids.R1, "r2": ids.R2, "second": ids.Second, "toNotes": ids.ToNotes, "ghost": ids.Ghost} {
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

// The paired card in Chromium, dark and light: header disclosure, the reply
// band that stays visible when folded, full-width placement, header tools,
// lazy body mount on expand, re:#pN chips that scroll and flash without
// unfolding (loaded, gap, lazy), the inert pending chip, unpaired panels,
// and #eR arrival on the band. Needs WS_PLAYWRIGHT_MODULE.
// WS_REPLY_PAIR_SHOTS=<dir> saves captures for the mockup check.
func TestReplyPairBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	st, ids := replyPairBrowserState(t)
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	page := func(lazy bool) string {
		view := replyPairBrowserView(st, lazy)
		regions, _, err := RenderRegionsWithTopics(view, nil)
		if err != nil {
			t.Fatal(err)
		}
		fetch := ""
		if lazy {
			// With ?hold the near-view prefetch (name=) stays pending, so
			// arrival must take the target= path.
			fetch = `<script>window.wbQueries=[];window.wbHistoryFetch=function(q){window.wbQueries.push(q);if(q.indexOf('name=')===0&&location.search.indexOf('hold')>=0)return new Promise(function(){});return fetch('/topic?'+q).then(function(r){return r.json();});};</script>`
		}
		return `<!DOCTYPE html><html><head><style>` + string(assets.CSS) + `</style></head><body>` + string(assets.Sprite) + `<main>` + string(regions.Board) + `</main><aside>` + string(regions.Panels) + `</aside>` + fetch + `<script>` + string(wsi18n.Script(view.Lang)) + `</script><script>` + string(assets.AnswersScript) + `</script><script>(function(){` + string(assets.FormScript) + `})();</script></body></html>`
	}
	eager, lazy := page(false), page(true)
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	lazyView := replyPairBrowserView(st, true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/lazy":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if r.URL.Path == "/lazy" {
				_, _ = w.Write([]byte(lazy))
			} else {
				_, _ = w.Write([]byte(eager))
			}
			return
		case "/topic":
			names := r.URL.Query()["name"]
			for _, target := range r.URL.Query()["target"] {
				if name, ok := st.TargetTopic(target); ok {
					names = append(names, name)
				}
			}
			frags, err := RenderTopicFragments(lazyView, names)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			out := make([]map[string]string, 0, len(frags))
			for _, f := range frags {
				out = append(out, map[string]string{"name": f.Name, "html": string(f.HTML)})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		if data, kind, ok := FrameAsset(strings.TrimPrefix(r.URL.Path, "/")); ok {
			w.Header().Set("Content-Type", kind)
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	spec, _ := json.Marshal(ids)
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/reply-pair.browser.cjs", srv.URL, string(spec), os.Getenv("WS_REPLY_PAIR_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("reply pair: %v", err)
	}
}

// replyPairCrossTopicIDs names the cross-topic fixture entries: destination
// panels in other topics (loaded, inside a history gap, and inside a deferred
// closed topic) and the replies in topic "plan" whose re: chips pin them.
type replyPairCrossTopicIDs struct {
	LoadedPanel  string `json:"loadedPanel"`
	GapPanel     string `json:"gapPanel"`
	ClosedPanel  string `json:"closedPanel"`
	ChipLoaded   string `json:"chipLoaded"`
	ChipGap      string `json:"chipGap"`
	ChipDeferred string `json:"chipDeferred"`
}

func replyPairCrossTopicState(t *testing.T) (*State, replyPairCrossTopicIDs) {
	t.Helper()
	st := &State{}
	day := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	step := 0
	apply := func(commands string) {
		t.Helper()
		env := testEnv()
		env.Now = day.Add(time.Duration(step) * time.Minute)
		step++
		before := make(map[string]int, len(st.Topics))
		for _, topic := range st.Topics {
			before[topic.Name] = len(topic.Entries)
		}
		if _, problems := Apply(st, commands, env); len(problems) > 0 {
			t.Fatalf("Apply(%s): %v", commands, problems)
		}
		// Match Store.Apply by stamping the batch Seq onto newly added entries
		// so the latest batch stays live under LazyHistory without prefetch.
		for ti := range st.Topics {
			for ei := before[st.Topics[ti].Name]; ei < len(st.Topics[ti].Entries); ei++ {
				st.Topics[ti].Entries[ei].Seq = st.Seq
			}
		}
	}
	// Destination topic c00 is closed and pushed past ClosedCap so BuildView
	// renders it as a deferred <template data-history-topic="c00"> (data-lazy on
	// lazy boards).
	apply(`<wb:topic name="c00" label="Deferred Closed"><wb:panel name="archive" recap="Deferred archive">` + "### Archive\n\n- deferred-archive-marker\n" + `</wb:panel><wb:close result="done"/></wb:topic>`)
	var closedRest strings.Builder
	for i := 1; i <= ClosedCap; i++ {
		fmt.Fprintf(&closedRest, `<wb:topic name="c%02d"><wb:log>closed log %02d</wb:log><wb:close result="done"/></wb:topic>`, i, i)
	}
	apply(closedRest.String())
	// Destination topic "design" has an early panel pushed behind 40 log batches
	// into a history gap, plus a latest-batch loaded panel.
	apply(`<wb:topic name="design" label="Design"><wb:panel name="arch" recap="Arch in gap">` + "### Arch\n\n- arch-gap-marker\n" + `</wb:panel></wb:topic>`)
	for i := 1; i <= 40; i++ {
		apply(logXML("design", fmt.Sprintf("design log %02d", i)))
	}
	apply(`<wb:topic name="design"><wb:panel name="spec" recap="Loaded spec">` + "### Spec\n\n- spec-loaded-marker\n" + `</wb:panel></wb:topic>`)

	var ids replyPairCrossTopicIDs
	var closedPID, gapPID, loadedPID string
	for _, topic := range st.Topics {
		for _, e := range topic.Entries {
			switch {
			case e.Kind == EntryPanel && strings.Contains(e.Text, "deferred-archive-marker"):
				ids.ClosedPanel, closedPID = e.ID, e.PanelID
			case e.Kind == EntryPanel && strings.Contains(e.Text, "arch-gap-marker"):
				ids.GapPanel, gapPID = e.ID, e.PanelID
			case e.Kind == EntryPanel && strings.Contains(e.Text, "spec-loaded-marker"):
				ids.LoadedPanel, loadedPID = e.ID, e.PanelID
			}
		}
	}
	if closedPID == "" || gapPID == "" || loadedPID == "" {
		t.Fatalf("missing destination panels: %+v", ids)
	}
	// Source topic "plan" emits cross-topic replies referencing the three panels
	// by board-wide pN IDs.
	apply(fmt.Sprintf(`<wb:topic name="plan" label="Plan"><wb:reply panel="%s">chip-to-loaded</wb:reply><wb:reply panel="%s">chip-to-gap</wb:reply><wb:reply panel="%s">chip-to-deferred</wb:reply></wb:topic>`, loadedPID, gapPID, closedPID))
	for _, topic := range st.Topics {
		if topic.Name != "plan" {
			continue
		}
		for _, e := range topic.Entries {
			switch {
			case e.IsReply() && e.Text == "chip-to-loaded":
				ids.ChipLoaded = e.ID
			case e.IsReply() && e.Text == "chip-to-gap":
				ids.ChipGap = e.ID
			case e.IsReply() && e.Text == "chip-to-deferred":
				ids.ChipDeferred = e.ID
			}
		}
	}
	for name, id := range map[string]string{
		"loadedPanel": ids.LoadedPanel, "gapPanel": ids.GapPanel, "closedPanel": ids.ClosedPanel,
		"chipLoaded": ids.ChipLoaded, "chipGap": ids.ChipGap, "chipDeferred": ids.ChipDeferred,
	} {
		if id == "" {
			t.Fatalf("cross-topic fixture lacks %s: %+v", name, ids)
		}
	}
	return st, ids
}

// Cross-topic re:#pN chips in Chromium (eager and lazy): clicking a resolved
// chip in topic "plan" reaches a pinned panel in another topic — already
// loaded, inside a history gap, or inside a deferred/lazy closed topic —
// scrolling and flashing it without unfolding a folded card.
func TestReplyPairCrossTopicChipBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	st, ids := replyPairCrossTopicState(t)
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	page := func(lazy bool) string {
		view := replyPairBrowserView(st, lazy)
		if len(view.DeferredTopics) != 1 || view.DeferredTopics[0].Name != "c00" {
			t.Fatalf("expected c00 deferred (lazy=%v), got %d deferred topics", lazy, len(view.DeferredTopics))
		}
		regions, _, err := RenderRegionsWithTopics(view, nil)
		if err != nil {
			t.Fatal(err)
		}
		fetch := ""
		if lazy {
			fetch = `<script>window.wbQueries=[];window.wbHistoryFetch=function(q){window.wbQueries.push(q);if(q.indexOf('name=')===0&&location.search.indexOf('hold')>=0)return new Promise(function(){});return fetch('/topic?'+q).then(function(r){return r.json();});};</script>`
		}
		return `<!DOCTYPE html><html><head><style>` + string(assets.CSS) + `</style></head><body>` + string(assets.Sprite) + `<main>` + string(regions.Board) + `</main><aside>` + string(regions.Panels) + `</aside>` + fetch + `<script>` + string(wsi18n.Script(view.Lang)) + `</script><script>` + string(assets.AnswersScript) + `</script><script>(function(){` + string(assets.FormScript) + `})();</script></body></html>`
	}
	eager, lazy := page(false), page(true)
	lazyView := replyPairBrowserView(st, true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/lazy":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if r.URL.Path == "/lazy" {
				_, _ = w.Write([]byte(lazy))
			} else {
				_, _ = w.Write([]byte(eager))
			}
			return
		case "/topic":
			names := r.URL.Query()["name"]
			for _, target := range r.URL.Query()["target"] {
				if name, ok := st.TargetTopic(target); ok {
					names = append(names, name)
				}
			}
			frags, err := RenderTopicFragments(lazyView, names)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			out := make([]map[string]string, 0, len(frags))
			for _, f := range frags {
				out = append(out, map[string]string{"name": f.Name, "html": string(f.HTML)})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		if data, kind, ok := FrameAsset(strings.TrimPrefix(r.URL.Path, "/")); ok {
			w.Header().Set("Content-Type", kind)
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	spec, _ := json.Marshal(ids)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/reply-pair-cross-topic.browser.cjs", srv.URL, string(spec))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("cross-topic reply chip: %v", err)
	}
}
