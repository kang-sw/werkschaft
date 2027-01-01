// Fixture storage only. The UI never reads this; it goes through mock-api.js.
(function () {
  function t(id, title, state, asks) { return { id: id, type: "topic", title: title, state: state, openAsks: asks || 0 }; }
  function c(id, title, kind) { return { id: id, type: "card", title: title, kind: kind, openAsks: 0 }; }
  window.__WB_FIXTURES = {
    closedMore: 12,
    items: [
      t("c1", "0.54 릴리스 준비와 태그 절차", "closed"),
      t("c2", "터미널 붙여넣기 줄바꿈 깨짐 수정", "closed"),
      t("c3", "설정 카탈로그 번역 누락 점검", "closed"),
      t("c4", "wsl-build 원격 잠금 프로필 도입", "closed"),
      t("c5", "로그인 게이트 라이트 테마 대비", "closed"),
      t("c6", "메일박스 답장 주소 만료 처리", "closed"),
      t("o1", "화이트보드 우측 다이얼 호버 펼침", "discussing", 2),
      t("o2", "보드 읽기 앵커가 sticky footer에서 밀리는 문제", "implementing"),
      t("o3", "토픽 헤더 최소화 버튼 범위", "awaiting-confirmation", 1),
      t("o4", "데스크톱 canary 서명과 공증", "waiting"),
      t("o5", "컴패니언 VRM Clip V2 기본값", "researching"),
      t("o6", "데몬 reload 후 live-source 복구", "implementing", 3),
      t("o7", "대시보드 성능 예산: 가려진 카드 가상화", "researching"),
      t("o8", "Windows dogfood 콜드 로드 수용 기준", "waiting"),
      t("o9", "작업 관리자 스냅샷 API 계약", "discussing"),
      c("d1", "go test ./internal/wsdashboard", "term"),
      c("d2", "dashboard-board-dial.js", "file"),
      c("d3", "anchor 여백 rebase 변경분.diff", "diff"),
      t("o10", "티켓 review gate 스폰 없는 점검", "implementing"),
      t("o11", "i18n 표의 ko/de 키 동기화", "awaiting-confirmation"),
      t("o12", "git worktree 풀 lease 회수 정책", "discussing", 1),
      c("d4", "릴리스 호환성 메모", "note"),
      t("o13", "세션 압축 체크포인트 요약 품질", "researching"),
      t("o14", "RTM #72 토픽 점프 감각 다듬기", "implementing", 1)
    ]
  };
})();
