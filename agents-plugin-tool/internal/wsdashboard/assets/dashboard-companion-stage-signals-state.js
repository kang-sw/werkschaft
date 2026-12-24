    function phoneState(snap) {
      if (!C.record(snap)) return;
      // Monotonic seq guard: a late HTTP /thread or /mark-read answer carrying
      // an older phone_active snapshot never overwrites a newer putdown/idle.
      if (!phoneSnapNewer(S.latestPhoneSnap, snap)) return;
      S.latestPhoneSnap = snap;
      if (snap.state === "phone_active") phoneWake();
      if (C.record(snap.mood)) S.latestMood = snap.mood;
      syncUnread();
      if (S.rig?.setPhoneState && !C.reflex?.suppressPhoneSnapshot?.(snap)) {
        S.rig.setPhoneState(snap);
      } else if (!S.rig && S.pendingPhoneGesture) {
        // A newer authoritative phone snapshot supersedes a phone gesture
        // buffered while no rig was mounted.
        S.pendingPhoneGesture = "";
      }
      if (deps.isVrm() && S.vrmRailVisible && (snap.state === "phone_active" || (snap.unreadAgent || 0) > 0 || snap.phoneFaceDown)) {
        deps.markVrmActivity();
        deps.schedule();
      }
    }

    function clearDialogue() {
      if (!S.quipUntil) return;
      S.quipUntil = 0;
      S.pendingQuip = "";
      S.quipCtrl?.hide?.();
      S.rig?.stopSpeech?.();
    }

    function speak(text, ttl) {
      if (S.characterHidden || !text || !S.rig || !S.vrmRailVisible || S.doc.hidden || S.rig.isContextLost?.()) return false;
      const durationMs = Math.min(ttl, C.vrmSpeech?.estimateDurationMs?.(text) || ttl);
      S.quipUntil = performance.now() + durationMs;
      S.pendingQuip = text;
      S.rig.startSpeech?.(text, { durationMs, mouthOnly: true });
      return true;
    }

    // Wildcard commands target the active shell companion.
    function command(payload) {
      if (!C.record(payload)) return false;
      if (payload.sessionId !== "*" && (!S.activeRid || payload.sessionId !== S.activeRid)) return false;
      if (C.reflex?.admitCommand(payload) === false) return false;
      const hasMood = C.record(payload.mood);
      if (hasMood) setMood(payload.mood);
      const directed = C.directedCommand(payload, S.model, S.runner);
      const popped = !!directed?.pop && !S.characterHidden && S.vrmRailVisible && !S.doc.hidden && !!S.rig?.pop?.(directed.pop);
      const spoken = speak(directed?.quip, directed?.ttl);
      const gesture = typeof payload.gesture === "string" ? payload.gesture.trim().toLowerCase() : "";
      const visual = (directed?.beats.length || gesture) && S.runner.acceptsDirect();
      if (visual) {
        C.reflex?.applyCommand(payload);
        if (gesture === "phone_pickup" || gesture === "phone_typing") phoneWake();
        if (!S.rig) {
          if (gesture.startsWith("phone_")) {
            S.pendingPhoneGesture = gesture;
            return true;
          }
          return hasMood;
        }
        if (directed?.beats.length) {
          S.runner.direct(directed.beats, S.now, directed.ttl, directed.id, directed.partial);
        }
        if (gesture) S.rig.triggerGesture?.(gesture);
        const breakoutClip = !C.stateMachine?.isUpdateActive?.() || directed?.beats.some(beat => C.clipV2?.hasDirectedClip?.(S.model, beat));
        if (directed?.breakout && breakoutClip && !S.characterHidden && deps.isVrm() && S.vrmRailVisible && !S.doc.hidden && !deps.isModalDimActive()) {
          S.rig.triggerBreakout?.(directed.breakout, {
            target: directed.breakoutTarget,
            reason: "directed-" + directed.breakout,
            duration: Number.isFinite(payload.ttl_ms) && payload.ttl_ms > 0 ? directed.ttl / 1000 : undefined
          });
        }
      }
      if (!visual && !spoken && !hasMood && !popped) return false;
      deps.markVrmActivity();
      deps.schedule();
      return true;
    }

    // sessionInactive: the viewed session is no longer live, by its frame's
    // own report or by its rail row. Home, tracker and settings views never
    // are (the stage's initial "home" context only stands in until the
    // viewed session's frame reports).
    function sessionInactive() {
      const rk = S.state?.routeKind;
      if (!S.activeRid || rk === "settings" || rk === "tracker") return false;
      return S.state.sessionInactive === true || !!S.railEvents.inactive?.(S.activeRid);
    }

    function updatePosture() {
      S.sessionInactive = sessionInactive();
      const next = S.railEvents.posture(S.activeRid, S.state.activity, S.sessionInactive);
      if (next.activity !== S.posture.activity) { S.lastBusy = S.now; S.nextIdle = S.now + 45000; }
      S.posture = next;
    }

    function fire(kind, signal) {
      S.guards.routeKind = S.state.routeKind;
      S.guards.pose = S.view?.pose || "stand";
      S.guards.idleMs = S.posture.activity === "idle" ? S.now - S.lastBusy : 0;
      S.runner.fire(kind, S.now, S.guards, signal);
      if (kind.startsWith("user.") || ((kind === "user:voice_activity" || kind === "user:typing_activity") && signal?.payload?.active === true)) {
        S.lastBusy = S.now;
        S.nextIdle = S.now + 45000;
      }
    }

    const keyedGate = signalKeyedGate();

    function receiveSignal(signal) {
      if (signal && (signal.kind === "brain.state" || signal.kind === "brain:phase")) {
        const rawBrain = signal.brain || signal.payload || signal;
        const brain = normalizeBrain(rawBrain);
        signal.handled = true;
        const sm = window.WsCompanion?.stateMachine;
        if (typeof sm?.reportBrain === "function") {
          const accepted = sm.reportBrain(rawBrain, { S, atMs: signal.atMs }) !== false;
          signal.accepted = accepted;
          if (!accepted) return;
          S.brain = typeof sm.brain === "function" ? sm.brain() : brain;
        } else {
          S.brain = brain;
          if (typeof S.runner?.fire === "function") {
            S.runner.fire(signal.kind, S.now, S.guards, signal);
          }
        }
        deps.markVrmActivity();
        deps.schedule();
        return;
      }
      if (typeof signal.kind === "string" && keyedGate.duplicate(signal, performance.now())) return;
      // The rail names the session behind the `!` even when the frame's
      // twin signal already startled her.
      if (signal.source === "rail" && signal.kind === "ask.open" && signal.reason && deps.isVrm() && S.vrmRailVisible &&
        !S.characterHidden && !S.doc.hidden && S.alertCtrl?.show(signal)) {
        S.alertUntil = S.now + ALERT_LINGER_MS;
        alertPill(undefined);
      }
      if (!S.pairs.observe(signal, performance.now())) fire(signal.kind, signal);
      deps.markVrmActivity();
      deps.schedule();
    }

    // headAnchor reads the rig's per-frame head crown projection (current
    // pose, O(1)); null falls back to the projected-bounds placement.
    function headAnchor() {
      return S.rig && typeof S.rig.getHeadAnchor === "function" ? S.rig.getHeadAnchor() : null;
    }

    // charBounds is the coarse projected AABB (TTL-cached mesh scan); with a
    // valid head anchor the pill skips it and the quip reads it lazily.
    function charBounds() {
      return S.rig?.getCharacterBounds?.();
    }

    // alertPill keeps the source pill up through its linger window and, for
    // an approval, for as long as that row still waits; then it hides.
    function alertPill(quipTop, anchor) {
      const src = S.alertCtrl?.isVisible() ? S.alertCtrl.current() : null;
      if (!src) return;
      const waiting = src.reason === "approval" && !!S.railEvents.pending?.(src.rid);
      if (!waiting && !(S.now < S.alertUntil)) { S.alertCtrl.hide(); return; }
      const ha = anchor === undefined ? headAnchor() : anchor;
      const haOk = !!(ha && Number.isFinite(ha.viewportX) && Number.isFinite(ha.viewportY));
      S.alertCtrl.position({
        vw: S.vw,
        vh: S.vh,
        headAnchor: ha,
        projectedBounds: haOk ? null : charBounds(),
        bodyBox: S.bodyBox,
        position: S.position,
        vrmHeight: S.vrmHeight,
        above: quipTop
      });
    }

    function reset(id, switched) {
      S.activeRid = id || "";
      S.state = window.WsShell.companionContext(S.activeRid ? "session" : "home");
      S.marks = Object.create(null);
      S.markedRid = undefined;
      S.railMark = null;
      railRectCache.clear();
      railReadJob?.cancel?.();
      railReadJob = null;
      railReadId = "";
      S.runner.reset();
      const smBrain = window.WsCompanion?.stateMachine?.brain?.();
      if (smBrain || S.brain) S.brain = normalizeBrain(smBrain || S.brain);
      S.pairs.clear();
      clearDialogue();
      // Arriving at the alert's session answers the pill.
      if (S.alertCtrl?.current()?.rid === S.activeRid) S.alertCtrl.hide();
      S.viewBeat = null;
      S.nextIdle = S.now + 45000;
      S.lastBusy = S.now;
      S.switchedAt = switched ? S.now : -Infinity;
      if (switched) {
        deps.abortVrmBreakout("session-switch");
        fire("route.switch");
      }
      updatePosture();
      deps.requestPack();
      deps.invalidated();
      deps.reportFocus();
    }

    function context(payload, frameRect) {
      const previous = S.state.activity;
      const previousComposer = S.marks["composer-top"];
      S.state = payload.activity === "streaming" ? { ...payload, activity: "replying" } : payload;
      S.frameBox = frameRect;
      S.marks = Object.create(null);
      for (const id of landmarks) {
        const m = payload.landmarks[id];
        if (!m || ![m.x, m.y, m.width, m.height].every(Number.isFinite) || m.width <= 0 || m.height <= 0) continue;
        const left = frameRect.left + m.x;
        const top = frameRect.top + m.y;
        S.marks[id] = { left, top, right: left + m.width, bottom: top + m.height, width: m.width, height: m.height, x: left + m.width / 2, y: top };
      }
      const composer = S.marks["composer-top"];
      if (composer?.left !== previousComposer?.left || composer?.y !== previousComposer?.y) {
        S.dirty = true;
      }
      deps.requestPack();
      updatePosture();
      for (const event of payload.events) {
        if (!event || typeof event.kind !== "string") continue;
        const token = typeof event.token === "string" ? event.token : "";
        const rid = token.startsWith("perm:") ? token.slice(5) : payload.sessionId;
        const cleanPayload = sanitizeInputSignalPayload(event.kind, event.payload);
        receiveSignal(cleanPayload
          ? { kind: event.kind, token, rid, source: "frame", payload: cleanPayload }
          : { kind: event.kind, token, rid, source: "frame" });
      }
      if (payload.events.length || previous !== S.state.activity) deps.markVrmActivity();
      deps.schedule();
    }

    function observeRail(fragment, id, baseline) {
      S.activeRid = id || "";
      S.markedRid = undefined;
      const signal = S.railEvents.read(fragment, S.activeRid, baseline);
      deps.reportFocus();
      updatePosture();
      if (signal) receiveSignal(signal);
      deps.schedule();
    }

    function measureRailLandmark(id) {
      if (!id || !S.rail) return null;
      const esc = typeof CSS !== "undefined" && typeof CSS.escape === "function"
        ? CSS.escape(id)
        : String(id).split("\\").join("\\\\").split('"').join('\\"');
      const row = S.rail.querySelector('.rs[data-rid="' + esc + '"]');
      let rect = row?.getBoundingClientRect();
      const parent = row?.closest(".rkids")?.previousElementSibling;
      if ((!rect?.width || !rect.height) && parent?.matches(railRowSelector)) rect = parent.getBoundingClientRect();
      if (rect?.width && rect.height && rect.right > 0 && rect.bottom > 0 && rect.left < S.vw && rect.top < S.vh) {
        return { x: rect.left + rect.width / 2, y: rect.top };
      }
      return null;
    }

    function refreshRailLandmark(id) {
      if (!id || !S.rail || S.cancel?.signal?.aborted || S.doc?.hidden) return;
      if (typeof window.wsReadPhase !== "function") {
        const mark = measureRailLandmark(id);
        railRectCache.set(id, mark);
        if (railRectCache.size > 32) railRectCache.delete(railRectCache.keys().next().value);
        S.markedRid = id;
        S.railMark = mark;
        return;
      }
      if (railReadJob && railReadId === id) return;
      railReadId = id;
      railReadJob = window.wsReadPhase(() => {
        railReadJob = null;
        if (railReadId !== id || S.cancel?.signal?.aborted || S.doc?.hidden || !S.rail) return;
        const mark = measureRailLandmark(id);
        railRectCache.set(id, mark);
        if (railRectCache.size > 32) railRectCache.delete(railRectCache.keys().next().value);
        S.markedRid = id;
        S.railMark = mark;
      }, { owner: "companion-stage", key: "rail-landmark" });
    }

    function railLandmark(id) {
      if (S.markedRid === id) return S.railMark;
      if (!id || !S.rail || S.cancel?.signal?.aborted) {
        S.markedRid = id;
        S.railMark = null;
        railReadJob?.cancel?.();
        railReadJob = null;
        railReadId = "";
        return null;
      }
      if (typeof window.wsReadPhase !== "function") {
        refreshRailLandmark(id);
        return S.railMark;
      }
      refreshRailLandmark(id);
      return railRectCache.has(id) ? railRectCache.get(id) : null;
    }

    function gazeMark(key, playing) {
      // Directional MixerState gaze is composed in 3D after clip evaluation.
      if (typeof key !== "string") return null;
      const signal = playing?.signal;
      const rid = signal?.rid || (!playing ? S.posture.rid : "");
      if (key === "rail-alert") return railLandmark(rid);
      if (key === "whiteboard-ask" && rid) {
        return (signal?.source === "frame" || rid === S.activeRid ? S.marks[key] : null) || railLandmark(rid);
      }
      return C.own(S.marks, key === "caret" ? "composer-top" : key);
    }

    function propAction(item) { return typeof item === "string" ? item : item?.id; }

    function setBeat(next, playing) {
      S.viewBeat = next;
      S.viewPlaying = playing;
      S.beat = next;
      S.viewStart = S.now;
      const renderPose = next.pose || "stand";
      S.view = S.rig.view(renderPose, next.gesture, next.expression || "idle", []);
      deps.markVrmActivity();
      S.node.dataset.pose = S.view.pose;
      S.node.dataset.scenario = playing?.entry.id || "";
      const rawFx = S.rig.prop?.(propAction(next.fx), "fx");
      S.fx = rawFx?.data ? rawFx : { ...(rawFx || { drawable: false, draw() {} }), data: C.own(C.fxDefaults, propAction(next.fx)) };
      S.lastCount = null;
    }

    function effects(playing, progress, age) {
      const def = S.fx?.data, count = playing?.count || 1;
      if (!playing) progress = def?.kind === "float" ? age % 2.3 / 2.3 : 0;
      if (!def && count < 2) {
        if (S.decoration) S.decoration.hidden = true;
        fxReadJob?.cancel?.();
        fxReadJob = null;
      } else {
        if (!S.decoration) {
          S.decoration = S.doc.createElement("div");
          S.decoration.className = "ws-companion-fx";
          S.decoration.setAttribute("aria-hidden", "true");
          S.node.insertBefore(S.decoration, S.menu);
        }
        if (S.lastCount !== count) {
          S.lastCount = count;
          S.decoration.replaceChildren();
          const glyphs = def?.kind === "particles" && Array.isArray(def.glyphs) ? def.glyphs : [def?.text || ""];
          for (const text of glyphs.slice(0, 8)) {
            const icon = S.doc.createElement("span");
            icon.textContent = typeof text === "string" ? text : "";
            S.decoration.append(icon);
          }
          if (count > 1) S.decoration.append("×" + count);
          S.decoration.style.color = typeof def?.color === "string" ? def.color : "";
          S.decoration.dataset.kind = def?.kind || "badge";
          S.decoration.hidden = false;
          if (typeof window.wsReadPhase === "function") {
            fxReadJob = window.wsReadPhase(() => {
              fxReadJob = null;
              if (S.cancel?.signal?.aborted || S.doc?.hidden || !S.decoration || S.decoration.hidden) return;
              S.fxWidth = S.decoration.offsetWidth || 36;
              S.fxHeight = S.decoration.offsetHeight || 24;
            }, { owner: "companion-stage", key: "fx-measure" });
          } else {
            S.fxWidth = S.decoration.offsetWidth || 36;
            S.fxHeight = S.decoration.offsetHeight || 24;
          }
        }
        S.decoration.hidden = false;
        const padX = def?.kind === "particles" ? 36 : 8;
        const padTop = def?.kind === "particles" ? 18 : 8;
        const fxW = S.fxWidth || 36;
        const fxH = S.fxHeight || 24;
        // Keep FX badges neatly perched near the upper-right of the bust,
        // anchored in document.body so .rail { overflow: hidden } never clips them.
        const minX = Math.max(padX, S.bodyBox.x + 12);
        const maxX = Math.max(minX, Math.min(S.vw - fxW - padX, S.bodyBox.x + S.bodyBox.width + 24));
        const fxX = clamp(S.position.x + S.size * 0.24, minX, maxX);
        const rawY = S.bodyBox.y + Math.round(S.vrmHeight * 0.14) - Math.round(Math.min(24, S.vrmHeight * 0.09) * progress);
        const minY = Math.max(padTop, S.bodyBox.y - 12);
        const maxY = Math.max(minY, Math.min(S.vh - fxH - 8, S.bodyBox.y + S.bodyBox.height - fxH - 8));
        const fxY = clamp(rawY, minY, maxY);
        S.decoration.style.transform = "translate3d(" + Math.round(fxX) + "px," + Math.round(fxY) + "px,0)";
        S.decoration.style.opacity = String(Math.min(1, (1 - progress) * 4, !playing && progress ? progress * 12 : 1));
        if (def?.kind === "particles") {
          const nodes = S.decoration.children;
          for (let i = 0; i < nodes.length; i++) {
            nodes[i].style.transform = "translate(" + (i - (nodes.length - 1) / 2) * progress * 52 +
              "px," + (-Math.sin(progress * Math.PI) * (10 + i * 3)) + "px)";
          }
        }
      }
      // Reveal during the same frame that anchors the bubble to the head.
      if (S.pendingQuip) {
        S.quipCtrl?.set(S.pendingQuip);
        S.pendingQuip = "";
      }
      let quipBox = null;
      // One crown projection per rendered frame, shared by quip and pill.
      const anchor = S.quipCtrl?.isVisible() || S.alertCtrl?.isVisible() ? headAnchor() : null;
      if (S.quipCtrl?.isVisible()) {
        quipBox = S.quipCtrl.position({
          vw: S.vw,
          vh: S.vh,
          isVrm: true,
          headAnchor: anchor,
          projectedBounds: charBounds,
          bodyBox: S.bodyBox,
          position: S.position,
          vrmHeight: S.vrmHeight,
          size: S.size
        });
      }
      alertPill(quipBox?.placement === "above" ? quipBox.top : undefined, anchor);
    }

    function look(age, dt, playing) {
      const gaze = S.beat.gaze;
      const key = gaze?.target === "dir" ? undefined : gaze;
      let x = S.home.rail && !S.cursorSeen ? 0.24 : (S.cursor.x - S.position.x) / 150;
      let y = S.home.rail && !S.cursorSeen ? -0.06 : (S.cursor.y - S.position.y + S.vrmHeight * 0.6) / 120;
      const mark = gazeMark(key, playing);
      if (mark) {
        x = (mark.x - S.position.x) / 160;
        y = (mark.y - S.position.y + S.vrmHeight * 0.61) / 160;
      } else if (key === "scan") { x = Math.sin(age * 3); y = 0.2; }
      else if (key === "up" || key === "down") { x = 0; y = key === "up" ? -1 : 1; }
      const easing = 1 - Math.exp(-dt / 75);
      S.gaze.x = mix(S.gaze.x, clamp(x, -1, 1), easing);
      S.gaze.y = mix(S.gaze.y, clamp(y, -1, 1), easing);
    }

    return {
      setActive(active) {
        railReadJob?.cancel?.(); railReadJob = null; railReadId = "";
        fxReadJob?.cancel?.(); fxReadJob = null;
        arriveWriteJob?.cancel?.(); arriveWriteJob = null;
        S.markedRid = undefined;
        if (!active) {
          for (const id of S.knockTimers) clearTimeout(id);
          S.knockTimers.clear(); arriveTimer = 0;
          S.knockFxLayer?.replaceChildren();
          S.unreadPop?.classList.remove("is-arriving");
          S.accountFrames?.();
        } else {
          // Geometry may have changed while observers were detached.
          railRectCache.clear(); S.lastCount = null;
        }
      },
      setMood,
      replayPhoneToRig,
      knockBody,
      phoneWake,
      syncUnread,
      brainUnread,
      markBrainRead,
      phoneState,
      command,
      reset,
      context,
      updatePosture,
      receiveSignal,
      observeRail,
      fire,
      setBeat,
      clearDialogue,
      effects,
      look
    };
  }

  C.stageInternals = {
    landmarks,
    RAIL_MIN_WIDTH,
    VRM_BREAKOUT_FPS,
    VRM_ACTIVE_FPS,
    VRM_IDLE_FPS,
    VRM_IDLE_AFTER_MS,
    VRM_SPLITTER_TRIM_PX,
    railRowSelector,
    tOr
  };
  C.stageSignals = { create };
  Object.assign(C, { phoneSnapNewer, railSignals, signalPairs, signalKeyedGate });
})(window.WsCompanion);
