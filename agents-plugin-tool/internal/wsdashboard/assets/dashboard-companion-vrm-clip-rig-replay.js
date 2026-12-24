(function (C) {
  "use strict";

  // Checkpoints contain only canonical, unbiased solver state. Final samples
  // use a deep copy so neither sampling cadence nor seek direction enters it.
  function createClipRigReplay(ctx) {
    const {
      THREE, engine, scene, host, bones, solvers, boneBasis, hips, hipsRest,
      matrixNodes, stagedProps, v, tmp, transform, worldPosition, syncBones, anchor,
      state: rs
    } = ctx;
    const step = 1 / 30, checkpointEvery = 15, checkpointLimit = 128, tau = 2 * Math.PI;
    const effectors = ["hand_l", "hand_r"];
    const pair = () => ({ hand_l: solvers.createArmState(), hand_r: solvers.createArmState() });
    function copyPair(dst, src) {
      for (const name of effectors) solvers.copyArmState(dst[name], src[name]);
    }
    const fresh = pair(), head = pair(), peek = pair(), carry = pair(), loopStart = pair(), loopEnd = pair();
    rs.frameStates = peek;
    rs.replaying = false;
    rs.captureTargets = undefined;
    rs.captureRevision = 0;
    let headStep = -1, spacing = checkpointEvery;
    let trajectoryKey, trajectoryInputs, trajectoryRest, trajectoryVersion, trajectoryScrub, windingReady = false;
    let seeking = false;
    const winding = { hand_l: 0, hand_r: 0 }, checkpoints = new Map();
    const replayTime = { total: 0, dt: step, scrub: true };
    const noop = () => {};
    const replayHost = { ...host,
      pose(result) {
        for (const [name, value] of result.bones) bones.get(name)?.quaternion.fromArray(value);
        if (hipsRest && result.hips) hips.position.copy(hips.parent.worldToLocal(v.fromArray(result.hips)));
        syncBones();
      },
      expressions: noop, spring: noop, eyes: noop, baseEyes: noop,
      convergence: noop, eyeSmile: noop, releaseProp: noop
    };
    const replayMixer = engine.createMixer(replayHost);
    // An invisible transform stand-in gives replay the same coffee anchors
    // without constructing or attaching a render model during a seek.
    const replayCup = new THREE.Object3D();
    replayCup.parent = scene;
    rs.replayCup = replayCup;
    const batches = [];
    let batchDepth = 0, batchState;
    const pinCaptures = new Map(), seekPinCaptures = new Map();
    let continuity;
    const baseInputValues = new Map();
    let baseInputRevision = 0;
    function baseInputKey() {
      const baseTargets = rs.baseTargets;
      let changed = false, count = 0;
      for (const name in baseTargets) {
        const angles = baseTargets[name];
        let saved = baseInputValues.get(name);
        if (!saved) { saved = []; baseInputValues.set(name, saved); changed = true; }
        for (let i = 0; i < 3; i++) {
          if (!Object.is(saved[i], angles[i])) { saved[i] = angles[i]; changed = true; }
        }
        count++;
      }
      if (count !== baseInputValues.size) {
        for (const name of baseInputValues.keys()) if (!Object.hasOwn(baseTargets, name)) baseInputValues.delete(name);
        changed = true;
      }
      if (changed) baseInputRevision++;
      return baseInputRevision;
    }
    function newBatch() {
      return { bones: Array.from(bones.values(), object => ({ object, position: [], rotation: [] })), props: new Map() };
    }
    function saveObject(object) {
      let saved = batchState.props.get(object);
      if (!saved) batchState.props.set(object, saved = { position: [], rotation: [], scale: [] });
      object.position.toArray(saved.position); object.quaternion.toArray(saved.rotation); object.scale.toArray(saved.scale);
      saved.visible = object.visible;
    }
    function replayBatch(run) {
      const parentBatch = batchState, savedReplay = rs.replaying, savedStates = rs.frameStates, savedTotal = replayTime.total;
      const savedCapture = rs.captureTargets;
      batchState = batches[batchDepth] || (batches[batchDepth] = newBatch());
      batchDepth++;
      const savedTime = rs.time, savedGrip = rs.gripped, savedScale = rs.restScale;
      const savedPhone = rs.clipOwnsPhone, savedPhoneGaze = rs.clipPhoneGazeWeight, savedLook = rs.headLook, savedStaged = Array.from(stagedProps);
      for (const object of rs.propObjects) saveObject(object);
      if (rs.cup) saveObject(rs.cup);
      else saveObject(replayCup);
      for (const saved of batchState.bones) {
        saved.object.position.toArray(saved.position); saved.object.quaternion.toArray(saved.rotation);
      }
      rs.replaying = true;
      try { run(); } finally {
        for (const object of rs.propObjects) restoreObject(object);
        restoreObject(rs.cup || replayCup);
        for (const saved of batchState.bones) {
          saved.object.position.fromArray(saved.position); saved.object.quaternion.fromArray(saved.rotation);
        }
        syncBones();
        rs.time = savedTime; rs.gripped = savedGrip; rs.restScale = savedScale;
        rs.clipOwnsPhone = savedPhone; rs.clipPhoneGazeWeight = savedPhoneGaze; rs.headLook = savedLook;
        stagedProps.clear(); for (const object of savedStaged) stagedProps.add(object);
        rs.replaying = savedReplay; rs.frameStates = savedStates; replayTime.total = savedTotal;
        batchDepth--; batchState = parentBatch; rs.captureTargets = savedCapture;
      }
    }
    function restoreObject(object) {
      const saved = batchState.props.get(object);
      object.position.fromArray(saved.position); object.quaternion.fromArray(saved.rotation); object.scale.fromArray(saved.scale);
      object.visible = saved.visible; object.updateWorldMatrix(false, false);
      matrixNodes.clear();
    }
    function solveAt(descriptor, total, states) {
      rs.frameStates = states;
      rs.time = replayTime; replayTime.total = total;
      stagedProps.clear(); rs.clipOwnsPhone = false; rs.clipPhoneGazeWeight = 0; rs.headLook = undefined;
      replayMixer.frame(descriptor.at(total, replayHost), replayTime);
    }
    function capturePin(effector, cueTime, name, tip, valueFrame) {
      const descriptor = continuity && valueFrame?.timelineReplay
        ? { at: valueFrame.timelineReplay } : continuity;
      if (!descriptor) {
        const at = anchor(name), captured = captureTip(effector, tip);
        return at && captured ? { effector: captured, anchor: at } : undefined;
      }
      const owner = valueFrame?.timelineKey || continuity.key;
      if (seeking && owner === continuity.key && continuity.periodic !== false && continuity.loop && cueTime >= continuity.loop[1]) {
        const [a, b] = continuity.loop;
        cueTime = a + (cueTime - a) % (b - a);
      }
      const tick = cueTime * 1000, nearest = Math.round(tick);
      if (Math.abs(tick - nearest) <= 1e-6) cueTime = nearest / 1000;
      const key = effector + ":" + cueTime + ":" + name + ":" + tip;
      // Canonical replay may visit future cues while measuring winding.
      // Those synthetic entries must never seed an actual live grip.
      const owners = seeking ? seekPinCaptures : pinCaptures;
      let captures = owners.get(owner);
      if (!captures) {
        // Crossfading slots have separate owners; retired slots must not retain
        // captures forever even when the active live trajectory never resets.
        if (owners.size >= 32) owners.delete(owners.keys().next().value);
        owners.set(owner, captures = new Map());
      }
      if (captures.has(key)) return captures.get(key);
      // Pending captures are cache hits too: ancestry or anchor re-entry must
      // never start the same boundary replay before its first solve completes.
      captures.set(key, undefined);
      let captured;
      try { replayBatch(() => {
        const states = pair();
        const k = preceding(cueTime);
        let best = seeking ? -1 : k;
        if (!seeking) copyPair(states, carry);
        if (seeking && owner === continuity.key) {
          if (headStep <= k) { best = headStep; copyPair(states, head); }
          for (const [index, saved] of checkpoints) if (index <= k && index > best) {
            best = index; copyPair(states, saved);
          }
        }
        for (let i = best + 1; i <= k; i++) solveAt(descriptor, i * step, states);
        // Select at the exact boundary, but solve the outgoing IK cues there.
        // Props keep their entry-time placement, so anchor and hand are sampled
        // together even for boundaries between fixed replay grid points.
        rs.time = replayTime; replayTime.total = cueTime;
        const sources = descriptor.at(cueTime, replayHost).map(source => ({
          ...source, tracks: source.tracks.flatMap(track => {
            if ((track.cue.kind !== "ik" && track.cue.kind !== "ik_off") || Math.abs(track.frame.total - track.totalAtCue) > 1e-8) return [track];
            let cue = track.previous;
            // Later writes replace every earlier write at the same timestamp.
            // Entry capture must reach the cue before that entire timestamp.
            while (cue && cue.tick === track.cue.tick) cue = cue.prior;
            if (!cue) return [];
            return [{ ...track, cue, previous: cue.prior, memory: {}, blendWeight: 1, maskWeight: 1,
              totalAtCue: track.totalAtCue - (track.cue.tick - cue.tick) / 1000,
              fraction: cue.duration > 0 ? Math.min(1, (track.cue.tick - cue.tick) / cue.duration) : 1 }];
          })
        }));
        rs.frameStates = states; rs.time = replayTime; replayTime.total = cueTime;
        rs.captureTargets = Object.create(null);
        replayMixer.frame(sources, replayTime);
        const at = name ? anchor(name) : {}, hand = captureTip(effector, tip);
        if (at && hand) captured = { effector: hand, anchor: at, target: rs.captureTargets[effector] };
      }); } finally { captures.delete(key); }
      if (captured) {
        if (captures.size >= 256) captures.delete(captures.keys().next().value);
        captures.set(key, captured);
      }
      return captured;
    }
    function captureTip(effector, tip) {
      const side = effector === "hand_l" ? "left" : "right";
      const at = transform(bones.get(effector === "head" ? "head" : side + "Hand"), boneBasis);
      if (at && tip === "index" && effector !== "head") {
        const distal = bones.get(side + "IndexDistal"), intermediate = bones.get(side + "IndexIntermediate");
        if (distal) {
          worldPosition(distal, v);
          if (intermediate) v.addScaledVector(tmp.subVectors(v, worldPosition(intermediate, tmp)), 0.65);
          at.position = v.toArray();
        }
      }
      return at;
    }
    function preceding(total) {
      // Strict inequality at grid points: the final solve reproduces S_k,
      // rather than applying the same grid sample twice.
      let k = Math.ceil(total / step) - 1;
      while (k >= 0 && k * step >= total) k--;
      while ((k + 1) * step < total) k++;
      return k;
    }
    function advance(descriptor, k) {
      let best = headStep <= k ? headStep : -1, saved;
      for (const [index, state] of checkpoints) if (index <= k && index > best) { best = index; saved = state; }
      if (best !== headStep) { copyPair(head, saved || fresh); headStep = best; }
      for (let index = headStep + 1; index <= k; index++) {
        for (const name of effectors) head[name].twistBias = 0;
        solveAt(descriptor, index * step, head);
        headStep = index;
        if (index % spacing === 0 && !checkpoints.has(index)) {
          const state = pair(); copyPair(state, head); checkpoints.set(index, state);
          if (checkpoints.size > checkpointLimit) {
            spacing *= 2;
            for (const key of checkpoints.keys()) if (key % spacing !== 0) checkpoints.delete(key);
          }
        }
      }
    }
    function prepareTrajectory(descriptor) {
      // Procedural breathing/gaze is a live input, never a seek-cache revision.
      // Studio supplies an authored identity (or compares authored targets).
      const inputsKey = descriptor.inputs ?? (seeking ? baseInputKey() : null);
      if (trajectoryKey !== descriptor.key || trajectoryInputs !== inputsKey || trajectoryScrub !== seeking ||
          trajectoryRest !== solvers.restSignature || trajectoryVersion !== C.clipSolverVersion) {
        const resetCaptures = seeking || trajectoryScrub !== seeking || trajectoryInputs !== inputsKey ||
          trajectoryRest !== solvers.restSignature || trajectoryVersion !== C.clipSolverVersion;
        trajectoryKey = descriptor.key; trajectoryInputs = inputsKey;
        trajectoryRest = solvers.restSignature; trajectoryVersion = C.clipSolverVersion;
        headStep = -1; spacing = checkpointEvery; checkpoints.clear();
        // An outgoing slot still owns its entry grip during a live crossfade.
        // Its owner-keyed captures expire under the same bounded cache policy.
        seekPinCaptures.clear();
        if (resetCaptures) { pinCaptures.clear(); rs.captureRevision++; }
        copyPair(head, fresh); windingReady = false; trajectoryScrub = seeking;
        return true;
      }
      return false;
    }
    function canonical(descriptor) {
      const total = Math.max(0, descriptor.time), loop = descriptor.periodic === false ? null : descriptor.loop;
      let local = descriptor.loop && !loop ? total : Math.min(total, descriptor.duration);
      replayBatch(() => {
        if (loop) {
          const [a, b] = loop, period = b - a;
          local = total;
          if (total >= a && !windingReady) {
            advance(descriptor, preceding(a)); copyPair(loopStart, head); solveAt(descriptor, a, loopStart);
            advance(descriptor, preceding(b)); copyPair(loopEnd, head); solveAt(descriptor, b, loopEnd);
            for (const name of effectors) winding[name] = loopStart[name].hasTwist && loopEnd[name].hasTwist
              ? tau * Math.round((loopEnd[name].twist - loopStart[name].twist) / tau) : 0;
            windingReady = true;
          }
          if (total >= b) local = a + (total - a) % period;
        }
        advance(descriptor, preceding(local)); copyPair(peek, head);
      });
      for (const name of effectors) {
        const w = windingReady && loop ? winding[name] : 0;
        // Remove the entire lifted winding within the canonical cycle before
        // conditioning. Equal phases then share an angle for every gain.
        peek[name].twistBias = loop ? w * Math.max(0, (local - loop[0]) / (loop[1] - loop[0])) : 0;
      }
      rs.frameStates = peek;
    }

    function live(descriptor, changed) {
      if (changed) copyPair(carry, fresh);
      // Periodic winding is a property of one finite authored cycle. An intro
      // may enter that cycle many frames after the trajectory first starts.
      // Live non-periodic clips never bootstrap from 0..elapsed.
      if (descriptor.periodic && descriptor.loop && !windingReady && descriptor.time >= descriptor.loop[0]) {
        seeking = true;
        try { canonical(descriptor); } finally { seeking = false; }
        copyPair(carry, peek);
        const [a, b] = descriptor.loop;
        const cycles = Math.max(0, Math.floor((descriptor.time - a) / (b - a)));
        for (const name of effectors) carry[name].twist += cycles * winding[name];
      }
      for (const name of effectors) {
        const loop = descriptor.periodic && descriptor.loop;
        carry[name].twistBias = loop && windingReady
          ? winding[name] * Math.max(0, (descriptor.time - loop[0]) / (loop[1] - loop[0])) : 0;
      }
      rs.frameStates = carry;
    }

    return {
      capturePin,
      setSeeking(value) { seeking = value; },
      prepareFrame(config) {
        continuity = config.continuity;
        if (continuity) {
          const changed = prepareTrajectory(continuity);
          if (seeking) canonical(continuity);
          else live(continuity, changed);
        }
        else if (config.scrub) { copyPair(peek, fresh); rs.frameStates = peek; }
        else rs.frameStates = carry;
      },
      endFrame() { continuity = undefined; }
    };
  }

  C._createClipRigReplay = createClipRigReplay;
})(window.WsCompanion);
