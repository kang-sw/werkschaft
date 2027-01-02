package wsdashboard

import (
	"bytes"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func semanticPanelEffect(topic, entryID, panelID, recap, after string) wslive.RingEntry {
	entry, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
		{Kind: "panel", Topic: topic, EntryID: entryID, PanelID: panelID, Field: "payload", After: after},
		{Kind: "panel", Topic: topic, EntryID: entryID, PanelID: panelID, Field: "recap", After: recap},
	})
	if !ok {
		panic("NewWhiteboardEffects failed")
	}
	return entry
}

type countingPanelPriorResolver struct {
	calls atomic.Int64
	reqs  []wswhiteboard.PanelPriorRequest
	data  map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision
}

func (c *countingPanelPriorResolver) Lookup(reqs []wswhiteboard.PanelPriorRequest) map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision {
	c.calls.Add(1)
	c.reqs = append([]wswhiteboard.PanelPriorRequest(nil), reqs...)
	out := make(map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision, len(reqs))
	for _, req := range reqs {
		if rev, ok := c.data[req]; ok {
			out[req] = rev
		}
	}
	return out
}

func TestSemanticPreviewArchetypes(t *testing.T) {
	t.Run("deep markdown section edit", func(t *testing.T) {
		priorText := "## 패널 수명 주기 정책\n\n" +
			"화이트보드 패널은 만들어진 뒤에도 계속 고쳐 쓰는 문서입니다.\n\n" +
			"### 1. 배경\n\n" +
			"지금까지는 개정본이 쌓이기만 했습니다.\n\n" +
			"### 2. 보관 규칙\n\n" +
			"최신 개정본과 고정한 개정본은 항상 남깁니다.\n\n" +
			"### 3. 롤아웃 단계\n\n" +
			"- 1단계는 내부 dogfood로 검증합니다.\n" +
			"- 2단계는 Canary soak를 12시간 통과한 뒤에 stable로 승격합니다.\n"
		curText := strings.Replace(priorText,
			"- 2단계는 Canary soak를 12시간 통과한 뒤에 stable로 승격합니다.\n",
			"- 2단계는 Canary soak를 24시간 통과한 뒤에 stable로 승격합니다.\n- 제약: 승격 중에는 daemon을 자동으로 재시작하지 않습니다.\n",
			1,
		)
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p871", Field: "payload", After: curText}
		prior := wswhiteboard.PanelPriorRevision{EntryID: "e1", Text: priorText, HasPrior: true}
		got := string(whiteboardPanelRevisionPreview(effect, prior, "ko"))
		for _, want := range []string{`<p class="wbupdate-preview-kicker">3. 롤아웃 단계</p>`, "<ul>", "<li>", "24시간", "자동으로 재시작하지 않습니다"} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q in %s", want, got)
			}
		}
		if strings.Contains(got, "만들어진 뒤에도 계속 고쳐 쓰는") {
			t.Errorf("unchanged top lead leaked into Option 1 preview: %s", got)
		}
	})

	t.Run("table row edit", func(t *testing.T) {
		priorText := "## 릴리스 전 검증 항목\n\n" +
			"버전이 다른 daemon과 클라이언트가 섞여도 안전한지 확인합니다.\n\n" +
			"### 검증 항목 표\n\n" +
			"| 항목 | 상태 | 비고 |\n" +
			"|---|---|---|\n" +
			"| Row 160 hello 핸드셰이크 | 완료 | T0 |\n" +
			"| M32 스윕 | 진행 중 | 회귀 없음 |\n"
		curText := "## 릴리스 전 검증 항목\n\n" +
			"버전이 다른 daemon과 클라이언트가 섞여도 안전한지 확인합니다.\n\n" +
			"### 검증 항목 표\n\n" +
			"| 항목 | 상태 | 비고 |\n" +
			"|---|---|---|\n" +
			"| Row 160 hello 핸드셰이크 | 완료 | T0 |\n" +
			"| M32 스윕 | 완료 | 회귀 없음 |\n" +
			"| Row 162 디스크 가드 | 대기 | 여유 30 GB |\n"
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e11", PanelID: "p903", Field: "payload", After: curText}
		prior := wswhiteboard.PanelPriorRevision{EntryID: "e10", Text: priorText, HasPrior: true}
		got := string(whiteboardPanelRevisionPreview(effect, prior, "ko"))
		for _, want := range []string{`<p class="wbupdate-preview-kicker">검증 항목 표</p>`, "M32 스윕: 완료, 회귀 없음", "Row 162 디스크 가드: 대기, 여유 30 GB"} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q in %s", want, got)
			}
		}
		for _, bad := range []string{"Row 160", "|---", "|"} {
			if strings.Contains(got, bad) {
				t.Errorf("unexpected %q in %s", bad, got)
			}
		}
	})

	t.Run("ws:view partial update", func(t *testing.T) {
		priorText := `<ws:view>
<v:article title="Canary #149 soak 리포트">
<v:lead>0.58.0-canary.149를 24시간 관찰한 결과입니다.</v:lead>
<v:tabs state="t">
<v:tab value="mem" label="메모리·힙">
<v:metric label="RSS" value="4,583 MiB"/>
<v:metric label="HeapInuse" value="1,920 MiB"/>
<v:callout title="PASS_WATCH">초기 관찰 중입니다.</v:callout>
<p>GC 주기는 안정적입니다.</p>
</v:tab>
<v:tab value="lat" label="지연">
<v:metric label="p50" value="12 ms"/>
<v:metric label="p95" value="28 ms"/>
<p>응답 지연은 예산 안쪽입니다.</p>
</v:tab>
</v:tabs>
</v:article>
</ws:view>`
		curText := strings.Replace(priorText, `value="4,583 MiB"`, `value="2,829 MiB"`, 1)
		curText = strings.Replace(curText, `value="1,920 MiB"`, `value="1,502 MiB"`, 1)
		curText = strings.Replace(curText, `초기 관찰 중입니다.`, `누수 징후는 없고 24시간 더 지켜봅니다.`, 1)
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "soak", EntryID: "e21", PanelID: "p932", Field: "payload", After: curText}
		prior := wswhiteboard.PanelPriorRevision{EntryID: "e20", Text: priorText, HasPrior: true}
		got := string(whiteboardPanelRevisionPreview(effect, prior, "ko"))
		for _, want := range []string{`<p class="wbupdate-preview-kicker">메모리·힙</p>`, "RSS: 2,829 MiB", "HeapInuse: 1,502 MiB", "PASS_WATCH: 누수 징후는 없고 24시간 더 지켜봅니다."} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q in %s", want, got)
			}
		}
		if strings.Contains(got, "응답 지연은 예산 안쪽입니다") {
			t.Errorf("unchanged tab leaked: %s", got)
		}
	})

	t.Run("opaque chart and mermaid plus localized other_changes", func(t *testing.T) {
		priorText := `<ws:view>
<v:article title="힙 할당 분석">
<v:beat id="b1" title="추이">
<v:chart title="시간대별 힙 할당 추이">{"$schema":"https://vega.github.io/schema/vega-lite/v5.json","mark":"line","data":{"values":[{"x":1,"y":10}]}}</v:chart>
<p>오전 구간의 할당이 컸습니다.</p>
</v:beat>
<v:beat id="b2" title="흐름">
<v:mermaid title="할당 경로">flowchart LR
A-->B</v:mermaid>
<p>고정된 설명입니다.</p>
</v:beat>
<v:beat id="b3" title="후속 Track D 후보">
<ul>
<li>기존 항목 A</li>
<li>기존 항목 B</li>
</ul>
</v:beat>
</v:article>
</ws:view>`
		curText := strings.Replace(priorText, `{"x":1,"y":10}`, `{"x":1,"y":42}`, 1)
		curText = strings.Replace(curText, `A-->B`, `A-->C`, 1)
		curText = strings.Replace(curText, `<li>기존 항목 B</li>`, `<li>트랜스크립트 디코드 버퍼 재사용</li>`, 1)
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "heap", EntryID: "e31", PanelID: "p948", Field: "payload", After: curText}
		prior := wswhiteboard.PanelPriorRevision{EntryID: "e30", Text: priorText, HasPrior: true}

		gotKO := string(whiteboardPanelRevisionPreview(effect, prior, "ko"))
		for _, want := range []string{
			`<span class="wbupdate-preview-kicker-sep">·</span>외 `,
			`곳 변경</p>`,
			`<span class="wbupdate-preview-badge">차트</span>`,
			`<span class="wbupdate-preview-alt">시간대별 힙 할당 추이</span> — 차트 갱신`,
		} {
			if !strings.Contains(gotKO, want) {
				t.Errorf("ko missing %q in %s", want, gotKO)
			}
		}
		for _, bad := range []string{"vega.github.io", "flowchart LR", `"$schema"`} {
			if strings.Contains(gotKO, bad) {
				t.Errorf("ko leaked raw visual spec %q in %s", bad, gotKO)
			}
		}

		gotEN := string(whiteboardPanelRevisionPreview(effect, prior, "en"))
		for _, want := range []string{
			`<span class="wbupdate-preview-kicker-sep">·</span>`,
			`other changes</p>`,
			`<span class="wbupdate-preview-badge">Chart</span>`,
			`<span class="wbupdate-preview-alt">시간대별 힙 할당 추이</span> — Chart updated`,
		} {
			if !strings.Contains(gotEN, want) {
				t.Errorf("en missing %q in %s", want, gotEN)
			}
		}

		// Mermaid update without title.
		mPrior := `<ws:view><p>a</p><p>b</p><v:mermaid>sequenceDiagram
A->>B: old</v:mermaid></ws:view>`
		mCur := `<ws:view><p>a</p><p>b</p><v:mermaid>sequenceDiagram
A->>B: new</v:mermaid></ws:view>`
		mEffect := wswhiteboard.Effect{Kind: "panel", Topic: "heap", EntryID: "e33", PanelID: "p949", Field: "payload", After: mCur}
		mRev := wswhiteboard.PanelPriorRevision{EntryID: "e32", Text: mPrior, HasPrior: true}
		gotMermaidEN := string(whiteboardPanelRevisionPreview(mEffect, mRev, "en"))
		if !strings.Contains(gotMermaidEN, `<span class="wbupdate-preview-badge">Diagram</span> <span class="wbupdate-preview-alt">Diagram updated</span>`) {
			t.Errorf("unexpected mermaid en output: %s", gotMermaidEN)
		}
		if strings.Contains(gotMermaidEN, "sequenceDiagram") {
			t.Errorf("leaked mermaid DSL: %s", gotMermaidEN)
		}
		gotMermaidKO := string(whiteboardPanelRevisionPreview(mEffect, mRev, "ko"))
		if !strings.Contains(gotMermaidKO, `<span class="wbupdate-preview-badge">다이어그램</span> <span class="wbupdate-preview-alt">다이어그램 갱신</span>`) {
			t.Errorf("unexpected mermaid ko output: %s", gotMermaidKO)
		}
	})
}

func TestSemanticPreviewTemplatesStandaloneAndPaired(t *testing.T) {
	priorText := "## Overview\n\nIntro stays unchanged.\n\n### Details\n\n- Old bullet.\n- Stable bullet.\n"
	curText := "## Overview\n\nIntro stays unchanged.\n\n### Details\n\n- Updated bullet.\n- Stable bullet.\n"
	req := wswhiteboard.PanelPriorRequest{Topic: "plan", PanelID: "p1", EntryID: "e2"}
	priors := PanelPriorMap{req: {EntryID: "e1", Text: priorText, HasPrior: true}}

	// Standalone .wbupdate-panel-wrap.
	standaloneEntry := semanticPanelEffect("plan", "e2", "p1", "Updated details", curText)
	set, err := renderSessionRegions(historyView([]wslive.RingRecord{ringRecord(1, standaloneEntry)}, "", PageContent{PanelPriors: priors}, sessionLookup{}), newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	html := string(set[regionEntries].HTML)
	for _, want := range []string{`class="wbupdate-panel-wrap"`, `class="wbupdate-panel-body md"`, `<p class="wbupdate-preview-kicker">Details</p>`, "Updated bullet."} {
		if !strings.Contains(html, want) {
			t.Errorf("standalone template missing %q: %s", want, html)
		}
	}

	// Paired .wbupdate-pair.
	pairedEntry, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
		{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p1", Field: "payload", After: curText},
		{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p1", Field: "recap", After: "Updated details"},
		{Kind: "log", Topic: "plan", EntryID: "e3", Field: "text", Role: wswhiteboard.EntryRoleReply, ForPanel: "p1", ForEntry: "e2", After: "Changed details bullet."},
	})
	if !ok {
		t.Fatal("NewWhiteboardEffects failed")
	}
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	conv := ConvEntry{RingEntry: pairedEntry, Lang: "en", PanelPriors: priors}
	card := conv.WhiteboardCard()
	if len(card.Topics) != 1 || len(card.Topics[0].Rows) != 1 || card.Topics[0].Rows[0].Pair == nil {
		t.Fatalf("expected paired panel row, got %+v", card)
	}
	var buf bytes.Buffer
	if err := a.templateFor("en").ExecuteTemplate(&buf, "wbupdatepair", card.Topics[0].Rows[0]); err != nil {
		t.Fatal(err)
	}
	pairHTML := buf.String()
	for _, want := range []string{`class="wbupdate-pair"`, `class="wbupdate-panel-body md"`, `<p class="wbupdate-preview-kicker">Details</p>`, "Updated bullet."} {
		if !strings.Contains(pairHTML, want) {
			t.Errorf("paired template missing %q: %s", want, pairHTML)
		}
	}
}

func TestSemanticPreviewSanitizerAllowList(t *testing.T) {
	raw := `<p class="wbupdate-preview-kicker" onclick="evil()" style="color:red">Sec <span class="wbupdate-preview-kicker-sep">·</span><span class="evil">1 other change</span></p>` +
		`<p class="evil">Body</p>` +
		`<p class="wbupdate-preview-kicker evil">Mixed</p>` +
		`<script>alert(1)</script><svg><path d="M0 0"/></svg><iframe src="https://evil.example"></iframe>`
	got := string(sanitizePreviewHTML(raw))
	for _, want := range []string{
		`<p class="wbupdate-preview-kicker">Sec <span class="wbupdate-preview-kicker-sep">·</span><span>1 other change</span></p>`,
		`<p>Body</p>`,
		`<p>Mixed</p>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	for _, bad := range []string{"onclick", "style=", `class="evil"`, `class="wbupdate-preview-kicker evil"`, "<script", "<svg", "<iframe", "alert(1)"} {
		if strings.Contains(got, bad) {
			t.Errorf("unsafe fragment %q survived sanitizePreviewHTML: %s", bad, got)
		}
	}
}

func TestSemanticPreviewFallbacks(t *testing.T) {
	baseText := "Top lead line.\n\nPara two.\n\nPara three.\n\nPara four.\n\nPara five."
	baseFallback := string(whiteboardPanelPreview(baseText, "en"))

	t.Run("new panel no prior", func(t *testing.T) {
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e1", PanelID: "p1", Field: "payload", After: baseText}
		got := string(whiteboardPanelRevisionPreview(effect, wswhiteboard.PanelPriorRevision{}, "en"))
		if got != baseFallback || strings.Contains(got, "wbupdate-preview-kicker") {
			t.Fatalf("new panel = %s, want fallback %s", got, baseFallback)
		}
	})

	t.Run("mockup prior", func(t *testing.T) {
		curText := baseText + "\n\nPara six."
		want := string(whiteboardPanelPreview(curText, "en"))
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p1", Field: "payload", After: curText}
		prior := wswhiteboard.PanelPriorRevision{EntryID: "e1", Text: baseText, HasPrior: true, Mockup: true}
		got := string(whiteboardPanelRevisionPreview(effect, prior, "en"))
		if got != want {
			t.Fatalf("mockup prior = %s, want fallback %s", got, want)
		}
	})

	t.Run("mockup current payload", func(t *testing.T) {
		curText := "Interactive HTML mockup snapshot from `mockups/a/index.html` (`abc123`).\n\nSummary body."
		want := string(whiteboardPanelPreview(curText, "en"))
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p1", Field: "payload", After: curText}
		prior := wswhiteboard.PanelPriorRevision{EntryID: "e1", Text: baseText, HasPrior: true}
		got := string(whiteboardPanelRevisionPreview(effect, prior, "en"))
		if got != want {
			t.Fatalf("mockup current = %s, want fallback %s", got, want)
		}
	})

	t.Run("delete-only partial diff", func(t *testing.T) {
		curText := "Top lead line.\n\nPara two.\n\nPara three.\n\nPara four."
		want := string(whiteboardPanelPreview(curText, "en"))
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p1", Field: "payload", After: curText}
		prior := wswhiteboard.PanelPriorRevision{EntryID: "e1", Text: baseText, HasPrior: true}
		got := string(whiteboardPanelRevisionPreview(effect, prior, "en"))
		if got != want {
			t.Fatalf("delete-only = %s, want fallback %s", got, want)
		}
	})

	t.Run("full rewrite >=70%", func(t *testing.T) {
		curText := "Brand new one.\n\nBrand new two.\n\nBrand new three.\n\nBrand new four.\n\nBrand new five."
		want := string(whiteboardPanelPreview(curText, "en"))
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p1", Field: "payload", After: curText}
		prior := wswhiteboard.PanelPriorRevision{EntryID: "e1", Text: baseText, HasPrior: true}
		got := string(whiteboardPanelRevisionPreview(effect, prior, "en"))
		if got != want {
			t.Fatalf("rewrite = %s, want fallback %s", got, want)
		}
	})

	t.Run("no-op diff", func(t *testing.T) {
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p1", Field: "payload", After: baseText}
		prior := wswhiteboard.PanelPriorRevision{EntryID: "e1", Text: baseText, HasPrior: true}
		got := string(whiteboardPanelRevisionPreview(effect, prior, "en"))
		if got != baseFallback {
			t.Fatalf("no-op = %s, want fallback %s", got, baseFallback)
		}
	})
}

func TestEntryCacheInvalidationOnPanelPriorChange(t *testing.T) {
	priorText := "## Doc\n\nTop lead stays here.\n\n### Deep Section\n\n- Old item.\n- Other item.\n"
	curText := "## Doc\n\nTop lead stays here.\n\n### Deep Section\n\n- New item.\n- Other item.\n"
	ring := []wslive.RingRecord{ringRecord(1, semanticPanelEffect("plan", "e2", "p1", "Updated deep item", curText))}
	cache := newEntryCache()

	// First render without PanelPriors caches fallback top-lead HTML.
	set1, err := renderSessionRegions(historyView(ring, "", PageContent{}, sessionLookup{}), cache)
	if err != nil {
		t.Fatal(err)
	}
	html1 := string(set1[regionEntries].HTML)
	if strings.Contains(html1, "wbupdate-preview-kicker") || !strings.Contains(html1, "Top lead stays here.") {
		t.Fatalf("expected fallback HTML without priors: %s", html1)
	}

	// Second render with PanelPriors must invalidate entryCache and emit Option 1 HTML.
	req := wswhiteboard.PanelPriorRequest{Topic: "plan", PanelID: "p1", EntryID: "e2"}
	priors := PanelPriorMap{req: {EntryID: "e1", Text: priorText, HasPrior: true}}
	set2, err := renderSessionRegions(historyView(ring, "", PageContent{PanelPriors: priors}, sessionLookup{}), cache)
	if err != nil {
		t.Fatal(err)
	}
	html2 := string(set2[regionEntries].HTML)
	for _, want := range []string{`<p class="wbupdate-preview-kicker">Deep Section</p>`, "New item."} {
		if !strings.Contains(html2, want) {
			t.Fatalf("stale fallback cached after priors arrived; missing %q in %s", want, html2)
		}
	}

	// Key checks: real prior uses rev:e1; mockup prior uses rev:fallback.
	eNoPrior := ConvEntry{RingEntry: ring[0].RingEntry}
	eWithPrior := ConvEntry{RingEntry: ring[0].RingEntry, PanelPriors: priors}
	eMockPrior := ConvEntry{RingEntry: ring[0].RingEntry, PanelPriors: PanelPriorMap{req: {EntryID: "e1", Text: priorText, HasPrior: true, Mockup: true}}}
	kNone := boardNavigationKey(eNoPrior)
	kPrior := boardNavigationKey(eWithPrior)
	kMock := boardNavigationKey(eMockPrior)
	if !strings.Contains(kNone, "\x00rev:fallback") || !strings.Contains(kPrior, "\x00rev:e1") || !strings.Contains(kMock, "\x00rev:fallback") {
		t.Fatalf("unexpected keys: none=%q prior=%q mock=%q", kNone, kPrior, kMock)
	}
	if kNone == kPrior {
		t.Fatal("boardNavigationKey must differ between fallback and prior e1")
	}

	// switchReadsEqual must refuse reuse when PanelPriors presence differs.
	v := SessionView{Lang: "en"}
	prev := pageRender{view: &v, reads: &sessionReads{page: PageContent{}}}
	if switchReadsEqual(v, &sessionReads{page: PageContent{PanelPriors: priors}}, prev) {
		t.Fatal("switchReadsEqual must treat PanelPriors presence as opaque/unequal")
	}
}

func TestPanelPriorBatchingAndGenerationCache(t *testing.T) {
	req1 := wswhiteboard.PanelPriorRequest{Topic: "plan", PanelID: "p1", EntryID: "e2"}
	req2 := wswhiteboard.PanelPriorRequest{Topic: "plan", PanelID: "p2", EntryID: "e4"}
	resolver := &countingPanelPriorResolver{
		data: map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision{
			req1: {EntryID: "e1", Text: "prior 1", HasPrior: true},
			req2: {EntryID: "e3", Text: "prior 2", HasPrior: true},
		},
	}

	e1 := semanticPanelEffect("plan", "e2", "p1", "one", "cur 1")
	e2Dup := semanticPanelEffect("plan", "e2", "p1", "dup", "cur 1")
	e3, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
		{Kind: "panel", Topic: "plan", EntryID: "e4", PanelID: "p2", Field: "payload", After: "cur 2"},
		{Kind: "panel", Topic: "plan", EntryID: "e5", PanelID: "p2", Field: "recap", After: "recap only"},
	})
	if !ok {
		t.Fatal("NewWhiteboardEffects failed")
	}
	cv := ConversationView{
		Entries: []ConvEntry{
			{RingEntry: e1, Key: "1"},
			{RingEntry: e2Dup, Key: "2", UserBlocks: []ConvEntry{{RingEntry: e3, Key: "3"}}},
		},
	}
	attributeBoardNavigation(&cv, nil, PageContent{PanelPriors: resolver})
	if got := resolver.calls.Load(); got != 1 {
		t.Fatalf("attributeBoardNavigation Lookup calls = %d, want 1", got)
	}
	if len(resolver.reqs) != 2 {
		t.Fatalf("batched distinct reqs = %+v, want 2", resolver.reqs)
	}

	// Subsequent boardNavigationKey and WhiteboardCard calls must do zero extra lookups.
	_ = boardNavigationKey(cv.Entries[0])
	_ = boardNavigationKey(cv.Entries[1])
	_ = cv.Entries[0].WhiteboardCard()
	_ = cv.Entries[1].UserBlocks[0].WhiteboardCard()
	if got := resolver.calls.Load(); got != 1 {
		t.Fatalf("extra Lookup calls after attributeBoardNavigation: got %d, want 1", got)
	}

	// Real BoardDB + ProjectedPanelPriors: repeat SSE ticks at same generation do zero extra SQLite queries.
	var stages int
	at := "2027-01-02T05:00:00Z"
	priorText := "## Policy\n\nIntro line.\n\n### Rules\n\n- Old rule.\n- Keep rule.\n"
	curText := "## Policy\n\nIntro line.\n\n### Rules\n\n- New rule.\n- Keep rule.\n"
	state := wswhiteboard.State{
		Seq: 4, LoadedAt: at, PanelCounter: 1, EntrySeq: 2,
		Labels: map[string]string{"plan": "Plan"},
		Topics: []wswhiteboard.TopicDoc{{
			Name: "plan",
			Entries: []wswhiteboard.Entry{
				{ID: "e1", Kind: wswhiteboard.EntryPanel, PanelID: "p1", PanelName: "policy", Seq: 1, At: at, Text: priorText},
				{ID: "e2", Kind: wswhiteboard.EntryPanel, PanelID: "p1", PanelName: "policy", Seq: 2, At: at, Text: curText},
			},
		}},
	}
	dbDir := t.TempDir()
	db, err := wswhiteboard.CreateBoardDB(dbDir, &state, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = wswhiteboard.OpenBoardDB(dbDir, nil, wswhiteboard.BoardDBOptions{
		Observe: func(stage string) {
			if stage == "panel-prior-meta-lookup" || stage == "panel-prior-body-lookup" {
				stages++
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	proj, _, _ := db.DisplayProjection()
	if ProjectedPanelPriors(nil) != nil {
		t.Fatal("ProjectedPanelPriors(nil) must return nil")
	}
	page := PageContent{PanelPriors: ProjectedPanelPriors(proj)}
	ring := []wslive.RingRecord{ringRecord(1, semanticPanelEffect("plan", "e2", "p1", "Updated rules", curText))}
	cache := newEntryCache()
	if _, err := renderSessionRegions(historyView(ring, "", page, sessionLookup{}), cache); err != nil {
		t.Fatal(err)
	}
	first := stages
	if _, err := renderSessionRegions(historyView(ring, "", page, sessionLookup{}), cache); err != nil {
		t.Fatal(err)
	}
	if stages != first {
		t.Fatalf("repeat SSE tick triggered extra SQLite panel-prior queries: %d -> %d", first, stages)
	}
}

func TestSemanticPreviewReferencesActionsAndTechnicalProse(t *testing.T) {
	base := "## Notes\n\nalpha\n\nbeta\n\ngamma\n\ndelta"
	cur := base + "\n\n" + `See <ws:wref p="42"/> and <ws:act name="focus" label="Focus item"/> and <a class="wbref" href="#p99" data-wb-nav="p99">Forged</a>.`
	effect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e2", PanelID: "p1", Field: "payload", After: cur}
	prior := wswhiteboard.PanelPriorRevision{EntryID: "e1", Text: base, HasPrior: true}
	lookup := wswhiteboard.ReferenceLookup{
		"p:p42": {Kind: "p", ID: "p42", Label: "p42", Anchor: "p42", Topic: "topic-plan", Resolved: true},
	}
	got := string(whiteboardPanelRevisionPreview(effect, prior, "en", lookup))
	for _, want := range []string{
		`<a class="wbref"`,
		`data-wb-nav="p42"`,
		`Focus item`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, `data-wb-nav="p99"`) || strings.Contains(got, `href="#p99"`) {
		t.Errorf("forged wbref survived sanitization: %s", got)
	}

	proseCur := base + "\n\n" + "Added `<ws:view>` and ensure a<b before retry."
	proseEffect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e3", PanelID: "p1", Field: "payload", After: proseCur}
	proseGot := string(whiteboardPanelRevisionPreview(proseEffect, prior, "en"))
	for _, want := range []string{`<code>&lt;ws:view&gt;</code>`, `a&lt;b before retry`} {
		if !strings.Contains(proseGot, want) {
			t.Errorf("technical prose corrupted; missing %q in %s", want, proseGot)
		}
	}

	// <ws:view><v:article> with <ws:wref>, <ws:act>, and escaped \<ws:wref/>.
	artPrior := `<ws:view><v:article title="Guide"><p>alpha</p><p>beta</p><p>gamma</p><p>delta</p></v:article></ws:view>`
	artCur := `<ws:view><v:article title="Guide"><p>alpha</p><p>beta</p><p>gamma</p>` + "\n\n" +
		`Check <ws:wref p="42"/> and <ws:act name="focus" label="Focus item"/> plus \<ws:wref p="44"/>.` + "\n\n" +
		`</v:article></ws:view>`
	artEffect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e4", PanelID: "p2", Field: "payload", After: artCur}
	artRev := wswhiteboard.PanelPriorRevision{EntryID: "e1", Text: artPrior, HasPrior: true}
	artGot := string(whiteboardPanelRevisionPreview(artEffect, artRev, "en", lookup))
	for _, want := range []string{`<a class="wbref"`, `data-wb-nav="p42"`, `Focus item`, `&lt;ws:wref p=&#34;44&#34;/&gt;`} {
		if !strings.Contains(artGot, want) {
			t.Errorf("ws:view v:article missing %q in %s", want, artGot)
		}
	}
	for _, bad := range []string{"wbref-missing", "wbact-label", `data-wb-nav="p44"`} {
		if strings.Contains(artGot, bad) {
			t.Errorf("ws:view v:article emitted dead tag %q in %s", bad, artGot)
		}
	}

	// Direct <code> and <v:article> inline code containing <ws:view> and <script> with trailing text.
	directPrior := `<ws:view><p>alpha</p><p>beta</p><p>gamma</p><p>delta</p></ws:view>`
	directCur := `<ws:view><p>alpha</p><p>beta</p><p>gamma</p><p>Tags <code>&lt;ws:view&gt;</code> and <code>&lt;script&gt;</code> keep trailing text.</p></ws:view>`
	directGot := string(whiteboardPanelRevisionPreview(
		wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e5", PanelID: "p3", Field: "payload", After: directCur},
		wswhiteboard.PanelPriorRevision{EntryID: "e1", Text: directPrior, HasPrior: true},
		"en",
	))
	for _, want := range []string{`<code>&lt;ws:view&gt;</code>`, `<code>&lt;script&gt;</code>`, "keep trailing text."} {
		if !strings.Contains(directGot, want) {
			t.Errorf("direct ws:view code missing %q in %s", want, directGot)
		}
	}
	if strings.Contains(directGot, "[Inline HTML content]") {
		t.Errorf("direct ws:view code degraded to placeholder: %s", directGot)
	}

	artCodePrior := `<ws:view><v:article title="Code"><p>alpha</p><p>beta</p><p>gamma</p><p>delta</p></v:article></ws:view>`
	artCodeCur := `<ws:view><v:article title="Code"><p>alpha</p><p>beta</p><p>gamma</p>` + "\n\n" +
		"Tags `<ws:view>` and `<script>` keep trailing text.\n\n</v:article></ws:view>"
	artCodeGot := string(whiteboardPanelRevisionPreview(
		wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e6", PanelID: "p4", Field: "payload", After: artCodeCur},
		wswhiteboard.PanelPriorRevision{EntryID: "e1", Text: artCodePrior, HasPrior: true},
		"en",
	))
	for _, want := range []string{`<code>&lt;ws:view&gt;</code>`, `<code>&lt;script&gt;</code>`, "keep trailing text."} {
		if !strings.Contains(artCodeGot, want) {
			t.Errorf("ws:view v:article code missing %q in %s", want, artCodeGot)
		}
	}
	if strings.Contains(artCodeGot, "[Inline HTML content]") {
		t.Errorf("ws:view v:article code degraded to placeholder: %s", artCodeGot)
	}
}

func TestEntryCacheHitWithLargePriorBodiesDoesZeroSQLQueries(t *testing.T) {
	// Keep the edited section ahead of the large padding paragraph so wslive's
	// 64 KiB ring-effect cap preserves the partial edit while BoardDB stores
	// >2 MiB of prior body text across the three panels.
	largePrior := "## Doc\n\nalpha\n\nbeta\n\ngamma\n\ndelta\n\n### Tail\n\n- old\n- keep\n\n" + strings.Repeat("x", 900<<10) + "\n"
	cur1 := strings.Replace(largePrior, "- old", "- new1", 1)
	cur2 := strings.Replace(largePrior, "- old", "- new2", 1)
	cur3 := strings.Replace(largePrior, "- old", "- new3", 1)
	at := "2027-01-02T05:00:00Z"
	state := wswhiteboard.State{
		Seq: 6, LoadedAt: at, PanelCounter: 3, EntrySeq: 6,
		Labels: map[string]string{"plan": "Plan"},
		Topics: []wswhiteboard.TopicDoc{{
			Name: "plan",
			Entries: []wswhiteboard.Entry{
				{ID: "e1", Kind: wswhiteboard.EntryPanel, PanelID: "p1", Seq: 1, At: at, Text: largePrior},
				{ID: "e2", Kind: wswhiteboard.EntryPanel, PanelID: "p2", Seq: 2, At: at, Text: largePrior},
				{ID: "e3", Kind: wswhiteboard.EntryPanel, PanelID: "p3", Seq: 3, At: at, Text: largePrior},
				{ID: "e4", Kind: wswhiteboard.EntryPanel, PanelID: "p1", Seq: 4, At: at, Text: cur1},
				{ID: "e5", Kind: wswhiteboard.EntryPanel, PanelID: "p2", Seq: 5, At: at, Text: cur2},
				{ID: "e6", Kind: wswhiteboard.EntryPanel, PanelID: "p3", Seq: 6, At: at, Text: cur3},
			},
		}},
	}
	dbDir := t.TempDir()
	db, err := wswhiteboard.CreateBoardDB(dbDir, &state, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	var metaQueries, bodyQueries atomic.Int64
	db, err = wswhiteboard.OpenBoardDB(dbDir, nil, wswhiteboard.BoardDBOptions{
		Observe: func(stage string) {
			switch stage {
			case "panel-prior-meta-lookup":
				metaQueries.Add(1)
			case "panel-prior-body-lookup":
				bodyQueries.Add(1)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	proj, _, _ := db.DisplayProjection()
	page := PageContent{PanelPriors: ProjectedPanelPriors(proj)}
	ring := []wslive.RingRecord{
		ringRecord(1, semanticPanelEffect("plan", "e4", "p1", "one", cur1)),
		ringRecord(2, semanticPanelEffect("plan", "e5", "p2", "two", cur2)),
		ringRecord(3, semanticPanelEffect("plan", "e6", "p3", "three", cur3)),
	}
	cache := newEntryCache()
	set1, err := renderSessionRegions(historyView(ring, "", page, sessionLookup{}), cache)
	if err != nil {
		t.Fatal(err)
	}
	metaBefore := metaQueries.Load()
	bodyBefore := bodyQueries.Load()
	if metaBefore == 0 {
		t.Fatalf("expected meta queries on cold load, got %d", metaBefore)
	}
	if bodyBefore != 1 {
		t.Fatalf("expected 1 batched body query for 3 cold entries with >2MiB total prior bodies, got %d", bodyBefore)
	}
	if !strings.Contains(string(set1[regionEntries].HTML), "wbupdate-preview-kicker") {
		t.Fatalf("expected Option 1 semantic preview kicker on cold load: %s", string(set1[regionEntries].HTML))
	}
	if _, err := renderSessionRegions(historyView(ring, "", page, sessionLookup{}), cache); err != nil {
		t.Fatal(err)
	}
	if metaQueries.Load() != metaBefore || bodyQueries.Load() != bodyBefore {
		t.Fatalf("cache-hit SSE tick with >2MiB bodies issued SQL queries: meta %d->%d body %d->%d",
			metaBefore, metaQueries.Load(), bodyBefore, bodyQueries.Load())
	}

	// Single entry whose own prior body exceeds 2 MiB must also execute at most
	// 1 panel-prior-body-lookup even though dashboard.tmpl calls .WhiteboardCard twice.
	t.Run("single >2MiB prior body reads once", func(t *testing.T) {
		hugePrior := "## Huge\n\nalpha\n\nbeta\n\ngamma\n\ndelta\n\n### Tail\n\n- before\n- keep\n\n" + strings.Repeat("y", (2<<20)+(64<<10)) + "\n"
		hugeCur := strings.Replace(hugePrior, "- before", "- after", 1)
		hState := wswhiteboard.State{
			Seq: 2, LoadedAt: at, PanelCounter: 1, EntrySeq: 2,
			Labels: map[string]string{"plan": "Plan"},
			Topics: []wswhiteboard.TopicDoc{{
				Name: "plan",
				Entries: []wswhiteboard.Entry{
					{ID: "e1", Kind: wswhiteboard.EntryPanel, PanelID: "p1", Seq: 1, At: at, Text: hugePrior},
					{ID: "e2", Kind: wswhiteboard.EntryPanel, PanelID: "p1", Seq: 2, At: at, Text: hugeCur},
				},
			}},
		}
		hDir := t.TempDir()
		hDB, err := wswhiteboard.CreateBoardDB(hDir, &hState, wswhiteboard.BoardDBOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := hDB.Close(); err != nil {
			t.Fatal(err)
		}
		var hBodyQueries atomic.Int64
		hDB, err = wswhiteboard.OpenBoardDB(hDir, nil, wswhiteboard.BoardDBOptions{
			Observe: func(stage string) {
				if stage == "panel-prior-body-lookup" {
					hBodyQueries.Add(1)
				}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = hDB.Close() }()
		hProj, _, _ := hDB.DisplayProjection()
		hPage := PageContent{PanelPriors: ProjectedPanelPriors(hProj)}
		hRing := []wslive.RingRecord{ringRecord(1, semanticPanelEffect("plan", "e2", "p1", "huge", hugeCur))}
		set, err := renderSessionRegions(historyView(hRing, "", hPage, sessionLookup{}), newEntryCache())
		if err != nil {
			t.Fatal(err)
		}
		if got := hBodyQueries.Load(); got != 1 {
			t.Fatalf("single >2MiB entry issued %d body queries, want 1", got)
		}
		if !strings.Contains(string(set[regionEntries].HTML), "wbupdate-preview-kicker") {
			t.Fatalf("expected Option 1 semantic preview kicker for single >2MiB entry")
		}
	})
}

type stubHistoryPageSource struct {
	page PageContent
}

func (s stubHistoryPageSource) ReadSession(Registration) (SessionData, bool, error) {
	return SessionData{HasBoard: true}, true, nil
}

func (s stubHistoryPageSource) ReadPage(Registration) (PageContent, bool, error) {
	return s.page, true, nil
}

func TestSemanticPreviewHistoryAndSSEParity(t *testing.T) {
	priorText := "## Release Notes\n\nStable intro text.\n\n### Highlights\n\n- Alpha build.\n- Beta build.\n"
	curText := "## Release Notes\n\nStable intro text.\n\n### Highlights\n\n- Alpha build.\n- Beta build with Option 1.\n"
	entry := semanticPanelEffect("rel", "e2", "p7", "Updated highlights", curText)
	req := wswhiteboard.PanelPriorRequest{Topic: "rel", PanelID: "p7", EntryID: "e2"}
	page := PageContent{PanelPriors: PanelPriorMap{req: {EntryID: "e1", Text: priorText, HasPrior: true}}}

	dir := t.TempDir()
	proj := t.TempDir()
	replyID := "paritysession"
	reg := liveSession(replyID, proj, testNow).Registration
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	ringDir := wslive.RingDir(SessionDir(dir, replyID))
	if err := wslive.AppendRing(ringDir, []wslive.RingEntry{entry}); err != nil {
		t.Fatal(err)
	}
	ringPage, err := wslive.ReadRingPage(ringDir, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}

	src := stubHistoryPageSource{page: page}
	for _, lang := range []string{"en", "ko"} {
		idx := NewIndex(IndexOptions{Dir: dir, Source: src})
		idx.Refresh()
		reader := pageReader{
			dir:    dir,
			index:  idx,
			source: src,
			lang:   lang,
		}
		cvHist, _, ok, err := reader.history(replyID, "", 10)
		if err != nil || !ok {
			t.Fatalf("%s reader.history: ok=%v err=%v", lang, ok, err)
		}
		cvHist.Lang = lang
		if err := renderEntries(assets, newEntryCache(), replyID, &cvHist); err != nil {
			t.Fatalf("%s history renderEntries: %v", lang, err)
		}
		histHTML := renderedEntries(cvHist.Entries)

		view := historyView(ringPage.Records, "", page, sessionLookup{})
		view.Lang = lang
		set, err := renderSessionRegions(view, newEntryCache())
		if err != nil {
			t.Fatalf("%s SSE/initial renderSessionRegions: %v", lang, err)
		}
		sseHTML := string(set[regionEntries].HTML)
		if !strings.Contains(sseHTML, histHTML) {
			t.Fatalf("%s /history article missing from SSE/initial region:\nhistory:\n%s\nsse:\n%s", lang, histHTML, sseHTML)
		}
		if lang == "ko" && !strings.Contains(histHTML, "패널") {
			t.Errorf("ko /history missing localized panel label: %s", histHTML)
		}
		for _, want := range []string{`<p class="wbupdate-preview-kicker">Highlights</p>`, "Beta build with Option 1."} {
			if !strings.Contains(histHTML, want) {
				t.Errorf("%s missing %q in %s", lang, want, histHTML)
			}
		}
	}
}

type countingMetaPriorResolver struct {
	meta        map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision
	full        map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision
	lookupCalls int
}

func (r *countingMetaPriorResolver) LookupMeta(reqs []wswhiteboard.PanelPriorRequest) map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision {
	out := make(map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision, len(reqs))
	for _, req := range reqs {
		if v, ok := r.meta[req]; ok {
			out[req] = v
		}
	}
	return out
}

func (r *countingMetaPriorResolver) Lookup(reqs []wswhiteboard.PanelPriorRequest) map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision {
	r.lookupCalls++
	out := make(map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision, len(reqs))
	for _, req := range reqs {
		if v, ok := r.full[req]; ok {
			out[req] = v
		}
	}
	return out
}

func TestPrefetchPanelPriorsForMissesSharesMapAndIsolatesBatches(t *testing.T) {
	req1 := wswhiteboard.PanelPriorRequest{Topic: "plan", PanelID: "p1", EntryID: "e2"}
	req2 := wswhiteboard.PanelPriorRequest{Topic: "plan", PanelID: "p2", EntryID: "e4"}
	req3 := wswhiteboard.PanelPriorRequest{Topic: "other", PanelID: "p3", EntryID: "e6"}

	resA := &countingMetaPriorResolver{
		meta: map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision{
			req1: {EntryID: "e1", HasPrior: true},
			req2: {EntryID: "e3", HasPrior: true},
		},
		full: map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision{
			req1: {EntryID: "e1", HasPrior: true, Text: "prior1"},
			req2: {EntryID: "e3", HasPrior: true, Text: "prior2"},
		},
	}
	resB := &countingMetaPriorResolver{
		meta: map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision{
			req3: {EntryID: "e5", HasPrior: true},
		},
		full: map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision{
			req3: {EntryID: "e5", HasPrior: true, Text: "prior3"},
		},
	}

	cvA := ConversationView{
		Entries: []ConvEntry{
			{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "plain user message"}, Key: "u1"},
			{RingEntry: semanticPanelEffect("plan", "e2", "p1", "one", "cur1"), Key: "wb1"},
			{RingEntry: semanticPanelEffect("plan", "e4", "p2", "two", "cur2"), Key: "wb2"},
		},
	}
	cvB := ConversationView{
		Entries: []ConvEntry{
			{RingEntry: semanticPanelEffect("other", "e6", "p3", "three", "cur3"), Key: "wb3"},
		},
	}
	attributeBoardNavigation(&cvA, nil, PageContent{PanelPriors: resA})
	attributeBoardNavigation(&cvB, nil, PageContent{PanelPriors: resB})

	rpA := cvA.Entries[1].PanelPriors.(resolvedPanelPriors)
	rpB := cvB.Entries[0].PanelPriors.(resolvedPanelPriors)
	if rpA.batch == nil || rpB.batch == nil || rpA.batch == rpB.batch {
		t.Fatalf("expected distinct non-nil batch tokens across attributeBoardNavigation calls: %p vs %p", rpA.batch, rpB.batch)
	}

	prepared := []ConvEntry{cvA.Entries[0], cvA.Entries[1], cvA.Entries[2], cvB.Entries[0]}
	prefetchPanelPriorsForMisses(prepared, []int{0, 1, 2, 3})

	if resA.lookupCalls != 1 || resB.lookupCalls != 1 {
		t.Fatalf("expected 1 batched lookup per resolver, got A=%d B=%d", resA.lookupCalls, resB.lookupCalls)
	}
	// Non-panel entry stays untouched as resolvedPanelPriors (no wasted map clone).
	if _, ok := prepared[0].PanelPriors.(resolvedPanelPriors); !ok {
		t.Fatalf("expected non-panel entry to skip map replacement, got %T", prepared[0].PanelPriors)
	}
	// Panel entries in batch A receive full text from resA, and batch B from resB.
	mapA1, ok1 := prepared[1].PanelPriors.(PanelPriorMap)
	mapA2, ok2 := prepared[2].PanelPriors.(PanelPriorMap)
	mapB, okB := prepared[3].PanelPriors.(PanelPriorMap)
	if !ok1 || !ok2 || !okB {
		t.Fatalf("expected merged PanelPriorMap on panel targets: %T, %T, %T", prepared[1].PanelPriors, prepared[2].PanelPriors, prepared[3].PanelPriors)
	}
	if mapA1[req1].Text != "prior1" || mapA2[req2].Text != "prior2" || mapB[req3].Text != "prior3" {
		t.Fatalf("unexpected fetched prior bodies: A1=%+v A2=%+v B=%+v", mapA1[req1], mapA2[req2], mapB[req3])
	}
	// Shared map identity check: mutating a sentinel key on mapA1 is visible via mapA2.
	sentinel := wswhiteboard.PanelPriorRequest{Topic: "__shared__"}
	mapA1[sentinel] = wswhiteboard.PanelPriorRevision{EntryID: "ok"}
	if mapA2[sentinel].EntryID != "ok" {
		t.Fatalf("expected batch A targets to share one merged PanelPriorMap, got separate clones")
	}
	if _, leaked := mapB[sentinel]; leaked {
		t.Fatalf("batch A map leaked into batch B")
	}
}
