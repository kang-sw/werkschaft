//go:build browser

package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWbUpdatePreviewOverflowBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")

	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	register(t, f.dir, "overflowsession", f.project, time.Now())

	// Case 1: Deep Markdown section edit (standalone, short -> no fade).
	c1Prior := "## 패널 수명 주기 정책\n\n" +
		"화이트보드 패널은 만들어진 뒤에도 계속 고쳐 쓰는 문서입니다.\n\n" +
		"### 1. 배경\n\n지금까지는 개정본이 쌓이기만 했습니다.\n\n" +
		"### 2. 보관 규칙\n\n최신 개정본과 고정한 개정본은 항상 남깁니다.\n\n" +
		"### 3. 롤아웃 단계\n\n" +
		"- 1단계는 내부 dogfood로 검증합니다.\n" +
		"- 2단계는 Canary soak를 12시간 통과한 뒤에 stable로 승격합니다.\n"
	c1Cur := strings.Replace(c1Prior,
		"- 2단계는 Canary soak를 12시간 통과한 뒤에 stable로 승격합니다.\n",
		"- 2단계는 Canary soak를 24시간 통과한 뒤에 stable로 승격합니다.\n- 제약: 승격 중에는 daemon을 자동으로 재시작하지 않습니다.\n",
		1,
	)

	// Case 2: Table row edit (standalone, short -> no fade).
	c2Prior := "## 릴리스 전 검증 항목\n\n" +
		"버전이 다른 daemon과 클라이언트가 섞여도 안전한지 확인합니다.\n\n" +
		"### 검증 항목 표\n\n" +
		"| 항목 | 상태 | 비고 |\n|---|---|---|\n" +
		"| Row 160 hello 핸드셰이크 | 완료 | T0 |\n" +
		"| M32 스윕 | 진행 중 | 회귀 없음 |\n"
	c2Cur := "## 릴리스 전 검증 항목\n\n" +
		"버전이 다른 daemon과 클라이언트가 섞여도 안전한지 확인합니다.\n\n" +
		"### 검증 항목 표\n\n" +
		"| 항목 | 상태 | 비고 |\n|---|---|---|\n" +
		"| Row 160 hello 핸드셰이크 | 완료 | T0 |\n" +
		"| M32 스윕 | 완료 | 회귀 없음 |\n" +
		"| Row 162 디스크 가드 | 대기 | 여유 30 GB |\n"

	// Case 3: <ws:view> tab/metric/callout partial update (paired card, short -> no fade).
	c3Prior := `<ws:view>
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
<p>응답 지연은 예산 안쪽입니다.</p>
</v:tab>
</v:tabs>
</v:article>
</ws:view>`
	c3Cur := strings.Replace(c3Prior, `value="4,583 MiB"`, `value="2,829 MiB"`, 1)
	c3Cur = strings.Replace(c3Cur, `value="1,920 MiB"`, `value="1,502 MiB"`, 1)
	c3Cur = strings.Replace(c3Cur, `초기 관찰 중입니다.`, `누수 징후는 없고 24시간 더 지켜봅니다.`, 1)

	// Case 4: Opaque chart + mermaid + multi-hunk (standalone, crisp 2-line Option 1 -> fade OFF).
	c4Prior := `<ws:view>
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
	c4Cur := strings.Replace(c4Prior, `{"x":1,"y":10}`, `{"x":1,"y":42}`, 1)
	c4Cur = strings.Replace(c4Cur, `A-->B`, `A-->C`, 1)
	c4Cur = strings.Replace(c4Cur, `<li>기존 항목 B</li>`, `<li>트랜스크립트 디코드 버퍼를 풀로 재사용합니다.</li><li>패널 미리보기 결과를 개정본 단위로 캐시합니다.</li>`, 1)

	// Case 4b: Standalone >4-line partial Option 1 update (overflowing -> fade ON).
	c4bPrior := "## 서비스 롤아웃 기록\n\n" +
		"### 1. 배경\n\n이전 배포에서는 단계별 체크리스트를 수동으로 확인했습니다.\n\n" +
		"### 2. 기준선\n\n지연과 오류율은 기존 SLO 안쪽을 유지합니다.\n\n" +
		"### 3. 검증 범위\n\n정적 자산과 스트림 재연결을 함께 확인합니다.\n\n" +
		"### 4. 세부 체크리스트\n\n" +
		"- 항목 1: 초기화 점검\n"
	c4bCur := strings.Replace(c4bPrior,
		"- 항목 1: 초기화 점검\n",
		"- 항목 1: 초기화 상태 점검 완료 및 경계 조건 확인\n"+
			"- 항목 2: 스트림 재연결 이후에도 중복 병합이 발생하지 않음\n"+
			"- 항목 3: 다크 모드와 라이트 모드 모두에서 하단 페이드 마스크 대비 확보\n"+
			"- 항목 4: 좁은 화면과 넓은 화면 전환 시 오버플로 상태가 즉시 재계산됨\n"+
			"- 항목 5: 추가 상세 설명 줄을 넣어 네 줄 클램프 높이를 확실히 초과시킴\n",
		1,
	)

	// Case 5: New-panel top-lead fallback (standalone, short -> no fade).
	c5Cur := "## 미리보기 추출 방식\n\n" +
		"저장된 패널 개정본 두 개를 서버에서 비교해, 바뀐 부분을 읽기 좋은 요약으로 만듭니다.\n\n" +
		"비교할 이전 개정본이 없으면 머리말을 보여줍니다."

	// Case 6: Paired card with >4 lines partial Option 1 update (overflowing -> fade ON).
	c6Prior := c4bPrior
	c6Cur := c4bCur

	// Case 7: Resize-sensitive card (starts <=4 lines wide, wraps >4 lines narrow).
	c7Prior := "## 반응형 래핑 테스트\n\n### 요약\n\n- 기본 문장\n"
	c7Cur := "## 반응형 래핑 테스트\n\n### 요약\n\n- 반응형 래핑 검증용 문장입니다. 넓은 창에서는 한두 줄에 들어가지만, 좁은 창에서는 여러 줄로 줄바꿈되어 네 줄 높이를 넘어갑니다. 동일한 카드가 폭 변화만으로 페이드 마스크를 켜고 끄는지 확인합니다.\n"

	makePanelEffects := func(topic, entryID, panelID, recap, body string) []wswhiteboard.Effect {
		return []wswhiteboard.Effect{
			{Kind: "panel", Topic: topic, EntryID: entryID, PanelID: panelID, Field: "payload", After: body},
			{Kind: "panel", Topic: topic, EntryID: entryID, PanelID: panelID, Field: "recap", After: recap},
		}
	}

	priors := PanelPriorMap{
		{Topic: "policy", PanelID: "p871", EntryID: "e2"}:  {EntryID: "e1", Text: c1Prior, HasPrior: true},
		{Topic: "release", PanelID: "p903", EntryID: "e4"}: {EntryID: "e3", Text: c2Prior, HasPrior: true},
		{Topic: "soak", PanelID: "p932", EntryID: "e6"}:    {EntryID: "e5", Text: c3Prior, HasPrior: true},
		{Topic: "heap", PanelID: "p948", EntryID: "e8"}:     {EntryID: "e7", Text: c4Prior, HasPrior: true},
		{Topic: "rollout", PanelID: "p949", EntryID: "e81"}: {EntryID: "e80", Text: c4bPrior, HasPrior: true},
		{Topic: "check", PanelID: "p960", EntryID: "e11"}:   {EntryID: "e10", Text: c6Prior, HasPrior: true},
		{Topic: "resize", PanelID: "p970", EntryID: "e13"}: {EntryID: "e12", Text: c7Prior, HasPrior: true},
	}

	mustEntry := func(effs []wswhiteboard.Effect) wslive.RingEntry {
		t.Helper()
		entry, ok := wslive.NewWhiteboardEffects(effs)
		if !ok {
			t.Fatalf("NewWhiteboardEffects rejected fixture: %+v", effs)
		}
		return entry
	}

	pairReply := func(topic, entryID, forEntry, forPanel, about, text string) wswhiteboard.Effect {
		return wswhiteboard.Effect{
			Kind: "log", Role: wswhiteboard.EntryRoleReply,
			Topic: topic, EntryID: entryID,
			ForEntry: forEntry, ForPanel: forPanel, About: about,
			Field: "text", After: text,
		}
	}

	entries := []wslive.RingEntry{
		mustEntry(makePanelEffects("policy", "e2", "p871", "롤아웃 조건을 조정했습니다", c1Cur)),
		mustEntry(makePanelEffects("release", "e4", "p903", "검증 표를 최신 상태로 맞췄습니다", c2Cur)),
		mustEntry(append(
			makePanelEffects("soak", "e6", "p932", "Canary #149 soak 중간 결과", c3Cur),
			pairReply("soak", "e61", "e6", "p932", "메모리가 아직도 계속 늘어나나요?", "아니요, 눈에 띄게 내려왔습니다. 패널의 메모리 지표와 판정을 갱신했습니다."),
		)),
		mustEntry(makePanelEffects("heap", "e8", "p948", "할당 추이와 후속 후보를 갱신했습니다", c4Cur)),
		mustEntry(makePanelEffects("rollout", "e81", "p949", "롤아웃 체크리스트 5개 항목 갱신", c4bCur)),
		mustEntry(makePanelEffects("design", "e9", "p951", "새 패널: 미리보기 추출 방식", c5Cur)),
		mustEntry(append(
			makePanelEffects("check", "e11", "p960", "장기 관찰 체크리스트 갱신", c6Cur),
			pairReply("check", "e111", "e11", "p960", "5개 항목 모두 반영했나요?", "네, 세부 확인 항목 5개를 모두 갱신했습니다."),
		)),
		mustEntry(makePanelEffects("resize", "e13", "p970", "반응형 래핑 테스트", c7Cur)),
	}

	ringDir := wslive.RingDir(SessionDir(f.dir, "overflowsession"))
	if err := wslive.AppendRing(ringDir, entries); err != nil {
		t.Fatal(err)
	}

	targets := BoardTargetMap{
		"p871": boardTopicTarget("policy"), "e2": boardTopicTarget("policy"),
		"p903": boardTopicTarget("release"), "e4": boardTopicTarget("release"),
		"p932": boardTopicTarget("soak"), "e6": boardTopicTarget("soak"), "e61": boardTopicTarget("soak"),
		"p948": boardTopicTarget("heap"), "e8": boardTopicTarget("heap"),
		"p949": boardTopicTarget("rollout"), "e81": boardTopicTarget("rollout"),
		"p951": boardTopicTarget("design"), "e9": boardTopicTarget("design"),
		"p960": boardTopicTarget("check"), "e11": boardTopicTarget("check"), "e111": boardTopicTarget("check"),
		"p970": boardTopicTarget("resize"), "e13": boardTopicTarget("resize"),
	}

	f.src.setPage("overflowsession", PageContent{
		HasBoard:     true,
		Seq:          1,
		Board:        boardRegions(t, "Board context"),
		BoardTargets: targets,
		PanelPriors:  priors,
	})
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Tracker = &fakeTracker{}
		o.Config, _ = workflowModeTestBackend(t)
	})
	bindGalleryShellServices(t, f.d)
	f.base = endpointURL(f.d.Endpoint(), "")
	if u, err := url.Parse(f.base); err != nil || u.Port() == "29417" {
		t.Fatal("fixture must use an ephemeral port, never 29417")
	}
	waitFor(t, "overflow session indexed", func() bool {
		_, ok := f.d.Index().Session("overflowsession")
		return ok
	})

	var mu sync.Mutex
	seq := 1
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Query().Get("action") {
		case "sse_append":
			seq++
			liveBody := "## 실시간 SSE 패널\n\n### 추가 항목\n\n" +
				"- SSE 첫 번째 줄\n- SSE 두 번째 줄\n- SSE 세 번째 줄\n- SSE 네 번째 줄\n- SSE 다섯 번째 줄로 페이드 마스크 활성화 확인\n"
			livePrior := "## 실시간 SSE 패널\n\n### 추가 항목\n\n- 초기 줄\n"
			entryID := fmt.Sprintf("e%d", 100+seq)
			nextPriors := make(PanelPriorMap, len(priors)+1)
			for k, v := range priors {
				nextPriors[k] = v
			}
			nextPriors[wswhiteboard.PanelPriorRequest{Topic: "sse", PanelID: "p990", EntryID: entryID}] = wswhiteboard.PanelPriorRevision{
				EntryID: "e99", Text: livePrior, HasPrior: true,
			}
			priors = nextPriors
			entry, ok := wslive.NewWhiteboardEffects(makePanelEffects("sse", entryID, "p990", "SSE 실시간 업데이트", liveBody))
			if !ok {
				http.Error(w, "reject", http.StatusInternalServerError)
				return
			}
			if err := wslive.AppendRing(ringDir, []wslive.RingEntry{entry}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			nextTargets := make(BoardTargetMap, len(targets)+2)
			for k, v := range targets {
				nextTargets[k] = v
			}
			nextTargets["p990"] = boardTopicTarget("sse")
			nextTargets[entryID] = boardTopicTarget("sse")
			targets = nextTargets
			f.src.setPage("overflowsession", PageContent{
				HasBoard:     true,
				Seq:          seq,
				Board:        boardRegions(t, "Board context"),
				BoardTargets: targets,
				PanelPriors:  priors,
			})
			f.d.Index().Refresh()
			f.d.broker.wake(ringDep("overflowsession"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"panel": "p990"})
		default:
			http.Error(w, "unknown action", http.StatusBadRequest)
		}
	}))
	defer control.Close()

	// Preflight check: verify the real page renders the Option 1 kicker, paired card, and standalone overflow module.
	req, err := http.NewRequest(http.MethodGet, f.base+"/s/overflowsession?frame=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: wsi18n.CookieName, Value: "ko"})
	req.AddCookie(authCookie(t, f.d))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("preflight status = %d", resp.StatusCode)
	}
	bodyBytes, err := os.ReadFile(func() string {
		p := filepath.Join(t.TempDir(), "preflight.html")
		buf := new(strings.Builder)
		tmp := make([]byte, 4096)
		for {
			n, rerr := resp.Body.Read(tmp)
			if n > 0 {
				buf.Write(tmp[:n])
			}
			if rerr != nil {
				break
			}
		}
		_ = os.WriteFile(p, []byte(buf.String()), 0o600)
		return p
	}())
	if err != nil {
		t.Fatal(err)
	}
	pageHTML := string(bodyBytes)
	if !strings.Contains(pageHTML, "wbupdate-preview-kicker") {
		t.Fatalf("preflight missing wbupdate-preview-kicker")
	}
	if got := strings.Count(pageHTML, `class="wbupdate-pair"`); got != 2 {
		t.Fatalf("preflight want 2 paired cards, got %d", got)
	}
	if !strings.Contains(pageHTML, "wbupdate-preview-overflow-") {
		t.Fatalf("preflight missing wbupdate-preview-overflow module script tag")
	}

	visualOut := os.Getenv("WS_WBUPDATE_VISUAL_OUT")
	if visualOut != "" && !filepath.IsAbs(visualOut) {
		t.Fatal("WS_WBUPDATE_VISUAL_OUT must be an absolute path")
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	args := []string{"testdata/wbupdate-preview-overflow.browser.cjs", f.base, control.URL}
	if visualOut != "" {
		args = append(args, visualOut)
	}
	cmd := exec.CommandContext(ctx, node, args...)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("wbupdate preview overflow browser test failed: %v", err)
	}
}
