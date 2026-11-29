/* Real-DOM interactive Werkschaft workspace stage controller (self-contained, offline, zero fetch). */
(function () {
  'use strict';

  var SESSIONS = {
    lead: {
      id: 'lead', proj: 'acme-api', name: 'oauth-refresh', branch: 'impl/develop/oauth-refresh',
      h: 'claude', hname: 'Claude', spinning: true, model: 'claude-opus-4', effort: 'high',
      ctxPct: 28, ctxTok: '56k / 200k', state: 'discussing', pillCls: 'discuss', pillIc: 'ws-st-discuss',
      pillTime: '4m', ago: '2m', subCount: 2,
      diff: [
        { c: 'da', t: '+ store := wscred.Open(cfg.Dir, 0600)' },
        { c: 'da', t: '+ if err := store.Save(slot, tok); err != nil { return err }' },
        { c: '', t: '  return keyring.Sync(slot)' }
      ]
    },
    worker: {
      id: 'worker', proj: 'acme-api', name: 'worker-auth', branch: 'wt/04-auth',
      h: 'codex', hname: 'Codex', spinning: true, model: 'gpt-5.3-codex', effort: 'high',
      ctxPct: 41, ctxTok: '82k / 200k', state: 'implementing', pillCls: 'impl', pillIc: 'ws-st-impl',
      pillTime: '1m', ago: '1m', subCount: 0,
      diff: [
        { c: 'da', t: '+ mode := info.Mode().Perm()' },
        { c: 'da', t: '+ if mode != 0o600 { t.Fatalf("want 0600, got %o", mode) }' },
        { c: '', t: '  // PASS TestStorePermissions (0.04s)' }
      ]
    },
    reviewer: {
      id: 'reviewer', proj: 'acme-api', name: 'review-diff', branch: 'impl/develop/oauth-refresh',
      h: 'agy', hname: 'Antigravity', spinning: false, model: 'gemini-3.5-pro', effort: 'medium',
      ctxPct: 19, ctxTok: '38k / 200k', state: 'confirm', pillCls: 'confirm', pillIc: 'ws-st-confirm',
      pillTime: '4m', ago: '4m', subCount: 0,
      diff: [
        { c: 'da', t: '+ 6 files checked · 0 blockers · 1 minor note' },
        { c: '', t: '  secret-redaction: clean across 12 log sites' },
        { c: '', t: '  watermark: ready for pass stamp' }
      ]
    },
    release: {
      id: 'release', proj: 'acme-api', name: 'release-notes', branch: 'develop',
      h: 'pi-rpc', hname: 'Pi-RPC', spinning: false, model: 'claude-sonnet-4', effort: 'low',
      ctxPct: 14, ctxTok: '28k / 200k', state: 'closed', pillCls: 'confirm', pillIc: 'ws-st-confirm',
      pillTime: '12m', ago: '12m', subCount: 0,
      diff: [
        { c: 'da', t: '+ ## v0.53.2 — 9 commits merged to develop' },
        { c: '', t: '  - Multi-account slot switcher in usage popover' },
        { c: '', t: '  - Early compaction threshold at 65% context' }
      ]
    }
  };

  var USAGE = [
    {
      id: 'claude', h: 'claude', name: 'Claude Code', colorVar: 'var(--k-claude)', active: 'default',
      slots: {
        default: { h5: [42, -8, '2h 14m'], d7: [61, 4, '3d 6h'], c5: [0, 12, 26, 35, 42], c7: [0, 18, 39, 52, 61] },
        work:    { h5: [18, -22, '3h 40m'], d7: [27, -19, '4d 11h'], c5: [0, 5, 9, 14, 18], c7: [0, 8, 15, 22, 27] },
        personal:{ h5: [84, 19, '42m'], d7: [76, 12, '1d 18h'], c5: [0, 25, 48, 70, 84], c7: [0, 22, 46, 62, 76] }
      }
    },
    {
      id: 'codex', h: 'codex', name: 'Codex', colorVar: 'var(--k-codex)', active: 'default',
      slots: {
        default: { h5: [28, -14, '3h 05m'], d7: [46, -6, '2d 19h'], c5: [0, 7, 15, 22, 28], c7: [0, 14, 27, 38, 46] },
        work:    { h5: [67, 11, '1h 12m'], d7: [58, 5, '2d 04h'], c5: [0, 19, 36, 54, 67], c7: [0, 16, 33, 47, 58] }
      }
    },
    {
      id: 'agy', h: 'agy', name: 'Antigravity', colorVar: 'var(--k-agyg)', active: 'default',
      slots: {
        default:  { h5: [19, -11, '4h 02m'], d7: [24, -15, '5d 02h'], c5: [0, 4, 10, 15, 19], c7: [0, 6, 13, 19, 24] },
        personal: { h5: [54, 6, '1h 55m'], d7: [41, -4, '3d 08h'], c5: [0, 14, 28, 42, 54], c7: [0, 11, 23, 33, 41] }
      }
    },
    {
      id: 'pi', h: 'pi-rpc', name: 'Pi-RPC', colorVar: 'var(--k-pi)', active: 'default',
      slots: {
        default: { h5: [31, -9, '2h 48m'], d7: [35, -10, '4d 01h'], c5: [0, 9, 17, 24, 31], c7: [0, 10, 19, 28, 35] },
        work:    { h5: [49, 2, '1h 36m'], d7: [53, 1, '2d 15h'], c5: [0, 13, 27, 39, 49], c7: [0, 15, 29, 43, 53] }
      }
    }
  ];

  var SVG_NS = 'http://www.w3.org/2000/svg';
  function $(s, r) { return (r || document).querySelector(s); }
  function $$(s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); }
  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function icon(id, cls) {
    var svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('class', cls || 'i');
    svg.setAttribute('aria-hidden', 'true');
    var u = document.createElementNS(SVG_NS, 'use');
    u.setAttribute('href', '#' + id);
    svg.appendChild(u);
    return svg;
  }
  function hb(h, sm, spin) {
    var s = el('span', 'hb' + (sm ? ' sm' : ''));
    s.setAttribute('data-h', h);
    s.setAttribute('aria-hidden', 'true');
    if (spin) s.appendChild(el('i', 'hbr'));
    return s;
  }

  window.WsStageReal = function (getT) {
    var root = $('#ws-stage-app');
    if (!root) return { render: function () {} };

    var st = {
      sess: 'lead',
      filter: 'all',
      decisions: { lead: null, worker: null, reviewer: null, release: null },
      usageOpen: false,
      railOpen: false,
      mobileTab: 'board'
    };

    function t(k, v) { return getT()(k, v); }

    function setRail(open) {
      st.railOpen = !!open;
      root.classList.toggle('rail-open', st.railOpen);
      var btn = $('#ws-railbtn');
      if (btn) btn.setAttribute('aria-expanded', String(st.railOpen));
    }

    function setUsage(open) {
      st.usageOpen = !!open;
      var pop = $('#ws-usage-pop');
      var btn = $('#ws-usage-btn');
      var topBtn = $('#ws-top-hs-btn');
      if (pop) pop.hidden = !st.usageOpen;
      if (btn) btn.setAttribute('aria-expanded', String(st.usageOpen));
      if (topBtn) topBtn.setAttribute('aria-expanded', String(st.usageOpen));
    }

    function renderTop() {
      var cur = SESSIONS[st.sess];
      $('#ws-top-proj').textContent = cur.proj;
      $('#ws-top-sess').textContent = cur.name;
      $('#ws-top-branch').textContent = cur.branch;
      var hEl = $('#ws-top-hb');
      hEl.setAttribute('data-h', cur.h);
      hEl.innerHTML = '';
      if (cur.spinning) hEl.appendChild(el('i', 'hbr'));
      $('#ws-top-hname').textContent = cur.hname;
      $('#ws-top-host').classList.toggle('stopped', !cur.spinning && cur.id === 'release');
    }

    function makeRailRow(id, isKid) {
      var s = SESSIONS[id];
      var b = el('button', 'rs' + (st.sess === id ? ' cur' : ''));
      b.type = 'button';
      b.dataset.sess = id;
      b.setAttribute('aria-pressed', String(st.sess === id));

      var s1 = el('span', 's1');
      var hiw = el('span', 'hiw');
      hiw.appendChild(hb(s.h, isKid, s.spinning));
      if (!st.decisions[id] && id === 'lead') hiw.appendChild(el('span', 'qdot'));
      s1.appendChild(hiw);
      s1.appendChild(el('span', 'rid' + (isKid ? '' : ' lbl'), s.name));
      if (isKid && s.branch === 'wt/04-auth') {
        var rbt = el('span', 'rbt');
        rbt.appendChild(icon('ws-branch'));
        rbt.appendChild(el('span', '', 'wt/04'));
        s1.appendChild(rbt);
      }
      s1.appendChild(el('span', 'when', s.ago));
      b.appendChild(s1);

      if (!isKid) {
        var meta = el('span', 'drmeta');
        if (s.subCount > 0) {
          var kt = el('span', 'kidtog');
          kt.appendChild(icon('ws-chev'));
          kt.appendChild(icon('ws-person'));
          kt.appendChild(el('span', '', String(s.subCount)));
          meta.appendChild(kt);
        }
        meta.appendChild(el('span', 's2', t('ws.s.' + id + '.sub')));
        b.appendChild(meta);
      }

      b.addEventListener('click', function () {
        st.sess = id;
        st.filter = 'all';
        setRail(false);
        renderAll();
      });
      return b;
    }

    function renderRail() {
      var list = $('#ws-rlist');
      list.innerHTML = '';

      var rws = el('div', 'rws');
      var bar = el('div', 'wsbar');
      var wsi = el('span', 'wsi'); wsi.appendChild(icon('ws-repo'));
      bar.appendChild(wsi);
      bar.appendChild(el('span', 'nm', 'acme-api'));
      bar.appendChild(el('span', 'pp', '~/work/acme-api'));
      bar.appendChild(el('span', 'ct', '3'));
      rws.appendChild(bar);

      // Worktree 1: feature branch with lead + 2 subagents
      var wt1 = el('div', 'rwt');
      var hd1 = el('div', 'wthd');
      hd1.appendChild(icon('ws-branch'));
      hd1.appendChild(el('span', 'br', 'impl/develop/oauth-refresh'));
      hd1.appendChild(el('span', 'gs', '+2 ~1'));
      wt1.appendChild(hd1);
      var rs1 = el('div', 'rsessions');
      rs1.appendChild(makeRailRow('lead', false));
      var kids = el('div', 'rkids');
      kids.appendChild(makeRailRow('worker', true));
      kids.appendChild(makeRailRow('reviewer', true));
      rs1.appendChild(kids);
      wt1.appendChild(rs1);
      rws.appendChild(wt1);

      // Worktree 2: develop branch
      var wt2 = el('div', 'rwt');
      var hd2 = el('div', 'wthd');
      hd2.appendChild(icon('ws-branch'));
      hd2.appendChild(el('span', 'br', 'develop'));
      wt2.appendChild(hd2);
      var rs2 = el('div', 'rsessions');
      rs2.appendChild(makeRailRow('release', false));
      wt2.appendChild(rs2);
      rws.appendChild(wt2);

      list.appendChild(rws);
    }

    function renderToolbar() {
      var openAsks = Object.keys(SESSIONS).filter(function (k) { return !st.decisions[k]; }).length;
      var meta = $('#ws-state-meta');
      meta.innerHTML = '';
      [['all', 4], ['asks', openAsks]].forEach(function (item) {
        var b = el('button', 'board-state-chip');
        b.type = 'button';
        b.setAttribute('role', 'radio');
        b.setAttribute('data-filter', item[0]);
        b.setAttribute('aria-checked', String(st.filter === item[0]));
        if (item[0] !== 'all') b.appendChild(el('span', 'board-state-dot'));
        b.appendChild(el('span', 'board-state-label', t('ws.f.' + item[0])));
        b.appendChild(el('span', 'board-state-count', String(item[1])));
        b.addEventListener('click', function () { st.filter = item[0]; renderToolbar(); });
        meta.appendChild(b);
      });

      var curState = SESSIONS[st.sess].state;
      var pipe = $('#ws-state-pipe');
      pipe.innerHTML = '';
      [
        ['discussing', 1],
        ['researching', 0],
        ['implementing', 1],
        ['confirm', 1],
        ['closed', 1]
      ].forEach(function (seg) {
        var b = el('button', 'board-state-seg');
        b.type = 'button';
        b.setAttribute('role', 'radio');
        b.setAttribute('data-filter', seg[0]);
        var active = (st.filter === seg[0]) || (st.filter === 'all' && curState === seg[0]);
        b.setAttribute('aria-checked', String(active));
        if (seg[1] === 0) b.setAttribute('data-zero', '');
        b.appendChild(el('span', 'board-state-label', t('ws.f.' + seg[0])));
        b.appendChild(el('span', 'board-state-count', String(seg[1])));
        b.addEventListener('click', function () {
          st.filter = seg[0];
          if (seg[0] === 'discussing') st.sess = 'lead';
          else if (seg[0] === 'implementing') st.sess = 'worker';
          else if (seg[0] === 'confirm') st.sess = 'reviewer';
          else if (seg[0] === 'closed') st.sess = 'release';
          renderAll();
        });
        pipe.appendChild(b);
      });
    }

    function renderConvo() {
      var cur = SESSIONS[st.sess];
      var dec = st.decisions[st.sess];
      var box = $('#ws-convo');
      box.innerHTML = '';

      var uMsg = el('div', 'msg user');
      var umh = el('div', 'mh');
      umh.appendChild(el('b', '', t('ws.you')));
      umh.appendChild(el('span', '', '13:34'));
      uMsg.appendChild(umh);
      uMsg.appendChild(el('div', 'bub', t('ws.s.' + cur.id + '.u1')));
      box.appendChild(uMsg);

      var lMsg = el('div', 'msg fromlead');
      var lmh = el('div', 'mh');
      var av = el('span', 'row-avatar'); av.appendChild(icon('ws-robot'));
      lmh.appendChild(av);
      lmh.appendChild(el('b', '', t('ws.lead')));
      lmh.appendChild(el('span', '', '13:35'));
      lMsg.appendChild(lmh);
      lMsg.appendChild(el('div', 'bub', t('ws.s.' + cur.id + '.l1')));
      box.appendChild(lMsg);

      var act = el('div', 'activity');
      if (cur.spinning && !dec) act.appendChild(el('span', 'spin'));
      act.appendChild(el('span', '', dec ? '(01) ' + dec + ' — ' + t('ws.staged.sent') : t('ws.s.' + cur.id + '.act')));
      box.appendChild(act);

      $('#ws-ctx-pct').textContent = cur.ctxPct + '%';
      $('#ws-ctx-fill').style.width = cur.ctxPct + '%';
      $('#ws-ctx-tok').textContent = cur.ctxTok;
      $('#ws-pill-model').textContent = cur.model;
      $('#ws-pill-effort').textContent = cur.effort;
      $('#ws-sbadge').hidden = cur.subCount === 0;
      $('#ws-sbadge-lbl').textContent = String(cur.subCount);

      var chips = $('#ws-cchips');
      chips.innerHTML = '';
      if (dec) {
        var chip = el('span', 'achip');
        chip.appendChild(el('b', '', '(01)'));
        chip.appendChild(document.createTextNode(' ' + dec));
        var rm = el('button', 'unchip', '×');
        rm.type = 'button';
        rm.setAttribute('aria-label', t('ws.reopen'));
        rm.addEventListener('click', function () {
          st.decisions[st.sess] = null;
          renderAll();
        });
        chip.appendChild(rm);
        chips.appendChild(chip);
      }
    }

    function renderBoard() {
      var cur = SESSIONS[st.sess];
      var dec = st.decisions[st.sess];
      var board = $('#ws-board');
      board.innerHTML = '';

      var topic = el('section', 'topic');
      var tophead = el('div', 'tophead');
      var tbar = el('div', 'tbar');
      var tlead = el('span', 'tlead');
      tlead.appendChild(el('span', 'tname', t('ws.s.' + cur.id + '.topic')));
      var sp = el('span', 'wb-state-pill ' + cur.pillCls);
      sp.appendChild(icon(cur.pillIc));
      sp.appendChild(el('span', '', cur.pillTime));
      tlead.appendChild(sp);
      tbar.appendChild(tlead);

      var pchip = el('span', 'chip ' + (dec ? 'wb-chip-ans' : 'policy'), dec ? t('ws.policy.settled', { x: dec }) : t('ws.policy.chip'));
      tbar.appendChild(pchip);
      tbar.appendChild(el('span', 'tago', cur.ago));
      tophead.appendChild(tbar);

      var tsub = el('div', 'tsub');
      tsub.appendChild(el('span', 'evi lead', 'L'));
      tsub.appendChild(el('span', '', t('ws.s.' + cur.id + '.recap')));
      tophead.appendChild(tsub);
      topic.appendChild(tophead);

      // Policy Ask Card (real .card.policy > .cbar + .cbody > .opts)
      var tbody = el('div', 'tbody wb-asks');
      var card = el('div', 'card policy' + (dec ? ' is-settled' : ''));
      card.id = 'ws-policy-card';

      var cbar = el('div', 'cbar');
      var head = el('span', 'head');
      head.appendChild(el('span', 'id', '(01)'));
      head.appendChild(el('span', 'cls', 'policy'));
      head.appendChild(el('span', 'title', t('ws.s.' + cur.id + '.q')));
      cbar.appendChild(head);
      var m1 = el('span', 'mini-ic'); m1.appendChild(icon('ws-pause'));
      var m2 = el('span', 'mini-ic'); m2.appendChild(icon('ws-pen'));
      cbar.appendChild(m1);
      cbar.appendChild(m2);
      card.appendChild(cbar);

      var cbody = el('div', 'cbody');
      cbody.appendChild(el('p', 'ctx', t('ws.s.' + cur.id + '.ctx')));

      var opts = el('div', 'opts');
      ['a', 'b'].forEach(function (letter) {
        var ob = el('button', 'opt');
        ob.type = 'button';
        ob.dataset.opt = letter;
        ob.setAttribute('aria-pressed', String(dec === letter));
        var k = el('span', 'k');
        k.appendChild(document.createTextNode(letter));
        if (letter === 'a') k.appendChild(icon('ws-star'));
        ob.appendChild(k);
        var txt = el('span');
        txt.appendChild(el('span', 'opt-b', t('ws.s.' + cur.id + '.' + letter)));
        txt.appendChild(el('span', 'opt-d', t('ws.s.' + cur.id + '.' + letter + 'd')));
        ob.appendChild(txt);
        ob.addEventListener('click', function () {
          st.decisions[st.sess] = letter;
          renderAll();
        });
        opts.appendChild(ob);
      });
      cbody.appendChild(opts);

      var rec = el('div', 'rec-line');
      var rb = el('b');
      rb.appendChild(icon('ws-star'));
      rb.appendChild(document.createTextNode('a'));
      rec.appendChild(rb);
      rec.appendChild(el('span', '', t('ws.s.' + cur.id + '.rec')));
      if (dec) {
        var re = el('button', 'wb-reopen', t('ws.reopen'));
        re.type = 'button';
        re.id = 'ws-reopen-btn';
        re.addEventListener('click', function () {
          st.decisions[st.sess] = null;
          renderAll();
        });
        rec.appendChild(re);
      }
      cbody.appendChild(rec);
      card.appendChild(cbody);
      tbody.appendChild(card);
      topic.appendChild(tbody);

      // Compact Topic Stream: settled row + collapsible entry-panel
      var stream = el('div', 'topic-stream');
      var mhead = el('div', 'mhead');
      mhead.appendChild(icon('ws-history'));
      mhead.appendChild(el('span', '', t('ws.stream')));
      mhead.appendChild(el('span', 'mmeta', t('ws.entries', { n: 2 })));
      stream.appendChild(mhead);

      var srow = el('div', 'srow');
      srow.appendChild(el('span', 'evi owner', 'O'));
      srow.appendChild(el('span', 'id', '(00)'));
      srow.appendChild(el('b', '', t('ws.s.' + cur.id + '.s0')));
      var pk = el('span', 'pick');
      pk.appendChild(el('span', 'k', t('ws.s.' + cur.id + '.p0')));
      srow.appendChild(pk);
      stream.appendChild(srow);

      var det = el('details', 'entry-panel');
      det.open = true;
      var sum = el('summary');
      sum.appendChild(icon('ws-mail-open'));
      sum.appendChild(el('span', '', t('ws.s.' + cur.id + '.panel')));
      sum.appendChild(el('span', 'pfver', 'v2/2'));
      det.appendChild(sum);
      var eb = el('div', 'entry-body');
      cur.diff.forEach(function (line) {
        eb.appendChild(el('div', line.c, line.t));
      });
      det.appendChild(eb);
      stream.appendChild(det);

      topic.appendChild(stream);
      board.appendChild(topic);
    }

    function fmtPace(n) { return (n > 0 ? '+' : '') + n + '%'; }

    function renderUsageBar() {
      var bar = $('#ws-usage-bar');
      bar.innerHTML = '';
      USAGE.slice(0, 3).forEach(function (u, idx) {
        var data = u.slots[u.active];
        var wrap = el('span', 'usage-harness' + (idx === 2 ? ' usage-extra' : ''));
        wrap.appendChild(hb(u.h, true, false));
        var c5 = el('span', 'usage-col');
        c5.appendChild(el('span', 'usage-key', '5h'));
        c5.appendChild(el('span', 'usage-num', data.h5[0] + '%'));
        c5.appendChild(el('span', 'usage-pace ' + (data.h5[1] > 0 ? 'over' : 'under'), fmtPace(data.h5[1])));
        wrap.appendChild(c5);
        if (idx === 0) {
          var c7 = el('span', 'usage-col usage-extra');
          c7.appendChild(el('span', 'usage-key', '7d'));
          c7.appendChild(el('span', 'usage-num', data.d7[0] + '%'));
          c7.appendChild(el('span', 'usage-pace ' + (data.d7[1] > 0 ? 'over' : 'under'), fmtPace(data.d7[1])));
          wrap.appendChild(c7);
        }
        bar.appendChild(wrap);
      });
    }

    function buildChart(title, subtitle, seriesKey) {
      var panel = el('div', 'up-cpanel');
      var h = el('div', 'up-cp-h');
      h.appendChild(el('span', 'up-cp-t', title));
      h.appendChild(el('span', 'up-cp-s', subtitle));
      panel.appendChild(h);

      var svg = document.createElementNS(SVG_NS, 'svg');
      svg.setAttribute('class', 'up-csvg');
      svg.setAttribute('viewBox', '0 0 260 88');
      svg.setAttribute('aria-hidden', 'true');

      [20, 44, 68].forEach(function (y) {
        var ln = document.createElementNS(SVG_NS, 'line');
        ln.setAttribute('class', 'usage-grid');
        ln.setAttribute('x1', '8'); ln.setAttribute('x2', '252');
        ln.setAttribute('y1', String(y)); ln.setAttribute('y2', String(y));
        svg.appendChild(ln);
      });

      var ideal = document.createElementNS(SVG_NS, 'line');
      ideal.setAttribute('class', 'usage-ideal');
      ideal.setAttribute('x1', '8'); ideal.setAttribute('y1', '80');
      ideal.setAttribute('x2', '252'); ideal.setAttribute('y2', '10');
      svg.appendChild(ideal);

      USAGE.forEach(function (u) {
        var pts = u.slots[u.active][seriesKey];
        var d = pts.map(function (v, i) {
          var x = 8 + i * 52;
          var y = 80 - (v * 0.7);
          return (i === 0 ? 'M' : 'L') + x + ' ' + y.toFixed(1);
        }).join(' ');
        var p = document.createElementNS(SVG_NS, 'path');
        p.setAttribute('class', 'usage-actual');
        p.setAttribute('stroke', u.colorVar);
        p.setAttribute('d', d);
        svg.appendChild(p);

        var lastX = 8 + (pts.length - 1) * 52;
        var lastY = 80 - (pts[pts.length - 1] * 0.7);
        var c = document.createElementNS(SVG_NS, 'circle');
        c.setAttribute('cx', String(lastX));
        c.setAttribute('cy', lastY.toFixed(1));
        c.setAttribute('r', '3.2');
        c.setAttribute('fill', u.colorVar);
        svg.appendChild(c);
      });

      panel.appendChild(svg);
      return panel;
    }

    function renderUsagePopover() {
      var charts = $('#ws-up-charts');
      charts.innerHTML = '';
      charts.appendChild(buildChart(t('ws.up.c5'), t('ws.up.pace'), 'c5'));
      charts.appendChild(buildChart(t('ws.up.c7'), t('ws.up.pace'), 'c7'));

      var rows = $('#ws-up-rows');
      rows.innerHTML = '';
      USAGE.forEach(function (u) {
        var data = u.slots[u.active];
        var row = el('div', 'up-hr');
        var idCol = el('div', 'up-hr-id');
        idCol.appendChild(hb(u.h, false, false));
        idCol.appendChild(el('span', 'up-hr-name', u.name));

        var slots = el('span', 'up-slots');
        Object.keys(u.slots).forEach(function (sname) {
          var sb = el('button', 'up-sp', sname);
          sb.type = 'button';
          sb.dataset.harness = u.id;
          sb.dataset.slot = sname;
          sb.setAttribute('aria-pressed', String(u.active === sname));
          sb.addEventListener('click', function () {
            u.active = sname;
            renderUsageBar();
            renderUsagePopover();
          });
          slots.appendChild(sb);
        });
        idCol.appendChild(slots);
        row.appendChild(idCol);

        [['5H', data.h5, 50], ['7D', data.d7, 57]].forEach(function (m) {
          var nc = el('div', 'up-nc');
          var top = el('div', 'up-nc-t');
          top.appendChild(el('span', 'up-nc-k', m[0]));
          top.appendChild(el('span', 'up-nc-n', m[1][0] + '%'));
          top.appendChild(el('span', 'up-nc-p ' + (m[1][1] > 0 ? 'over' : 'under'), fmtPace(m[1][1])));
          top.appendChild(el('span', 'up-nc-r', t('ws.up.reset', { t: m[1][2] })));
          nc.appendChild(top);
          var mg = el('div', 'up-mg');
          mg.style.setProperty('--kc', u.colorVar);
          var fill = el('i');
          fill.style.width = m[1][0] + '%';
          var nw = el('i', 'nw');
          nw.style.left = m[2] + '%';
          mg.appendChild(fill);
          mg.appendChild(nw);
          nc.appendChild(mg);
          row.appendChild(nc);
        });

        rows.appendChild(row);
      });
    }

    function renderAll() {
      renderTop();
      renderRail();
      renderToolbar();
      renderConvo();
      renderBoard();
      renderUsageBar();
      renderUsagePopover();
    }

    // Event wiring
    $('#ws-railbtn').addEventListener('click', function () { setRail(!st.railOpen); });
    $('#ws-rscrim').addEventListener('click', function () { setRail(false); });
    $('#ws-usage-btn').addEventListener('click', function () { setUsage(!st.usageOpen); });
    $('#ws-top-hs-btn').addEventListener('click', function () { setUsage(!st.usageOpen); });
    $('#ws-usage-close').addEventListener('click', function () { setUsage(false); });
    $('#ws-ov-btn').addEventListener('click', function () {
      var on = this.getAttribute('aria-pressed') === 'true';
      this.setAttribute('aria-pressed', String(!on));
    });
    $$('[data-mtab]', root).forEach(function (b) {
      b.addEventListener('click', function () {
        st.mobileTab = b.dataset.mtab;
        root.setAttribute('data-mobile-tab', st.mobileTab);
        $$('[data-mtab]', root).forEach(function (x) {
          x.setAttribute('aria-selected', String(x.dataset.mtab === st.mobileTab));
        });
      });
    });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') {
        if (st.usageOpen) setUsage(false);
        if (st.railOpen) setRail(false);
      }
    });

    return { render: renderAll };
  };
})();
