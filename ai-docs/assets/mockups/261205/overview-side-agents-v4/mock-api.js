/* Portable mock API adapter for Overview Side-Agents v4 interactive mockup.
 * Canonical A1 visual base + 1-row compressed ended-session badge array scenarios:
 *   1) topic-ticket-promo: 2 active ribbons + 4 ended badges
 *   2) topic-gallery-fix:  1 active ribbon  + 8 ended badges (+N overflow)
 *   3) topic-fe-archived:  0 active       + 3 ended badges (ultra-compact slim row)
 *   4) topic-mockup-v4:    1 active ribbon  + 0 ended badges
 *   5) topic-quiet-wait:   0 active       + 0 ended (empty scrim click-through)
 */
(function (global) {
  "use strict";

  var STORAGE_KEY = "ws.mock.overview_side_agents.v4";

  var INITIAL_TOPICS = [
    {
      id: "topic-ticket-promo",
      state: "implementing",
      quiet: false,
      title: "261204-unified-card-dashboard 티켓 승격 및 설계·완전성 검증",
      recap: "ticket-handler 리드와 Sage 설계 리뷰가 병렬 실행 중이며, 선행 완료·실패된 4개 종료 세션 이력이 하단 1행에 압축 표시됩니다.",
      timeAgo: "방금",
      badges: [
        { kind: "open", count: 1, label: "열린 질문 1" },
        { kind: "done", count: 3, label: "완료된 결정 3" }
      ],
      previewSnippet: {
        summary: "활성 2개 세션(ticket-handler + Sage 설계 리뷰)이 Phase 2 통합 카드 모델과 T0 호환성을 검증 중입니다. 선행 완료된 3건과 스키마 실패 1건은 종료 1행 배지로 압축되었습니다.",
        asks: [
          { id: "Q-518", status: "open", text: "종료 세션 1행 압축 시 V4-A 인라인 칩 어레이를 기본으로 확정할까요?" },
          { id: "Q-515", status: "done", text: "agent_relations + wslive.Agent RAM 스냅샷 0-IO 조합 확정" }
        ]
      },
      agents: [
        {
          id: "ag-ticket-handler",
          replyId: "th-unified-71a2",
          roleTag: "ticket-handler",
          label: "통합 카드 대시보드 티켓 핸들러 (Phase 2 조율)",
          harness: "claude",
          harnessLabel: "Claude Code",
          tier: "claude.medium",
          effort: "medium",
          model: "claude-sonnet-4-5",
          status: "running",
          phase: "thinking",
          phaseLabel: "생각 중",
          toolPreview: "ws/tickets.sage_gate · landing: \"ready\" 완전성 판정 통합 중",
          liveSnippet: "Sage 설계 리뷰 응답(T0 호환성 확인) 수신 대기 중 — 수신 즉시 ready/ 승격 처리 예정",
          worktree: "orbit-flint-harbor",
          branch: "impl/develop/unified-card-dashboard",
          dirty: { modified: 4, staged: 1, untracked: 0 },
          commits: 3,
          filesChanged: 5,
          ramMb: 44,
          contextTokens: 84000,
          contextWindow: 200000,
          compactionCount: 2,
          outputTps: 64.2,
          elapsedSec: 222,
          turns: 11,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 1, held: 0, latest: "from Sage 완전성 리뷰: Phase 1-3 AC 누락 없음 확인" },
          children: [
            {
              id: "ag-sage-design",
              parentId: "ag-ticket-handler",
              replyId: "ch-sage-design-9c01",
              roleTag: "sage",
              label: "Sage 설계 리뷰 (T0 호환성·아키텍처 감사)",
              harness: "codex",
              harnessLabel: "Codex CLI",
              tier: "codex.large",
              effort: "high",
              model: "gpt-5-codex",
              status: "running",
              phase: "tool",
              phaseLabel: "작업 중",
              toolPreview: "read_file · agents-plugin-tool/internal/wsdashboard/overview.js:110-260",
              liveSnippet: "wsagent.State JSON 직렬화 필드 추가 시 구버전 클라이언트 T0 투명성 확인 중",
              worktree: "read-only",
              branch: "read-only",
              dirty: { modified: 0, staged: 0, untracked: 0 },
              commits: 0,
              filesChanged: 0,
              ramMb: 28,
              contextTokens: 30720,
              contextWindow: 128000,
              compactionCount: 0,
              outputTps: 78.5,
              elapsedSec: 78,
              turns: 4,
              execJobs: { running: 0, failed: 0, summary: "" },
              mail: { unread: 0, held: 0, latest: "" }
            }
          ]
        }
      ],
      endedAgents: [
        {
          id: "ag-sage-complete",
          parentId: "ag-ticket-handler",
          replyId: "ch-sage-comp-44b8",
          roleTag: "sage",
          shortRole: "완전성",
          shortMetric: "완료 · 리뷰",
          label: "Sage 완전성 리뷰 (수용 기준·테스트 매핑)",
          harness: "agy",
          harnessLabel: "Antigravity",
          tier: "agy.medium",
          effort: "medium",
          model: "gemini-2.5-pro",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "2분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: 티켓 Phase 1–3 수용 기준 검증 완료 · 누락 항목 없음",
          liveSnippet: "verdict: pass — 3개 Phase 모두 테스트 파일과 1:1 매핑 및 롤백 절차 확인됨",
          worktree: "read-only",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          filesChanged: 0,
          ramMb: 14,
          contextTokens: 38000,
          contextWindow: 200000,
          compactionCount: 0,
          outputTps: 0,
          elapsedSec: 54,
          turns: 3,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-arch-probe",
          replyId: "ch-probe-20f1",
          roleTag: "explore",
          shortRole: "탐색",
          shortMetric: "완료 · 구조",
          label: "Overview 상태 직렬화 경로 탐색 워커",
          harness: "werk",
          harnessLabel: "Werkschaft",
          tier: "werk.small",
          effort: "low",
          model: "werk-fast",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "5분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: wslive/state.go 및 frontend/overview.ts 호출부 14곳 매핑 완료",
          liveSnippet: "SnapshotBuilder() 내 0-IO 메모리 조인 경로 정리 보고서 전달 완료",
          worktree: "read-only",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          filesChanged: 0,
          ramMb: 12,
          contextTokens: 35840,
          contextWindow: 128000,
          compactionCount: 1,
          outputTps: 0,
          elapsedSec: 78,
          turns: 4,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-reviewer-corr",
          replyId: "ch-rev-corr-18e5",
          roleTag: "reviewer",
          shortRole: "코드리뷰",
          shortMetric: "완료 · 2커밋",
          label: "독립 코드 리뷰어 R1 (correctness · 동시성 안전)",
          harness: "codex",
          harnessLabel: "Codex CLI",
          tier: "codex.large",
          effort: "high",
          model: "gpt-5-codex",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "8분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: overview_test.go 동시성 계약 검증 통과 · Critical 0건",
          liveSnippet: "라운드 1 리뷰 완료 — RWMutex 락 경합 없음, Minor 스타일 1건 코멘트",
          worktree: "orbit-flint-harbor",
          branch: "impl/develop/unified-card-dashboard",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 2,
          filesChanged: 3,
          ramMb: 22,
          contextTokens: 42240,
          contextWindow: 128000,
          compactionCount: 1,
          outputTps: 0,
          elapsedSec: 125,
          turns: 5,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-schema-lint",
          replyId: "ch-lint-66a3",
          roleTag: "audit",
          shortRole: "스키마",
          shortMetric: "실패 · 검증",
          label: "티켓 프론트매터·JSON 스키마 사전 검증기",
          harness: "claude",
          harnessLabel: "Claude Code",
          tier: "claude.small",
          effort: "low",
          model: "claude-haiku-4-5",
          status: "failed",
          outcome: "failed",
          ended: true,
          endedAgo: "11분 전 종료",
          phase: "idle",
          phaseLabel: "실패 · 종료",
          toolPreview: "exec_shell · ws/tickets.verify (exit 1 · legacy_slot 필드 누락)",
          liveSnippet: "Phase 2 초안의 compat_tier 미기재로 실패 종료 — 핸들러가 수정 후 후속 검증 진행",
          worktree: "orbit-flint-harbor",
          branch: "impl/develop/unified-card-dashboard",
          dirty: { modified: 1, staged: 0, untracked: 0 },
          commits: 0,
          filesChanged: 1,
          ramMb: 15,
          contextTokens: 58000,
          contextWindow: 128000,
          compactionCount: 1,
          outputTps: 0,
          elapsedSec: 49,
          turns: 3,
          execJobs: { running: 0, failed: 1, summary: "ws/tickets.verify (exit 1)" },
          mail: { unread: 0, held: 0, latest: "" }
        }
      ]
    },
    {
      id: "topic-gallery-fix",
      state: "implementing",
      quiet: false,
      title: "갤러리 패널 폭 깨짐 수정 및 Chromium E2E 회귀 테스트",
      recap: "활성 수정 워커 1개가 실행 중이며, 선행 스냅샷·CSS 추적·회귀 테스트 등 종료 세션 8건이 단일 행 +N 오버플로로 압축됩니다.",
      timeAgo: "1분 전",
      badges: [
        { kind: "open", count: 1, label: "열린 질문 1" },
        { kind: "ack", count: 1, label: "확인됨 1" }
      ],
      previewSnippet: {
        summary: "gallery-width 패치 워커가 실행 중입니다. 이전 8개 종료 세션(실사 3건, 단위 테스트 실패 1건, CSS 추적/리뷰/폴백 검증 등)은 1행 배지 + 오버플로 팝오버로 조회할 수 있습니다.",
        asks: [
          { id: "Q-512", status: "open", text: "1040px 2-col 전환 시 #bgal 숨김 트랜지션 지연을 제거할까요?" }
        ]
      },
      agents: [
        {
          id: "ag-fix-gallery",
          replyId: "ch-fix-81c4",
          roleTag: "worker",
          label: "갤러리 폭 버그수정 및 CSS 그리드 패치 워커",
          harness: "codex",
          harnessLabel: "Codex CLI",
          tier: "codex.large",
          effort: "high",
          model: "gpt-5-codex",
          status: "running",
          phase: "tool",
          phaseLabel: "작업 중",
          toolPreview: "exec_shell · go test ./internal/wsdashboard -run TestGalleryWidth",
          liveSnippet: "=== RUN TestGalleryWidth_ResponsiveTabs — 1280px/1440px/1680px 그리드 단언 실행 중",
          worktree: "cedar-prism-latch",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 3, staged: 0, untracked: 1 },
          commits: 5,
          filesChanged: 6,
          ramMb: 62,
          contextTokens: 156000,
          contextWindow: 200000,
          compactionCount: 4,
          outputTps: 96.4,
          elapsedSec: 134,
          turns: 18,
          execJobs: { running: 1, failed: 0, summary: "go test ./internal/wsdashboard -run TestGalleryWidth" },
          mail: { unread: 0, held: 0, latest: "" }
        }
      ],
      endedAgents: [
        {
          id: "ag-e2e-1280",
          replyId: "ch-e2e-1280",
          roleTag: "tester",
          shortRole: "1280실사",
          shortMetric: "완료 · 실사",
          label: "Chromium 1280px 다크/라이트 스냅샷 실사",
          harness: "agy",
          harnessLabel: "Antigravity",
          tier: "agy.medium",
          effort: "medium",
          model: "gemini-2.5-pro",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "3분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: 1280×800 스크린샷 캡처 및 바운딩 박스 검증 통과",
          liveSnippet: "#bgal 4열→3열 전환 시 min-width 겹침 0건, 콘솔 에러 0건 확인",
          worktree: "cedar-prism-latch",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 1,
          filesChanged: 2,
          ramMb: 19,
          contextTokens: 76000,
          contextWindow: 200000,
          compactionCount: 1,
          outputTps: 0,
          elapsedSec: 72,
          turns: 6,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-e2e-1440",
          replyId: "ch-e2e-1440",
          roleTag: "tester",
          shortRole: "1440실사",
          shortMetric: "완료 · 실사",
          label: "Chromium 1440px 4열 프리뷰 스테이지 실사",
          harness: "agy",
          harnessLabel: "Antigravity",
          tier: "agy.medium",
          effort: "medium",
          model: "gemini-2.5-pro",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "6분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: 1440×900 Quick Look 패널 폭 클램프 검증 완료",
          liveSnippet: "우측 프리뷰 패널 340~370px 범위 안정 유지 확인",
          worktree: "cedar-prism-latch",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 1,
          filesChanged: 1,
          ramMb: 17,
          contextTokens: 62000,
          contextWindow: 200000,
          compactionCount: 0,
          outputTps: 0,
          elapsedSec: 58,
          turns: 4,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-go-assert-fail",
          replyId: "ch-go-fail-11a",
          roleTag: "tester",
          shortRole: "단언실패",
          shortMetric: "실패 · 테스트",
          label: "Go 템플릿 폭 회귀 단언 초안 실행기",
          harness: "codex",
          harnessLabel: "Codex CLI",
          tier: "codex.medium",
          effort: "medium",
          model: "gpt-5-codex",
          status: "failed",
          outcome: "failed",
          ended: true,
          endedAgo: "9분 전 종료",
          phase: "idle",
          phaseLabel: "실패 · 종료",
          toolPreview: "exec_shell · go test ./internal/wsdashboard (FAIL: TestGalleryMinWidth)",
          liveSnippet: "minmax(300px, 370px) 미적용 상태에서 폭 284px로 축소되어 테스트 실패 종료",
          worktree: "cedar-prism-latch",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          filesChanged: 1,
          ramMb: 21,
          contextTokens: 65280,
          contextWindow: 128000,
          compactionCount: 1,
          outputTps: 0,
          elapsedSec: 95,
          turns: 8,
          execJobs: { running: 0, failed: 1, summary: "go test (TestGalleryMinWidth FAIL)" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-css-bisect",
          replyId: "ch-css-bisect",
          roleTag: "explore",
          shortRole: "CSS추적",
          shortMetric: "완료 · 탐색",
          label: "CSS Grid min-width:auto 원인 커밋 이진 탐색기",
          harness: "werk",
          harnessLabel: "Werkschaft",
          tier: "werk.small",
          effort: "low",
          model: "werk-fast",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "14분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: dashboard-shell.css:218 회귀 커밋 4a81c0d 특정 완료",
          liveSnippet: "minmax(0, 1fr) 대신 1fr 사용으로 인한 그리드 트랙 팽창 원인 규명",
          worktree: "read-only",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          filesChanged: 0,
          ramMb: 11,
          contextTokens: 28160,
          contextWindow: 128000,
          compactionCount: 0,
          outputTps: 0,
          elapsedSec: 41,
          turns: 3,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-rev-patch",
          replyId: "ch-rev-patch",
          roleTag: "reviewer",
          shortRole: "리뷰",
          shortMetric: "완료 · 리뷰",
          label: "그리드 CSS 패치 및 스크롤바 클리핑 리뷰어",
          harness: "claude",
          harnessLabel: "Claude Code",
          tier: "claude.medium",
          effort: "medium",
          model: "claude-sonnet-4-5",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "18분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: overflow:clip 적용 및 sticky 헤더 모서리 누수 없음 확인",
          liveSnippet: "dashboard-style.md sticky 규칙 100% 준수 확인 (Critical 0)",
          worktree: "cedar-prism-latch",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 2,
          filesChanged: 2,
          ramMb: 24,
          contextTokens: 88000,
          contextWindow: 200000,
          compactionCount: 1,
          outputTps: 0,
          elapsedSec: 110,
          turns: 7,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-dom-audit",
          replyId: "ch-dom-audit",
          roleTag: "audit",
          shortRole: "DOM감사",
          shortMetric: "완료 · 4→2열",
          label: "4열→2열 반응형 브레이크포인트 DOM 감사기",
          harness: "werk",
          harnessLabel: "Werkschaft",
          tier: "werk.small",
          effort: "low",
          model: "werk-fast",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "22분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: 1560/1120/760px 경계 전환 시 포커스 유실 0건 확인",
          liveSnippet: "ResizeObserver 디바운스 지연 0프레임 동기 검증",
          worktree: "read-only",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          filesChanged: 0,
          ramMb: 10,
          contextTokens: 34560,
          contextWindow: 128000,
          compactionCount: 0,
          outputTps: 0,
          elapsedSec: 47,
          turns: 3,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-mobile-chk",
          replyId: "ch-mob-chk",
          roleTag: "tester",
          shortRole: "1열폴백",
          shortMetric: "완료 · 폴백",
          label: "640px 1열 인라인 폴백 레이아웃 검증기",
          harness: "agy",
          harnessLabel: "Antigravity",
          tier: "agy.small",
          effort: "low",
          model: "gemini-2.5-flash",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "27분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: 1열 카드 내부 인라인 리본 및 터치 타겟 크기 통과",
          liveSnippet: "360px 최소 폭에서도 가로 스크롤바 미발생 확인",
          worktree: "cedar-prism-latch",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 1,
          filesChanged: 1,
          ramMb: 13,
          contextTokens: 36000,
          contextWindow: 200000,
          compactionCount: 0,
          outputTps: 0,
          elapsedSec: 34,
          turns: 2,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-reflow-prof",
          replyId: "ch-reflow-prof",
          roleTag: "worker",
          shortRole: "프로파일",
          shortMetric: "완료 · 리플로우",
          label: "Overview 스크롤 리플로우 성능 프로파일러",
          harness: "codex",
          harnessLabel: "Codex CLI",
          tier: "codex.medium",
          effort: "medium",
          model: "gpt-5-codex",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "31분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: 120fps 스크롤 프레임 버짓(2.1ms/frame) 계측 완료",
          liveSnippet: "forced synchronous layout 0회 확인 후 종료",
          worktree: "cedar-prism-latch",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          filesChanged: 1,
          ramMb: 18,
          contextTokens: 44800,
          contextWindow: 128000,
          compactionCount: 1,
          outputTps: 0,
          elapsedSec: 68,
          turns: 5,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        }
      ]
    },
    {
      id: "topic-fe-archived",
      state: "awaiting-confirmation",
      quiet: false,
      title: "프론트엔드 TypeScript 번들 빌드 및 임베드 자산 동기화",
      recap: "실행 중인 세션이 없어 종료 세션 3건(실패 1 · 완료 2)만 초슬림 1행으로 표시되며 토픽 행 높이가 늘어나지 않습니다.",
      timeAgo: "9분 전",
      badges: [
        { kind: "open", count: 1, label: "열린 질문 1" },
        { kind: "held", count: 1, label: "보류 1" }
      ],
      previewSnippet: {
        summary: "빌드 워커가 TS2345 타입 오류로 실패 종료되었고, 탐색기와 자산 감사기 2건이 완료되었습니다. 활성 세션 0개 상태에서도 종료 이력 3건이 1행으로 슬림하게 유지됩니다.",
        asks: [
          { id: "Q-504", status: "open", text: "AgentRelationRow nullable 가드 추가 후 프론트엔드 번들을 재빌드할까요?" }
        ]
      },
      agents: [],
      endedAgents: [
        {
          id: "ag-fe-build-fail",
          replyId: "ch-febld-39c0",
          roleTag: "worker",
          shortRole: "빌드",
          shortMetric: "실패 · 빌드",
          label: "프론트엔드 TypeScript 번들 빌드 워커",
          harness: "claude",
          harnessLabel: "Claude Code",
          tier: "claude.medium",
          effort: "medium",
          model: "claude-sonnet-4-5",
          status: "failed",
          outcome: "failed",
          ended: true,
          endedAgo: "9분 전 종료",
          phase: "idle",
          phaseLabel: "실패 · 종료",
          toolPreview: "exec_shell · npm run build:dashboard (exit 2 · TS2345 overview_bay.ts:142)",
          liveSnippet: "error TS2345: Argument of type 'AgentRelationRow | undefined' is not assignable to parameter of type 'AgentNode'.",
          worktree: "lumen-slate-anvil",
          branch: "impl/develop/fe-overview-bay",
          dirty: { modified: 2, staged: 0, untracked: 1 },
          commits: 7,
          filesChanged: 9,
          ramMb: 51,
          contextTokens: 174000,
          contextWindow: 200000,
          compactionCount: 5,
          outputTps: 0,
          elapsedSec: 249,
          turns: 24,
          execJobs: { running: 0, failed: 1, summary: "npm run build:dashboard (exit 2)" },
          mail: { unread: 2, held: 0, latest: "from explore: AgentRelationRow 타입 정의 위치 전달" }
        },
        {
          id: "ag-fe-explore",
          replyId: "ch-exp-77d1",
          roleTag: "explore",
          shortRole: "타입탐색",
          shortMetric: "완료 · 탐색",
          label: "TypeScript wslive 타입 계약 탐색기",
          harness: "werk",
          harnessLabel: "Werkschaft",
          tier: "werk.small",
          effort: "low",
          model: "werk-fast",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "10분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: frontend/src/types/wslive.ts:44 정의 위치 전달 완료",
          liveSnippet: "parentId?: string 필드 누락으로 strictNullChecks 오류 발생 확인",
          worktree: "read-only",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          filesChanged: 0,
          ramMb: 16,
          contextTokens: 20480,
          contextWindow: 128000,
          compactionCount: 0,
          outputTps: 0,
          elapsedSec: 46,
          turns: 3,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-fe-assets",
          replyId: "ch-asset-15c2",
          roleTag: "audit",
          shortRole: "자산동기",
          shortMetric: "완료 · 임베드",
          label: "go:embed 생성 자산 해시 무결성 감사기",
          harness: "agy",
          harnessLabel: "Antigravity",
          tier: "agy.small",
          effort: "low",
          model: "gemini-2.5-flash",
          status: "closed",
          outcome: "completed",
          ended: true,
          endedAgo: "12분 전 종료",
          phase: "idle",
          phaseLabel: "완료 · 종료",
          toolPreview: "마지막 턴: generated_assets.go SHA-256 매니페스트 정합성 검증 완료",
          liveSnippet: "이전 빌드 산출물 해시 일치 확인 후 안전 종료",
          worktree: "read-only",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          filesChanged: 0,
          ramMb: 11,
          contextTokens: 24320,
          contextWindow: 128000,
          compactionCount: 0,
          outputTps: 0,
          elapsedSec: 31,
          turns: 2,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        }
      ]
    },
    {
      id: "topic-mockup-v4",
      state: "discussing",
      quiet: false,
      title: "Overview 좌측 스크림 에이전트 베이 v4 (종료 세션 1행 압축)",
      recap: "A1 정돈 톤을 표준으로 채택하고 종료 세션 1행 배지 어레이(V4-A / V4-B)와 +N 오버플로 퀵 인스펙터를 구현 중.",
      timeAgo: "방금",
      badges: [
        { kind: "open", count: 1, label: "열린 질문 1" },
        { kind: "done", count: 2, label: "완료된 결정 2" }
      ],
      previewSnippet: {
        summary: "활성 세션 1개만 실행 중이고 종료된 이력이 없는 토픽입니다. 하단 종료 행 없이 깔끔한 단일 A1 광폭 리본으로 표시됩니다.",
        asks: [
          { id: "Q-524", status: "open", text: "V4-A(인라인 칩 어레이)와 V4-B(아이콘·도트 초압축 필 + 호버 확장) 중 기본 밀도를 확정할까요?" }
        ]
      },
      agents: [
        {
          id: "ag-mockup-v4",
          replyId: "ch-mockv4-92d0",
          roleTag: "mockup",
          label: "Overview v4 종료 세션 1행 압축 목업 워커",
          harness: "agy",
          harnessLabel: "Antigravity",
          tier: "agy.medium",
          effort: "high",
          model: "gemini-2.5-pro",
          status: "running",
          phase: "replying",
          phaseLabel: "응답 중",
          toolPreview: "edit_file · ai-docs/assets/mockups/261205/overview-side-agents-v4/app.js",
          liveSnippet: "1280px/1440px 다크·라이트 헤드리스 Chromium 레이아웃 및 +N 팝오버 검증 준비 중",
          worktree: "blatancy-accurate-outclass",
          branch: "impl/develop/mockup-overview-side-agents-v4",
          dirty: { modified: 4, staged: 0, untracked: 4 },
          commits: 1,
          filesChanged: 4,
          ramMb: 38,
          contextTokens: 54000,
          contextWindow: 200000,
          compactionCount: 1,
          outputTps: 112.8,
          elapsedSec: 94,
          turns: 6,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 1, held: 0, latest: "from lead: A1 정돈 톤 유지 + 종료 세션 1행 배지 어레이 반영" }
        }
      ],
      endedAgents: []
    },
    {
      id: "topic-quiet-wait",
      state: "waiting",
      quiet: true,
      title: "워크트리 풀 유휴 회수 임계값 45분 상향 (다음 마이너 보류)",
      recap: "활성·종료 에이전트가 모두 없는 보류 토픽입니다. 좌측 스크림 빈 공간 클릭-스루로 Overview가 즉시 닫힙니다.",
      timeAgo: "34분 전",
      badges: [
        { kind: "held", count: 1, label: "보류 1" }
      ],
      previewSnippet: {
        summary: "이 토픽에는 활성 또는 종료된 세션이 없습니다. 좌측 스크림의 빈 영역을 클릭하면 그대로 스크림 클릭-스루로 동작합니다.",
        asks: []
      },
      agents: [],
      endedAgents: []
    }
  ];

  var CONVO_MESSAGES = [
    {
      role: "user",
      time: "08:38",
      text: "v3 A1 정돈 톤 아주 깔끔하네! 이걸 정식 베이스로 확정하자. 다만 토픽마다 최근 종료된 세션도 같이 보여야 '이 토픽에 몇 개 세션이 붙어서 일했는지' 한눈에 파악되는데, 활성 리본처럼 세로로 쌓으면 카드 높이가 끝없이 커져. 종료 세션은 1행 배지 어레이로 딱 한 줄로만 압축해줘."
    },
    {
      role: "lead",
      time: "08:41",
      title: "v4 종료 세션 1행 압축 설계 반영 사항",
      body: "승인된 A1 정돈 톤 와이드 리본을 그대로 유지하면서, 토픽별 종료 세션을 고정 높이 단일 행(28px)으로 압축하는 v4를 구성했습니다.",
      bullets: [
        "활성 세션: 기존 A1 3단 광폭 텔레메트리 리본으로 시인성 유지",
        "종료 세션 1행 압축: 총 세션 수·종료 수 요약 + V4-A(인라인 칩) / V4-B(아이콘·도트 초압축 + 호버 확장) 비교 전환",
        "8개 이상 종료 세션 시 단일 행 +N 오버플로 필 자동 산출 (세로 줄바꿈 0건)",
        "종료 배지 및 +N 필 클릭 시 동일한 Quick Inspector 팝오버에서 요약·커밋·압축·컨텍스트 링·소요 시간 확인"
      ]
    },
    {
      role: "user",
      time: "08:45",
      text: "활성 2+종료 4, 활성 1+종료 8, 활성 0+종료 3, 활성 1+종료 0 시나리오를 다 넣어서 1280px, 1440px 다크/라이트로 확인하자."
    }
  ];

  var RAIL_WORKTREES = [
    {
      branch: "develop",
      workflow: "lead",
      sessions: [
        { id: "lead-main", name: "Werkschaft 통합 리드", harness: "agy", active: true, running: true, act: "작업 중" },
        { id: "th-unified-71a2", name: "통합 카드 티켓 핸들러", harness: "claude", active: false, running: true, isChild: true, act: "생각 중" },
        { id: "ch-sage-design-9c01", name: "Sage 설계 리뷰", harness: "codex", active: false, running: true, isChild: true, act: "작업 중" }
      ]
    },
    {
      branch: "impl/develop/fix-gallery-width",
      workflow: "bugfix",
      sessions: [
        { id: "ch-fix-81c4", name: "갤러리 폭 버그수정", harness: "codex", active: false, running: true, act: "작업 중" }
      ]
    },
    {
      branch: "impl/develop/mockup-overview-side-agents-v4",
      workflow: "mockup",
      sessions: [
        { id: "ch-mockv4-92d0", name: "Overview v4 목업 워커", harness: "agy", active: false, running: true, act: "응답 중" }
      ]
    },
    {
      branch: "impl/develop/fe-overview-bay",
      workflow: "build",
      sessions: [
        { id: "ch-febld-39c0", name: "TS 번들 빌드 (종료)", harness: "claude", active: false, failed: true, act: "실패" }
      ]
    }
  ];

  function clone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  function createAdapter() {
    var topics = clone(INITIAL_TOPICS);
    var listeners = [];

    function loadPrefs() {
      try {
        var raw = global.localStorage && global.localStorage.getItem(STORAGE_KEY);
        return raw ? JSON.parse(raw) : {};
      } catch (_) {
        return {};
      }
    }

    function savePrefs(patch) {
      try {
        if (!global.localStorage) return;
        var cur = loadPrefs();
        Object.keys(patch).forEach(function (k) { cur[k] = patch[k]; });
        global.localStorage.setItem(STORAGE_KEY, JSON.stringify(cur));
      } catch (_) {}
    }

    function emit(event, payload) {
      listeners.forEach(function (fn) {
        try { fn(event, payload); } catch (_) {}
      });
    }

    function forEachAgent(cb) {
      topics.forEach(function (t) {
        (t.agents || []).forEach(function (ag) {
          cb(ag, t, null, false);
          (ag.children || []).forEach(function (ch) {
            cb(ch, t, ag, false);
          });
        });
        (t.endedAgents || []).forEach(function (ea) {
          var parent = null;
          if (ea.parentId) {
            for (var i = 0; i < (t.agents || []).length; i++) {
              if (t.agents[i].id === ea.parentId) { parent = t.agents[i]; break; }
            }
          }
          cb(ea, t, parent, true);
        });
      });
    }

    function findAgentInternal(agentId) {
      var found = null;
      forEachAgent(function (ag, t, parent, isEnded) {
        if (!found && ag.id === agentId) {
          found = { agent: ag, topic: t, parent: parent, isEnded: isEnded };
        }
      });
      return found;
    }

    function totalRamMb() {
      var sum = 0;
      forEachAgent(function (ag, _t, _p, isEnded) {
        if (!isEnded) sum += ag.ramMb || 0;
      });
      return sum;
    }

    return {
      getSnapshot: function () {
        return {
          topics: clone(topics),
          messages: clone(CONVO_MESSAGES),
          rail: clone(RAIL_WORKTREES),
          totalRamMb: totalRamMb(),
          prefs: loadPrefs()
        };
      },
      savePrefs: savePrefs,
      totalRamMb: totalRamMb,
      tickElapsed: function () {
        var changed = false;
        forEachAgent(function (ag, _t, _p, isEnded) {
          if (!isEnded && ag.status === "running") {
            ag.elapsedSec += 1;
            if (ag.outputTps > 0) {
              var delta = ((ag.elapsedSec % 3) - 1) * 1.4;
              ag.outputTps = Math.max(24, Math.round((ag.outputTps + delta) * 10) / 10);
            }
            changed = true;
          }
        });
        if (changed) emit("tick", { topics: clone(topics) });
      },
      interruptOrResumeAgent: function (agentId) {
        var f = findAgentInternal(agentId);
        if (!f) return null;
        var ag = f.agent;
        var topic = f.topic;
        var action = "interrupted";

        if (f.isEnded) {
          // Re-open ended session into active list
          action = "reopened";
          topic.endedAgents = (topic.endedAgents || []).filter(function (x) { return x.id !== ag.id; });
          ag.ended = false;
          ag.status = "running";
          ag.phase = "tool";
          ag.phaseLabel = "작업 중";
          ag.outputTps = 72.4;
          ag.turns = (ag.turns || 1) + 1;
          ag.toolPreview = "세션 재개됨 — " + ag.toolPreview.replace(/^마지막 턴:\s*/, "");
          topic.agents = topic.agents || [];
          topic.agents.push(ag);
        } else if (ag.status === "running") {
          ag._savedPhase = ag.phase;
          ag._savedPhaseLabel = ag.phaseLabel;
          ag._savedTool = ag.toolPreview;
          ag._savedTps = ag.outputTps;
          ag.status = "idle";
          ag.phase = "idle";
          ag.phaseLabel = "대기";
          ag.toolPreview = "턴 중단됨 — " + ag.toolPreview;
          ag.outputTps = 0;
          if (ag.execJobs && ag.execJobs.running > 0) {
            ag.execJobs.running = 0;
          }
        } else {
          action = "resumed";
          ag.status = "running";
          ag.phase = ag._savedPhase || "tool";
          ag.phaseLabel = ag._savedPhaseLabel || "작업 중";
          if (ag._savedTool) ag.toolPreview = ag._savedTool;
          ag.outputTps = ag._savedTps || 84.5;
          ag.turns = (ag.turns || 1) + 1;
        }
        emit("topics:updated", { topics: clone(topics) });
        return { action: action, agent: clone(ag), topic: clone(topic) };
      },
      findAgent: function (agentId) {
        var f = findAgentInternal(agentId);
        if (!f) return null;
        return {
          agent: clone(f.agent),
          topic: clone(f.topic),
          parent: f.parent ? clone(f.parent) : null,
          isEnded: f.isEnded
        };
      },
      findTopic: function (topicId) {
        for (var i = 0; i < topics.length; i++) {
          if (topics[i].id === topicId) return clone(topics[i]);
        }
        return null;
      },
      jumpToTopic: function (topicId) {
        var topic = this.findTopic(topicId);
        return { ok: !!topic, topic: topic };
      },
      jumpToConversation: function (agentId) {
        var f = findAgentInternal(agentId);
        if (!f) return { ok: false };
        return {
          ok: true,
          replyId: f.agent.replyId,
          agent: clone(f.agent),
          topic: clone(f.topic),
          isEnded: f.isEnded
        };
      },
      subscribe: function (fn) {
        if (typeof fn === "function") listeners.push(fn);
        return function () {
          listeners = listeners.filter(function (f) { return f !== fn; });
        };
      }
    };
  }

  global.MockOverviewV4Api = createAdapter();
})(window);
