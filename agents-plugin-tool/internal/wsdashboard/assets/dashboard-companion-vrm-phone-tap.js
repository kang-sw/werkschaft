(function (C) {
  "use strict";
  // Closed-loop phone-typing tap (right index), main dashboard only: kept out of
  // the shared vrm-ik/vrm-clip playback budget the rig studio also loads. The tip
  // target hovers a positive clearance in front of the live held-phone screen
  // (props palmGrip) with a subtle tap + scroll drift; an analytic 2-bone solve
  // (the vrmIk.solveTwoBoneArmIK law of cosines + pole projection, in world space
  // on preallocated vectors) places the elbow and world quaternions map back to
  // locals through the parent chain, so no XYZ Euler singularity or VRM 0.x
  // conjugation enters. The wrist swing is capped and part of the hand twist
  // moves to the forearm. The left grip curls its fingers over the middle of the
  // glass (and wide sleeves bury the lower half), so the tap anchors in the upper
  // screen band, reached from the right edge, and left finger segments push the
  // target out and lift it over them.
  // All scratch is preallocated: apply() allocates nothing per frame.
  const DEG = Math.PI / 180, TAU = Math.PI * 2;
  const clamp = (v, lo, hi) => (v < lo ? lo : v > hi ? hi : v);
  const TAP = Object.freeze({ approach: 42 * DEG, maxBend: 34 * DEG, clear: 0.11, lift: 0.18, tipExt: 0.85, foreTwist: 0.55, rate: 10.4, su: 0.9, sv: 0.57,
    au: 0.24, av: 0.72, du: 0.14, dv: 0.07, rf: 0.11, keep: 0.42, settle: 6 });

  function createPhoneTapArm(THREE) {
    if (typeof THREE?.Vector3 !== "function" || typeof THREE?.Quaternion !== "function" || typeof THREE?.Matrix4 !== "function") return null;
    const V = () => new THREE.Vector3(), Q = () => new THREE.Quaternion();
    const vS = V(), vL = V(), vE = V(), vEnd = V(), vW = V(), vTip = V(), vTipL = V(), vO = V(), vN = V(), vAx = V(), vAy = V(), vD = V(), vBd = V();
    const vR = V(), vUp = V(), vF = V(), vApp = V(), vAim = V(), vPalm = V(), vPole = V(), vU = V(), vFa = V(), vHn = V(), vHd = V(), vK = V();
    const vA = V(), vB = V(), vC = V(), vScl = V(), vX = new THREE.Vector3(1, 0, 0), vY = new THREE.Vector3(0, 1, 0), vPalmL = new THREE.Vector3(0, -1, 0);
    const qP = Q(), qU = Q(), qL = Q(), qH = Q(), qA = Q(), qB = Q(), m4 = new THREE.Matrix4();
    const stats = { active: false, weight: 0, clearance: 0, otherClear: 0, leftGap: 9, wristBendDeg: 0, elbowFlexDeg: 0, reachErr: 0, u: 0, v: 0 };
    const near = [0, 0, 9];
    let rig = null, rigVrm = null, wS = 0, tapPh = 0, suPh = 0, svPh = 0, depth = 0, hw = 0, hh = 0, tU = 0, tV = 0, eL = 0, L1 = 0, L2 = 0;

    function basisQ(out, a, b) {
      vA.copy(a).normalize(); vC.crossVectors(vA, b);
      if (vC.lengthSq() < 1e-10) vC.crossVectors(vA, Math.abs(vA.y) < 0.9 ? vY : vX);
      vC.normalize(); vB.crossVectors(vC, vA);
      return out.setFromRotationMatrix(m4.makeBasis(vA, vB, vC));
    }
    // Rotation taking the local pair (aL, bL) onto the world pair (aW, bW).
    function mapQ(out, aL, bL, aW, bW) { basisQ(qB, aL, bL); basisQ(out, aW, bW); return out.multiply(qB.invert()); }

    function bind(vrm) {
      if (vrm === rigVrm) return rig;
      rigVrm = vrm; rig = null; wS = 0;
      const h = vrm?.humanoid, g = n => h?.getNormalizedBoneNode?.(n) || null;
      const r = { upper: g("rightUpperArm"), lower: g("rightLowerArm"), hand: g("rightHand"), lUpper: g("leftUpperArm"),
        iP: g("rightIndexProximal"), iI: g("rightIndexIntermediate"), iD: g("rightIndexDistal") };
      if (!r.upper?.parent || !r.lower || !r.hand || !r.lUpper?.parent || !r.iP || !r.iI || !r.iD) return null;
      const mP = g("rightMiddleProximal") || r.iP;
      r.aU = r.lower.position.clone().normalize(); r.aL = r.hand.position.clone().normalize(); r.aH = mP.position.clone().normalize();
      r.handLen = mP.position.length();
      // Clearance probes [node, tip extension]: palm knuckles, curled joints, fingertips.
      r.probes = [[r.hand, 0], [r.iP, 0], [mP, 0]];
      for (const k of ["Middle", "Ring", "Little"]) for (const s of ["Intermediate", "Distal"]) { const n = g("right" + k + s); if (n) r.probes.push([n, 0]); }
      for (const k of ["Middle", "Ring", "Little", "Thumb"]) { const n = g("right" + k + "Distal"); if (n) r.probes.push([n, TAP.tipExt]); }
      // Left grip finger chains: hand -> 3 joints -> tip, as screen-frame (u, v, h) points.
      r.lHand = g("leftHand"); r.lChains = [];
      if (r.lHand) for (const k of ["Thumb", "Index", "Middle", "Ring", "Little"]) {
        const c = (k === "Thumb" ? ["Metacarpal", "Proximal", "Distal"] : ["Proximal", "Intermediate", "Distal"]).map(s => g("left" + k + s));
        if (c.every(Boolean)) r.lChains.push(c);
      }
      r.lPts = new Float64Array(r.lChains.length * 15);
      // Whole-hand guard points: index tip + joints, then the clearance probes.
      r.gProbes = [[r.iD, TAP.tipExt], [r.iD, 0], [r.iI, 0], ...r.probes];
      r.gS = new Float64Array(r.gProbes.length * 3);
      return (rig = r);
    }

    function leftPts(r) {
      const c = r.lChains, p = r.lPts;
      if (!c.length) return 0;
      r.lUpper.updateMatrixWorld(true);
      for (let i = 0, k = 0; i < c.length; i++) for (let j = 0; j < 5; j++, k += 3) {
        if (j === 0) vA.setFromMatrixPosition(r.lHand.matrixWorld);
        else if (j < 4) vA.setFromMatrixPosition(c[i][j - 1].matrixWorld);
        else vA.copy(c[i][2].position).multiplyScalar(TAP.tipExt).applyMatrix4(c[i][2].matrixWorld);
        vA.sub(vO); p[k] = vA.dot(vAx); p[k + 1] = vA.dot(vAy); p[k + 2] = vA.dot(vN) - depth;
      }
      return c.length;
    }
    // Nearest left segment in front of the glass to screen point (cu, cv):
    // near = [away u, away v, distance].
    function nearLeft(cu, cv) {
      const p = rig.lPts, n = rig.lChains.length * 5;
      near[2] = 9;
      for (let i = 0; i < n; i += 5) for (let j = 0; j < 4; j++) {
        const a = (i + j) * 3, b = a + 3, ex = p[b] - p[a], ey = p[b + 1] - p[a + 1], l2 = ex * ex + ey * ey;
        const t = l2 > 1e-12 ? clamp(((cu - p[a]) * ex + (cv - p[a + 1]) * ey) / l2, 0, 1) : 0;
        if (p[a + 2] + (p[b + 2] - p[a + 2]) * t < 0) continue;
        const du = cu - p[a] - ex * t, dv = cv - p[a + 1] - ey * t, d = Math.sqrt(du * du + dv * dv);
        if (d < near[2]) { near[0] = du; near[1] = dv; near[2] = d; }
      }
    }
    // Lift along the screen normal that keeps every right-hand guard point off
    // the glass (inside the plate) and 2.2 finger radii off the left segments.
    // The hand orientation is fixed before the solve, so lifting the tip
    // translates the whole hand rigidly.
    function handLift(r, sc, rf, cap) {
      const g = r.gProbes, s = r.gS, nl = r.lChains.length;
      for (let i = 0; i < g.length; i++) {
        const nd = g[i][0];
        vA.copy(nd.position).multiplyScalar(g[i][1]);
        for (let o = nd; o && o !== r.hand; o = o.parent) vA.applyQuaternion(o.quaternion).add(o.position);
        vA.sub(vTipL).multiplyScalar(sc).applyQuaternion(qH).add(vTip).sub(vO);
        s[i * 3] = vA.dot(vAx); s[i * 3 + 1] = vA.dot(vAy); s[i * 3 + 2] = vA.dot(vN) - depth;
      }
      let lift = 0;
      for (let it = 0; it < 6; it++) {
        let need = 0;
        for (let i = 0; i < s.length; i += 3) {
          const z = s[i + 2] + lift;
          if (Math.abs(s[i]) <= hw * 1.15 && Math.abs(s[i + 1]) <= hh * 1.15) need = Math.max(need, 0.3 * rf - z);
          if (nl) need = Math.max(need, 2.2 * rf - leftDist(s[i], s[i + 1], z));
        }
        if (need <= 1e-5) break;
        lift = Math.min(lift + need * 1.3, cap);
      }
      return lift;
    }
    // 3D distance from a screen-frame point to the nearest left finger segment.
    function leftDist(x, y, z) {
      const p = rig.lPts, n = rig.lChains.length * 5;
      let m = 81;
      for (let i = 0; i < n; i += 5) for (let j = 0; j < 4; j++) {
        const a = (i + j) * 3, b = a + 3, ex = p[b] - p[a], ey = p[b + 1] - p[a + 1], ez = p[b + 2] - p[a + 2], l2 = ex * ex + ey * ey + ez * ez;
        const t = l2 > 1e-12 ? clamp(((x - p[a]) * ex + (y - p[a + 1]) * ey + (z - p[a + 2]) * ez) / l2, 0, 1) : 0;
        const dx = x - p[a] - ex * t, dy = y - p[a + 1] - ey * t, dz = z - p[a + 2] - ez * t;
        m = Math.min(m, dx * dx + dy * dy + dz * dz);
      }
      return Math.sqrt(m);
    }

    // Wrist target from the tip target and hand orientation, then the elbow:
    // reach clamped to the chain, law-of-cosines angle at the shoulder, bend
    // toward the pole projected off the shoulder -> wrist line.
    function solve(sc) {
      vW.copy(vTipL).multiplyScalar(sc).applyQuaternion(qH); vW.subVectors(vTip, vW);
      vD.subVectors(vW, vS);
      const raw = vD.length(), d = clamp(raw, Math.abs(L1 - L2) + 0.004, (L1 + L2) * 0.998);
      if (raw > 1e-6) vD.divideScalar(raw); else vD.copy(vR);
      const cosA = clamp((L1 * L1 + d * d - L2 * L2) / (2 * L1 * d), -1, 1), sinA = Math.sqrt(Math.max(0, 1 - cosA * cosA));
      vBd.copy(vPole).addScaledVector(vD, -vPole.dot(vD));
      if (vBd.lengthSq() < 1e-10) vBd.set(0, -1, 0).addScaledVector(vD, vD.y);
      vBd.normalize();
      vE.copy(vS).addScaledVector(vD, L1 * cosA).addScaledVector(vBd, L1 * sinA);
      vEnd.copy(vS).addScaledVector(vD, d);
      vU.subVectors(vE, vS).normalize(); vFa.subVectors(vEnd, vE).normalize();
      vHn.crossVectors(vU, vFa);
      if (vHn.lengthSq() < 1e-10) vHn.crossVectors(vPole, vU);
      vHn.normalize();
    }

    function apply(vrm, grip, weight, dt) {
      const r = bind(vrm), step = Number.isFinite(dt) ? clamp(dt, 0, 0.1) : 0;
      const live = !!r && grip?.mode === "palm" && grip.halfH > 0 && !!grip.axisZ && !!grip.origin &&
        Number.isFinite(grip.origin.x + grip.origin.y + grip.origin.z + grip.axisZ.x + grip.axisZ.y + grip.axisZ.z);
      if (live) {
        vO.set(grip.origin.x, grip.origin.y, grip.origin.z); vN.set(grip.axisZ.x, grip.axisZ.y, grip.axisZ.z).normalize();
        vAx.set(grip.axisX.x, grip.axisX.y, grip.axisX.z); vAy.set(grip.axisY.x, grip.axisY.y, grip.axisY.z);
        depth = grip.screenDepth; hw = grip.halfW; hh = grip.halfH;
      }
      // Own damping at the FK bone lerp rate: forced beats snap the weight 0 <-> 1,
      // and a lost palm grip fades out over the last cached screen frame.
      const snap = !stats.active;
      wS += ((live ? clamp(Number.isFinite(weight) ? weight : 0, 0, 1) : 0) - wS) * (1 - Math.exp(-8.5 * step));
      const w = wS * wS * (3 - 2 * wS);
      stats.weight = w; stats.active = !!r && w > 0.001;
      if (!stats.active) return false;
      tapPh = (tapPh + step * TAP.rate) % TAU; suPh = (suPh + step * TAP.su) % TAU; svPh = (svPh + step * TAP.sv) % TAU;

      // FK parent frames this frame (bones were just posed; matrices are stale).
      r.upper.parent.updateWorldMatrix(true, false);
      r.lUpper.parent.updateWorldMatrix(true, false);
      r.upper.parent.matrixWorld.decompose(vA, qP, vScl);
      const sc = Math.abs(vScl.x) > 1e-6 ? Math.abs(vScl.x) : 1;
      vS.copy(r.upper.position).applyMatrix4(r.upper.parent.matrixWorld);
      vL.copy(r.lUpper.position).applyMatrix4(r.lUpper.parent.matrixWorld);
      vR.subVectors(vS, vL); vR.y = 0;
      if (vR.lengthSq() < 1e-10) vR.set(-1, 0, 0);
      vR.normalize(); vUp.set(0, 1, 0); vF.crossVectors(vUp, vR);
      const hl = Math.max(1e-3, r.handLen * sc);
      L1 = Math.max(1e-4, r.lower.position.length() * sc); L2 = Math.max(1e-4, r.hand.position.length() * sc);

      // Index tip in hand-local units through the live (point preset) curl.
      vTipL.copy(r.iD.position).multiplyScalar(TAP.tipExt).applyQuaternion(r.iD.quaternion).add(r.iD.position)
        .applyQuaternion(r.iI.quaternion).add(r.iI.position).applyQuaternion(r.iP.quaternion).add(r.iP.position);
      // Tip target (screen frame, metres): upper-band anchor + scroll drift, pushed
      // off the left grip fingers and eased so nothing pops. It hovers a positive
      // clearance off the glass, dips on taps, and backs off while the FK blend
      // fades in or out.
      const s = Math.max(0, Math.sin(tapPh)), dip = s * s * s * s, sx = vAx.dot(vR) >= 0 ? 1 : -1;
      const rf = TAP.rf * hl, keep = TAP.keep * hl, nl = leftPts(r);
      let cu = sx * (TAP.au + TAP.du * Math.sin(suPh)) * hw, cv = (TAP.av + TAP.dv * Math.sin(svPh)) * hh;
      if (nl) {
        nearLeft(cu, cv);
        if (near[2] < keep && near[2] > 1e-6) { const k = (keep - near[2]) / near[2]; cu += near[0] * k; cv += near[1] * k; }
        cu = clamp(cu, -0.85 * hw, 0.85 * hw); cv = clamp(cv, -0.9 * hh, 0.9 * hh);
      }
      const ke = snap ? 1 : 1 - Math.exp(-TAP.settle * step);
      tU += (cu - tU) * ke; tV += (cv - tV) * ke;
      vTip.copy(vO).addScaledVector(vAx, tU).addScaledVector(vAy, tV)
        .addScaledVector(vN, depth + hl * (TAP.clear + TAP.lift * (1 - dip) + (1 - w) * 0.8));
      // Index aims into the glass, leaning away from the hand, which comes in
      // over the screen's right edge; palm faces down/inward (curled fingers clear).
      vApp.copy(vAx).multiplyScalar(sx * 0.92).addScaledVector(vAy, -0.38).normalize();
      vAim.copy(vN).multiplyScalar(-Math.cos(TAP.approach)).addScaledVector(vApp, -Math.sin(TAP.approach));
      vPalm.copy(vUp).multiplyScalar(-0.8).addScaledVector(vR, -0.3).addScaledVector(vN, -0.25);
      mapQ(qH, vTipL, vPalmL, vAim, vPalm);

      // Elbow pole: down, out to the character right, slightly back.
      vPole.copy(vUp).negate().addScaledVector(vR, 0.55).addScaledVector(vF, -0.2);
      solve(sc);
      // Wrist swing cap: tip the hand toward the forearm by the excess, re-solve.
      let bend = vHd.copy(r.aH).applyQuaternion(qH).angleTo(vFa);
      for (let i = 0; i < 2 && bend > TAP.maxBend + 1e-3; i++) {
        vK.crossVectors(vHd, vFa);
        if (vK.lengthSq() < 1e-10) break;
        qH.premultiply(qA.setFromAxisAngle(vK.normalize(), bend - TAP.maxBend));
        solve(sc);
        bend = vHd.copy(r.aH).applyQuaternion(qH).angleTo(vFa);
      }
      // Whole hand over the glass and the left grip fingers: rises at once,
      // settles back eased.
      const need = handLift(r, sc, rf, 1.5 * hl);
      eL = snap || need > eL ? need : eL + (need - eL) * ke;
      if (eL > 1e-5) { vTip.addScaledVector(vN, eL); solve(sc); bend = vHd.copy(r.aH).applyQuaternion(qH).angleTo(vFa); }
      mapQ(qU, r.aU, vY, vU, vHn);
      mapQ(qL, r.aL, vY, vFa, vHn);
      // Forearm takes part of the hand twist (no candy-wrapper wrist).
      qA.copy(qL).invert().multiply(qH);
      let tw = 2 * Math.atan2(qA.x * r.aL.x + qA.y * r.aL.y + qA.z * r.aL.z, qA.w);
      if (tw > Math.PI) tw -= TAU; else if (tw < -Math.PI) tw += TAU;
      qL.multiply(qA.setFromAxisAngle(r.aL, tw * TAP.foreTwist));
      // World -> local through the FK parent chain, blended over the FK pose.
      r.upper.quaternion.slerp(qA.copy(qP).invert().multiply(qU), w);
      r.lower.quaternion.slerp(qA.copy(qU).invert().multiply(qL), w);
      r.hand.quaternion.slerp(qA.copy(qL).invert().multiply(qH), w);

      r.upper.updateMatrixWorld(true);
      vA.copy(r.iD.position).multiplyScalar(TAP.tipExt).applyMatrix4(r.iD.matrixWorld).sub(vO);
      stats.clearance = vA.dot(vN) - depth;
      stats.u = hw > 0 ? vA.dot(vAx) / hw : 0; stats.v = hh > 0 ? vA.dot(vAy) / hh : 0;
      let oc = 9, lg = nl ? leftDist(vA.dot(vAx), vA.dot(vAy), vA.dot(vN) - depth) : 9;
      for (let i = -2; i < r.probes.length; i++) {
        const p = i < 0 ? null : r.probes[i], n = p ? p[0] : i === -2 ? r.iD : r.iI;
        vA.copy(n.position).multiplyScalar(p ? p[1] : 0).applyMatrix4(n.matrixWorld).sub(vO);
        const x = vA.dot(vAx), y = vA.dot(vAy), z = vA.dot(vN) - depth;
        if (nl) lg = Math.min(lg, leftDist(x, y, z));
        if (p && Math.abs(x) <= hw * 1.15 && Math.abs(y) <= hh * 1.15) oc = Math.min(oc, z);
      }
      stats.otherClear = oc; stats.leftGap = nl ? lg - 2 * rf : 9; stats.wristBendDeg = bend / DEG; stats.elbowFlexDeg = vU.angleTo(vFa) / DEG; stats.reachErr = vEnd.distanceTo(vW);
      return true;
    }
    return { apply, stats, TAP };
  }

  function createPhoneGaze(THREE) {
    const center = new THREE.Vector3(), scan = new THREE.Vector3();
    const sight = new THREE.Vector3(), eye = new THREE.Vector3();
    const parentWorld = new THREE.Quaternion(), pose = new THREE.Quaternion(), aim = new THREE.Quaternion();
    const neckUndo = new THREE.Quaternion(), rawParent = new THREE.Quaternion();
    const euler = new THREE.Euler(0, 0, 0, "YXZ");
    const maxYaw = 42 * DEG, minPitch = -24 * DEG, maxPitchDown = 16 * DEG;
    const finite = v => Number.isFinite(v.x) && Number.isFinite(v.y) && Number.isFinite(v.z);
    let yaw = 0, pitch = 0;
    const forwardSign = vrm => vrm.meta?.metaVersion === "0" ? -1 : 1;

    function angles(head, left, right, parent, sign) {
      if (left && right) left.getWorldPosition(sight).lerp(right.getWorldPosition(eye), 0.5);
      else (left || right || head).getWorldPosition(sight);
      parent.getWorldQuaternion(parentWorld);
      sight.subVectors(center, sight).applyQuaternion(parentWorld.invert());
      if (!finite(sight) || sight.lengthSq() < 1e-8) return false;
      yaw = Math.atan2(sign * sight.x, sign * sight.z);
      pitch = Math.atan2(-sight.y, Math.hypot(sight.x, sight.z));
      return true;
    }

    function eyeDownLimit(applier) {
      // Close reading uses more vertical eye travel than the default LookAt.
      const degrees = applier?.rangeMapVerticalDown?.outputScale;
      return clamp(degrees * 2.8, 0, 28) * DEG;
    }

    function headPitch(eyeLimit) {
      return clamp(pitch - Math.min(Math.max(pitch * 0.62, 0), eyeLimit), minPitch, maxPitchDown);
    }

    function apply(vrm, readScreen, target, hold, elapsed) {
      if (!(hold > 0) || !target || !readScreen?.(center) || !finite(center)) return false;
      const humanoid = vrm?.humanoid;
      const head = humanoid?.getNormalizedBoneNode?.("head");
      if (!head?.parent) return false;
      const neck = humanoid.getNormalizedBoneNode("neck");
      const left = humanoid.getNormalizedBoneNode("leftEye"), right = humanoid.getNormalizedBoneNode("rightEye");
      const sign = forwardSign(vrm);
      const neckParent = head.parent === neck ? neck.parent : null;
      const parent = neckParent || head.parent;
      const w = Math.min(hold, 1);
      if (!angles(head, left, right, parent, sign)) return false;
      const applier = vrm.lookAt?.applier;
      // Bone maps specify degrees. Expression maps specify blendshape weights.
      const downLimit = applier?.constructor.type === "bone" ? eyeDownLimit(applier) : NaN;
      const eyeLimit = Number.isFinite(downLimit) ? downLimit : 8 * DEG;
      pose.copy(head.quaternion);
      aim.copy(pose);
      if (neckParent) aim.premultiply(neck.quaternion);
      const roll = euler.setFromQuaternion(aim).z;
      neckUndo.identity();
      if (neckParent) {
        const neckYaw = clamp(yaw, -maxYaw, maxYaw) * 0.48;
        const neckPitch = headPitch(eyeLimit) * 0.22;
        aim.setFromEuler(euler.set(sign * neckPitch, neckYaw, 0));
        neck.quaternion.slerp(aim, w);
        neckUndo.copy(aim).invert();
      }
      // The eye midpoint moves around the head pivot as the face tilts.
      for (let i = 0; i < 4 && angles(head, left, right, parent, sign); i++) {
        const y = clamp(yaw, -maxYaw, maxYaw);
        aim.setFromEuler(euler.set(sign * headPitch(eyeLimit), y, roll)).premultiply(neckUndo);
        head.quaternion.copy(pose).slerp(aim, w);
      }

      // The reading scan lives in the glass plane and spans a few percent of it.
      const t = Number.isFinite(elapsed) ? elapsed : 0;
      if (!readScreen(scan, 0.004 * Math.sin(t * 5.3), 0.004 * Math.sin(t * 2.1)) || !finite(scan)) scan.copy(center);
      if (w === 1) target.position.copy(scan);
      else target.position.lerp(scan, w);
      return true;
    }

    function convergeEye(humanoid, applier, name, left, point, w, sign) {
      const eyeNode = humanoid?.getNormalizedBoneNode?.(name), rawEye = humanoid?.getRawBoneNode?.(name);
      if (!eyeNode?.parent || !rawEye?.parent) return;
      eyeNode.parent.getWorldQuaternion(parentWorld);
      sight.subVectors(point, rawEye.getWorldPosition(eye)).applyQuaternion(aim.copy(parentWorld).invert());
      if (!finite(sight) || sight.lengthSq() < 1e-8) return;
      const y = Math.atan2(sign * sight.x, sign * sight.z);
      const p = Math.atan2(-sight.y, Math.hypot(sight.x, sight.z));
      const horizontal = ((y >= 0) === left ? applier.rangeMapHorizontalOuter : applier.rangeMapHorizontalInner)?.outputScale * DEG;
      const vertical = p >= 0 ? eyeDownLimit(applier) : applier.rangeMapVerticalUp?.outputScale * DEG;
      if (!(horizontal >= 0 && vertical >= 0) || !Number.isFinite(horizontal + vertical)) return;
      aim.setFromEuler(euler.set(sign * clamp(p, -vertical, vertical), clamp(y, -horizontal, horizontal), 0));
      pose.copy(eyeNode.quaternion).invert();
      eyeNode.quaternion.slerp(aim, w);
      // Transfer the normalized eye delta into the raw bone's parent frame.
      rawEye.parent.getWorldQuaternion(rawParent);
      parentWorld.premultiply(rawParent.invert());
      aim.copy(eyeNode.quaternion).multiply(pose);
      rawEye.quaternion.premultiply(aim.premultiply(parentWorld).multiply(parentWorld.invert()));
    }

    function convergeEyes(vrm, target, w) {
      const applier = vrm.lookAt?.applier;
      if (!(w > 0) || applier?.constructor.type !== "bone") return;
      w = Math.min(w, 1);
      const point = target.getWorldPosition(scan);
      const sign = forwardSign(vrm);
      // A nearby phone needs separate rays for the two eyes. The native LookAt
      // drives a shared direction, and still handles the target for all rigs.
      convergeEye(vrm.humanoid, applier, "leftEye", true, point, w, sign);
      convergeEye(vrm.humanoid, applier, "rightEye", false, point, w, sign);
    }

    return { apply, convergeEyes };
  }

  C.vrmPhoneTap = { createPhoneTapArm, createPhoneGaze, TAP };
})(window.WsCompanion);
