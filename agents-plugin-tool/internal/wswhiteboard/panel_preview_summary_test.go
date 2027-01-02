package wswhiteboard

import (
	"fmt"
	"strings"
	"testing"
)

func TestSummarizePanelRevisionArchetypes(t *testing.T) {
	t.Run("deep markdown section edit", func(t *testing.T) {
		prior := Entry{
			ID: "e1", Kind: EntryPanel, PanelID: "p871",
			Text: "## 패널 수명 주기 정책\n\n" +
				"화이트보드 패널은 만들어진 뒤에도 계속 고쳐 쓰는 문서입니다.\n\n" +
				"### 1. 배경\n\n" +
				"지금까지는 개정본이 쌓이기만 했습니다.\n\n" +
				"### 2. 보관 규칙\n\n" +
				"최신 개정본과 고정한 개정본은 항상 남깁니다.\n\n" +
				"### 3. 롤아웃 단계\n\n" +
				"- 1단계는 내부 dogfood로 검증합니다.\n" +
				"- 2단계는 Canary soak를 12시간 통과한 뒤에 stable로 승격합니다.\n",
		}
		cur := Entry{
			ID: "e2", Kind: EntryPanel, PanelID: "p871",
			Text: strings.Replace(prior.Text,
				"- 2단계는 Canary soak를 12시간 통과한 뒤에 stable로 승격합니다.\n",
				"- 2단계는 Canary soak를 24시간 통과한 뒤에 stable로 승격합니다.\n- 제약: 승격 중에는 daemon을 자동으로 재시작하지 않습니다.\n",
				1,
			),
		}
		sum, ok := SummarizePanelRevision(prior, cur)
		if !ok || sum == nil {
			t.Fatal("expected Option 1 summary for deep markdown section edit")
		}
		if sum.Kicker != "3. 롤아웃 단계" {
			t.Fatalf("kicker = %q, want %q", sum.Kicker, "3. 롤아웃 단계")
		}
		if len(sum.Blocks) != 2 {
			t.Fatalf("blocks = %+v, want 2 bullets", sum.Blocks)
		}
		if !strings.HasPrefix(sum.Blocks[0].Markdown, "- ") || !strings.Contains(sum.Blocks[0].Markdown, "24시간") {
			t.Fatalf("block[0] = %q", sum.Blocks[0].Markdown)
		}
		if !strings.HasPrefix(sum.Blocks[1].Markdown, "- ") || !strings.Contains(sum.Blocks[1].Markdown, "자동으로 재시작하지 않습니다") {
			t.Fatalf("block[1] = %q", sum.Blocks[1].Markdown)
		}
		if sum.OtherChanges != 0 {
			t.Fatalf("OtherChanges = %d, want 0", sum.OtherChanges)
		}
	})

	t.Run("markdown table row edit", func(t *testing.T) {
		prior := Entry{
			ID: "e10", Kind: EntryPanel, PanelID: "p903",
			Text: "## 릴리스 전 검증 항목\n\n" +
				"버전이 다른 daemon과 클라이언트가 섞여도 안전한지 확인합니다.\n\n" +
				"### 검증 항목 표\n\n" +
				"| 항목 | 상태 | 비고 |\n" +
				"|---|---|---|\n" +
				"| Row 160 hello 핸드셰이크 | 완료 | T0 |\n" +
				"| M32 스윕 | 진행 중 | 회귀 없음 |\n",
		}
		cur := Entry{
			ID: "e11", Kind: EntryPanel, PanelID: "p903",
			Text: "## 릴리스 전 검증 항목\n\n" +
				"버전이 다른 daemon과 클라이언트가 섞여도 안전한지 확인합니다.\n\n" +
				"### 검증 항목 표\n\n" +
				"| 항목 | 상태 | 비고 |\n" +
				"|---|---|---|\n" +
				"| Row 160 hello 핸드셰이크 | 완료 | T0 |\n" +
				"| M32 스윕 | 완료 | 회귀 없음 |\n" +
				"| Row 162 디스크 가드 | 대기 | 여유 30 GB |\n",
		}
		sum, ok := SummarizePanelRevision(prior, cur)
		if !ok || sum == nil {
			t.Fatal("expected summary for markdown table edit")
		}
		if sum.Kicker != "검증 항목 표" {
			t.Fatalf("kicker = %q, want %q", sum.Kicker, "검증 항목 표")
		}
		joined := joinSummaryMarkdown(sum)
		if strings.Contains(joined, "Row 160") {
			t.Fatalf("unchanged table row leaked: %q", joined)
		}
		if strings.Contains(joined, "|---") || strings.Contains(joined, "|") {
			t.Fatalf("raw markdown table pipe leaked: %q", joined)
		}
		if !strings.Contains(joined, "M32 스윕: 완료, 회귀 없음") || !strings.Contains(joined, "Row 162 디스크 가드: 대기, 여유 30 GB") {
			t.Fatalf("changed/added rows missing: %q", joined)
		}
	})

	t.Run("ws:view partial update not misclassified as rewrite", func(t *testing.T) {
		prior := Entry{
			ID: "e20", Kind: EntryPanel, PanelID: "p932",
			Text: `<ws:view>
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
</ws:view>`,
		}
		curText := strings.Replace(prior.Text, `value="4,583 MiB"`, `value="2,829 MiB"`, 1)
		curText = strings.Replace(curText, `value="1,920 MiB"`, `value="1,502 MiB"`, 1)
		curText = strings.Replace(curText, `초기 관찰 중입니다.`, `누수 징후는 없고 24시간 더 지켜봅니다.`, 1)
		cur := Entry{ID: "e21", Kind: EntryPanel, PanelID: "p932", Text: curText}

		sum, ok := SummarizePanelRevision(prior, cur)
		if !ok || sum == nil {
			t.Fatal("expected partial summary for ws:view update (must not be classified as >=70% rewrite)")
		}
		if sum.Kicker != "메모리·힙" {
			t.Fatalf("kicker = %q, want %q", sum.Kicker, "메모리·힙")
		}
		joined := joinSummaryMarkdown(sum)
		if !strings.Contains(joined, "RSS: 2,829 MiB") || !strings.Contains(joined, "HeapInuse: 1,502 MiB") {
			t.Fatalf("expected updated metrics in summary, got %+v", sum.Blocks)
		}
		if !strings.Contains(joined, "PASS_WATCH: 누수 징후는 없고 24시간 더 지켜봅니다.") {
			t.Fatalf("expected updated callout in summary, got %+v", sum.Blocks)
		}
	})

	t.Run("opaque chart and mermaid updates plus other changes", func(t *testing.T) {
		prior := Entry{
			ID: "e30", Kind: EntryPanel, PanelID: "p948",
			Text: `<ws:view>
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
</ws:view>`,
		}
		curText := strings.Replace(prior.Text, `{"x":1,"y":10}`, `{"x":1,"y":42}`, 1)
		curText = strings.Replace(curText, `A-->B`, `A-->C`, 1)
		curText = strings.Replace(curText, `<li>기존 항목 B</li>`, `<li>트랜스크립트 디코드 버퍼 재사용</li>`, 1)
		cur := Entry{ID: "e31", Kind: EntryPanel, PanelID: "p948", Text: curText}

		sum, ok := SummarizePanelRevision(prior, cur)
		if !ok || sum == nil {
			t.Fatal("expected summary for opaque chart/mermaid update")
		}
		if sum.Blocks[0].VisualKind != PanelRevisionVisualChart || sum.Blocks[0].VisualTitle != "시간대별 힙 할당 추이" {
			t.Fatalf("block[0] = %+v, want chart visual", sum.Blocks[0])
		}
		if sum.OtherChanges < 2 {
			t.Fatalf("OtherChanges = %d, want >= 2 (mermaid card + Track D card)", sum.OtherChanges)
		}
		for _, b := range sum.Blocks {
			if strings.Contains(b.Markdown, "vega.github.io") || strings.Contains(b.Markdown, "flowchart") {
				t.Fatalf("raw opaque spec leaked into markdown: %q", b.Markdown)
			}
		}

		// Also verify standalone mermaid visual kind.
		mPrior := Entry{
			ID: "e32", Kind: EntryPanel, PanelID: "p949",
			Text: `<ws:view><p>a</p><p>b</p><v:mermaid title="시퀀스 다이어그램">sequenceDiagram
A->>B: old</v:mermaid></ws:view>`,
		}
		mCur := Entry{
			ID: "e33", Kind: EntryPanel, PanelID: "p949",
			Text: `<ws:view><p>a</p><p>b</p><v:mermaid title="시퀀스 다이어그램">sequenceDiagram
A->>B: new</v:mermaid></ws:view>`,
		}
		mSum, mOK := SummarizePanelRevision(mPrior, mCur)
		if !mOK || len(mSum.Blocks) != 1 || mSum.Blocks[0].VisualKind != PanelRevisionVisualMermaid || mSum.Blocks[0].VisualTitle != "시퀀스 다이어그램" {
			t.Fatalf("mermaid summary = %+v ok=%v", mSum, mOK)
		}
		if strings.Contains(mSum.Blocks[0].Markdown, "sequenceDiagram") {
			t.Fatalf("raw mermaid leaked: %q", mSum.Blocks[0].Markdown)
		}
	})

	t.Run("atomic card and callout nested visual change", func(t *testing.T) {
		cardOld := Entry{
			ID: "e40", Kind: EntryPanel, PanelID: "p950",
			Text: `<ws:view><v:article title="Report"><p>one</p><p>two</p><p>three</p><v:card title="Latency"><v:chart title="P95 trend">{"mark":"line","data":{"values":[{"x":1,"y":10}]}}</v:chart><p>Steady state note.</p></v:card></v:article></ws:view>`,
		}
		cardNew := Entry{
			ID: "e41", Kind: EntryPanel, PanelID: "p950",
			Text: strings.Replace(cardOld.Text, `{"x":1,"y":10}`, `{"x":1,"y":99}`, 1),
		}
		cardSum, cardOK := SummarizePanelRevision(cardOld, cardNew)
		if !cardOK || len(cardSum.Blocks) != 1 || cardSum.Blocks[0].VisualKind != PanelRevisionVisualChart || cardSum.Blocks[0].VisualTitle != "P95 trend" {
			t.Fatalf("card nested chart summary = %+v ok=%v", cardSum, cardOK)
		}

		callOld := Entry{
			ID: "e42", Kind: EntryPanel, PanelID: "p951",
			Text: `<ws:view><v:article title="Report"><p>one</p><p>two</p><p>three</p><v:callout title="Flow"><v:mermaid title="Retry path">flowchart LR
A-->B</v:mermaid><p>Unchanged caption.</p></v:callout></v:article></ws:view>`,
		}
		callNew := Entry{
			ID: "e43", Kind: EntryPanel, PanelID: "p951",
			Text: strings.Replace(callOld.Text, `A-->B`, `A-->C`, 1),
		}
		callSum, callOK := SummarizePanelRevision(callOld, callNew)
		if !callOK || len(callSum.Blocks) != 1 || callSum.Blocks[0].VisualKind != PanelRevisionVisualMermaid || callSum.Blocks[0].VisualTitle != "Retry path" {
			t.Fatalf("callout nested mermaid summary = %+v ok=%v", callSum, callOK)
		}
		if strings.Contains(callSum.Blocks[0].Markdown, "flowchart") {
			t.Fatalf("raw mermaid leaked: %q", callSum.Blocks[0].Markdown)
		}
	})

	t.Run("fenced mermaid block emits visual without leaking DSL", func(t *testing.T) {
		prior := Entry{
			ID: "e50", Kind: EntryPanel, PanelID: "p960",
			Text: "## Architecture\n\nIntro paragraph.\n\nSecond paragraph.\n\nThird paragraph.\n\n```mermaid\nflowchart LR\nA-->B\n```\n",
		}
		cur := Entry{
			ID: "e51", Kind: EntryPanel, PanelID: "p960",
			Text: strings.Replace(prior.Text, "A-->B", "A-->C", 1),
		}
		sum, ok := SummarizePanelRevision(prior, cur)
		if !ok || sum == nil || len(sum.Blocks) != 1 {
			t.Fatalf("expected mermaid visual summary, got %+v ok=%v", sum, ok)
		}
		if sum.Blocks[0].VisualKind != PanelRevisionVisualMermaid {
			t.Fatalf("VisualKind = %v, want PanelRevisionVisualMermaid", sum.Blocks[0].VisualKind)
		}
		if strings.Contains(sum.Blocks[0].Markdown, "flowchart LR") || strings.Contains(sum.Blocks[0].Markdown, "sequenceDiagram") {
			t.Fatalf("raw mermaid DSL leaked: %q", sum.Blocks[0].Markdown)
		}
	})

	t.Run("markdown table row deletion falls back", func(t *testing.T) {
		prior := Entry{
			ID: "e60", Kind: EntryPanel, PanelID: "p970",
			Text: "## Checks\n\nIntro.\n\nSecond.\n\n### Matrix\n\n| Item | Status |\n|---|---|\n| A | Done |\n| B | Open |\n",
		}
		cur := Entry{
			ID: "e61", Kind: EntryPanel, PanelID: "p970",
			Text: "## Checks\n\nIntro.\n\nSecond.\n\n### Matrix\n\n| Item | Status |\n|---|---|\n| A | Done |\n",
		}
		if sum, ok := SummarizePanelRevision(prior, cur); ok || sum != nil {
			t.Fatalf("row-deletion-only markdown table edit should fall back, got %+v ok=%v", sum, ok)
		}
	})

	t.Run("technical prose and preserved ws tags", func(t *testing.T) {
		baseProse := Entry{
			ID: "e70", Kind: EntryPanel, PanelID: "p980",
			Text: "# Notes\n\nalpha\n\nbeta\n\ngamma\n\ndelta",
		}
		cases := []struct {
			name string
			line string
			want string
		}{
			{"ws view in code span", "Added `<ws:view>` partial diff", "Added `<ws:view>` partial diff"},
			{"generic type in code span", "Changed `Map<string, int>`", "Changed `Map<string, int>`"},
			{"comparison lt", "Ensure a<b before retry", "Ensure a<b before retry"},
			{"script tag in code span", "Reject `<script>` tags in previews", "Reject `<script>` tags in previews"},
		}
		for _, tc := range cases {
			cur := Entry{ID: "e71", Kind: EntryPanel, PanelID: "p980", Text: baseProse.Text + "\n\n" + tc.line}
			sum, ok := SummarizePanelRevision(baseProse, cur)
			if !ok || sum == nil || len(sum.Blocks) != 1 || sum.Blocks[0].Markdown != tc.want {
				t.Errorf("%s: got %+v ok=%v, want %q", tc.name, sum, ok, tc.want)
			}
		}

		// Preserved <ws:wref> and <ws:act> in Markdown partial edit.
		wsCur := Entry{
			ID: "e72", Kind: EntryPanel, PanelID: "p980",
			Text: baseProse.Text + "\n\n" + `See <ws:wref kind="panel" id="p42"/> and <ws:act name="focus" label="Focus item"/>.`,
		}
		wsSum, wsOK := SummarizePanelRevision(baseProse, wsCur)
		if !wsOK || len(wsSum.Blocks) != 1 {
			t.Fatalf("ws tag markdown summary failed: %+v ok=%v", wsSum, wsOK)
		}
		for _, want := range []string{`<ws:wref kind="panel" id="p42"/>`, `<ws:act name="focus" label="Focus item"/>`} {
			if !strings.Contains(wsSum.Blocks[0].Markdown, want) {
				t.Errorf("missing %q in %q", want, wsSum.Blocks[0].Markdown)
			}
		}

		// Preserved <ws:wref> and <ws:act> inside <ws:view>.
		viewOld := Entry{
			ID: "e73", Kind: EntryPanel, PanelID: "p981",
			Text: `<ws:view><p>one</p><p>two</p><p>three</p><p>old line</p></ws:view>`,
		}
		viewNew := Entry{
			ID: "e74", Kind: EntryPanel, PanelID: "p981",
			Text: `<ws:view><p>one</p><p>two</p><p>three</p><p>Link <ws:wref q="42"/> <ws:act name="focus">Focus</ws:act> <script>alert(1)</script></p></ws:view>`,
		}
		vSum, vOK := SummarizePanelRevision(viewOld, viewNew)
		if !vOK || len(vSum.Blocks) != 1 {
			t.Fatalf("ws:view tag summary failed: %+v ok=%v", vSum, vOK)
		}
		got := vSum.Blocks[0].Markdown
		for _, want := range []string{`<ws:wref q="42"/>`, `<ws:act name="focus">Focus</ws:act>`} {
			if !strings.Contains(got, want) {
				t.Errorf("ws:view missing %q in %q", want, got)
			}
		}
		if strings.Contains(got, "<script") || strings.Contains(got, "alert(1)") {
			t.Errorf("ws:view leaked script tag: %q", got)
		}

		// Preserved <ws:wref> and <ws:act> inside <ws:view><v:article> (plus inline <v:badge>)
		// and backslash-escaped \<ws:wref/>.
		artOld := Entry{
			ID: "e75", Kind: EntryPanel, PanelID: "p982",
			Text: `<ws:view><v:article title="Guide"><p>intro</p><p>two</p><p>three</p><p>old note</p></v:article></ws:view>`,
		}
		artNew := Entry{
			ID: "e76", Kind: EntryPanel, PanelID: "p982",
			Text: `<ws:view><v:article title="Guide"><p>intro</p><p>two</p><p>three</p>` + "\n\n" +
				`See <ws:wref p="42"/> and <ws:act name="focus" label="Focus item"/> and <v:badge><ws:wref p="43"/></v:badge> plus \<ws:wref p="44"/>.` + "\n\n" +
				`</v:article></ws:view>`,
		}
		artSum, artOK := SummarizePanelRevision(artOld, artNew)
		if !artOK || len(artSum.Blocks) != 1 {
			t.Fatalf("ws:view v:article tag summary failed: %+v ok=%v", artSum, artOK)
		}
		artGot := artSum.Blocks[0].Markdown
		for _, want := range []string{`<ws:wref p="42"/>`, `<ws:act name="focus" label="Focus item"/>`, `<ws:wref p="43"/>`, `plus \<ws:wref p="44"/>.`} {
			if !strings.Contains(artGot, want) {
				t.Errorf("ws:view v:article missing %q in %q", want, artGot)
			}
		}
		for _, bad := range []string{"wbref-missing", "wbact-label", `plus <ws:wref p="44"/>.`} {
			if strings.Contains(artGot, bad) {
				t.Errorf("ws:view v:article unexpected %q in %q", bad, artGot)
			}
		}

		// <code> tags in <ws:view> and fenced code blocks wrap content in backticks.
		codeViewOld := Entry{
			ID: "e77", Kind: EntryPanel, PanelID: "p983",
			Text: `<ws:view><p>one</p><p>two</p><p>three</p><p>old</p></ws:view>`,
		}
		codeViewNew := Entry{
			ID: "e78", Kind: EntryPanel, PanelID: "p983",
			Text: `<ws:view><p>one</p><p>two</p><p>three</p><p>Use <code>&lt;ws:view&gt;</code> and <code>&lt;script&gt;</code> then keep reading.</p></ws:view>`,
		}
		cvSum, cvOK := SummarizePanelRevision(codeViewOld, codeViewNew)
		if !cvOK || len(cvSum.Blocks) != 1 {
			t.Fatalf("ws:view code summary failed: %+v ok=%v", cvSum, cvOK)
		}
		if got := cvSum.Blocks[0].Markdown; got != "Use `<ws:view>` and `<script>` then keep reading." {
			t.Errorf("ws:view code summary = %q", got)
		}

		artCodeOld := Entry{
			ID: "e79", Kind: EntryPanel, PanelID: "p984",
			Text: `<ws:view><v:article title="Code"><p>one</p><p>two</p><p>three</p><p>old</p></v:article></ws:view>`,
		}
		artCodeNew := Entry{
			ID: "e80", Kind: EntryPanel, PanelID: "p984",
			Text: `<ws:view><v:article title="Code"><p>one</p><p>two</p><p>three</p>` + "\n\n" +
				"Inline `<ws:view>` and `<script>` trailing text.\n\n</v:article></ws:view>",
		}
		acSum, acOK := SummarizePanelRevision(artCodeOld, artCodeNew)
		if !acOK || len(acSum.Blocks) != 1 {
			t.Fatalf("ws:view v:article code summary failed: %+v ok=%v", acSum, acOK)
		}
		if got := acSum.Blocks[0].Markdown; got != "Inline `<ws:view>` and `<script>` trailing text." {
			t.Errorf("ws:view v:article code summary = %q", got)
		}

		// Fenced code block first non-empty line is wrapped with codeSpanFence.
		fcbCur := Entry{
			ID: "e81", Kind: EntryPanel, PanelID: "p980",
			Text: baseProse.Text + "\n\n```html\n\n<script>alert(1)</script>\n<p>second line</p>\n```\n",
		}
		fcbSum, fcbOK := SummarizePanelRevision(baseProse, fcbCur)
		if !fcbOK || len(fcbSum.Blocks) != 1 {
			t.Fatalf("fenced code block summary failed: %+v ok=%v", fcbSum, fcbOK)
		}
		if got := fcbSum.Blocks[0].Markdown; got != "`<script>alert(1)</script>`" {
			t.Errorf("fenced code block summary = %q, want %q", got, "`<script>alert(1)</script>`")
		}
	})

	t.Run("diffWSViewPreservingWSTags aligns wrapper ws tags and sibling spans", func(t *testing.T) {
		oldRaw := `<ws:view><p>one</p><p>two</p><p>three</p><v:row><ws:wref p="1"/><ws:act name="focus" label="Go"/><span>alpha</span></v:row></ws:view>`
		curSpanRaw := strings.Replace(oldRaw, "<span>alpha</span>", "<span>beta</span>", 1)
		vd, _, curTree := diffWSViewPreservingWSTags(oldRaw, curSpanRaw)
		if vd == nil || curTree == nil {
			t.Fatal("expected diffWSViewPreservingWSTags result")
		}
		if curTree.nodes["v:row[0]/ws:wref[0]"] == nil || curTree.nodes["v:row[0]/ws:act[0]"] == nil || curTree.nodes["v:row[0]/span[0]"] == nil {
			t.Fatalf("expected unshifted ws:wref[0], ws:act[0], and span[0] locators in %+v", curTree.locs)
		}
		for _, item := range vd.Items {
			if item.Kind == MarkNew || item.Kind == MarkMod {
				if curTree.nodes[item.Locator] == nil {
					t.Fatalf("diff locator %q missing from curTree.nodes", item.Locator)
				}
			}
		}

		sumSpan, ok := SummarizePanelRevision(
			Entry{ID: "e90", Kind: EntryPanel, PanelID: "p990", Text: oldRaw},
			Entry{ID: "e91", Kind: EntryPanel, PanelID: "p990", Text: curSpanRaw},
		)
		if !ok || len(sumSpan.Blocks) != 1 || !strings.Contains(sumSpan.Blocks[0].Markdown, "beta") {
			t.Fatalf("sibling span edit summary = %+v ok=%v", sumSpan, ok)
		}

		curTagRaw := strings.Replace(oldRaw, `<ws:wref p="1"/>`, `<ws:wref p="2"/>`, 1)
		sumTag, ok := SummarizePanelRevision(
			Entry{ID: "e90", Kind: EntryPanel, PanelID: "p990", Text: oldRaw},
			Entry{ID: "e92", Kind: EntryPanel, PanelID: "p990", Text: curTagRaw},
		)
		if !ok || len(sumTag.Blocks) != 1 || !strings.Contains(sumTag.Blocks[0].Markdown, `<ws:wref p="2"/>`) || !strings.Contains(sumTag.Blocks[0].Markdown, "alpha") {
			t.Fatalf("wrapper ws:wref edit summary = %+v ok=%v", sumTag, ok)
		}
	})
}

func TestSummarizePanelRevisionFallbacksAndSanitization(t *testing.T) {
	base := Entry{ID: "e1", Kind: EntryPanel, PanelID: "p1", Text: "one\n\ntwo\n\nthree\n\nfour\n\nfive"}
	mod := Entry{ID: "e2", Kind: EntryPanel, PanelID: "p1", Text: "one\n\ntwo\n\nthree\n\nfour\n\nfive updated"}

	// Empty prior/current.
	if _, ok := SummarizePanelRevision(Entry{ID: "e0", Text: "   "}, mod); ok {
		t.Fatal("empty prior should fall back")
	}
	if _, ok := SummarizePanelRevision(base, Entry{ID: "e2", Text: ""}); ok {
		t.Fatal("empty current should fall back")
	}

	// Mockup on either side.
	mock := &MockupMeta{Root: "index.html", SHA256: "abc"}
	baseMock := base
	baseMock.Mockup = mock
	modMock := mod
	modMock.Mockup = mock
	if _, ok := SummarizePanelRevision(baseMock, mod); ok {
		t.Fatal("mockup prior should fall back")
	}
	if _, ok := SummarizePanelRevision(base, modMock); ok {
		t.Fatal("mockup current should fall back")
	}

	// No-op diff.
	if _, ok := SummarizePanelRevision(base, Entry{ID: "e2", Text: base.Text}); ok {
		t.Fatal("identical pair should fall back")
	}

	// Delete-only partial diff (<70%).
	deleted := Entry{ID: "e2", Kind: EntryPanel, PanelID: "p1", Text: "one\n\ntwo\n\nthree\n\nfour"}
	if _, ok := SummarizePanelRevision(base, deleted); ok {
		t.Fatal("delete-only diff should fall back")
	}

	// >=70% Markdown rewrite.
	mdOld := Entry{ID: "e1", Text: "a\n\nb\n\nc\n\nd\n\ne\n\nf\n\ng\n\nh\n\ni\n\nj"}
	mdNew := Entry{ID: "e2", Text: "A1\n\nB1\n\nC1\n\nD1\n\nE1\n\nF1\n\nG1\n\nh\n\ni\n\nj"}
	if _, ok := SummarizePanelRevision(mdOld, mdNew); ok {
		t.Fatal("70% markdown rewrite should fall back")
	}

	// >=70% ws:view rewrite.
	wsvOld := Entry{ID: "e1", Text: `<ws:view><p>p1</p><p>p2</p><p>p3</p><p>p4</p><p>p5</p></ws:view>`}
	wsvNew := Entry{ID: "e2", Text: `<ws:view><p>P1</p><p>P2</p><p>P3</p><p>P4</p><p>p5</p></ws:view>`}
	if _, ok := SummarizePanelRevision(wsvOld, wsvNew); ok {
		t.Fatal("80% ws:view rewrite should fall back")
	}

	// Raw HTML sanitization inside changed markdown and chart titles.
	htmlOld := Entry{ID: "e1", Text: "# Safe\n\nalpha\n\nbeta\n\ngamma"}
	htmlNew := Entry{ID: "e2", Text: "# Safe\n\nalpha\n\nbeta\n\ngamma <script>alert(1)</script><b>clean</b>"}
	sum, ok := SummarizePanelRevision(htmlOld, htmlNew)
	if !ok || sum == nil {
		t.Fatal("expected sanitized summary")
	}
	joined := joinSummaryMarkdown(sum)
	if strings.Contains(joined, "<script") || strings.Contains(joined, "alert(1)") || strings.Contains(joined, "<b>") {
		t.Fatalf("unsafe HTML leaked into summary: %q", joined)
	}
	if !strings.Contains(joined, "clean") {
		t.Fatalf("expected safe text to survive sanitization: %q", joined)
	}

	// Chart title sanitization + fallback JSON title extraction.
	cOld := Entry{ID: "e1", Text: `<ws:view><p>a</p><p>b</p><p>c</p><v:chart>{"title":"JSON Chart","mark":"bar","data":{"values":[{"x":1}]}}</v:chart></ws:view>`}
	cNew := Entry{ID: "e2", Text: `<ws:view><p>a</p><p>b</p><p>c</p><v:chart>{"title":"JSON Chart","mark":"bar","data":{"values":[{"x":2}]}}</v:chart></ws:view>`}
	cSum, cOK := SummarizePanelRevision(cOld, cNew)
	if !cOK || len(cSum.Blocks) != 1 || cSum.Blocks[0].VisualKind != PanelRevisionVisualChart || cSum.Blocks[0].VisualTitle != "JSON Chart" {
		t.Fatalf("chart JSON title fallback failed: %+v ok=%v", cSum, cOK)
	}

	// Diff-budget overrun: > maxDiffCells (1025 * 1025 > 1<<20).
	var bigA, bigB strings.Builder
	for i := 0; i < 1025; i++ {
		fmt.Fprintf(&bigA, "old block %d\n\n", i)
		fmt.Fprintf(&bigB, "new block %d\n\n", i)
	}
	if _, ok := SummarizePanelRevision(Entry{ID: "b1", Text: bigA.String()}, Entry{ID: "b2", Text: bigB.String()}); ok {
		t.Fatal("diff-budget overrun should fall back")
	}
}

func TestPanelSummaryCacheLRUAndIsolation(t *testing.T) {
	c := newPanelSummaryCache(2, 1<<20)
	k1 := panelDiffCacheKeyFor("p1", "c1", "old1", "new1")
	k2 := panelDiffCacheKeyFor("p2", "c2", "old2", "new2")
	k3 := panelDiffCacheKeyFor("p3", "c3", "old3", "new3")
	s1 := &PanelRevisionSummary{Kicker: "k1", Blocks: []PanelRevisionBlock{{Markdown: "b1"}}, OtherChanges: 1}

	c.put(k1, "old1", "new1", s1, true)
	c.put(k2, "old2", "new2", nil, false)

	// Caller mutation isolation (put side).
	s1.Blocks[0].Markdown = "MUTATED"
	got1, ok1, hit1 := c.get(k1, "old1", "new1")
	if !hit1 || !ok1 || got1 == nil || got1.Blocks[0].Markdown != "b1" {
		t.Fatalf("put isolation failed: %+v ok=%v hit=%v", got1, ok1, hit1)
	}

	// Caller mutation isolation (get side).
	got1.Blocks[0].Markdown = "MUTATED2"
	again, _, _ := c.get(k1, "old1", "new1")
	if again.Blocks[0].Markdown != "b1" {
		t.Fatalf("get isolation failed: %+v", again)
	}

	// Negative cache hit (checked before promoting k1 for eviction test).
	if got2, ok2, hit2 := c.get(k2, "old2", "new2"); !hit2 || ok2 || got2 != nil {
		t.Fatalf("negative cache miss: %+v ok=%v hit=%v", got2, ok2, hit2)
	}

	// Same key with mismatched text must miss.
	if _, _, hit := c.get(k1, "old1", "different"); hit {
		t.Fatal("exact-text check failed on same key")
	}

	// Promote k1; inserting k3 evicts the least-recently-used k2.
	if _, _, hit := c.get(k1, "old1", "new1"); !hit {
		t.Fatal("expected k1 hit before eviction")
	}
	c.put(k3, "old3", "new3", nil, false)
	if _, _, hit := c.get(k2, "old2", "new2"); hit {
		t.Fatal("expected k2 to be evicted")
	}
	if _, _, hit := c.get(k1, "old1", "new1"); !hit {
		t.Fatal("expected promoted k1 to remain")
	}

	// Byte-cap eviction.
	pText, cText := strings.Repeat("a", 80), strings.Repeat("b", 80)
	ka := panelDiffCacheKeyFor("pa", "ca", pText, cText)
	kb := panelDiffCacheKeyFor("pb", "cb", pText, cText)
	one := panelSummaryCacheCost(ka, pText, cText, s1)
	bc := newPanelSummaryCache(10, 2*one-1)
	bc.put(ka, pText, cText, s1, true)
	bc.put(kb, pText, cText, s1, true)
	if entries, bytes := bc.size(); entries != 1 || bytes != one {
		t.Fatalf("byte-cap eviction kept %d/%d, want 1/%d", entries, bytes, one)
	}

	// End-to-end memoized wrapper same-ID modified-text miss.
	p := Entry{ID: "sum-same-p", Kind: EntryPanel, Text: "# H\n\none\n\ntwo\n\nthree\n\nfour"}
	curA := Entry{ID: "sum-same-c", Kind: EntryPanel, Text: "# H\n\none\n\ntwo\n\nthree\n\nfour alpha"}
	curB := Entry{ID: "sum-same-c", Kind: EntryPanel, Text: "# H\n\none\n\ntwo\n\nthree\n\nfour beta"}
	resA, okA := SummarizePanelRevision(p, curA)
	resB, okB := SummarizePanelRevision(p, curB)
	if !okA || !okB || !strings.Contains(joinSummaryMarkdown(resA), "alpha") || !strings.Contains(joinSummaryMarkdown(resB), "beta") {
		t.Fatalf("same-ID modified text served stale summary: A=%+v B=%+v", resA, resB)
	}
}

func joinSummaryMarkdown(s *PanelRevisionSummary) string {
	if s == nil {
		return ""
	}
	parts := make([]string, len(s.Blocks))
	for i, b := range s.Blocks {
		parts[i] = b.Markdown
	}
	return strings.Join(parts, "\n")
}

func TestEscapeLiteralWSTagsUTF8CaseFoldLength(t *testing.T) {
	// U+212A Kelvin sign shrinks under strings.ToLower (3 bytes -> 1 byte),
	// and U+0130 dotted I expands (2 bytes -> 3 bytes). Neither may panic or
	// shift ASCII prefix offsets.
	cases := []struct {
		in   string
		want string
	}{
		{in: "300\u212a <ws:wref/> <", want: "300\u212a \\<ws:wref/> <"},
		{in: "\u212a\u212a\u212a\u212a\u212a\u212a<WS:WREF p=\"44\"/>", want: "\u212a\u212a\u212a\u212a\u212a\u212a\\<WS:WREF p=\"44\"/>"},
		{in: "\u0130stanbul <ws:wref p=\"44\"/> and </WS:ACT>", want: "\u0130stanbul \\<ws:wref p=\"44\"/> and \\</WS:ACT>"},
		{in: "Already \\<ws:wref/> stays escaped", want: "Already \\<ws:wref/> stays escaped"},
		{in: "Unicode long-s <w\u017f:wref/> untouched", want: "Unicode long-s <w\u017f:wref/> untouched"},
	}
	for _, tc := range cases {
		if got := escapeLiteralWSTagsInText(tc.in); got != tc.want {
			t.Errorf("escapeLiteralWSTagsInText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	prior := Entry{
		ID:   "e1",
		Kind: EntryPanel,
		Text: "<ws:view>\n<v:article title=\"Temp\">\n\n## Notes\n\nAlpha line.\n\nBeta line.\n\nGamma line.\n\n</v:article>\n</ws:view>",
	}
	cur := Entry{
		ID:   "e2",
		Kind: EntryPanel,
		Text: "<ws:view>\n<v:article title=\"Temp\">\n\n## Notes\n\nAlpha line.\n\n\u0130stanbul 300\u212a \\<ws:wref p=\"44\"/> <\n\nGamma line.\n\n</v:article>\n</ws:view>",
	}
	sum, ok := SummarizePanelRevision(prior, cur)
	if !ok {
		t.Fatalf("expected summary for UTF-8 article edit, got fallback")
	}
	got := joinSummaryMarkdown(sum)
	if !strings.Contains(got, `\<ws:wref p="44"/>`) {
		t.Fatalf("expected escaped literal ws:wref in summary, got %q", got)
	}
}
