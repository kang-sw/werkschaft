/* mock-api.js — fixture + preview-service adapter for the Rig Studio Wave 2 view mockup.
 * UI code (app.js / stage.js) only talks to window.MockRigApi, mirroring the real contracts:
 *   loadClip()            -> Promise<{ok, data:{clip}} | {ok:false, error:{code,message}}>   (HTTP-like envelope)
 *   Preview.snap(t,fps)   -> number   (pure, runs client-side in production too)
 *   Preview.activeAt(...) -> diagnostics for the read-only "Active Now" panel
 *   Preview.samplePose(t) -> effector/root/gaze/expr sample used by the viewport + onion skin
 * Production would back Preview.* with the runtime clip/v2 evaluator; no property CRUD exists here. */
(function (g) {
  'use strict';

  var DUR = 2.0;
  var HANDLE_CH = { ik: 1, root: 1, look: 1 }; // channels that own a 3D gizmo handle
  var EFFECTOR = { rHand: 'rHand', lHand: 'lHand', lFoot: 'lFoot', hips: 'hips', gaze: 'gaze' };

  var CLIP = {
    id: 'desk_reach_laptop', name: 'desk_reach_laptop', format: 'clip/v2', dur: DUR, fps: 30,
    lanes: [
      { id: 'ik.rHand', ch: 'ik', target: 'rHand', label: 'R손' },
      { id: 'ik.lHand', ch: 'ik', target: 'lHand', label: 'L손' },
      { id: 'ik.lFoot', ch: 'ik', target: 'lFoot', label: 'L발' },
      { id: 'prop', ch: 'prop', target: 'laptop', label: '노트북' },
      { id: 'look', ch: 'look', target: 'gaze', label: '시선' },
      { id: 'expr', ch: 'expr', target: 'smile', label: '미소' },
      { id: 'blend', ch: 'blend', target: 'in', label: '인' },
      { id: 'root', ch: 'root', target: 'hips', label: '골반' }
    ],
    cues: [
      { id: 'c1', ch: 'ik', target: 'rHand', t: 0.0, mode: 'hold', label: 'R손 · 책상 위' },
      { id: 'c2', ch: 'ik', target: 'rHand', t: 0.6, mode: 'dur', dur: 0.5, ease: 0.12, label: 'R손 · 노트북 도달' },
      { id: 'c3', ch: 'ik', target: 'lHand', t: 0.0, mode: 'hold', label: 'L손 · 책상 위' },
      { id: 'c4', ch: 'ik', target: 'lFoot', t: 1.0, mode: 'dur', dur: 0.6, ease: 0.15, lock: true, label: 'L발 · 디딤 (상위 잠금)' },
      { id: 'c5', ch: 'prop', target: 'laptop', t: 0.2, mode: 'hold', until: 1.6, label: '노트북 표시' },
      { id: 'c6', ch: 'look', target: 'gaze', t: 0.4, mode: 'dur', dur: 0.8, osc: 'sin(t·8)·0.3', label: '시선 흔들림' },
      { id: 'c7', ch: 'expr', target: 'smile', t: 0.8, mode: 'dur', dur: 0.6, ease: 0.2, label: '미소' },
      { id: 'c8', ch: 'blend', target: 'in', t: 0.0, mode: 'dur', dur: 0.3, ease: 0.1, label: '블렌드 인' },
      { id: 'c9', ch: 'root', target: 'hips', t: 0.0, mode: 'hold', label: '골반 기본' },
      { id: 'c10', ch: 'root', target: 'hips', t: 1.2, mode: 'dur', dur: 0.5, ease: 0.15, label: '골반 낮춤' }
    ]
  };

  // Effector keyframes [t, x, y] in stage units (viewBox 480x440), smoothstep between keys.
  var TRACKS = {
    rHand: [[0, 292, 322], [0.6, 292, 322], [1.1, 335, 232], [2, 335, 232]],
    lHand: [[0, 188, 322], [2, 188, 322]],
    rFoot: [[0, 268, 430], [2, 268, 430]],
    lFoot: [[0, 212, 430], [1.0, 212, 430], [1.6, 176, 410], [2, 176, 410]],
    hips: [[0, 0, 0], [1.2, 0, 0], [1.7, 0, 12], [2, 0, 12]]
  };

  function normalize(clip) {
    var cues = clip.cues.map(function (c) {
      var o = Object.assign({}, c);
      if (o.mode === 'hold') {
        var nxt = clip.cues.filter(function (d) { return d.ch === c.ch && d.target === c.target && d.t > c.t; })
          .sort(function (a, b) { return a.t - b.t; })[0];
        o.end = c.until != null ? c.until : (nxt ? nxt.t : clip.dur);
      } else o.end = Math.min(clip.dur, c.t + c.dur);
      o.lane = c.ch === 'ik' ? 'ik.' + c.target : c.ch;
      o.hasHandle = !!HANDLE_CH[c.ch];
      o.effector = o.hasHandle ? EFFECTOR[c.target] : null;
      return o;
    });
    return Object.assign({}, clip, { cues: cues });
  }
  var NORM = normalize(CLIP);

  function smooth(x) { x = Math.max(0, Math.min(1, x)); return x * x * (3 - 2 * x); }
  function sample(keys, t) {
    if (t <= keys[0][0]) return keys[0].slice(1);
    for (var i = 1; i < keys.length; i++) {
      if (t <= keys[i][0]) {
        var a = keys[i - 1], b = keys[i], k = smooth((t - a[0]) / (b[0] - a[0] || 1));
        return [a[1] + (b[1] - a[1]) * k, a[2] + (b[2] - a[2]) * k];
      }
    }
    return keys[keys.length - 1].slice(1);
  }
  var Preview = {
    snap: function (t, fps) {
      t = Math.max(0, Math.min(DUR, t));
      return fps ? Math.min(DUR, Math.round(t * fps) / fps) : Math.round(t * 1000) / 1000;
    },
    frameOf: function (t, fps) { return Math.round(t * (fps || 30)); },
    activeAt: function (t, fps) {
      var half = (fps ? 0.5 / fps : 0.004) + 1e-6;
      var items = [];
      NORM.cues.forEach(function (c) {
        var active = t >= c.t - half && (t < c.end - 1e-9 || Math.abs(t - c.t) <= half);
        if (!active) return;
        var atStart = Math.abs(t - c.t) <= half;
        var u = c.mode === 'dur' ? Math.max(0, Math.min(1, (t - c.t) / (c.end - c.t))) : null;
        var kind;
        if (c.lock) kind = 'lock';
        else if (c.osc) kind = 'osc';
        else if (!c.hasHandle) kind = 'json';
        else if (atStart) kind = 'editable';
        else if (c.mode === 'dur') kind = 'dur';
        else kind = 'inherited';
        items.push({ cue: c, kind: kind, atStart: atStart, u: u, from: c.t });
      });
      var cur = items.filter(function (i) { return i.atStart; });
      var inh = items.filter(function (i) { return !i.atStart; });
      var ik = items.filter(function (i) { return i.cue.ch === 'ik'; });
      var ikKey = ik.filter(function (i) { return i.kind === 'editable'; });
      var summary = ikKey.length ? { kind: 'ok', n: ikKey.length }
        : ik.length ? { kind: 'none', from: Math.max.apply(null, ik.map(function (i) { return i.from; })) }
        : { kind: 'empty' };
      return { t: t, current: cur, inherited: inh, items: items, summary: summary };
    },
    samplePose: function (t) {
      t = Math.max(0, Math.min(DUR, t));
      var h = sample(TRACKS.hips, t);
      var look = NORM.cues.filter(function (c) { return c.ch === 'look'; })[0];
      var gaze = t >= look.t && t <= look.end ? Math.sin(t * 8) * 0.3 : 0;
      var ex = NORM.cues.filter(function (c) { return c.ch === 'expr'; })[0];
      var smile = t < ex.t ? 0 : smooth((t - ex.t) / ex.ease);
      var pr = NORM.cues.filter(function (c) { return c.ch === 'prop'; })[0];
      return {
        root: h, gaze: gaze, smile: smile, prop: t >= pr.t && t < pr.end,
        eff: { rHand: sample(TRACKS.rHand, t), lHand: sample(TRACKS.lHand, t), rFoot: sample(TRACKS.rFoot, t), lFoot: sample(TRACKS.lFoot, t) }
      };
    }
  };

  g.MockRigApi = {
    loadClip: function (opts) {
      opts = opts || {};
      return new Promise(function (resolve) {
        setTimeout(function () {
          if (opts.fail) resolve({ ok: false, error: { code: 'clip_unavailable', message: '클립을 불러오지 못했습니다' } });
          else resolve({ ok: true, data: { clip: NORM } });
        }, 160);
      });
    },
    Preview: Preview
  };
})(window);
