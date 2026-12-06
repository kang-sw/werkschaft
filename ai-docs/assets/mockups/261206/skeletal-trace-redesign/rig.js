/* Synthetic humanoid rig: 3D poses per clip, perspective projection, reversal detection. */
(function (g) {
  'use strict';
  const V = (x, y, z) => ({ x, y, z });
  const add = (a, b, s = 1) => V(a.x + b.x * s, a.y + b.y * s, a.z + b.z * s);
  const sub = (a, b) => V(a.x - b.x, a.y - b.y, a.z - b.z);
  const len = a => Math.hypot(a.x, a.y, a.z);
  const nrm = a => { const l = len(a) || 1; return V(a.x / l, a.y / l, a.z / l); };
  const dot = (a, b) => a.x * b.x + a.y * b.y + a.z * b.z;
  const cross = (a, b) => V(a.y * b.z - a.z * b.y, a.z * b.x - a.x * b.z, a.x * b.y - a.y * b.x);
  const lerp = (a, b, t) => a + (b - a) * t;
  const lerpV = (a, b, t) => V(lerp(a.x, b.x, t), lerp(a.y, b.y, t), lerp(a.z, b.z, t));
  const sm = t => { t = Math.min(1, Math.max(0, t)); return t * t * (3 - 2 * t); };
  const TAU = Math.PI * 2;

  // Two-bone IK: returns [elbow, reachedHand].
  function ik(S, T, l1, l2, pole) {
    const dir = nrm(sub(T, S));
    const D = Math.min(Math.max(len(sub(T, S)), .02), l1 + l2 - 1e-3);
    const a = (l1 * l1 - l2 * l2 + D * D) / (2 * D), h = Math.sqrt(Math.max(0, l1 * l1 - a * a));
    const p = nrm(sub(pole, V(dir.x * dot(pole, dir), dir.y * dot(pole, dir), dir.z * dot(pole, dir))));
    return [add(add(S, dir, a), p, h), add(S, dir, D)];
  }

  const SIDES = ['left', 'right'];
  const FING = ['ThumbProximal', 'ThumbDistal', 'IndexProximal', 'IndexDistal', 'LittleProximal', 'LittleDistal'];
  const BODY = ['hips', 'spine', 'chest', 'upperChest', 'neck', 'head'];
  SIDES.forEach(s => ['UpperLeg', 'LowerLeg', 'Foot', 'Toes', 'Shoulder', 'UpperArm', 'LowerArm', 'Hand'].forEach(p => BODY.push(s + p)));
  const ALL = BODY.slice();
  SIDES.forEach(s => FING.forEach(p => ALL.push(s + p)));
  const KEY = ['hips', 'chest', 'head', 'leftShoulder', 'leftLowerArm', 'leftHand', 'rightShoulder', 'rightLowerArm', 'rightHand',
    'leftLowerLeg', 'leftFoot', 'rightLowerLeg', 'rightFoot'];
  const EDGES = [['spine', 'hips'], ['chest', 'spine'], ['upperChest', 'chest'], ['neck', 'upperChest'], ['head', 'neck']];
  SIDES.forEach(s => EDGES.push([s + 'Shoulder', 'upperChest'], [s + 'UpperArm', s + 'Shoulder'], [s + 'LowerArm', s + 'UpperArm'],
    [s + 'Hand', s + 'LowerArm'], [s + 'UpperLeg', 'hips'], [s + 'LowerLeg', s + 'UpperLeg'], [s + 'Foot', s + 'LowerLeg'], [s + 'Toes', s + 'Foot']));

  function body(P) {
    const o = {}, cl = Math.cos(P.lean), ax = V(Math.sin(P.tilt) * cl, Math.cos(P.tilt) * cl, Math.sin(P.lean));
    const sL = nrm(V(Math.cos(P.tilt), -Math.sin(P.tilt), 0)), H = P.hips;
    o.hips = H; o.spine = add(H, ax, .10); o.chest = add(H, ax, .22); o.upperChest = add(H, ax, .35); o.neck = add(H, ax, .48);
    o.head = add(o.neck, nrm(V(ax.x, ax.y, ax.z + P.nod)), .13);
    [['left', 1], ['right', -1]].forEach(([s, k]) => {
      const uc = o.upperChest, side = V(sL.x * k, sL.y * k, sL.z * k);
      o[s + 'Shoulder'] = add(uc, side, .06);
      const sh = add(add(uc, side, .17), ax, -.03); o[s + 'UpperArm'] = sh;
      const [el, ha] = ik(sh, k > 0 ? P.handL : P.handR, .28, .26, V(.55 * k, -1, -.45));
      o[s + 'LowerArm'] = el; o[s + 'Hand'] = ha;
      const fd = nrm(sub(ha, el));
      let lat = cross(fd, V(0, 0, 1)); if (len(lat) < .35) lat = cross(fd, V(0, 1, 0));
      lat = nrm(lat); if (lat.x * k < 0) lat = V(-lat.x, -lat.y, -lat.z);
      [['Thumb', -.028, .03], ['Index', -.012, .06], ['Little', .03, .05]].forEach(([f, off, l1]) => {
        o[s + f + 'Proximal'] = add(add(ha, fd, l1), lat, off);
        o[s + f + 'Distal'] = add(add(ha, fd, l1 + .035), lat, off * 1.15);
      });
      const hip = add(H, V(.09 * k, -.03, 0), 1), [kn, ft] = ik(hip, k > 0 ? P.footL : P.footR, .46, .46, V(0, .2, 1));
      o[s + 'UpperLeg'] = hip; o[s + 'LowerLeg'] = kn; o[s + 'Foot'] = ft; o[s + 'Toes'] = add(ft, V(0, -.05, .12));
    });
    return o;
  }

  const REST_R = V(-.27, .86, .06), REST_L = V(.27, .86, .06), STAND = { footL: V(.10, .08, 0), footR: V(-.10, .08, 0), nod: 0 };
  const CLIPS = {
    phone: { label: 'Phone Raise (오른손 스마트폰 들기)', dur: 1.2, cy: .88, D: 4.2, fn(u) {
      const x = Math.min(1, u / .75), e = .5 * x + .5 * sm(x);
      let hr = lerpV(REST_R, V(-.12, 1.58, .10), e); hr.z += .16 * Math.sin(Math.PI * e);
      if (u > .75) { const b = sm((u - .75) / .25); hr = add(hr, V(.02, -.10, .02), b); }
      return Object.assign({ hips: V(0, .95, 0), lean: .03, tilt: .05 * e, handR: hr,
        handL: add(REST_L, V(.05 * u, .06 * u, .05 * u)) }, STAND, { nod: .3 * e });
    } },
    wave: { label: 'Wave & Lean (인사 + 상체 흔들기)', dur: 1.5, cy: .88, D: 4.2, fn(u) {
      const r = sm(u / .3), ph = TAU * 1.5 * u;
      const hr = lerpV(REST_R, V(-.30, 1.62, .10), r); hr.x += .13 * Math.sin(ph) * r; hr.y += .03 * Math.cos(ph) * r;
      return Object.assign({ hips: V(.03 * sm(u), .95, 0), lean: .04, tilt: .12 * sm(u),
        handR: hr, handL: add(REST_L, V(.03 * Math.sin(ph * .5), 0, .02 * Math.sin(ph * .5))) }, STAND, { nod: .1 * sm(u) });
    } },
    typing: { label: 'Typing / Seated Shift (노트북 타이핑 + 미세 반전)', dur: 1.0, cy: .62, D: 4.2, fn(u) {
      const s = u < .55 ? sm(u / .55) : 1 - .9 * sm((u - .55) / .45), a = TAU * u;
      return { hips: V(0, .50, -.12 + .06 * s), lean: .12 + .10 * s, tilt: .03 * u, nod: .25 + .1 * u,
        handL: V(.11 + .08 * Math.sin(a * 2), .76 + .03 * Math.sin(a * 3 + .4), .40 + .03 * u),
        handR: V(-.11 - .08 * Math.sin(a * 2 + 1.7), .76 + .03 * Math.sin(a * 3 + 2.1), .40 + .03 * u),
        footL: V(.12, .08, .55), footR: V(-.12, .08, .55) };
    } },
  };
  const VIEWS = { front: 0, q34: 38 * Math.PI / 180, side: Math.PI / 2 };
  const FOCAL = 256 / Math.tan(15.3 * Math.PI / 180), N = 12;

  function project(p, az, clip) {
    const sa = Math.sin(az), ca = Math.cos(az), depth = clip.D - (p.x * sa + p.z * ca);
    if (depth <= .1) return { x: 0, y: 0, depth, s: 0, visible: false };
    const s = FOCAL / depth;
    return { x: 256 + (p.x * ca - p.z * sa) * s, y: 256 - (p.y - clip.cy) * s, depth, s, visible: true };
  }
  const cache = {};
  function build(clipId, viewId, mode) {
    const key = clipId + viewId + mode; if (cache[key]) return cache[key];
    const clip = CLIPS[clipId], az = VIEWS[viewId], frames = [];
    for (let i = 0; i <= N; i++) frames.push(body(clip.fn(i / N)));
    const ribbons = mode === 'full' ? ALL : KEY, bones = [...new Set([...ribbons, ...BODY])], pts = {};
    bones.forEach(n => { pts[n] = frames.map(f => project(f[n], az, clip)); });
    return cache[key] = { clip, ribbons, bones, edges: EDGES, pts, N, floor: project(V(0, 0, 0), az, clip) };
  }
  // Same rule as skeletal-trace.ts detectTraceReversals.
  function detectRev(points, floorPx = 1.5, dotLimit = -.25) {
    const out = []; let prev;
    for (let i = 1; i < points.length; i++) {
      const x = points[i].x - points[i - 1].x, y = points[i].y - points[i - 1].y, l = Math.hypot(x, y);
      if (l < floorPx || l === 0) continue;
      const nx = { x: x / l, y: y / l };
      if (prev && prev.x * nx.x + prev.y * nx.y < dotLimit) out.push(i - 1);
      prev = nx;
    }
    return out;
  }
  g.TR = { build, detectRev, CLIPS, VIEWS };
})(window);
