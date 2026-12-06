/* mock-api.js — fixture + preview-service adapter for the Rig Studio Wave 2 (view-only) mockup.
 * UI code (app.js / stage.js) only talks to window.MockRigApi, which mirrors the intended contracts:
 *   loadClip()             -> Promise<{ok,data:{clip,clips}} | {ok:false,error:{code,message}}>
 *   Preview.snap/frameOf   -> pure helpers (client-side in production too)
 *   Preview.activeAt(t,fps)-> read-only diagnostics for the Inspector "Active Now" card
 *   Preview.samplePose(t)  -> effector/gaze/face/prop sample for the viewport + onion skin
 * Fixtures are inline JS (no fetch) so the bundle also works from file://. No property CRUD exists by design. */
(function (g) {
  'use strict';
  var DUR = 2.0;

  // 8 read-only lanes, in display order.
  var LANES = [
    { id: 'pose', label: 'Pose/FK', color: 'var(--ch-pose)' },
    { id: 'ik', label: 'IK', color: 'var(--ch-ik)' },
    { id: 'look', label: 'Look', color: 'var(--ch-look)' },
    { id: 'head', label: 'Head', color: 'var(--ch-head)' },
    { id: 'face', label: 'Face', color: 'var(--ch-face)' },
    { id: 'voice', label: 'Voice', color: 'var(--ch-voice)' },
    { id: 'osc', label: 'Motion/Osc', color: 'var(--ch-osc)' },
    { id: 'props', label: 'Props/Mark', color: 'var(--ch-props)' }
  ];

  // Cues: `at` (diamond) and `dur` (>0 => span bar). eff = owning 3D handle (if any).
  var CUES = [
    { id: 'p1', lane: 'pose', at: 0.0, dur: 0, label: 'pose · idle_desk' },
    { id: 'p2', lane: 'pose', at: 0.9, dur: 0.4, label: 'pose · lean_fwd' },
    { id: 'i1', lane: 'ik', at: 0.0, dur: 0, label: 'R손 · 책상', eff: 'rHand', key: 'rHand' },
    { id: 'i2', lane: 'ik', at: 0.6, dur: 0.5, label: 'R손 → 노트북', eff: 'rHand', key: 'rHand' },
    { id: 'i3', lane: 'ik', at: 0.0, dur: 0, label: 'L손 · 책상', eff: 'lHand', key: 'lHand' },
    { id: 'i4', lane: 'ik', at: 1.0, dur: 0.6, label: 'L발 · 디딤', eff: 'lFoot', key: 'lFoot', lock: true },
    { id: 'l1', lane: 'look', at: 0.4, dur: 0.9, label: 'look → 화면', eff: 'gaze', key: 'gaze' },
    { id: 'h1', lane: 'head', at: 0.5, dur: 0.3, label: 'head nod' },
    { id: 'f1', lane: 'face', at: 0.0, dur: 0, label: 'face · neutral', key: 'face' },
    { id: 'f2', lane: 'face', at: 0.8, dur: 0.6, label: 'face · smile 0.8', key: 'face' },
    { id: 'v1', lane: 'voice', at: 0.7, dur: 0.9, label: 'say「okay, done」' },
    { id: 'o1', lane: 'osc', at: 0.4, dur: 0.8, label: 'osc look.yaw', osc: 'sin(t·8)·0.3', eff: 'gaze', owns: 'gaze' },
    { id: 'o2', lane: 'osc', at: 1.2, dur: 0.6, label: 'osc hips.y', osc: 'sin(t·6)·4', eff: 'hips', owns: 'hips' },
    { id: 'r1', lane: 'props', at: 0.2, dur: 1.4, label: 'prop · laptop 표시' },
    { id: 'r2', lane: 'props', at: 1.0, dur: 0, label: 'mark · touch' }
  ];

  var HANDLES = [['rHand', 'R손'], ['lHand', 'L손'], ['lFoot', 'L발'], ['hips', '골반'], ['gaze', '시선']];
  var CLIPS = [
    { key: 'desk_reach_laptop', fmt: 'v2', sub: '2.00s · 15 cues', sel: true, dirty: false },
    { key: 'greet_wave', fmt: 'v2', sub: '1.20s · 6 cues' },
    { key: 'idle_breathe', fmt: 'v2', sub: '4.00s · 4 cues' },
    { key: 'sit_down.vrma', fmt: 'v1', sub: 'read-only · convert' }
  ];

  // Hold end for dur==0 cues (inherited until the next cue of the same lane+key, else clip end).
  CUES.forEach(function (c) {
    if (c.dur > 0) { c.end = Math.min(DUR, c.at + c.dur); c.span = true; return; }
    var nx = CUES.filter(function (d) { return d.lane === c.lane && d.key === c.key && d.at > c.at; })
      .sort(function (a, b) { return a.at - b.at; })[0];
    c.end = nx ? nx.at : DUR; c.span = false;
  });

  var TRACKS = { // effector keys [t,x,y] in stage units (viewBox 480x440), smoothstep between keys
    rHand: [[0, 292, 322], [0.6, 292, 322], [1.1, 335, 232], [2, 335, 232]],
    lHand: [[0, 188, 322], [2, 188, 322]],
    rFoot: [[0, 268, 430], [2, 268, 430]],
    lFoot: [[0, 212, 430], [1.0, 212, 430], [1.6, 176, 410], [2, 176, 410]]
  };
  function smooth(x) { x = Math.max(0, Math.min(1, x)); return x * x * (3 - 2 * x); }
  function sample(keys, t) {
    if (t <= keys[0][0]) return keys[0].slice(1);
    for (var i = 1; i < keys.length; i++) if (t <= keys[i][0]) {
      var a = keys[i - 1], b = keys[i], k = smooth((t - a[0]) / (b[0] - a[0] || 1));
      return [a[1] + (b[1] - a[1]) * k, a[2] + (b[2] - a[2]) * k];
    }
    return keys[keys.length - 1].slice(1);
  }
  function cue(id) { return CUES.filter(function (c) { return c.id === id; })[0]; }
  function inside(c, t, half) { return t >= c.at - half && (t < c.end - 1e-9 || Math.abs(t - c.at) <= half); }

  var Preview = {
    snap: function (t, fps) {
      t = Math.max(0, Math.min(DUR, t));
      return fps ? Math.min(DUR, Math.round(t * fps) / fps) : Math.round(t * 1000) / 1000;
    },
    frameOf: function (t, fps) { return Math.round(t * (fps || 30)); },
    // Items = every cue active at t, with a one-word `kind` explaining WHY the 3D handle is (not) editable.
    activeAt: function (t, fps) {
      var half = (fps ? 0.5 / fps : 0.004) + 1e-6, act = CUES.filter(function (c) { return inside(c, t, half); });
      var oscBy = {}; act.forEach(function (c) { if (c.owns) oscBy[c.owns] = c; });
      var items = act.map(function (c) {
        var atStart = Math.abs(t - c.at) <= half, kind, by = null;
        if (c.osc) kind = 'osc';
        else if (c.eff && oscBy[c.eff]) { kind = 'overridden'; by = oscBy[c.eff]; }
        else if (c.lock) kind = 'lock';
        else if (!c.eff) kind = 'json';
        else if (atStart) kind = 'editable';
        else kind = c.span ? 'dur' : 'inherited';
        return { cue: c, kind: kind, by: by, atStart: atStart, u: c.span ? Math.max(0, Math.min(1, (t - c.at) / (c.end - c.at))) : null, from: c.at };
      });
      // Ownership per 3D handle (priority: osc > lock > editable > dur > inherited).
      var rank = { osc: 5, overridden: 0, lock: 4, editable: 3, dur: 2, inherited: 1 }, own = {};
      HANDLES.forEach(function (h) {
        var mine = items.filter(function (i) { return i.cue.eff === h[0] && rank[i.kind] != null; })
          .sort(function (a, b) { return rank[b.kind] - rank[a.kind]; });
        own[h[0]] = mine[0] || null;
      });
      var ik = items.filter(function (i) { return i.cue.lane === 'ik'; });
      var ed = ik.filter(function (i) { return i.kind === 'editable'; });
      var summary = ed.length ? { kind: 'ok' }
        : items.some(function (i) { return i.kind === 'lock'; }) ? { kind: 'lock', it: items.filter(function (i) { return i.kind === 'lock'; })[0] }
        : items.some(function (i) { return i.kind === 'osc'; }) ? { kind: 'osc', it: items.filter(function (i) { return i.kind === 'osc'; })[0] }
        : ik.length ? { kind: 'none', from: Math.max.apply(null, ik.map(function (i) { return i.from; })) } : { kind: 'empty' };
      return { t: t, items: items, own: own, summary: summary };
    },
    samplePose: function (t) {
      t = Math.max(0, Math.min(DUR, t));
      var half = 0.004, o1 = cue('o1'), o2 = cue('o2'), l1 = cue('l1'), f2 = cue('f2'), r1 = cue('r1');
      var yaw = inside(o1, t, half) ? Math.sin(t * 8) * 0.3 : inside(l1, t, half) ? 0.18 : 0;
      var hy = inside(o2, t, half) ? Math.sin(t * 6) * 4 : 0;
      return {
        root: [0, hy], gaze: yaw, smile: t < f2.at ? 0 : smooth((t - f2.at) / 0.2), prop: t >= r1.at && t < r1.end,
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
          else resolve({ ok: true, data: { clip: { id: 'desk_reach_laptop', format: 'clip/v2', dur: DUR, fps: 30, lanes: LANES, cues: CUES }, clips: CLIPS, handles: HANDLES } });
        }, 120);
      });
    },
    Preview: Preview
  };
})(window);
