/* Fixtures only. mock-api.js is the single consumer; UI code never reads this. */
window.CQ_FIXTURES = {
  lead: { harness: "Claude", tier: "small", session: "아트" },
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
    { id: 2547, title: "스카이 팩 메타데이터 필드 이름 확정", status: "open", tone: "warn", sub: "skybox-scenery" },
    { id: 2552, title: "Ctrl+K 기본 모드: 하이브리드 vs 채팅 전용", status: "open", tone: "primary", sub: "ctrl-k-rework" },
    { id: 2530, title: "rig 프리뷰 FPS 상한", status: "answered", tone: "ok", sub: "답변됨 · 60fps" }
  ],
  entries: [
    { id: "e7657", title: "Wave 1 머지 보고 (661cfa735)", sub: "rig-studio-wave1 · 라인 12" },
    { id: "e7640", title: "gizmo Selection SoT guard 리뷰 결과", sub: "rig-studio-wave1 · 라인 4" }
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
    { id: "f1", title: "agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css", sub: "CSS · 18 KB", body: "/* composer: recessed well */\n.cfield { border: 0; border-radius: 10px;\n  background: var(--wb-muted); }\n.cfield:focus-within { outline: 1.5px solid var(--wb-primary); }" },
    { id: "f2", title: "agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css", sub: "CSS · 31 KB", body: ".fpane[data-max] { display: flex; position: fixed;\n  z-index: var(--z-modal); top: var(--files-top, 52px);\n  border-radius: var(--wb-radius); }" },
    { id: "f3", title: "agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl", sub: "HTML template · 24 KB", body: "<header class=\"d-topbar\">…</header>\n<aside class=\"rail\">…</aside>\n<main class=\"board\">…</main>" },
    { id: "f4", title: "ai-docs/manuals/dashboard-style.md", sub: "Markdown · 12 KB", body: "# Dashboard & Mockup Visual Style Guide\n\n## 1. Design Philosophy: Seamless, Low-Contrast,\nBorderless Material Tonal Surfaces" },
    { id: "f5", title: "ai-docs/manuals/companion-pet-rigging.md", sub: "Markdown · 15 KB", body: "# Companion pet rigging\n\nClip V2 sentinel defaults, VRM manifests\nand Rig Studio authoring previews." }
  ],
  content: [
    { id: "g1", file: "dashboard-composer.css", line: 42, text: "outline: 1.5px solid var(--wb-primary);", ctx: [".cfield:focus-within {", "  outline: 1.5px solid var(--wb-primary);", "}"] },
    { id: "g2", file: "dashboard-shell.css", line: 26, text: ":root { --z-cards: 1; --z-panels: 40; --z-modal: 70; }", ctx: ["/* layers */", ":root { --z-cards: 1; --z-panels: 40; --z-modal: 70; }", "body { margin: 0; }"] },
    { id: "g3", file: "companion-pet-rigging.md", line: 88, text: "Clip V2 sentinel defaults keep existing clips loading cleanly.", ctx: ["## Forward compatibility", "Clip V2 sentinel defaults keep existing clips loading cleanly.", "Prefer forward-tolerant parsing."] },
    { id: "g4", file: "dashboard-board.css", line: 99, text: ".bcard[data-max] .bc-in { z-index: var(--z-modal, 70); }", ctx: [".bc-scrim { position: fixed; }", ".bcard[data-max] .bc-in { z-index: var(--z-modal, 70); }", ""] }
  ],
  conv: [
    { id: "v1", session: "아트", when: "오늘 17:42", text: "Rig Studio gizmo 선택이 두 군데 상태를 갖고 있어서 Selection SoT guard를 추가했습니다.", ref: "e7640" },
    { id: "v2", session: "미라", when: "어제 21:10", text: "스카이박스 팩은 T1 상한이라 daemon crash 위험이 없으면 patch로 처리합니다.", ref: "(2547)" },
    { id: "v3", session: "아트", when: "어제 14:03", text: "Ctrl+K 드로어는 FTS와 파일 검색이 섞여서 stale 상태가 됐습니다. 중앙 모달로 재작업.", ref: "ctrl-k-rework" },
    { id: "v4", session: "노바", when: "12/04", text: "rig 프리뷰 FPS 상한은 60으로 답변 완료.", ref: "(2530)" }
  ],
  audit: [
    { id: "a1", kind: "tracker", title: "ticket 2518 · 마일스톤 상태 → ready", sub: "tracker.move · 12분 전", detail: "actor: 아트\nfrom: todo\nto: ready" },
    { id: "a2", kind: "audit", title: "worktree.acquire · blatancy-accurate-outclass", sub: "audit · 41분 전", detail: "profile: dev\nbase: develop\nresult: ok" },
    { id: "a3", kind: "audit", title: "git.commit 661cfa735 (rig-studio)", sub: "audit · 1시간 전", detail: "branch: impl/develop/fix-rig-studio\nfiles: 6" },
    { id: "a4", kind: "tracker", title: "ask (2541) 생성", sub: "tracker.ask · 2시간 전", detail: "topic: rig-studio-wave1\nstate: open" }
  ],
  prefixes: [
    { p: "?", label: "도움말", desc: "접두어 치트시트", chip: "? 도움말" },
    { p: ">", label: "커맨드", desc: "커맨드 · 설정", chip: "> 커맨드" },
    { p: "@", label: "화이트보드", desc: "토픽 · 패널 · 열린 ask (nn)", chip: "@ 화이트보드" },
    { p: ":", label: "질문/ID", desc: "ask (2541) · entry e7657 · 토픽 라인", chip: ": 질문/ID" },
    { p: "#", label: "전체 대화", desc: "ConvSearch · 세션 간 FTS", chip: "# 전체 대화" },
    { p: "/", label: "파일", desc: "워크스페이스 파일 (/fs/find)", chip: "/ 파일" },
    { p: "\"", label: "본문", desc: "파일 내용 검색 (/fs/search)", chip: "\" 본문" },
    { p: "!", label: "트래커·감사", desc: "트래커 · 감사 이벤트 (/audit/search)", chip: "! 트래커·감사" }
  ],
  history: [
    { role: "user", text: "방금 Rig Studio Wave 1 머지 SHA랑 남은 작업 요약해줘", at: "17:31" },
    { role: "agent", at: "17:31", text: "Wave 1은 `661cfa735`로 develop에 머지됐습니다. 남은 작업은 두 가지입니다: ① Clip V2 sentinel 기본값 확정 (ask 2541, 열림) ② 기즈모 선택 SoT 후속 리뷰 항목.", refs: [["topic", "rig-studio-wave1"], ["entry", "e7657"], ["ask", "(2541)"]] },
    { role: "user", text: "지금 열린 ask 몇 개야?", at: "17:36" },
    { role: "agent", at: "17:36", text: "열린 ask는 3건입니다: (2541) · (2547) · (2552). 가장 오래 대기한 것은 (2541)입니다.", refs: [["ask", "(2541)"], ["ask", "(2547)"], ["ask", "(2552)"]] },
    { role: "user", text: "리드에게 방금 본 버그 우선순위 올려달라고 요약해서 메일 넣어줘", at: "17:40" },
    { role: "agent", at: "17:40", text: "요약해서 리드 메일함에 넣었습니다.", refs: [["entry", "e7640"]], digest: { sent: true, id: "아트", subject: "[우선순위 상향 요청] gizmo 선택 상태 이중화 버그", body: "Rig Studio에서 기즈모 선택이 두 상태에 저장되어 프리뷰와 불일치합니다. Wave 2 이전 처리를 요청드립니다. (근거: e7640)" } }
  ]
};
