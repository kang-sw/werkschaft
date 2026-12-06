/* Fixtures only. mock-api.js is the single consumer; UI code never reads this. */
window.CQ_FIXTURES = {
  /* miniRid = the per-lead mini-assistant session hosted by the compact iframe;
     parentReplyId = Parent.ReplyID, the ONLY digest mail recipient (2544)=a. */
  lead: { harness: "Claude", tier: "small", session: "아트", miniRid: "mini-art-7f3", parentReplyId: "id:art-lead-4f2" },
  harnesses: ["Claude", "Codex", "Gemini"],
  topics: [
    { id: "rig-studio-wave1", title: "Rig Studio Wave 1 머지 정리", status: "진행", tone: "primary", sub: "7 entries · 최근 e7657" },
    { id: "skybox-scenery", title: "스카이박스 · 씬 배경 팩", status: "대기", tone: "warn", sub: "Companion 시각 요소 · T1 상한" },
    { id: "ctrl-k-rework", title: "Ctrl+K 중앙 모달 재설계", status: "진행", tone: "primary", sub: "mockup 261206" },
    { id: "inbox-rail-fix", title: "세션 레일 열린 ask 투영 수정", status: "완료", tone: "ok", sub: "e47f5ac63 머지됨" },
    { id: "release-compat", title: "릴리스 호환성 T0–T4 점검", status: "검토", tone: "warn", sub: "5 open (nn)" }
  ],
  panels: [
    { id: "p-rig-gizmo", title: "Rig Studio 기즈모 선택 SoT 다이어그램", status: "패널", tone: "muted", sub: "rig-studio-wave1" },
    { id: "p-sky-moodboard", title: "스카이 무드보드 (SVG)", status: "패널", tone: "muted", sub: "skybox-scenery" },
    { id: "p-ctrlk", title: "Ctrl+K 팝업 mockup", status: "패널", tone: "muted", sub: "ctrl-k-rework" }
  ],
  asks: [
    { id: 2541, title: "Clip V2 sentinel 기본값을 0으로 고정할까요?", status: "open", tone: "warn", sub: "rig-studio-wave1 · 리드 대기 2h" },
    { id: 2547, title: "Ctrl+K 재사용 아키텍처: Option A+", status: "answered", tone: "ok", sub: "ctrl-k-rework · =c 확정" },
    { id: 2552, title: "Ctrl+K 기본 입력: 하이브리드 vs 채팅 전용", status: "answered", tone: "ok", sub: "ctrl-k-rework · =a 하이브리드" },
    { id: 2530, title: "rig 프리뷰 FPS 상한", status: "answered", tone: "ok", sub: "답변됨 · 60fps" }
  ],
  tickets: [
    { id: "T-2518", title: "Companion 장식 기능 T1 상한 정책", status: "ready", tone: "primary", sub: "policy · cosmetic-avatar-max-t1" },
    { id: "T-2561", title: "Ctrl+K 단일 소유자 + 미니 어시스턴트", status: "todo", tone: "warn", sub: "dashboard · Option A+ (2547)=c" },
    { id: "T-2549", title: "prose-writer 플레이북 · 디자인 그룹 UI 확장", status: "ready", tone: "primary", sub: "docs · playbook" },
    { id: "T-2533", title: "Rig Studio Wave 2 인터랙티브 목업", status: "done", tone: "ok", sub: "mockup · 29998802d" }
  ],
  entries: [
    { id: "e7657", title: "Wave 1 머지 보고 (661cfa735)", sub: "rig-studio-wave1 · 라인 12" },
    { id: "e7640", title: "gizmo Selection SoT guard 리뷰 결과", sub: "rig-studio-wave1 · 라인 4" }
  ],
  sessions: [
    { id: "s-art", kind: "lead", title: "아트", status: "lead", tone: "primary", sub: "리드 · Claude · 작업 중 · 열린 ask 3", detail: "role: lead\nharness: Claude\nmini: mini-art-7f3\nparent: id:art-lead-4f2" },
    { id: "s-mira", kind: "lead", title: "미라", status: "lead", tone: "primary", sub: "리드 · Codex · 대기", detail: "role: lead\nharness: Codex\nmini: mini-mira-2c1" },
    { id: "s-sub1", kind: "sub", title: "worker · even-preformed-subway", status: "sub", tone: "muted", sub: "서브에이전트 · mockup-writer · 실행 중", detail: "role: subagent\nplaybook: mockup-writer\nparent: 아트" },
    { id: "s-sub2", kind: "sub", title: "reviewer · code-review-fit", status: "sub", tone: "muted", sub: "서브에이전트 · 대기", detail: "role: subagent\nplaybook: code-review-fit\nparent: 미라" }
  ],
  commands: [
    { id: "c1", icon: "⟳", title: "데몬 리로드", sub: "daemon.reload · 확인 필요", keys: "" },
    { id: "c2", icon: "◐", title: "다크/라이트 테마 전환", sub: "theme.toggle", keys: "Alt+T" },
    { id: "c3", icon: "◈", title: "Rig Studio 열기", sub: "companion.rigStudio.open", keys: "" },
    { id: "c4", icon: "⚙", title: "설정: 에이전트 티어 라우팅", sub: "settings › agents › tiers", keys: "" },
    { id: "c5", icon: "⚙", title: "설정: 컴패니언 아바타 표시", sub: "settings › companion", keys: "" },
    { id: "c6", icon: "▣", title: "새 세션 시작", sub: "session.new", keys: "Ctrl+N" }
  ],
  files: [
    { id: "f1", title: "wsdashboard/assets/dashboard-compact-composer.css", sub: "CSS · .ccomp .cc-well .cc-input .cc-send", body: ".ccomp .cc-well { background: var(--cc-well);\n  border-radius: 10px; padding: 2px 10px; }\n.ccomp .cc-send { width: 34px; border-radius: 10px; }" },
    { id: "f2", title: "wsdashboard/assets/dashboard-composer-ucmd.css", sub: "CSS · .ucmd-card .uc-row .uc-body", body: ".uc-row { display: flex; height: 40px;\n  padding: 0 8px 0 10px; border-radius: 10px; }" },
    { id: "f3", title: "wsdashboard/assets/dashboard-conversation.css", sub: "CSS · .conv .msg .bub", body: ".conv { display: flex; flex-direction: column; gap: 10px; }\n.msg.user .bub { border-radius: 12px 12px 4px 12px; }" },
    { id: "f4", title: "ai-docs/manuals/dashboard-style.md", sub: "Markdown · 12 KB", body: "# Dashboard & Mockup Visual Style Guide\n\n## 1. Design Philosophy: Seamless, Low-Contrast,\nBorderless Material Tonal Surfaces" },
    { id: "f5", title: "ai-docs/manuals/companion-pet-rigging.md", sub: "Markdown · 15 KB", body: "# Companion pet rigging\n\nClip V2 sentinel defaults, VRM manifests\nand Rig Studio authoring previews." }
  ],
  symbols: [
    { id: "g1", file: "dashboard-compact-composer.js", line: 258, text: "WsCompactComposer.create → .cc-well / .cc-input", ctx: ["var well = inst.well = mk(doc, \"div\", \"cc-well\");", "var ta = inst.ta = mk(doc, \"textarea\", \"cc-input\");", "well.append(ta);"] },
    { id: "g2", file: "dashboard-composer-ucmd-card.js", line: 41, text: "ucmdBuildCard(c) → .uc-item.ucmd-card > .uc-row > .uc-body", ctx: ["function ucmdBuildCard(c) {", "  var el = ucmdMk(\"div\", \"uc-item ucmd-card\");", "  var row = ucmdMk(\"div\", \"uc-row\");"] },
    { id: "g3", file: "dashboard-conv-turns.css", line: 2, text: ".d-turn { align-self: stretch; min-width: 0; }", ctx: ["/* Collapsed turn tool summary */", ".d-turn { align-self: stretch; min-width: 0; }", ".d-turn > summary.d-turn-sum { … }"] }
  ],
  conv: [
    { id: "v1", session: "아트", when: "오늘 17:42", text: "Rig Studio gizmo 선택이 두 군데 상태를 갖고 있어서 Selection SoT guard를 추가했습니다.", ref: "e7640" },
    { id: "v2", session: "미라", when: "어제 21:10", text: "스카이박스 팩은 T1 상한이라 daemon crash 위험이 없으면 patch로 처리합니다.", ref: "T-2518" },
    { id: "v3", session: "아트", when: "어제 14:03", text: "Ctrl+K 드로어는 FTS와 파일 검색이 섞여서 stale 상태가 됐습니다. 중앙 모달로 재작업.", ref: "ctrl-k-rework" },
    { id: "v4", session: "노바", when: "12/04", text: "rig 프리뷰 FPS 상한은 60으로 답변 완료.", ref: "(2530)" }
  ],
  audit: [
    { id: "a1", kind: "tracker", title: "ticket T-2518 · 마일스톤 상태 → ready", sub: "tracker.move · 12분 전", detail: "actor: 아트\nfrom: todo\nto: ready" },
    { id: "a2", kind: "audit", title: "worktree.acquire · blatancy-accurate-outclass", sub: "audit · 41분 전", detail: "profile: dev\nbase: develop\nresult: ok" },
    { id: "a3", kind: "audit", title: "git.commit 661cfa735 (rig-studio)", sub: "audit · 1시간 전", detail: "branch: impl/develop/fix-rig-studio\nfiles: 6" },
    { id: "a4", kind: "exec", title: "exec · go test ./wsdashboard/... (exit 0)", sub: "exec · 3분 전 · 41s", detail: "cmd: go test ./internal/wsdashboard/...\nexit: 0\nelapsed: 41s" },
    { id: "a5", kind: "exec", title: "exec · node --check app.js (running)", sub: "exec · 방금", detail: "cmd: node --check app.js\nstate: running" }
  ],
  prefixes: [
    { p: "?", label: "도움말", desc: "전체 접두어 치트시트", chip: "? 도움말" },
    { p: ">", label: "커맨드", desc: "커맨드 · 액션 · 설정", chip: "> 커맨드" },
    { p: "@", label: "화이트보드", desc: "토픽 · 패널 · 항목", chip: "@ 화이트보드" },
    { p: ":", label: "티켓", desc: "티켓 · ask (nn) · entry", chip: ": 티켓" },
    { p: "#", label: "세션", desc: "세션 · 리드 · 서브에이전트", chip: "# 세션" },
    { p: "/", label: "파일·심볼", desc: "워크스페이스 파일 · 심볼", chip: "/ 파일·심볼" },
    { p: "\"", label: "대화 기록", desc: "ConvSearch · 세션 간 FTS", chip: "\" 대화 기록" },
    { p: "!", label: "감사·로그", desc: "감사 · 트래커 로그 · exec", chip: "! 감사·로그" }
  ],
  history: [
    { role: "user", text: "방금 Rig Studio Wave 1 머지 SHA랑 남은 작업 요약해줘", at: "17:31" },
    { role: "agent", at: "17:31", tools: [{ name: "ws/whiteboard.query", arg: "topic=rig-studio-wave1", ms: 210 }, { name: "ws/tickets.query", arg: "query=Wave 1", ms: 340 }],
      text: "Wave 1은 `661cfa735`로 develop에 머지됐습니다. 남은 작업은 두 가지입니다: ① Clip V2 sentinel 기본값 확정 (ask 2541, 열림) ② 기즈모 선택 SoT 후속 리뷰 항목.", refs: [["topic", "rig-studio-wave1"], ["entry", "e7657"], ["ask", "(2541)"]] },
    { role: "user", text: "리드에게 방금 본 버그 우선순위 올려달라고 요약해서 메일 넣어줘", at: "17:40" },
    { role: "agent", at: "17:40", tools: [{ name: "ws/mailbox.send", arg: "to=id:art-lead-4f2", ms: 120 }], text: "요약해서 리드 메일함에 넣었습니다.", refs: [["entry", "e7640"]],
      digest: { sent: true, to: "id:art-lead-4f2", subject: "[우선순위 상향 요청] gizmo 선택 상태 이중화 버그", body: "Rig Studio에서 기즈모 선택이 두 상태에 저장되어 프리뷰와 불일치합니다. Wave 2 이전 처리를 요청드립니다. (근거: e7640)" } }
  ]
};
