/* Mock adapter. Mirrors the intended production contract:
 *   quick(q)            -> {ok, items[]}            ~ /search/quick (topics > panels > asks)
 *   search(prefix, q)   -> Promise<{ok, groups[]}>  ~ ws/ConvSearch, /fs/find, /fs/search, /audit/search
 *   ask(prompt, opts)   -> Promise<{ok, stream, refs, digest}>   read-only `small` agent
 *   sendDigest(digest)  -> Promise<{ok, id, locked:"lead-only"}> mail locked to the caller's own lead
 *   history()/pushHistory(m), getHarness()/setHarness(h)
 * UI code must only use window.CqApi. */
(function () {
  var F = window.CQ_FIXTURES;
  var sleep = function (ms) { return new Promise(function (r) { setTimeout(r, ms); }); };
  var hist = JSON.parse(JSON.stringify(F.history));
  var pinned = null; // null = follow current lead
  try { pinned = localStorage.getItem("cq.harness") || null; } catch (e) { /* opaque origin */ }

  function norm(s) { return String(s || "").toLowerCase().trim(); }
  function hit(item, q) {
    if (!q) return true;
    var hay = norm([item.title, item.sub, item.id, item.text, item.file, item.p, item.label, item.desc].join(" "));
    return q.split(/\s+/).every(function (t) { return hay.indexOf(t) >= 0; });
  }
  function mk(group, list, q, map) {
    return { label: group, items: list.filter(function (i) { return hit(i, q); }).map(map) };
  }

  function quick(raw) {
    var q = norm(raw), out = [];
    function add(list, kind, label) {
      list.forEach(function (i) {
        if (hit(i, q) && out.length < 4) out.push({ kind: kind, kindLabel: label, id: i.id, title: i.title, status: i.status, tone: i.tone, sub: i.sub });
      });
    }
    add(F.topics, "topic", "토픽"); add(F.panels, "panel", "패널"); add(F.asks.filter(function (a) { return a.status === "open"; }), "ask", "열린 ask");
    return { ok: true, items: out };
  }

  function search(prefix, raw) {
    var q = norm(raw), groups;
    switch (prefix) {
      case "?":
        groups = [{ label: "접두어 치트시트", items: F.prefixes.filter(function (x) { return hit(x, q); }).map(function (x) {
          return { kind: "prefix", id: x.p, icon: x.p, title: x.label, sub: x.desc, preview: x.label + "\n" + x.desc + "\n\n클릭하면 '" + x.p + "' 모드로 전환합니다." };
        }) }];
        break;
      case ">":
        groups = [mk("커맨드 · 설정", F.commands, q, function (c) { return { kind: "cmd", id: c.id, icon: c.icon, title: c.title, sub: c.sub, keys: c.keys, preview: c.title + "\n" + c.sub }; })];
        break;
      case "@":
        groups = [
          mk("토픽", F.topics, q, function (t) { return { kind: "topic", id: t.id, icon: "▤", title: t.title, sub: t.sub, status: t.status, tone: t.tone, preview: t.title + "\n" + t.sub }; }),
          mk("패널", F.panels, q, function (t) { return { kind: "panel", id: t.id, icon: "▦", title: t.title, sub: t.sub, status: t.status, tone: t.tone, preview: t.title + "\n" + t.sub }; }),
          mk("열린 ask (nn)", F.asks, q, function (a) { return { kind: "ask", id: a.id, icon: "?", title: "(" + a.id + ") " + a.title, sub: a.sub, status: a.status, tone: a.tone, preview: "(" + a.id + ") " + a.title + "\n" + a.sub }; })
        ];
        break;
      case ":":
        groups = [
          mk("Ask (nn)", F.asks, q.replace(/[()]/g, ""), function (a) { return { kind: "ask", id: a.id, icon: "?", title: "(" + a.id + ") " + a.title, sub: a.sub, status: a.status, tone: a.tone, preview: "ask (" + a.id + ")\n" + a.title }; }),
          mk("Entry", F.entries, q, function (e) { return { kind: "entry", id: e.id, icon: "e", title: e.id + " · " + e.title, sub: e.sub, preview: e.id + "\n" + e.title + "\n" + e.sub }; }),
          mk("토픽 라인", F.topics, q, function (t) { return { kind: "topic", id: t.id, icon: "▤", title: t.id + ":L1", sub: t.title, preview: t.title }; })
        ];
        break;
      case "#":
        groups = [{ label: "전체 대화 · 세션 간 FTS", items: F.conv.filter(function (c) { return hit(c, q); }).map(function (c) {
          return { kind: "conv", id: c.id, icon: "#", title: c.text, sub: c.session + " · " + c.when + " · " + c.ref, hl: q, preview: c.session + " · " + c.when + "\n\n" + c.text + "\n\n→ " + c.ref };
        }) }];
        break;
      case "/":
        groups = [{ label: "워크스페이스 파일", items: F.files.filter(function (f) { return hit(f, q); }).map(function (f) { return { kind: "file", id: f.id, icon: "▭", title: f.title, sub: f.sub, hl: q, preview: f.body }; }) }];
        break;
      case "\"":
        groups = [{ label: "파일 내용", items: F.content.filter(function (c) { return hit(c, q); }).map(function (c) {
          return { kind: "line", id: c.id, icon: "≡", title: c.text, sub: c.file + ":" + c.line, hl: q, preview: c.ctx.map(function (l, i) { return (c.line - 1 + i) + "  " + l; }).join("\n") };
        }) }];
        break;
      case "!":
        groups = [{ label: "트래커 · 감사 이벤트", items: F.audit.filter(function (a) { return hit(a, q); }).map(function (a) {
          return { kind: a.kind, id: a.id, icon: a.kind === "tracker" ? "◆" : "◇", title: a.title, sub: a.sub, hl: q, preview: a.detail };
        }) }];
        break;
      default: groups = [];
    }
    groups = groups.filter(function (g) { return g.items.length; });
    return sleep(prefix === "#" || prefix === "\"" ? 160 : 60).then(function () { return { ok: true, groups: groups }; });
  }

  var ANSWERS = [
    [/rig|리그|기즈모/, "Rig Studio 토픽을 읽기 전용으로 확인했습니다. Wave 1은 `661cfa735`로 머지됐고, 열린 항목은 Clip V2 sentinel 기본값(2541)입니다.", [["topic", "rig-studio-wave1"], ["entry", "e7657"], ["ask", "(2541)"]]],
    [/스카이|배경|scenery/, "스카이박스 팩은 장식 기능이라 T1 상한이 적용됩니다. 메타데이터 필드 이름(2547)만 확정되면 patch로 진행 가능합니다.", [["topic", "skybox-scenery"], ["ask", "(2547)"]]],
    [/ctrl|모달|검색/, "Ctrl+K 재설계 토픽에는 하이브리드/채팅 전용 비교 질문(2552)이 열려 있습니다. 리드 히스토리에서는 기존 드로어가 stale이라는 결론이 있습니다.", [["topic", "ctrl-k-rework"], ["ask", "(2552)"]]]
  ];

  function ask(prompt, opts) {
    var p = norm(prompt);
    if (p === "에러테스트") return sleep(500).then(function () { return { ok: false, error: { code: "agent_timeout", message: "small 에이전트가 응답하지 않습니다. 다시 시도해 주세요." } }; });
    var text = "화이트보드와 리드 히스토리를 읽기 전용으로 확인했습니다. \"" + prompt + "\"와 직접 일치하는 결정은 없지만 관련 토픽은 아래 참조에 있습니다.";
    var refs = [["topic", "ctrl-k-rework"]];
    for (var i = 0; i < ANSWERS.length; i++) if (ANSWERS[i][0].test(p)) { text = ANSWERS[i][1]; refs = ANSWERS[i][2]; break; }
    var h = (opts && opts.harness) || (pinned ? pinned : F.lead.harness);
    var digest = { sent: false, subject: "[확인 요청] " + String(prompt).slice(0, 28), body: text.replace(/`/g, ""), auto: /메일/.test(p) };
    return sleep(450).then(function () {
      return { ok: true, harness: h, tier: F.lead.tier, refs: refs, digest: digest,
        stream: function (onChunk, signal) {
          var words = text.split(/(\s+)/), i = 0;
          return new Promise(function (res) {
            (function tick() {
              if (signal && signal.aborted) return res();
              if (i >= words.length) return res();
              onChunk(words[i++]); setTimeout(tick, 22);
            })();
          });
        } };
    });
  }

  function sendDigest(d) {
    return sleep(500).then(function () { return { ok: true, id: F.lead.session, locked: "lead-only", subject: d.subject }; });
  }

  window.CqApi = {
    lead: F.lead, harnesses: F.harnesses, prefixes: F.prefixes,
    quick: quick, search: search, ask: ask, sendDigest: sendDigest, topics: F.topics, asks: F.asks, panels: F.panels,
    history: function () { return hist.slice(); },
    pushHistory: function (m) { hist.push(m); },
    getHarness: function () { return pinned; },
    setHarness: function (h) { pinned = h; try { if (h) localStorage.setItem("cq.harness", h); else localStorage.removeItem("cq.harness"); } catch (e) { /* ignore */ } }
  };
})();
