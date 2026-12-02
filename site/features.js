/* Werkschaft landing v2 (Piece 3 v3) — Sticky Scrollytelling Core Features & 5 Interactive Previews. */
(function () {
  'use strict';

  var SLOTS = {
    claude: {
      a: { lbl: 'work-1', p5: 34, c5: '', p7: 52, c7: 'mid' },
      b: { lbl: 'work-2', p5: 12, c5: '', p7: 19, c7: '' }
    },
    codex: {
      a: { lbl: 'plus-a', p5: 78, c5: 'hi', p7: 41, c7: '' },
      b: { lbl: 'plus-b', p5: 22, c5: '', p7: 28, c7: '' }
    }
  };

  var KIDS = [
    { id: 'k1', h: 'codex', b: 'Co', tier: 'codex.small', role: 'lookup-auth', st: 'feat.2.k1.st', stCls: 'ok', mail: 'feat.2.k1.mail' },
    { id: 'k2', h: 'claude', b: 'Cl', tier: 'claude.large', role: 'impl-refresh', st: 'feat.2.k2.st', stCls: 'impl', dot: true, mail: 'feat.2.k2.mail' },
    { id: 'k3', h: 'agy', b: 'Ag', tier: 'agy.large', role: 'review-diff', st: 'feat.2.k3.st', stCls: 'warn', mail: 'feat.2.k3.mail' }
  ];

  var VRM_STATES = [
    { id: 'idle', chip: 'feat.5.s1', expr: 'happy', exprCls: 'ok', clip: 'wave_greet.vrma', quip: 'feat.5.q1' },
    { id: 'drone', chip: 'feat.5.s2', expr: 'focused', exprCls: 'impl', clip: 'drone_watch.vrma', quip: 'feat.5.q2' },
    { id: 'mail', chip: 'feat.5.s3', expr: 'wink', exprCls: 'discuss', clip: 'mail_peek.vrma', quip: 'feat.5.q3' },
    { id: 'alert', chip: 'feat.5.s4', expr: 'startled', exprCls: 'fail', clip: 'alert_ping.vrma', quip: 'feat.5.q4' }
  ];

  function esc(s) {
    return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  }
  function ic(id) {
    return '<svg class="fp-i" aria-hidden="true"><use href="#' + id + '"/></svg>';
  }
  function prefersReduced() {
    return !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
  }
  function isDesktop() {
    return window.innerWidth >= 900;
  }

  window.WsFeatures = function (getT) {
    var root = document.getElementById('features');
    var rail = document.getElementById('feat-rail');
    var well = document.getElementById('fs-well');
    var stage = root && root.querySelector('.feat-stage-wrap');
    var chapters = root && root.querySelector('.feat-chapters');
    if (!root || !well) return { render: function () {} };

    var chaps = Array.prototype.slice.call(root.querySelectorAll('.feat-chap'));
    var dots = Array.prototype.slice.call(root.querySelectorAll('.fs-dot-btn'));
    var stepNum = document.getElementById('fs-step-num');
    var stepTitle = document.getElementById('fs-step-title');
    var chromePath = document.getElementById('fs-chrome-path');
    var chromeMeta = document.getElementById('fs-chrome-meta');

    var activeIdx = 0;
    var qPick = null;
    var kidPick = 'k2';
    var slotPick = { claude: 'a', codex: 'a' };
    var vrmPick = 'idle';
    var vrmMissing = false;
    var lockUntil = 0;
    var rafId = 0;

    function t(k, v) { return getT()(k, v); }

    function panel1Body() {
      var settled = !!qPick;
      var badgeCls = settled ? 'fp-pill settled' : 'fp-pill policy';
      var badgeTxt = settled ? t('ws.policy.settled', { x: qPick }) : t('ws.policy.chip');
      return '<div class="fp-card">' +
        '<div class="fp-tbar">' +
          '<span class="fp-tname">' + esc(t('feat.1.topic')) + '</span>' +
          '<span class="fp-pill discuss">' + ic('ws-st-discuss') + '<span>' + esc(t('feat.1.state')) + '</span></span>' +
          '<span class="fp-sp"></span>' +
          '<span class="' + badgeCls + '">' + esc(badgeTxt) + '</span>' +
        '</div>' +
        '<div class="fp-tbody">' +
          '<div class="fp-qcard' + (settled ? ' is-settled' : '') + '">' +
            '<div class="fp-cbar">' +
              '<span class="fp-qid">(04)</span>' +
              '<span class="fp-qcls">' + esc(t('feat.1.cls')) + '</span>' +
              '<span class="fp-qtitle">' + esc(t('feat.1.q')) + '</span>' +
            '</div>' +
            '<div class="fp-qbody">' +
              '<div class="fp-opts">' +
                '<button type="button" class="fp-opt" data-opt="a" aria-pressed="' + String(qPick === 'a') + '">' +
                  '<span class="fp-opt-k">a' + ic('ws-star') + '</span>' +
                  '<span><span class="fp-opt-b">' + esc(t('feat.1.oa')) + '</span><span class="fp-opt-d">' + esc(t('feat.1.oad')) + '</span></span>' +
                '</button>' +
                '<button type="button" class="fp-opt" data-opt="b" aria-pressed="' + String(qPick === 'b') + '">' +
                  '<span class="fp-opt-k">b</span>' +
                  '<span><span class="fp-opt-b">' + esc(t('feat.1.ob')) + '</span><span class="fp-opt-d">' + esc(t('feat.1.obd')) + '</span></span>' +
                '</button>' +
              '</div>' +
              '<div class="fp-qfoot">' +
                '<span>' + esc(t('feat.1.hint')) + '</span>' +
                '<button type="button" class="fp-reopen" data-reopen="1"' + (settled ? '' : ' hidden') + '>' + esc(t('ws.reopen')) + '</button>' +
              '</div>' +
            '</div>' +
          '</div>' +
        '</div>' +
        '<div class="fp-stream">' +
          '<div class="fp-srow">' +
            '<span class="fp-pill tech">' + esc(t('feat.1.auto')) + '</span>' +
            '<span class="fp-mono">(03)</span>' +
            '<b>' + esc(t('feat.1.s0')) + '</b>' +
            '<span class="fp-pill muted" style="margin-left:auto">' + esc(t('feat.1.s0tag')) + '</span>' +
          '</div>' +
          '<div class="fp-diff">' +
            ic('ws-layers') +
            '<span class="fp-diff-f">auth-flow.diff</span>' +
            '<span class="fp-pill muted">v2</span>' +
            '<span class="fp-diff-stat"><span class="fp-da">+18</span><span class="fp-dr">-4</span></span>' +
          '</div>' +
        '</div>' +
      '</div>';
    }

    function quotaRow(h, badge, name) {
      var cur = slotPick[h];
      var d = SLOTS[h][cur];
      return '<div class="fp-qrow">' +
        '<div class="fp-qrow-hd">' +
          '<span class="fp-hb" data-h="' + h + '" aria-hidden="true">' + badge + '</span>' +
          '<span class="fp-qrow-nm">' + name + '</span>' +
          '<span class="fp-slots">' +
            '<button type="button" class="fp-slot" data-h="' + h + '" data-slot="a" aria-pressed="' + String(cur === 'a') + '">' + SLOTS[h].a.lbl + '</button>' +
            '<button type="button" class="fp-slot" data-h="' + h + '" data-slot="b" aria-pressed="' + String(cur === 'b') + '">' + SLOTS[h].b.lbl + '</button>' +
          '</span>' +
        '</div>' +
        '<div class="fp-bars">' +
          '<div class="fp-bar-col">' +
            '<span class="fp-bar-lbl"><span>' + esc(t('feat.2.w5')) + '</span><b>' + d.p5 + '%</b></span>' +
            '<span class="fp-track"><i class="fp-fill' + (d.c5 ? ' ' + d.c5 : '') + '" style="width:' + d.p5 + '%"></i></span>' +
          '</div>' +
          '<div class="fp-bar-col">' +
            '<span class="fp-bar-lbl"><span>' + esc(t('feat.2.w7')) + '</span><b>' + d.p7 + '%</b></span>' +
            '<span class="fp-track"><i class="fp-fill' + (d.c7 ? ' ' + d.c7 : '') + '" style="width:' + d.p7 + '%"></i></span>' +
          '</div>' +
        '</div>' +
      '</div>';
    }

    function panel2Body() {
      var curKid = KIDS.filter(function (k) { return k.id === kidPick; })[0] || KIDS[1];
      var kidHtml = KIDS.map(function (k) {
        return '<button type="button" class="fp-kid" data-kid="' + k.id + '" aria-pressed="' + String(k.id === kidPick) + '">' +
          '<span class="fp-hb" data-h="' + k.h + '" aria-hidden="true">' + k.b + '</span>' +
          '<span class="fp-kid-tier">' + k.tier + '</span>' +
          '<span class="fp-kid-role">' + k.role + '</span>' +
          '<span class="fp-pill ' + k.stCls + '">' + (k.dot ? '<span class="fs-dot blue" aria-hidden="true"></span>' : '') + '<span>' + esc(t(k.st)) + '</span></span>' +
        '</button>';
      }).join('');

      return '<div class="fp-card">' +
        '<div class="fp-sec-hd"><span>' + esc(t('feat.2.tree')) + '</span><span class="fp-sec-sub">' + esc(t('feat.2.tree.sub')) + '</span></div>' +
        '<div class="fp-sub-body">' +
          '<div class="fp-lead-row">' +
            '<span class="fp-hb" data-h="agy" aria-hidden="true">Ag</span>' +
            '<span class="fp-lead-nm">' + esc(t('feat.2.lead')) + '</span>' +
            '<span class="fp-lead-sub">Antigravity</span>' +
            '<span class="fp-pill ok" style="margin-left:auto"><span class="fs-dot" aria-hidden="true"></span><span>' + esc(t('feat.2.orch')) + '</span></span>' +
          '</div>' +
          '<div class="fp-kids">' + kidHtml + '</div>' +
          '<div class="fp-mail-line">' +
            ic('ws-mail-open') +
            '<span class="fp-mail-tag">mailbox</span>' +
            '<span class="fp-mail-tx">' + esc(t(curKid.mail)) + '</span>' +
          '</div>' +
        '</div>' +
      '</div>' +
      '<div class="fp-card">' +
        '<div class="fp-sec-hd"><span>' + esc(t('feat.2.quota')) + '</span><span class="fp-sec-sub">' + esc(t('feat.2.quota.sub')) + '</span></div>' +
        '<div class="fp-qlist">' + quotaRow('claude', 'Cl', 'Claude') + quotaRow('codex', 'Co', 'Codex') + '</div>' +
      '</div>';
    }

    function panel3Body() {
      return '<div class="fp-card fp-wt-hub">' +
        '<span class="fp-br">' + ic('ws-branch') + 'develop</span>' +
        '<span class="fp-pill muted">' + esc(t('feat.3.hub')) + '</span>' +
        '<span class="fp-pill ok" style="margin-left:auto">' + esc(t('feat.3.clean')) + '</span>' +
      '</div>' +
      '<div class="fp-wt-tree">' +
        '<div class="fp-card fp-wt-row">' +
          '<div class="fp-wt-top">' +
            '<span class="fp-hb" data-h="claude" aria-hidden="true">Cl</span>' +
            '<span class="fp-br">' + ic('ws-branch') + 'impl/develop/oauth-refresh</span>' +
            '<span class="fp-wt-pool">wt/01</span>' +
          '</div>' +
          '<div class="fp-wt-meta">' +
            '<code>worker-auth</code>' +
            '<span><span class="fp-da">+142</span> <span class="fp-dr">-19</span></span>' +
            '<span class="fp-pill impl" style="margin-left:auto">' + ic('ws-st-impl') + '<span>' + esc(t('feat.3.s1st')) + '</span></span>' +
          '</div>' +
        '</div>' +
        '<div class="fp-card fp-wt-row">' +
          '<div class="fp-wt-top">' +
            '<span class="fp-hb" data-h="codex" aria-hidden="true">Co</span>' +
            '<span class="fp-br">' + ic('ws-branch') + 'impl/develop/quota-meter</span>' +
            '<span class="fp-wt-pool">wt/02</span>' +
          '</div>' +
          '<div class="fp-wt-meta">' +
            '<code>worker-quota</code>' +
            '<span><span class="fp-da">+88</span> <span class="fp-dr">-12</span></span>' +
            '<span class="fp-pill ok" style="margin-left:auto">' + ic('ws-check') + '<span>' + esc(t('feat.3.s2st')) + '</span></span>' +
          '</div>' +
        '</div>' +
      '</div>' +
      '<div class="fp-merge-gate">' +
        ic('ws-check') +
        '<span class="fp-merge-cmd">git merge-tree --write-tree develop impl/develop/quota-meter</span>' +
        '<span class="fp-pill ok">' + esc(t('feat.3.ok')) + '</span>' +
      '</div>';
    }

    function panel4Body() {
      return '<div class="fp-card">' +
        '<div class="fp-rev-hd">' +
          '<span class="fp-hb" data-h="agy" aria-hidden="true">Ag</span>' +
          '<span class="fp-rev-title">' + esc(t('feat.4.rev')) + '</span>' +
          '<span class="fp-rev-verdict">APPROVE</span>' +
        '</div>' +
        '<div class="fp-rev-body">' +
          '<div class="fp-sev-strip">' +
            '<span class="fp-pill ok">' + esc(t('feat.4.crit')) + '</span>' +
            '<span class="fp-pill ok">' + esc(t('feat.4.imp')) + '</span>' +
            '<span class="fp-pill muted">' + esc(t('feat.4.min')) + '</span>' +
            '<span class="fp-pill tech">' + esc(t('feat.4.tier')) + '</span>' +
          '</div>' +
          '<div class="fp-checks">' +
            '<div class="fp-chk">' + ic('ws-check') + '<span class="fp-chk-cmd">go test ./...</span><span class="fp-chk-res">' + esc(t('feat.4.c1')) + '</span></div>' +
            '<div class="fp-chk">' + ic('ws-check') + '<span class="fp-chk-cmd">secret-redaction</span><span class="fp-chk-res">' + esc(t('feat.4.c2')) + '</span></div>' +
            '<div class="fp-chk">' + ic('ws-check') + '<span class="fp-chk-cmd">cross-model sweep</span><span class="fp-chk-res">' + esc(t('feat.4.c3')) + '</span></div>' +
          '</div>' +
        '</div>' +
      '</div>' +
      '<div class="fp-ledger">' +
        '<div class="fp-ledger-top">' + ic('ws-history') + '<span>' + esc(t('feat.4.ledger')) + '</span></div>' +
        '<div class="fp-ledger-row">' +
          '<span>a91c4e0..f42b81d</span>' +
          '<span class="fp-pill settled">pass</span>' +
          '<span class="fp-ledger-gate"><span class="fs-dot" aria-hidden="true"></span><span>' + esc(t('feat.4.gate')) + '</span></span>' +
        '</div>' +
      '</div>';
    }

    function panel5Body() {
      var st = VRM_STATES.filter(function (s) { return s.id === vrmPick; })[0] || VRM_STATES[0];
      var chips = VRM_STATES.map(function (s) {
        return '<button type="button" class="fp-vchip" data-vrm="' + s.id + '" aria-pressed="' + String(s.id === st.id) + '">' + esc(t(s.chip)) + '</button>';
      }).join('');

      return '<div class="fp-card fp-vrm-card">' +
        '<div class="fp-vrm-stage">' +
          '<div class="fp-vrm-fig' + (vrmMissing ? ' is-fallback' : '') + '" id="fp-vrm-fig">' +
            '<span class="fp-vrm-pedestal" aria-hidden="true"></span>' +
            '<img class="fp-vrm-img" id="fp-vrm-img" src="./companion-wave.png" alt="' + esc(t('feat.5.alt')) + '">' +
            '<div class="fp-vrm-fallback" aria-hidden="true">' +
              '<svg viewBox="0 0 16 16"><use href="#ws-person"/></svg>' +
              '<span>ws-vrm-boy.vrm</span>' +
            '</div>' +
          '</div>' +
          '<div class="fp-vrm-hud">' +
            '<div class="fp-quip">' + esc(t(st.quip)) + '</div>' +
            '<div class="fp-vrm-tags">' +
              '<span class="fp-pill ' + st.exprCls + '">' + esc(st.expr) + '</span>' +
              '<span class="fp-vrm-clip">' + esc(st.clip) + '</span>' +
            '</div>' +
          '</div>' +
        '</div>' +
        '<div class="fp-vrm-chips" role="group" aria-label="' + esc(t('feat.5.chips.aria')) + '">' + chips + '</div>' +
      '</div>' +
      '<div class="fp-vrm-foot">' +
        '<span><code>ws-vrm-boy.vrm</code> · VRM 1.0</span>' +
        '<span class="fp-pill muted">' + esc(t('feat.5.rig')) + '</span>' +
      '</div>';
    }

    var builders = [panel1Body, panel2Body, panel3Body, panel4Body, panel5Body];
    var panelEls = [];

    function mountPanels() {
      well.innerHTML = '';
      panelEls = builders.map(function (fn, i) {
        var el = document.createElement('div');
        el.className = 'feat-panel' + (i === activeIdx ? ' is-active' : '');
        el.id = 'feat-panel-' + (i + 1);
        el.setAttribute('aria-labelledby', 'feat-chap-' + (i + 1));
        el.setAttribute('aria-hidden', String(i !== activeIdx));
        el.innerHTML = fn();
        well.appendChild(el);
        return el;
      });
      bindVrmImage();
    }

    function updatePanel(idx) {
      if (!panelEls[idx]) return;
      panelEls[idx].innerHTML = builders[idx]();
      if (idx === 4) bindVrmImage();
    }

    function bindVrmImage() {
      var img = document.getElementById('fp-vrm-img');
      var fig = document.getElementById('fp-vrm-fig');
      if (!img || !fig) return;
      img.addEventListener('error', function () {
        vrmMissing = true;
        fig.classList.add('is-fallback');
      });
      img.addEventListener('load', function () {
        vrmMissing = false;
        fig.classList.remove('is-fallback');
      });
    }

    function syncChrome() {
      var chap = chaps[activeIdx];
      if (stepNum) stepNum.textContent = '0' + (activeIdx + 1) + ' / 0' + chaps.length;
      if (chap) {
        var tk = chap.getAttribute('data-title-key');
        if (stepTitle && tk) stepTitle.textContent = t(tk);
        if (chromePath) chromePath.textContent = chap.getAttribute('data-chrome-path') || '';
        var mk = chap.getAttribute('data-chrome-meta');
        if (chromeMeta && mk) chromeMeta.textContent = t(mk);
      }
      dots.forEach(function (d, i) {
        d.setAttribute('aria-pressed', String(i === activeIdx));
      });
    }

    function setActive(idx) {
      var next = Math.max(0, Math.min(chaps.length - 1, idx));
      activeIdx = next;
      chaps.forEach(function (c, i) {
        c.setAttribute('aria-current', i === activeIdx ? 'step' : 'false');
      });
      panelEls.forEach(function (p, i) {
        p.classList.toggle('is-active', i === activeIdx);
        p.classList.toggle('is-above', i < activeIdx);
        p.setAttribute('aria-hidden', String(i !== activeIdx));
      });
      syncChrome();
    }

    // Keep one full midpoint-to-midpoint interval for the last chapter before
    // the preview hits the deck bottom. Measure only when geometry changes,
    // never from the scroll handler; translated copy can change chapter heights.
    function sizeTail() {
      if (!isDesktop() || !stage || !chapters || chaps.length < 2) return;
      var last = chaps[chaps.length - 1].getBoundingClientRect();
      var prev = chaps[chaps.length - 2].getBoundingClientRect();
      var spacing = (last.top + last.height / 2) - (prev.top + prev.height / 2);
      var tail = stage.getBoundingClientRect().height + parseFloat(getComputedStyle(stage).top) -
        window.innerHeight * 0.44 + spacing / 2 - last.height / 2;
      chapters.style.setProperty('--feat-tail', Math.max(0, tail) + 'px');
    }

    function syncFromScroll() {
      rafId = 0;
      if (!isDesktop() || chaps.length < 2) return;
      var focalY = window.innerHeight * 0.44;
      var firstRect = chaps[0].getBoundingClientRect();
      var lastRect = chaps[chaps.length - 1].getBoundingClientRect();
      var firstMid = firstRect.top + firstRect.height * 0.5;
      var lastMid = lastRect.top + lastRect.height * 0.5;
      var span = Math.max(1, lastMid - firstMid);
      var prog = Math.max(0, Math.min(1, (focalY - firstMid) / span));
      if (rail) rail.style.setProperty('--feat-progress', prog.toFixed(4));

      if (Date.now() < lockUntil) return;
      var best = 0;
      var bestDist = Infinity;
      for (var i = 0; i < chaps.length; i++) {
        var r = chaps[i].getBoundingClientRect();
        var mid = r.top + r.height * 0.5;
        var dist = Math.abs(mid - focalY);
        if (dist < bestDist) { bestDist = dist; best = i; }
      }
      if (best !== activeIdx) setActive(best);
    }

    function scheduleSync() {
      if (!rafId) rafId = window.requestAnimationFrame(syncFromScroll);
    }

    function jumpTo(idx) {
      setActive(idx);
      if (isDesktop() && chaps[idx]) {
        lockUntil = Date.now() + 600;
        chaps[idx].scrollIntoView({ behavior: prefersReduced() ? 'auto' : 'smooth', block: 'center' });
      }
    }

    chaps.forEach(function (chap, idx) {
      chap.addEventListener('click', function () { jumpTo(idx); });
    });
    dots.forEach(function (dot, idx) {
      dot.addEventListener('click', function () { jumpTo(idx); });
    });

    window.addEventListener('scroll', scheduleSync, { passive: true });
    window.addEventListener('resize', function () { sizeTail(); scheduleSync(); }, { passive: true });
    if (window.ResizeObserver) {
      var geometryObserver = new ResizeObserver(sizeTail);
      if (stage) geometryObserver.observe(stage);
      chaps.forEach(function (c) { geometryObserver.observe(c); });
    }
    window.addEventListener('wheel', function () { lockUntil = 0; }, { passive: true });
    window.addEventListener('touchstart', function () { lockUntil = 0; }, { passive: true });

    if (window.IntersectionObserver) {
      var io = new IntersectionObserver(scheduleSync, { threshold: [0, 0.25, 0.5, 0.75, 1] });
      chaps.forEach(function (c) { io.observe(c); });
    }

    well.addEventListener('click', function (e) {
      var opt = e.target.closest('.fp-opt');
      if (opt) { qPick = opt.getAttribute('data-opt'); updatePanel(0); return; }
      if (e.target.closest('[data-reopen]')) { qPick = null; updatePanel(0); return; }
      var kid = e.target.closest('.fp-kid');
      if (kid) { kidPick = kid.getAttribute('data-kid'); updatePanel(1); return; }
      var slot = e.target.closest('.fp-slot');
      if (slot) {
        var h = slot.getAttribute('data-h');
        var s = slot.getAttribute('data-slot');
        if (SLOTS[h] && SLOTS[h][s]) { slotPick[h] = s; updatePanel(1); }
        return;
      }
      var vchip = e.target.closest('.fp-vchip');
      if (vchip) { vrmPick = vchip.getAttribute('data-vrm'); updatePanel(4); }
    });

    function renderAll() {
      if (!panelEls.length) mountPanels();
      else {
        for (var i = 0; i < builders.length; i++) updatePanel(i);
      }
      setActive(activeIdx);
      sizeTail();
      scheduleSync();
    }

    renderAll();

    return { render: renderAll };
  };
})();
