/* Realistic Werkschaft left-rail fixture (Korean UI). Builds .rlist rows that
   mirror dashboard-rail.css markup: .rws > .wsbar + .wsbody > .rwt > .wthd +
   .rsessions > .rs (+ .rfold), ending with the unregistered-workspace bar. */
(function () {
  "use strict";

  var WORKSPACES = [
    {
      name: "devenv", path: "D:\\Workspace\\Repos\\devenv", count: 9,
      trees: [
        {
          branch: "develop", gs: '<span class="up">↑1</span> <span class="dirty">±3</span>',
          rows: [
            { h: "claude", t: "컴패니언 레일 창 무대 목업", when: "방금", who: "Cl", msg: "WebGL 배경 3종 비교 목업 작성 중", cur: true, run: true, star: true },
            { h: "codex", t: "티켓: puppeteer opt-in 오버라이드", when: "4분", who: "나", msg: "레이어 우선순위 결정 대기", attn: true, q: true },
            { h: "claude", t: "tier routing 호버 하이라이트", when: "12분", who: "Cl", msg: "완료 · 커밋 9231583" },
            { h: "werk", t: "audit 창 JSON 포맷 정리", when: "38분", who: "Wk", msg: "word-wrap 기본값 ON 반영", run: true },
            { h: "claude", t: "테스트 스위트 lite/heavy 분할", when: "2시간", stopped: true }
          ],
          fold: { arch: 3, ended: 12 }
        },
        {
          branch: "impl/companion/rail-slot", gs: '<span class="up">↑4</span>',
          rows: [
            { h: "claude", t: "rail-slot SpringBone 튜닝", when: "21분", who: "Cl", msg: "gravityPower 0.35 → 스크롤 연동", run: true },
            { h: "agy", t: "VRM 마스크 페이드 점검", when: "1시간", who: "Ag", msg: "--vrm-fade-start 93% 유지" }
          ]
        }
      ]
    },
    {
      name: "wsflow-site", path: "D:\\Workspace\\Repos\\wsflow-site", count: 4,
      trees: [
        {
          branch: "main", gs: "",
          rows: [
            { h: "codex", t: "랜딩 페이지 카피 수정", when: "9분", who: "Co", msg: "한국어 헤드라인 2안 제안", run: true },
            { h: "claude", t: "문서 사이드바 정렬", when: "47분", who: "Cl", msg: "목차 깊이 3단계로 제한" },
            { h: "claude", t: "빌드 캐시 조사", when: "어제", stopped: true },
            { h: "werk", t: "릴리스 노트 초안", when: "어제", who: "Wk", msg: "v0.42 변경 사항 요약", star: true }
          ]
        }
      ]
    },
    {
      name: "hb-erp-sync", path: "D:\\Work\\hb-erp-sync", count: 5,
      trees: [
        {
          branch: "develop", gs: '<span class="dirty">±1</span>',
          rows: [
            { h: "claude", t: "주문 동기화 재시도 로직", when: "16분", who: "Cl", msg: "지수 백오프 상한 30초", run: true },
            { h: "codex", t: "마이그레이션 0042 검토", when: "52분", who: "Co", msg: "인덱스 추가 후 잠금 시간 확인", q: true },
            { h: "agy", t: "Grafana 대시보드 정리", when: "3시간", stopped: true }
          ]
        },
        {
          branch: "feat/batch-export", gs: "",
          rows: [
            { h: "claude", t: "배치 내보내기 CSV 인코딩", when: "25분", who: "Cl", msg: "UTF-8 BOM 옵션 추가", run: true },
            { h: "codex", t: "성능 회귀 원인 분석", when: "2시간", who: "Co", msg: "N+1 쿼리 2곳 발견" }
          ]
        }
      ]
    },
    {
      name: "notes", path: "~/notes", count: 1,
      trees: [
        { branch: "main", gs: "", rows: [ { h: "claude", t: "주간 회고 정리", when: "어제", who: "나", msg: "다음 주 목표 3가지" } ] }
      ]
    }
  ];

  var HB = { claude: "Cl", codex: "Co", agy: "Ag", werk: "Wk" };

  function esc(s) {
    return String(s).replace(/[&<>"]/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]; });
  }

  function rowHTML(r) {
    var cls = "rs" + (r.cur ? " cur" : "") + (r.attn ? " attn" : "") + (r.stopped ? " stopped" : "");
    var badge = '<span class="hiw"><span class="hb' + (r.run ? " run" : "") + '" data-h="' + r.h + '">' + HB[r.h] + "</span>" +
      (r.q ? '<span class="qdot" title="미결 결정"></span>' : "") +
      (r.star ? '<span class="hstar"><svg viewBox="0 0 24 24"><use href="#ic-star"/></svg></span>' : "") + "</span>";
    var s2 = r.msg ? '<span class="s2"><span class="who">' + esc(r.who) + "</span>" + esc(r.msg) + "</span>" : "";
    return '<div class="' + cls + '"><div class="drbody"><div class="s1">' + badge +
      '<span class="rid">' + esc(r.t) + '</span><span class="when">' + esc(r.when) + "</span></div>" + s2 + "</div></div>";
  }

  function build(list) {
    var html = "";
    WORKSPACES.forEach(function (ws) {
      html += '<section class="rws"><div class="wsbar"><span class="wsi"><svg class="i"><use href="#ic-folder"/></svg></span>' +
        '<span class="nm">' + esc(ws.name) + '</span><span class="pp">' + esc(ws.path) + '</span><span class="ct">' + ws.count + "</span></div>" +
        '<div class="wsbody">';
      ws.trees.forEach(function (wt) {
        html += '<div class="rwt"><div class="wthd"><svg class="i"><use href="#ic-branch"/></svg><span class="br">' + esc(wt.branch) +
          '</span><span class="gs">' + wt.gs + '</span></div><div class="rsessions">';
        wt.rows.forEach(function (r) { html += rowHTML(r); });
        if (wt.fold) {
          html += '<div class="rfold"><span class="rfh">보관 ' + wt.fold.arch + '</span><span class="rfh">종료 ' + wt.fold.ended + "</span></div>";
        }
        html += "</div></div>";
      });
      html += "</div></section>";
    });
    html += '<section class="rws unreg"><div class="wsbar"><span class="chev">›</span><span class="dot"></span>' +
      '<span class="nm">미등록 워크스페이스 (0)</span></div></section>';
    list.innerHTML = html;
  }

  window.CrsRail = { build: build };
})();
