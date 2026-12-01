// Lightweight stylized 3D viewport stand-in, PiP bust renderer, and interactive gizmo overlay.
(function (global) {
  "use strict";

  function degToRad(d) {
    return (Number(d) || 0) * Math.PI / 180;
  }

  function createStageRenderer(opts) {
    const canvas = opts.canvas;
    const overlay = opts.overlay;
    const pipCanvas = opts.pipCanvas;
    const viewport = opts.viewport;

    let camera = { yaw: 0.24, pitch: 0.14, zoom: 1.0 };
    let gizmoMode = "ik";
    let theme = "dark";
    let lastPoseState = null;
    let dragState = null;
    let activeHandles = [];

    function setTheme(next) {
      theme = next === "light" ? "light" : "dark";
    }

    function setGizmoMode(mode) {
      gizmoMode = mode || "ik";
    }

    function resetCamera() {
      camera = { yaw: 0.24, pitch: 0.14, zoom: 1.0 };
    }

    function project(p, w, h, cam, scaleFactor) {
      const cy = Math.cos(cam.yaw);
      const sy = Math.sin(cam.yaw);
      const cp = Math.cos(cam.pitch);
      const sp = Math.sin(cam.pitch);

      const x0 = p[0];
      const y0 = p[1] - (cam.targetY ?? 1.08);
      const z0 = p[2] - (cam.targetZ ?? 0.08);

      const x1 = x0 * cy - z0 * sy;
      const z1 = x0 * sy + z0 * cy;
      const y2 = y0 * cp - z1 * sp;
      const z2 = y0 * sp + z1 * cp;

      const dist = 2.6 / (cam.zoom || 1);
      const depth = Math.max(0.4, dist + z2);
      const f = (Math.min(w, h) * (scaleFactor || 1.15)) / depth;

      return {
        x: w * 0.5 + x1 * f,
        y: h * 0.54 - y2 * f,
        scale: f,
        depth
      };
    }

    // Solve simple 2-bone arm IK in 3D towards target
    function solveArm(shoulder, handTarget, isLeft, fkUpper, fkLower, ikActive) {
      const upperLen = 0.27;
      const lowerLen = 0.25;
      if (!ikActive) {
        // Drive from FK Euler approximation (VRM-like arm angles)
        const sgn = isLeft ? -1 : 1;
        const uz = degToRad(fkUpper[2] || (sgn * 72));
        const uy = degToRad(fkUpper[1] || 0);
        const lz = degToRad(fkLower[2] || 0);
        const ly = degToRad(fkLower[1] || 0);

        const dirU = [
          Math.cos(uz) * (isLeft ? 1 : -1) * Math.cos(uy),
          Math.sin(uz) * (isLeft ? 1 : -1),
          Math.sin(uy) * (isLeft ? -1 : 1) + 0.12
        ];
        const normU = Math.hypot(dirU[0], dirU[1], dirU[2]) || 1;
        const elbow = [
          shoulder[0] + (dirU[0] / normU) * upperLen,
          shoulder[1] + (dirU[1] / normU) * upperLen,
          shoulder[2] + (dirU[2] / normU) * upperLen
        ];
        const totalZ = uz + lz;
        const totalY = uy + ly;
        const dirL = [
          Math.cos(totalZ) * (isLeft ? 1 : -1) * Math.cos(totalY),
          Math.sin(totalZ) * (isLeft ? 1 : -1),
          Math.sin(totalY) * (isLeft ? -1 : 1) + 0.22
        ];
        const normL = Math.hypot(dirL[0], dirL[1], dirL[2]) || 1;
        const hand = [
          elbow[0] + (dirL[0] / normL) * lowerLen,
          elbow[1] + (dirL[1] / normL) * lowerLen,
          elbow[2] + (dirL[2] / normL) * lowerLen
        ];
        return { elbow, hand };
      }

      const dx = handTarget[0] - shoulder[0];
      const dy = handTarget[1] - shoulder[1];
      const dz = handTarget[2] - shoulder[2];
      const d = Math.max(0.08, Math.min(upperLen + lowerLen - 0.01, Math.hypot(dx, dy, dz)));
      const cosA = (upperLen * upperLen + d * d - lowerLen * lowerLen) / (2 * upperLen * d);
      const sinA = Math.sqrt(Math.max(0, 1 - cosA * cosA));
      const nx = dx / d;
      const ny = dy / d;
      const nz = dz / d;
      // Pole direction pushes elbow outward & slightly backward/down
      const pole = [isLeft ? 0.55 : -0.55, -0.55, -0.45];
      const dot = pole[0] * nx + pole[1] * ny + pole[2] * nz;
      let px = pole[0] - dot * nx;
      let py = pole[1] - dot * ny;
      let pz = pole[2] - dot * nz;
      const plen = Math.hypot(px, py, pz) || 1;
      px /= plen; py /= plen; pz /= plen;

      const elbow = [
        shoulder[0] + upperLen * (cosA * nx + sinA * px),
        shoulder[1] + upperLen * (cosA * ny + sinA * py),
        shoulder[2] + upperLen * (cosA * nz + sinA * pz)
      ];
      return { elbow, hand: [...handTarget] };
    }

    function computeRigJoints(pose) {
      const spineTilt = degToRad(pose.bones.spine[0] + pose.bones.chest[0]) * 0.5;
      const hips = [0, 0.88, 0];
      const chest = [0, 1.18, 0.02 + Math.sin(spineTilt) * 0.04];
      const neck = [0, 1.37, 0.02 + Math.sin(spineTilt) * 0.05];

      let headPitch = degToRad(pose.bones.head[0]);
      let headYaw = degToRad(pose.bones.head[1]);
      const headRoll = degToRad(pose.bones.head[2]);
      if (pose.ik.head.active) {
        const tgt = pose.ik.head.target;
        headYaw += Math.atan2(tgt[0], Math.max(0.2, tgt[2])) * 0.45;
        headPitch += Math.atan2(1.48 - tgt[1], Math.max(0.2, tgt[2])) * 0.45;
      }

      const head = [Math.sin(headYaw) * 0.02, 1.50 - Math.sin(headPitch) * 0.02, 0.04];
      const shoulderL = [0.17, 1.33, 0.02];
      const shoulderR = [-0.17, 1.33, 0.02];

      const armL = solveArm(
        shoulderL,
        pose.ik.hand_l.pos,
        true,
        pose.bones.leftUpperArm,
        pose.bones.leftLowerArm,
        pose.ik.hand_l.active
      );
      const armR = solveArm(
        shoulderR,
        pose.ik.hand_r.pos,
        false,
        pose.bones.rightUpperArm,
        pose.bones.rightLowerArm,
        pose.ik.hand_r.active
      );

      // Update passive hand positions if FK drove them
      if (!pose.ik.hand_l.active) pose.ik.hand_l.pos = [...armL.hand];
      if (!pose.ik.hand_r.active) pose.ik.hand_r.pos = [...armR.hand];

      return {
        hips, chest, neck, head, headPitch, headYaw, headRoll,
        shoulderL, shoulderR, armL, armR
      };
    }

    function drawScene(ctx, w, h, cam, pose, joints, isPip) {
      ctx.clearRect(0, 0, w, h);
      const isLight = theme === "light";
      const gridCol = isLight ? "rgba(34,36,42,0.10)" : "rgba(231,231,228,0.08)";
      const deskFill = isLight ? "rgba(180,176,166,0.45)" : "rgba(34,37,45,0.72)";
      const deskEdge = isLight ? "rgba(34,36,42,0.18)" : "rgba(231,231,228,0.14)";
      const bodyFill = isLight ? "#363b47" : "#2e3442";
      const bodyStroke = isLight ? "#1f232c" : "#8b97b3";
      const skinFill = isLight ? "#f4d7c8" : "#d8c4b8";
      const accentHair = isLight ? "#2a3142" : "#6b85c8";

      const sf = isPip ? 1.55 : 1.18;

      if (!isPip) {
        // Studio floor grid
        ctx.strokeStyle = gridCol;
        ctx.lineWidth = 1;
        for (let g = -1.2; g <= 1.21; g += 0.3) {
          const a = project([g, 0.25, -0.8], w, h, cam, sf);
          const b = project([g, 0.25, 1.0], w, h, cam, sf);
          ctx.beginPath(); ctx.moveTo(a.x, a.y); ctx.lineTo(b.x, b.y); ctx.stroke();
        }
        for (let z = -0.8; z <= 1.01; z += 0.3) {
          const a = project([-1.2, 0.25, z], w, h, cam, sf);
          const b = project([1.2, 0.25, z], w, h, cam, sf);
          ctx.beginPath(); ctx.moveTo(a.x, a.y); ctx.lineTo(b.x, b.y); ctx.stroke();
        }
      }

      // Desk slab at y=0.77
      const dCorners = [
        project([-0.55, 0.77, 0.16], w, h, cam, sf),
        project([0.55, 0.77, 0.16], w, h, cam, sf),
        project([0.55, 0.77, 0.56], w, h, cam, sf),
        project([-0.55, 0.77, 0.56], w, h, cam, sf)
      ];
      ctx.beginPath();
      ctx.moveTo(dCorners[0].x, dCorners[0].y);
      dCorners.slice(1).forEach((pt) => ctx.lineTo(pt.x, pt.y));
      ctx.closePath();
      ctx.fillStyle = deskFill;
      ctx.fill();
      ctx.strokeStyle = deskEdge;
      ctx.lineWidth = 1;
      ctx.stroke();

      // Desk spot marker
      const spotP = project([0, 0.775, 0.29], w, h, cam, sf);
      ctx.beginPath();
      ctx.ellipse(spotP.x, spotP.y, 18 * (spotP.scale / 380), 8 * (spotP.scale / 380), 0, 0, Math.PI * 2);
      ctx.strokeStyle = isLight ? "rgba(47,95,208,0.28)" : "rgba(122,162,255,0.28)";
      ctx.setLineDash([3, 3]);
      ctx.stroke();
      ctx.setLineDash([]);

      // Project skeleton
      const pHips = project(joints.hips, w, h, cam, sf);
      const pChest = project(joints.chest, w, h, cam, sf);
      const pNeck = project(joints.neck, w, h, cam, sf);
      const pHead = project(joints.head, w, h, cam, sf);
      const pShL = project(joints.shoulderL, w, h, cam, sf);
      const pShR = project(joints.shoulderR, w, h, cam, sf);
      const pElbL = project(joints.armL.elbow, w, h, cam, sf);
      const pHandL = project(joints.armL.hand, w, h, cam, sf);
      const pElbR = project(joints.armR.elbow, w, h, cam, sf);
      const pHandR = project(joints.armR.hand, w, h, cam, sf);

      // Torso silhouette
      ctx.beginPath();
      ctx.moveTo(pShL.x, pShL.y);
      ctx.lineTo(pShR.x, pShR.y);
      ctx.lineTo(pHips.x - 24 * (pHips.scale / 380), pHips.y);
      ctx.lineTo(pHips.x + 24 * (pHips.scale / 380), pHips.y);
      ctx.closePath();
      ctx.fillStyle = bodyFill;
      ctx.fill();
      ctx.strokeStyle = bodyStroke;
      ctx.lineWidth = 1.6;
      ctx.stroke();

      // Neck & Collar
      ctx.beginPath();
      ctx.moveTo(pChest.x, pChest.y);
      ctx.lineTo(pNeck.x, pNeck.y);
      ctx.lineTo(pHead.x, pHead.y);
      ctx.strokeStyle = skinFill;
      ctx.lineWidth = Math.max(5, 11 * (pNeck.scale / 380));
      ctx.lineCap = "round";
      ctx.stroke();

      // Arms helper
      function drawArm(pSh, pElb, pHand, handRotZ, isActiveIk, colorHex) {
        ctx.beginPath();
        ctx.moveTo(pSh.x, pSh.y);
        ctx.lineTo(pElb.x, pElb.y);
        ctx.lineTo(pHand.x, pHand.y);
        ctx.strokeStyle = isActiveIk ? colorHex : bodyStroke;
        ctx.lineWidth = Math.max(4, 10 * (pSh.scale / 380));
        ctx.lineCap = "round";
        ctx.lineJoin = "round";
        ctx.stroke();

        // Hand capsule (reflects wave bone Z rotation!)
        ctx.save();
        ctx.translate(pHand.x, pHand.y);
        ctx.rotate(degToRad(handRotZ) * 0.6);
        ctx.beginPath();
        ctx.roundRect(-6, -8, 12, 16, 5);
        ctx.fillStyle = skinFill;
        ctx.fill();
        ctx.strokeStyle = isActiveIk ? colorHex : bodyStroke;
        ctx.lineWidth = 1.4;
        ctx.stroke();
        ctx.restore();
      }

      // Draw back-to-front roughly by depth
      if (pHandL.depth > pHandR.depth) {
        drawArm(pShL, pElbL, pHandL, pose.bones.leftHand[2], pose.ik.hand_l.active, "#5fd0e0");
      } else {
        drawArm(pShR, pElbR, pHandR, pose.bones.rightHand[2], pose.ik.hand_r.active, "#ff8a80");
      }

      // Head + Hair + Face Expression
      const headR = Math.max(14, 34 * (pHead.scale / 380));
      ctx.save();
      ctx.translate(pHead.x, pHead.y);
      ctx.rotate(joints.headRoll * 0.5);

      // Hair back halo
      ctx.beginPath();
      ctx.arc(0, -headR * 0.12, headR * 1.12, Math.PI * 0.85, Math.PI * 2.15);
      ctx.fillStyle = accentHair;
      ctx.fill();

      // Face circle
      ctx.beginPath();
      ctx.arc(0, 0, headR, 0, Math.PI * 2);
      ctx.fillStyle = skinFill;
      ctx.fill();
      ctx.strokeStyle = bodyStroke;
      ctx.lineWidth = 1.5;
      ctx.stroke();

      // Hair fringe
      ctx.beginPath();
      ctx.arc(0, -headR * 0.25, headR * 1.02, Math.PI * 1.05, Math.PI * 1.95);
      ctx.fillStyle = accentHair;
      ctx.fill();

      // Eyes & expression shifted by headYaw/look
      const gx = Math.sin(joints.headYaw) * headR * 0.25;
      const gy = Math.sin(joints.headPitch) * headR * 0.18;
      const eyeY = -headR * 0.02 + gy;
      const eyeSpread = headR * 0.36;
      const happyW = pose.expr.happy || 0;
      const halfLidW = pose.expr.half_lid || 0;
      const curiousW = pose.expr.curious || 0;

      ctx.strokeStyle = "#1d2028";
      ctx.fillStyle = "#1d2028";
      ctx.lineWidth = Math.max(1.4, headR * 0.08);
      [-1, 1].forEach((side) => {
        const ex = gx + side * eyeSpread;
        if (happyW > 0.25) {
          ctx.beginPath();
          ctx.arc(ex, eyeY + 2, headR * 0.14, Math.PI * 1.1, Math.PI * 1.9);
          ctx.stroke();
        } else if (halfLidW > 0.2) {
          ctx.beginPath();
          ctx.moveTo(ex - headR * 0.13, eyeY);
          ctx.lineTo(ex + headR * 0.13, eyeY + 1);
          ctx.stroke();
        } else {
          ctx.beginPath();
          ctx.ellipse(ex, eyeY, headR * 0.1, headR * (0.13 + curiousW * 0.04), 0, 0, Math.PI * 2);
          ctx.fill();
        }
      });

      // Mouth
      ctx.beginPath();
      const my = headR * 0.36 + gy * 0.6;
      if (happyW > 0.2) {
        ctx.arc(gx, my - 2, headR * 0.18, 0.15, Math.PI - 0.15);
      } else if (curiousW > 0.25) {
        ctx.ellipse(gx, my, headR * 0.08, headR * 0.06, 0, 0, Math.PI * 2);
      } else {
        ctx.moveTo(gx - headR * 0.12, my);
        ctx.lineTo(gx + headR * 0.12, my);
      }
      ctx.stroke();
      ctx.restore();

      // Front arm
      if (pHandL.depth > pHandR.depth) {
        drawArm(pShR, pElbR, pHandR, pose.bones.rightHand[2], pose.ik.hand_r.active, "#ff8a80");
      } else {
        drawArm(pShL, pElbL, pHandL, pose.bones.leftHand[2], pose.ik.hand_l.active, "#5fd0e0");
      }

      // Props
      if (pose.props.phone && pose.props.phone.show) {
        const pp = project(pose.props.phone.pos, w, h, cam, sf);
        const pw = 16 * (pp.scale / 380);
        const ph = 28 * (pp.scale / 380);
        ctx.save();
        ctx.translate(pp.x, pp.y);
        ctx.rotate(pose.props.phone.attach === "desk#spot" ? Math.PI * 0.42 : -0.18);
        ctx.fillStyle = "#161a24";
        ctx.strokeStyle = "#8fe0a8";
        ctx.lineWidth = 1.6;
        ctx.beginPath();
        ctx.roundRect(-pw * 0.5, -ph * 0.5, pw, ph, 3);
        ctx.fill();
        ctx.stroke();
        // Glowing screen
        ctx.fillStyle = "rgba(122,162,255,0.45)";
        ctx.fillRect(-pw * 0.36, -ph * 0.36, pw * 0.72, ph * 0.72);
        ctx.restore();
      }

      if (pose.props.coffee && pose.props.coffee.show) {
        const cp = project(pose.props.coffee.pos, w, h, cam, sf);
        const mr = 10 * (cp.scale / 380);
        ctx.save();
        ctx.translate(cp.x, cp.y);
        ctx.fillStyle = "#d9c7b2";
        ctx.strokeStyle = "#8fe0a8";
        ctx.lineWidth = 1.6;
        ctx.beginPath();
        ctx.roundRect(-mr, -mr * 1.1, mr * 2, mr * 2.2, 4);
        ctx.fill();
        ctx.stroke();
        ctx.beginPath();
        ctx.arc(mr, 0, mr * 0.55, -Math.PI * 0.5, Math.PI * 0.5);
        ctx.stroke();
        ctx.restore();
      }

      if (pose.props.laptop && pose.props.laptop.show) {
        const lp = project(pose.props.laptop.pos, w, h, cam, sf);
        ctx.save();
        ctx.translate(lp.x, lp.y);
        ctx.fillStyle = "#262b36";
        ctx.strokeStyle = "#8fe0a8";
        ctx.lineWidth = 1.4;
        ctx.beginPath();
        ctx.roundRect(-24, -14, 48, 28, 4);
        ctx.fill();
        ctx.stroke();
        ctx.restore();
      }

      // LookAt ray in main stage
      if (!isPip && pose.look.active) {
        const pLook = project(pose.look.pos, w, h, cam, sf);
        ctx.save();
        ctx.beginPath();
        ctx.moveTo(pHead.x, pHead.y);
        ctx.lineTo(pLook.x, pLook.y);
        ctx.strokeStyle = "rgba(183,165,245,0.45)";
        ctx.setLineDash([4, 4]);
        ctx.lineWidth = 1.4;
        ctx.stroke();
        ctx.restore();
      }

      return { pHandL, pHandR, pElbL, pElbR, pHead };
    }

    function renderOverlay(w, h, pose, joints, cam) {
      const handles = [];
      const pHandL = project(pose.ik.hand_l.pos, w, h, cam, 1.18);
      const pHandR = project(pose.ik.hand_r.pos, w, h, cam, 1.18);
      const pElbL = project(joints.armL.elbow, w, h, cam, 1.18);
      const pElbR = project(joints.armR.elbow, w, h, cam, 1.18);
      const pLook = project(pose.look.pos, w, h, cam, 1.18);

      let activePropName = null;
      if (pose.props.phone && pose.props.phone.show) activePropName = "phone";
      else if (pose.props.coffee && pose.props.coffee.show) activePropName = "coffee";

      if (gizmoMode === "ik") {
        handles.push({ id: "hand_l", kind: "ik", label: "hand_l", x: pHandL.x, y: pHandL.y, color: "var(--c-l)", world: pose.ik.hand_l.pos });
        handles.push({ id: "hand_r", kind: "ik", label: "hand_r", x: pHandR.x, y: pHandR.y, color: "var(--c-r)", world: pose.ik.hand_r.pos });
      } else if (gizmoMode === "pole") {
        handles.push({ id: "pole_l", kind: "pole", label: "pole_l", x: pElbL.x, y: pElbL.y, color: "var(--c-pole)", world: joints.armL.elbow });
        handles.push({ id: "pole_r", kind: "pole", label: "pole_r", x: pElbR.x, y: pElbR.y, color: "var(--c-pole)", world: joints.armR.elbow });
      } else if (gizmoMode === "look") {
        handles.push({ id: "look", kind: "look", label: "look", x: pLook.x, y: pLook.y, color: "var(--c-look)", world: pose.look.pos });
      } else if (gizmoMode === "prop") {
        const pObj = activePropName ? pose.props[activePropName] : pose.props.phone;
        const pp = project(pObj.pos, w, h, cam, 1.18);
        handles.push({ id: activePropName || "phone", kind: "prop", label: activePropName || "phone", x: pp.x, y: pp.y, color: "var(--c-prop)", world: pObj.pos });
      }

      activeHandles = handles;
      overlay.setAttribute("viewBox", `0 0 ${w} ${h}`);
      overlay.innerHTML = handles.map((hd) => {
        const shape = hd.kind === "pole"
          ? `<polygon points="${hd.x},${hd.y - 9} ${hd.x + 9},${hd.y} ${hd.x},${hd.y + 9} ${hd.x - 9},${hd.y}" fill="${hd.color}" fill-opacity="0.24" stroke="${hd.color}" stroke-width="2"/>`
          : hd.kind === "look"
            ? `<circle cx="${hd.x}" cy="${hd.y}" r="11" fill="${hd.color}" fill-opacity="0.16" stroke="${hd.color}" stroke-width="2"/><circle cx="${hd.x}" cy="${hd.y}" r="3" fill="${hd.color}"/>`
            : `<circle cx="${hd.x}" cy="${hd.y}" r="10" fill="${hd.color}" fill-opacity="0.20" stroke="${hd.color}" stroke-width="2"/><line x1="${hd.x - 14}" y1="${hd.y}" x2="${hd.x + 14}" y2="${hd.y}" stroke="${hd.color}" stroke-width="1.2" opacity="0.65"/><line x1="${hd.x}" y1="${hd.y - 14}" x2="${hd.x}" y2="${hd.y + 14}" stroke="${hd.color}" stroke-width="1.2" opacity="0.65"/>`;
        return `<g class="rs-gizmo-handle" data-handle="${hd.id}" style="pointer-events:auto;cursor:grab">
          ${shape}
          <rect x="${hd.x + 13}" y="${hd.y - 10}" width="${hd.label.length * 6.8 + 10}" height="17" rx="5" fill="rgba(20,21,24,0.82)"/>
          <text x="${hd.x + 18}" y="${hd.y + 2}" fill="#e7e7e4" font-size="10.5" font-family="ui-monospace,monospace" font-weight="600">${hd.label}</text>
        </g>`;
      }).join("");
    }

    function render(poseState) {
      lastPoseState = poseState;
      const rect = viewport.getBoundingClientRect();
      const w = Math.max(240, Math.round(rect.width));
      const h = Math.max(200, Math.round(rect.height));
      const dpr = Math.min(2, window.devicePixelRatio || 1);

      if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
        canvas.width = Math.round(w * dpr);
        canvas.height = Math.round(h * dpr);
      }
      const ctx = canvas.getContext("2d");
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);

      const joints = computeRigJoints(poseState);
      drawScene(ctx, w, h, { ...camera, targetY: 1.06, targetZ: 0.08 }, poseState, joints, false);
      renderOverlay(w, h, poseState, joints, { ...camera, targetY: 1.06, targetZ: 0.08 });

      if (pipCanvas && pipCanvas.offsetParent !== null) {
        const pr = pipCanvas.getBoundingClientRect();
        const pw = Math.max(100, Math.round(pr.width));
        const ph = Math.max(100, Math.round(pr.height));
        if (pipCanvas.width !== Math.round(pw * dpr) || pipCanvas.height !== Math.round(ph * dpr)) {
          pipCanvas.width = Math.round(pw * dpr);
          pipCanvas.height = Math.round(ph * dpr);
        }
        const pctx = pipCanvas.getContext("2d");
        pctx.setTransform(dpr, 0, 0, dpr, 0, 0);
        drawScene(pctx, pw, ph, { yaw: 0.05, pitch: 0.04, zoom: 1.45, targetY: 1.28, targetZ: 0.1 }, poseState, joints, true);
      }
    }

    // Bind pointer interaction for gizmo dragging & orbit camera
    function bindInteractions() {
      overlay.addEventListener("pointerdown", (e) => {
        const g = e.target.closest("[data-handle]");
        if (!g) return;
        e.stopPropagation();
        const id = g.getAttribute("data-handle");
        const hd = activeHandles.find((h) => h.id === id);
        if (!hd) return;
        dragState = {
          type: "gizmo",
          handle: hd,
          lastX: e.clientX,
          lastY: e.clientY,
          accum: [0, 0, 0]
        };
        overlay.setPointerCapture?.(e.pointerId);
      });

      viewport.addEventListener("pointerdown", (e) => {
        if (e.target.closest(".rs-float, .rs-pip, [data-handle]")) return;
        dragState = {
          type: "orbit",
          lastX: e.clientX,
          lastY: e.clientY
        };
      });

      window.addEventListener("pointermove", (e) => {
        if (!dragState) return;
        const dx = e.clientX - dragState.lastX;
        const dy = e.clientY - dragState.lastY;
        dragState.lastX = e.clientX;
        dragState.lastY = e.clientY;

        if (dragState.type === "orbit") {
          camera.yaw += dx * 0.008;
          camera.pitch = Math.max(-0.5, Math.min(0.75, camera.pitch + dy * 0.006));
          if (lastPoseState) render(lastPoseState);
          return;
        }
        if (dragState.type === "gizmo") {
          const sens = 0.0024;
          const worldDx = dx * sens * Math.cos(camera.yaw);
          const worldDy = -dy * sens;
          const worldDz = -dx * sens * Math.sin(camera.yaw);
          opts.onGizmoDrag?.(dragState.handle.kind, dragState.handle.id, [worldDx, worldDy, worldDz]);
        }
      });

      window.addEventListener("pointerup", () => {
        if (dragState && dragState.type === "gizmo") {
          opts.onGizmoRelease?.(dragState.handle.kind, dragState.handle.id);
        }
        dragState = null;
      });
    }

    bindInteractions();

    return {
      render,
      setTheme,
      setGizmoMode,
      resetCamera
    };
  }

  global.MockRigStageRenderer = { create: createStageRenderer };
})(window);
