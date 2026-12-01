// Rig Studio v2 Co-Authoring interactive controller.
(function () {
  "use strict";

  const api = window.MockRigStudioAPI.create();
  const { groupStepsByAt, serializeClipV2, evaluateClipAtTime } = window.MockRigStudioAPI;

  const state = {
    packs: [],
    stdAssets: [],
    packId: "my-vrm-local",
    clipRef: "phone_check", // clip key or "std:..."
    clip: null,
    etag: "",
    readonly: false,
    sourceRef: "clips-v2/phone_check.clip2.json",

    layout: "a",       // "a" | "b-split" | "b-tabs"
    b2Tab: "cues",     // "cues" | "chat"
    vw: "fit",         // "fit" | "1440" | "1280" | "1120"
    chatCollapsed: false,
    chatWidth: 340,
    chatHeightPct: 46,
    density: "compact", // "compact" | "rows"
    jsonOpen: false,
    ambientOpen: false,

    playing: false,
    loop: true,
    speed: 1.0,
    playhead: 0.42,
    forcedProp: "auto",
    stageTheme: "dark",
    slotPx: 280,
    pipCollapsed: false,

    selectedAtIdx: 2,
    selectedStepIndex: null,
    modifiedPaths: new Set(),
    recentTweaks: [],
    validationError: null,

    undoStack: [],
    redoStack: [],
    chatMessages: [
      {
        role: "assistant",
        time: "22:00",
        text: "Rig Studio v2 공동 저작 세션이 연결되었습니다. 왼쪽 수치 칩이나 3D 기즈모를 미세조정하면 <code>&lt;ws-ambient&gt;</code> 문맥으로 자동 동기화되며, 에이전트가 <code>clips-v2/*.clip2.json</code>을 수정하면 <code>playhead_s</code>를 유지한 채 즉시 핫 리로드됩니다."
      }
    ]
  };

  const $ = (id) => document.getElementById(id);

  const stageRenderer = window.MockRigStageRenderer.create({
    canvas: $("studioCanvas"),
    overlay: $("studioOverlay"),
    pipCanvas: $("pipCanvas"),
    viewport: $("vp"),
    onGizmoDrag: handleGizmoDrag,
    onGizmoRelease: handleGizmoRelease
  });

  const inspector = window.MockRigInspector.create({
    $, state, groupStepsByAt, serializeClipV2,
    getByPath, setByPath, pathKey, clone,
    pushUndo, persistClip, renderStageOnly, syncAmbientContext, updateUndoButtons
  });
  const renderInspector = inspector.renderInspector;
  const renderJsonDrawer = inspector.renderJsonDrawer;

  let gizmoDragSnapshot = null;
  let toastTimer = null;
  let rafId = null;
  let lastFrameTs = 0;

  function showToast(msg, isErr) {
    const el = $("toast");
    el.textContent = msg;
    el.className = "rs-toast show" + (isErr ? " err" : "");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { el.classList.remove("show"); }, 2600);
  }

  function currentPack() {
    return state.packs.find((p) => p.id === state.packId) || state.packs[0];
  }

  function clone(v) {
    return JSON.parse(JSON.stringify(v));
  }

  function getByPath(root, path) {
    let cur = root;
    for (const seg of path) cur = cur[seg];
    return cur;
  }

  function setByPath(root, path, val) {
    let cur = root;
    for (let i = 0; i < path.length - 1; i++) cur = cur[path[i]];
    cur[path[path.length - 1]] = val;
  }

  function pathKey(path) {
    return path.map((p) => (typeof p === "number" ? `[${p}]` : `.${p}`)).join("");
  }

  function pushUndo(label) {
    if (!state.clip || state.readonly) return;
    state.undoStack.push({
      clipKey: state.clipRef,
      clip: clone(state.clip),
      modifiedPaths: Array.from(state.modifiedPaths),
      label
    });
    if (state.undoStack.length > 40) state.undoStack.shift();
    state.redoStack = [];
    updateUndoButtons();
  }

  async function persistClip(label, tweakRecord) {
    if (state.readonly || state.clipRef.startsWith("std:")) return;
    const pill = $("saveStatusPill");
    pill.textContent = "저장 중...";
    pill.className = "rs-save-pill rs-mono saving";
    const res = await api.putClipV2(state.packId, state.clipRef, state.clip, state.etag);
    if (res.ok) {
      state.etag = res.etag;
      pill.textContent = `If-Match 저장됨 · ${res.etag.slice(3, 9)}`;
      pill.className = "rs-save-pill rs-mono";
      $("jsonEtagTag").textContent = `If-Match: "${res.etag}"`;
      if (tweakRecord) {
        state.recentTweaks.unshift(tweakRecord);
        if (state.recentTweaks.length > 6) state.recentTweaks.pop();
      }
      syncAmbientContext();
      renderJsonDrawer();
    } else {
      pill.textContent = "저장 오류";
      pill.className = "rs-save-pill rs-mono err";
      showToast(res.error || "저장 실패", true);
    }
  }

  function syncAmbientContext() {
    const groups = groupStepsByAt(state.clip);
    const g = groups[state.selectedAtIdx] || groups[0];
    const cue = g?.cues?.find((c) => c.stepIndex === state.selectedStepIndex) || g?.cues?.[0];
    const selectedCueStr = cue
      ? `#${cue.stepIndex} ${cue.op} ${typeof cue.args[0] === "string" ? cue.args[0] : ""} @ ${g.at}s`.trim()
      : null;

    const ctx = api.postStudioContext({
      pack_id: state.packId,
      clip_path: state.sourceRef,
      playhead_s: Number(state.playhead.toFixed(2)),
      selected_cue: selectedCueStr,
      recent_user_tweaks: state.recentTweaks
    }).context;

    $("ambientSummary").textContent = `${state.clip?.key || "-"} @ ${ctx.playhead_s.toFixed(2)}s · tweak ${ctx.recent_user_tweaks.length}`;
    $("ambientErrBadge").hidden = !ctx.validation_error;
    $("ambientPre").textContent = JSON.stringify(ctx, null, 2);
  }

  function loadClip(ref, opts = {}) {
    const data = api.getClip(state.packId, ref);
    if (!data) return;
    state.clipRef = ref;
    state.clip = data.clip;
    state.etag = data.etag;
    state.readonly = data.readonly;
    state.sourceRef = data.sourceRef;
    if (!opts.preservePlayhead) {
      state.playhead = ref === "phone_check" ? 0.42 : 0;
    } else {
      state.playhead = Math.min(state.clip.dur, Math.max(0, state.playhead));
    }
    state.modifiedPaths = new Set();
    const groups = groupStepsByAt(state.clip);
    if (!opts.preservePlayhead && ref === "phone_check") {
      state.selectedAtIdx = Math.min(2, Math.max(0, groups.length - 1));
    } else {
      state.selectedAtIdx = findNearestAtIndex(groups, state.playhead);
    }
    state.selectedStepIndex = groups[state.selectedAtIdx]?.cues?.[0]?.stepIndex ?? null;
    renderAll();
  }

  function findNearestAtIndex(groups, t) {
    if (!groups.length) return 0;
    let best = 0;
    for (let i = 0; i < groups.length; i++) {
      if (groups[i].at <= t + 0.02) best = i;
    }
    return best;
  }

  function updateUndoButtons() {
    $("btnUndo").disabled = state.undoStack.length === 0;
    $("btnRedo").disabled = state.redoStack.length === 0;
  }

  async function performUndo() {
    const snap = state.undoStack.pop();
    if (!snap) return;
    state.redoStack.push({
      clipKey: state.clipRef,
      clip: clone(state.clip),
      modifiedPaths: Array.from(state.modifiedPaths),
      label: snap.label
    });
    if (snap.clipKey !== state.clipRef) {
      state.clipRef = snap.clipKey;
      state.sourceRef = `clips-v2/${snap.clipKey}.clip2.json`;
    }
    state.clip = clone(snap.clip);
    state.modifiedPaths = new Set(snap.modifiedPaths);
    state.validationError = null;
    await persistClip("undo");
    renderAll();
    showToast(`실행 취소: ${snap.label}`);
  }

  async function performRedo() {
    const snap = state.redoStack.pop();
    if (!snap) return;
    state.undoStack.push({
      clipKey: state.clipRef,
      clip: clone(state.clip),
      modifiedPaths: Array.from(state.modifiedPaths),
      label: snap.label
    });
    state.clip = clone(snap.clip);
    state.modifiedPaths = new Set(snap.modifiedPaths);
    await persistClip("redo");
    renderAll();
    showToast(`다시 실행: ${snap.label}`);
  }

  // ───────── Topbar, Pack Menu & Banner ─────────
  function renderTopbarAndBanner() {
    const pack = currentPack();
    $("packName").textContent = pack.name;
    $("packDot").className = "rs-vdot" + (pack.editable ? "" : " ro");

    const savePill = $("saveStatusPill");
    if (state.validationError) {
      savePill.textContent = "검증 오류 (기존 프리뷰 유지)";
      savePill.className = "rs-save-pill rs-mono err";
    } else if (state.readonly) {
      savePill.textContent = state.clipRef.startsWith("std:") ? "std: 읽기 전용" : "공식 팩 읽기 전용";
      savePill.className = "rs-save-pill rs-mono ro";
    } else {
      savePill.textContent = `If-Match 저장됨 · ${state.etag.slice(3, 9)}`;
      savePill.className = "rs-save-pill rs-mono";
    }

    $("packMenu").innerHTML = state.packs.map((p) => `
      <button type="button" class="rs-pack-opt ${p.id === state.packId ? "on" : ""}" data-pack="${p.id}">
        <span>
          <div>${p.name}</div>
          <div class="rs-pack-sub rs-mono">${p.origin === "local" ? "local · editable" : "zip · read-only"} · ${p.clips.length} clips</div>
        </span>
        <span class="rs-vdot ${p.editable ? "" : "ro"}"></span>
      </button>
    `).join("");

    const banner = $("studioBanner");
    const bTag = $("studioBannerTag");
    const bMsg = $("studioBannerMsg");
    const bPri = $("studioBannerPrimary");
    const bSec = $("studioBannerSecondary");
    bPri.hidden = true;
    bSec.hidden = true;

    if (state.validationError) {
      banner.hidden = false;
      banner.className = "rs-banner err";
      bTag.textContent = "VALIDATION ERROR";
      bMsg.textContent = `${state.validationError.clip_path}: ${state.validationError.errors[0].message} (이전 유효 AST로 스테이지 유지 중)`;
      bPri.hidden = false;
      bPri.textContent = "에이전트에 자동 수정 요청";
      bPri.onclick = () => triggerAgent("에이전트에 검증 오류 자동 수정을 요청합니다.", { scenario: "autofix_error" });
      bSec.hidden = false;
      bSec.textContent = "닫기";
      bSec.onclick = () => { state.validationError = null; renderTopbarAndBanner(); };
    } else if (!pack.editable) {
      banner.hidden = false;
      banner.className = "rs-banner";
      bTag.textContent = "OFFICIAL ZIP · READ-ONLY";
      bMsg.textContent = `"${pack.name}" 공식 마켓플레이스 팩은 읽기 전용입니다. 로컬 팩으로 복제하면 수치 미세조정 및 에이전트 공동 저작이 가능합니다.`;
      bPri.hidden = false;
      bPri.textContent = "로컬 팩으로 복제 (Fork to Local)";
      bPri.onclick = handleForkPack;
    } else if (state.clipRef.startsWith("std:")) {
      banner.hidden = false;
      banner.className = "rs-banner info";
      bTag.textContent = "STD ASSET PREVIEW";
      bMsg.textContent = `${state.clipRef} 기본 애셋을 읽기 전용으로 미리보는 중입니다. 이 팩의 clips-v2/로 풀어서 커스터마이즈할 수 있습니다.`;
      bPri.hidden = false;
      bPri.textContent = "이 팩에 풀기 (Unpack)";
      bPri.onclick = () => handleUnpackStd(state.clipRef, true);
    } else {
      banner.hidden = true;
    }
    updateUndoButtons();
  }

  async function handleForkPack() {
    const res = await api.forkPackToLocal(state.packId);
    if (!res.ok) return;
    state.packs = api.getBootstrap().packs;
    state.packId = res.pack.id;
    loadClip(state.clipRef.startsWith("std:") ? "phone_check" : state.clipRef, { preservePlayhead: true });
    showToast(`"${res.pack.name}" 로컬 팩으로 복제 완료`);
  }

  async function handleUnpackStd(stdRef, openAfter) {
    const pack = currentPack();
    if (!pack.editable) {
      showToast("공식 팩은 먼저 로컬 팩으로 복제해야 풀 수 있습니다.", true);
      return;
    }
    const res = await api.unpackStdAsset(state.packId, stdRef);
    if (!res.ok) {
      showToast(res.error || "풀기 실패", true);
      return;
    }
    state.packs = api.getBootstrap().packs;
    if (openAfter) {
      loadClip(res.key, { preservePlayhead: false });
    } else {
      renderRail();
    }
    showToast(`clips-v2/${res.key}.clip2.json 으로 풀었습니다`);
  }

  async function handleUnpackAll() {
    const pack = currentPack();
    if (!pack.editable) {
      showToast("공식 팩은 먼저 로컬 팩으로 복제해 주세요.", true);
      return;
    }
    const res = await api.unpackAllStdAssets(state.packId);
    if (!res.ok) return;
    state.packs = api.getBootstrap().packs;
    renderRail();
    showToast(res.keys.length ? `std: 애셋 ${res.keys.length}개를 clips-v2/에 풀었습니다` : "모든 std: 애셋이 이미 풀려 있습니다");
  }

  // ───────── Left Clip Rail ─────────
  function renderRail() {
    const pack = currentPack();
    const localKeys = new Set(pack.clips.map((c) => c.key));

    let html = `
      <div class="rs-sec-lbl">
        <span>clips-v2/ (이 팩)</span>
        <small class="rs-num">${pack.clips.length}</small>
      </div>
    `;
    html += pack.clips.map((c) => {
      const cur = state.clipRef === c.key;
      const hasDirty = cur && state.modifiedPaths.size > 0;
      const badge = c.loop ? "loop" : `${c.dur}s`;
      return `
        <button type="button" class="rs-clip-row ${cur ? "cur" : ""}" data-clip="${c.key}">
          <span class="rs-cr-dot ${hasDirty ? "dirty" : ""}"></span>
          <span class="rs-cr-main">
            <span class="rs-cr-key">${c.key}</span>
            <span class="rs-cr-meta rs-mono">${badge} · ${c.stepCount} steps</span>
          </span>
        </button>
      `;
    }).join("");

    html += `
      <div class="rs-sec-lbl spaced">
        <span>기본 std: 애셋</span>
        <span class="rs-sec-acts">
          <button type="button" class="rs-mini-act" id="btnUnpackAll">전체 풀기</button>
        </span>
      </div>
    `;

    html += state.stdAssets.map((a) => {
      const cur = state.clipRef === a.ref;
      const unpacked = localKeys.has(a.shortKey);
      return `
        <div class="rs-clip-row ${cur ? "cur" : ""}" data-std="${a.ref}" role="button" tabindex="0">
          <span class="rs-cr-dot std"></span>
          <span class="rs-cr-main">
            <span class="rs-cr-key">${a.category}/${a.shortKey}</span>
            <span class="rs-cr-meta rs-mono">${a.dur}s${a.blend ? " · " + a.blend : ""}</span>
          </span>
          ${unpacked
            ? `<span class="rs-unpacked-tag">풀림</span>`
            : `<button type="button" class="rs-unpack-btn" data-unpack="${a.ref}" title="이 팩에 풀기">풀기</button>`}
        </div>
      `;
    }).join("");

    $("railScroll").innerHTML = html;
    $("railFootL").textContent = `origin: ${pack.origin}${pack.editable ? "" : " (ro)"}`;
    $("railFootR").textContent = `${pack.clips.length} clips`;

    $("btnUnpackAll")?.addEventListener("click", (e) => {
      e.stopPropagation();
      handleUnpackAll();
    });
  }

  // ───────── Timeline ─────────
  function renderTimeline() {
    if (!state.clip) return;
    const dur = Math.max(0.1, state.clip.dur);
    const groups = groupStepsByAt(state.clip);

    $("vDur").textContent = `${dur.toFixed(2)}s`;
    $("vSpeed").textContent = `${state.speed}x`;
    $("tlTime").innerHTML = `<b>${state.playhead.toFixed(2)}</b> / ${dur.toFixed(2)}s`;

    const loopBand = $("loopBand");
    if (Array.isArray(state.clip.loop) && state.clip.loop.length === 2) {
      const [l0, l1] = state.clip.loop;
      $("pLoopRange").hidden = false;
      $("vLoopRange").textContent = `${l0.toFixed(2)}–${l1.toFixed(2)}s`;
      const trackW = $("lane").clientWidth || 400;
      const leftPx = 26 + (l0 / dur) * trackW;
      const widthPx = Math.max(6, ((l1 - l0) / dur) * trackW);
      loopBand.hidden = false;
      loopBand.style.left = `${leftPx}px`;
      loopBand.style.width = `${widthPx}px`;
    } else {
      $("pLoopRange").hidden = true;
      loopBand.hidden = true;
    }

    // Active mark pill
    const activeGroup = groups[findNearestAtIndex(groups, state.playhead)];
    const markPill = $("tlActiveMark");
    if (activeGroup && activeGroup.marks.length) {
      markPill.hidden = false;
      markPill.textContent = `#${activeGroup.marks[0].name}`;
    } else {
      markPill.hidden = true;
    }

    // Ruler ticks
    const step = dur <= 1.5 ? 0.25 : 0.5;
    let rulerHtml = "";
    for (let t = 0; t <= dur + 0.001; t += step) {
      const pct = Math.min(100, (t / dur) * 100);
      rulerHtml += `<div class="rs-tick maj" style="left:${pct}%"></div>`;
      rulerHtml += `<div class="rs-tick-l" style="left:${pct}%">${t.toFixed(1)}</div>`;
    }
    $("ruler").innerHTML = rulerHtml;

    // Clickable at/mark markers
    $("lane").innerHTML = groups.map((g, i) => {
      const pct = Math.max(0, Math.min(100, (g.at / dur) * 100));
      const isSel = i === state.selectedAtIdx;
      const mark = g.marks[0]?.name;
      const sub = mark ? `#${mark} (${g.cues.length})` : `${g.cues.length} cues`;
      return `
        <button type="button" class="rs-at-marker ${isSel ? "sel" : ""}" data-at-idx="${i}" style="left:${pct}%">
          <span class="rs-at-t">${g.at.toFixed(2)}s</span>
          <span class="rs-at-sub ${mark ? "has-mark" : ""}">${sub}</span>
        </button>
      `;
    }).join("");

    updatePlayheadVisual();
  }

  function updatePlayheadVisual() {
    if (!state.clip) return;
    const dur = Math.max(0.1, state.clip.dur);
    const laneW = $("lane").clientWidth || 400;
    const x = 26 + Math.max(0, Math.min(1, state.playhead / dur)) * laneW;
    $("playhead").style.transform = `translateX(${x}px)`;
    $("tlTime").innerHTML = `<b>${state.playhead.toFixed(2)}</b> / ${dur.toFixed(2)}s`;
  }

  // ───────── 3D Gizmo Dragging -> Non-destructive AST Patch ─────────
  function findEditableCueForGizmo(kind, id) {
    const groups = groupStepsByAt(state.clip);
    let candidate = null;
    for (const g of groups) {
      if (g.at > state.playhead + 0.05) break;
      for (const cue of g.cues) {
        if (kind === "ik" && cue.op === "ik" && cue.args[0] === id) candidate = cue;
        if (kind === "look" && cue.op === "look") candidate = cue;
        if (kind === "prop" && cue.op === "prop" && cue.args[0] === id) candidate = cue;
      }
    }
    return candidate;
  }

  function handleGizmoDrag(kind, id, delta) {
    if (state.readonly || !state.clip) return;
    const cue = findEditableCueForGizmo(kind, id);
    if (!cue) return;
    if (!gizmoDragSnapshot) {
      gizmoDragSnapshot = {
        clip: clone(state.clip),
        mods: Array.from(state.modifiedPaths),
        cueStep: cue.stepIndex,
        targetId: id
      };
    }

    const stepArr = state.clip.steps[cue.stepIndex];
    const targetExpr = cue.op === "look" ? stepArr[1] : stepArr[2];
    if (Array.isArray(targetExpr) && targetExpr[0] === "rel") {
      targetExpr[2] = Number((Number(targetExpr[2]) + delta[0]).toFixed(3));
      targetExpr[3] = Number((Number(targetExpr[3]) + delta[1]).toFixed(3));
      targetExpr[4] = Number((Number(targetExpr[4]) + delta[2]).toFixed(3));
      state.modifiedPaths.add(pathKey(["steps", cue.stepIndex, cue.op === "look" ? 1 : 2, 2]));
      state.modifiedPaths.add(pathKey(["steps", cue.stepIndex, cue.op === "look" ? 1 : 2, 3]));
      state.modifiedPaths.add(pathKey(["steps", cue.stepIndex, cue.op === "look" ? 1 : 2, 4]));
    } else {
      // Preserve pos_of / uv_of / attach S-expr intact, patch opts.offset!
      const last = stepArr[stepArr.length - 1];
      let optsIdx = stepArr.length - 1;
      if (!last || typeof last !== "object" || Array.isArray(last)) {
        stepArr.push({});
        optsIdx = stepArr.length - 1;
      }
      const optsObj = stepArr[optsIdx];
      const field = cue.op === "prop" && Array.isArray(optsObj.pos) ? "pos" : "offset";
      const curOff = Array.isArray(optsObj[field]) ? optsObj[field] : [0, 0, 0];
      optsObj[field] = [
        Number((Number(curOff[0]) + delta[0]).toFixed(3)),
        Number((Number(curOff[1]) + delta[1]).toFixed(3)),
        Number((Number(curOff[2]) + delta[2]).toFixed(3))
      ];
      state.modifiedPaths.add(pathKey(["steps", cue.stepIndex, optsIdx, field, 0]));
      state.modifiedPaths.add(pathKey(["steps", cue.stepIndex, optsIdx, field, 1]));
      state.modifiedPaths.add(pathKey(["steps", cue.stepIndex, optsIdx, field, 2]));
    }
    renderStageOnly();
  }

  function handleGizmoRelease(kind, id) {
    if (!gizmoDragSnapshot) return;
    state.undoStack.push({
      clipKey: state.clipRef,
      clip: gizmoDragSnapshot.clip,
      modifiedPaths: gizmoDragSnapshot.mods,
      label: `${id} 기즈모 이동`
    });
    state.redoStack = [];
    updateUndoButtons();
    persistClip("gizmo", { path: `steps[${gizmoDragSnapshot.cueStep}] (${id})`, action: "gizmo_drag" });
    gizmoDragSnapshot = null;
    renderInspector();
  }

  // ───────── Studio Agent Chat & SSE Subscription ─────────
  function renderChatLog() {
    const log = $("chatLog");
    log.innerHTML = state.chatMessages.map((m) => `
      <div class="rs-msg ${m.role}">
        <div class="rs-msg-meta">
          <span>${m.role === "user" ? "나" : "Studio Agent"}</span>
          <span class="rs-mono">${m.time}</span>
        </div>
        ${m.toolCall ? `<div class="rs-msg-tool ${m.isErr ? "err" : ""}"><span>${m.toolCall}</span><span>${m.isErr ? "ERR" : "SSE"}</span></div>` : ""}
        <div>${m.text}</div>
      </div>
    `).join("");
    log.scrollTop = log.scrollHeight;
  }

  async function triggerAgent(promptText, opts = {}) {
    if (!promptText.trim()) return;
    if (state.layout === "b-tabs" && state.b2Tab !== "chat" && !opts.silentTab) {
      setB2Tab("chat");
    }
    if (state.layout === "a" && state.chatCollapsed) {
      state.chatCollapsed = false;
      applyLayoutClasses();
    }

    const now = new Date().toTimeString().slice(0, 5);
    state.chatMessages.push({ role: "user", time: now, text: promptText });
    renderChatLog();

    $("sseDot").className = "rs-chat-dot busy";
    $("sseStatusPill").textContent = "에이전트 편집 중...";

    await new Promise((r) => setTimeout(r, 280));
    const res = await api.runAgentTurn(promptText, opts);

    $("sseDot").className = "rs-chat-dot" + (res.result?.validationError ? " err" : "");
    $("sseStatusPill").textContent = res.result?.validationError ? "SSE 검증 오류" : "SSE 연결됨";

    const formatted = res.reply.replace(/`([^`]+)`/g, "<code>$1</code>");
    state.chatMessages.push({
      role: "assistant",
      time: new Date().toTimeString().slice(0, 5),
      toolCall: res.toolCall,
      isErr: !!res.result?.validationError,
      text: formatted
    });
    renderChatLog();
  }

  api.subscribeEvents((evt) => {
    if (evt.type === "clip_hot_reload") {
      const { packId, key, clip, prevClip, etag, summary } = evt.payload;
      if (prevClip) {
        state.undoStack.push({
          clipKey: key,
          clip: prevClip,
          modifiedPaths: Array.from(state.modifiedPaths),
          label: `에이전트 수정 (${summary})`
        });
        state.redoStack = [];
      }
      state.packs = api.getBootstrap().packs;
      state.packId = packId;
      state.clipRef = key;
      state.clip = clip;
      state.etag = etag;
      state.readonly = false;
      state.sourceRef = `clips-v2/${key}.clip2.json`;
      state.playhead = Math.min(clip.dur, state.playhead);
      state.validationError = null;
      const groups = groupStepsByAt(clip);
      state.selectedAtIdx = findNearestAtIndex(groups, state.playhead);
      state.selectedStepIndex = groups[state.selectedAtIdx]?.cues?.[0]?.stepIndex ?? null;
      state.recentTweaks = [];
      renderAll();
      showToast(`SSE 핫 리로드: ${summary} (playhead ${state.playhead.toFixed(2)}s 유지)`);
    } else if (evt.type === "clip_validation_error") {
      state.validationError = api.getAmbientContext().validation_error;
      renderTopbarAndBanner();
      syncAmbientContext();
      showToast(`검증 오류: ${evt.payload.summary}`, true);
    }
  });

  // ───────── Layout, Width Simulator & Resizer ─────────
  function applyLayoutClasses() {
    const app = $("studioApp");
    app.setAttribute("data-layout", state.layout);
    app.setAttribute("data-b2tab", state.b2Tab);
    app.setAttribute("data-vw", state.vw);
    app.classList.toggle("chat-collapsed", state.layout === "a" && state.chatCollapsed);
    app.style.setProperty("--chat-w", `${state.chatWidth}px`);
    app.style.setProperty("--chat-h", `${state.chatHeightPct}%`);

    const host = $("mkViewportHost");
    if (state.vw === "fit") {
      host.classList.remove("is-framed");
      app.style.width = "100%";
    } else {
      host.classList.add("is-framed");
      app.style.width = `${state.vw}px`;
    }

    $("b2Tabs").hidden = state.layout !== "b-tabs";
    $("mkChatWidthGrp").style.display = state.layout === "a" ? "inline-flex" : "none";
    $("mkChatWidthVal").textContent = state.chatCollapsed ? "접힘" : `${state.chatWidth}px`;
    $("btnToggleChat").classList.toggle("on", !state.chatCollapsed);

    requestAnimationFrame(() => {
      renderTimeline();
      renderStageOnly();
    });
  }

  function setB2Tab(tab) {
    state.b2Tab = tab;
    $("b2Tabs").querySelectorAll(".rs-tab").forEach((b) => {
      const on = b.dataset.b2tab === tab;
      b.classList.toggle("on", on);
      b.setAttribute("aria-selected", String(on));
    });
    applyLayoutClasses();
  }

  function bindLayoutAndMockupBar() {
    $("mkLayoutSeg").addEventListener("click", (e) => {
      const btn = e.target.closest("[data-layout]");
      if (!btn) return;
      state.layout = btn.dataset.layout;
      $("mkLayoutSeg").querySelectorAll("button").forEach((b) => b.classList.toggle("on", b === btn));
      applyLayoutClasses();
    });

    $("mkWidthSeg").addEventListener("click", (e) => {
      const btn = e.target.closest("[data-vw]");
      if (!btn) return;
      state.vw = btn.dataset.vw;
      $("mkWidthSeg").querySelectorAll("button").forEach((b) => b.classList.toggle("on", b === btn));
      applyLayoutClasses();
    });

    $("btnToggleChat").addEventListener("click", () => {
      state.chatCollapsed = !state.chatCollapsed;
      applyLayoutClasses();
    });

    $("b2Tabs").addEventListener("click", (e) => {
      const btn = e.target.closest("[data-b2tab]");
      if (btn) setB2Tab(btn.dataset.b2tab);
    });

    // Drag resizer for Layout A (horizontal) and Layout B1 (vertical)
    let resDrag = null;
    $("paneResizer").addEventListener("pointerdown", (e) => {
      resDrag = {
        x: e.clientX,
        y: e.clientY,
        startW: state.chatWidth,
        startH: state.chatHeightPct,
        hostRect: $("rightHost").getBoundingClientRect()
      };
    });
    window.addEventListener("pointermove", (e) => {
      if (!resDrag) return;
      if (state.layout === "a") {
        const dx = resDrag.x - e.clientX;
        state.chatWidth = Math.max(250, Math.min(460, Math.round(resDrag.startW + dx)));
        applyLayoutClasses();
      } else if (state.layout === "b-split") {
        const dy = resDrag.y - e.clientY;
        const deltaPct = (dy / Math.max(200, resDrag.hostRect.height)) * 100;
        state.chatHeightPct = Math.max(28, Math.min(68, Math.round(resDrag.startH + deltaPct)));
        applyLayoutClasses();
      }
    });
    window.addEventListener("pointerup", () => { resDrag = null; });
  }

  // ───────── Playback Loop & Stage ─────────
  function renderStageOnly() {
    if (!state.clip) return;
    const pose = evaluateClipAtTime(state.clip, state.playhead, state.forcedProp);
    stageRenderer.render(pose);
  }

  function stepPlayback(now) {
    if (!state.playing || !state.clip) return;
    if (!lastFrameTs) lastFrameTs = now;
    const dt = Math.min(0.05, (now - lastFrameTs) / 1000) * state.speed;
    lastFrameTs = now;

    const dur = Math.max(0.1, state.clip.dur);
    let next = state.playhead + dt;
    if (state.loop && Array.isArray(state.clip.loop)) {
      const [l0, l1] = state.clip.loop;
      if (next >= l1) next = l0 + (next - l1);
    } else if (next >= dur) {
      if (state.loop) next = 0;
      else {
        next = dur;
        state.playing = false;
        $("btnPlay").textContent = "▶";
      }
    }
    state.playhead = next;
    updatePlayheadVisual();
    renderStageOnly();
    if (state.playing) rafId = requestAnimationFrame(stepPlayback);
    else syncAmbientContext();
  }

  function togglePlay() {
    state.playing = !state.playing;
    $("btnPlay").textContent = state.playing ? "❚❚" : "▶";
    if (state.playing) {
      lastFrameTs = 0;
      rafId = requestAnimationFrame(stepPlayback);
    } else {
      cancelAnimationFrame(rafId);
      syncAmbientContext();
    }
  }

  // ───────── All Wireups ─────────
  function renderAll() {
    renderTopbarAndBanner();
    renderRail();
    renderTimeline();
    renderInspector();
    renderStageOnly();
    syncAmbientContext();
  }

  function bindGlobalEvents() {
    // Pack dropdown
    $("packPill").addEventListener("click", (e) => {
      e.stopPropagation();
      const menu = $("packMenu");
      menu.hidden = !menu.hidden;
      $("packPill").setAttribute("aria-expanded", String(!menu.hidden));
    });
    $("packMenu").addEventListener("click", (e) => {
      const opt = e.target.closest("[data-pack]");
      if (!opt) return;
      state.packId = opt.dataset.pack;
      $("packMenu").hidden = true;
      state.validationError = null;
      loadClip(state.clipRef.startsWith("std:") ? "phone_check" : state.clipRef, { preservePlayhead: false });
    });
    window.addEventListener("click", () => { $("packMenu").hidden = true; });

    // Rail selection & Unpack
    $("railScroll").addEventListener("click", (e) => {
      const unpackBtn = e.target.closest("[data-unpack]");
      if (unpackBtn) {
        e.stopPropagation();
        handleUnpackStd(unpackBtn.dataset.unpack, true);
        return;
      }
      const clipBtn = e.target.closest("[data-clip]");
      if (clipBtn) {
        loadClip(clipBtn.dataset.clip, { preservePlayhead: false });
        return;
      }
      const stdBtn = e.target.closest("[data-std]");
      if (stdBtn) {
        loadClip(stdBtn.dataset.std, { preservePlayhead: false });
      }
    });

    // Stage floating controls
    $("segModes").addEventListener("click", (e) => {
      const b = e.target.closest("[data-mode]");
      if (!b) return;
      $("segModes").querySelectorAll("button").forEach((x) => x.classList.toggle("on", x === b));
      stageRenderer.setGizmoMode(b.dataset.mode);
      renderStageOnly();
    });
    $("segSlot").addEventListener("click", (e) => {
      const b = e.target.closest("[data-slot]");
      if (!b) return;
      state.slotPx = Number(b.dataset.slot);
      $("vp").setAttribute("data-slot", String(state.slotPx));
      $("pipSlotBadge").textContent = `${state.slotPx}px`;
      $("segSlot").querySelectorAll("button").forEach((x) => x.classList.toggle("on", x === b));
      renderStageOnly();
    });
    $("btnPipToggle").addEventListener("click", () => {
      state.pipCollapsed = !state.pipCollapsed;
      $("pipCard").setAttribute("data-collapsed", String(state.pipCollapsed));
      $("btnPipToggle").textContent = state.pipCollapsed ? "+" : "−";
      if (!state.pipCollapsed) renderStageOnly();
    });
    $("segProp").addEventListener("click", (e) => {
      const b = e.target.closest("[data-prop]");
      if (!b) return;
      state.forcedProp = b.dataset.prop;
      $("segProp").querySelectorAll("button").forEach((x) => x.classList.toggle("on", x === b));
      renderStageOnly();
    });
    $("segTheme").addEventListener("click", (e) => {
      const b = e.target.closest("[data-theme]");
      if (!b) return;
      state.stageTheme = b.dataset.theme;
      $("vp").setAttribute("data-theme", state.stageTheme);
      stageRenderer.setTheme(state.stageTheme);
      $("segTheme").querySelectorAll("button").forEach((x) => x.classList.toggle("on", x === b));
      renderStageOnly();
    });
    $("btnCamReset").addEventListener("click", () => {
      stageRenderer.resetCamera();
      renderStageOnly();
    });

    // Timeline scrubbing & markers
    $("btnPlay").addEventListener("click", togglePlay);
    $("btnLoop").addEventListener("click", () => {
      state.loop = !state.loop;
      $("btnLoop").classList.toggle("on", state.loop);
    });
    $("btnSpeed").addEventListener("click", () => {
      state.speed = state.speed === 1.0 ? 0.5 : 1.0;
      $("vSpeed").textContent = `${state.speed}x`;
    });

    let scrubActive = false;
    function scrubToClientX(clientX) {
      if (!state.clip) return;
      const rect = $("lane").getBoundingClientRect();
      const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / Math.max(1, rect.width)));
      state.playhead = Number((ratio * state.clip.dur).toFixed(2));
      const groups = groupStepsByAt(state.clip);
      const nextAt = findNearestAtIndex(groups, state.playhead);
      if (nextAt !== state.selectedAtIdx) {
        state.selectedAtIdx = nextAt;
        state.selectedStepIndex = groups[nextAt]?.cues?.[0]?.stepIndex ?? null;
        renderInspector();
        $("lane").querySelectorAll(".rs-at-marker").forEach((m, idx) => m.classList.toggle("sel", idx === nextAt));
      }
      updatePlayheadVisual();
      renderStageOnly();
    }
    $("track").addEventListener("pointerdown", (e) => {
      const marker = e.target.closest("[data-at-idx]");
      if (marker) {
        const idx = Number(marker.dataset.atIdx);
        const groups = groupStepsByAt(state.clip);
        state.selectedAtIdx = idx;
        state.playhead = groups[idx]?.at ?? 0;
        state.selectedStepIndex = groups[idx]?.cues?.[0]?.stepIndex ?? null;
        renderTimeline();
        renderInspector();
        renderStageOnly();
        syncAmbientContext();
        return;
      }
      scrubActive = true;
      scrubToClientX(e.clientX);
    });
    window.addEventListener("pointermove", (e) => { if (scrubActive) scrubToClientX(e.clientX); });
    window.addEventListener("pointerup", () => {
      if (scrubActive) {
        scrubActive = false;
        syncAmbientContext();
      }
    });

    // Inspector nav & density & JSON drawer
    $("btnPrevAt").addEventListener("click", () => {
      if (state.selectedAtIdx <= 0) return;
      const groups = groupStepsByAt(state.clip);
      state.selectedAtIdx--;
      state.playhead = groups[state.selectedAtIdx]?.at ?? 0;
      state.selectedStepIndex = groups[state.selectedAtIdx]?.cues?.[0]?.stepIndex ?? null;
      renderTimeline(); renderInspector(); renderStageOnly(); syncAmbientContext();
    });
    $("btnNextAt").addEventListener("click", () => {
      const groups = groupStepsByAt(state.clip);
      if (state.selectedAtIdx >= groups.length - 1) return;
      state.selectedAtIdx++;
      state.playhead = groups[state.selectedAtIdx]?.at ?? 0;
      state.selectedStepIndex = groups[state.selectedAtIdx]?.cues?.[0]?.stepIndex ?? null;
      renderTimeline(); renderInspector(); renderStageOnly(); syncAmbientContext();
    });
    $("densitySeg").addEventListener("click", (e) => {
      const b = e.target.closest("[data-density]");
      if (!b) return;
      state.density = b.dataset.density;
      $("densitySeg").querySelectorAll("button").forEach((x) => x.classList.toggle("on", x === b));
      renderInspector();
    });

    function toggleJsonDrawer() {
      state.jsonOpen = !state.jsonOpen;
      $("jsonDrawer").setAttribute("data-open", String(state.jsonOpen));
      $("jsonDrawerBody").hidden = !state.jsonOpen;
      $("btnToggleJson").classList.toggle("on", state.jsonOpen);
      $("btnToggleJson").setAttribute("aria-expanded", String(state.jsonOpen));
    }
    $("jsonDrawerHeader").addEventListener("click", toggleJsonDrawer);
    $("btnToggleJson").addEventListener("click", toggleJsonDrawer);

    // Undo / Redo & keyboard shortcuts
    $("btnUndo").addEventListener("click", performUndo);
    $("btnRedo").addEventListener("click", performRedo);
    window.addEventListener("keydown", (e) => {
      if (e.target.matches("input, textarea")) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "z") {
        e.preventDefault();
        if (e.shiftKey) performRedo();
        else performUndo();
      } else if (e.code === "Space") {
        e.preventDefault();
        togglePlay();
      }
    });

    // Ambient bar & Chat composer & 3 demo scenarios
    $("btnAmbientToggle").addEventListener("click", () => {
      state.ambientOpen = !state.ambientOpen;
      $("ambientBar").setAttribute("data-open", String(state.ambientOpen));
      $("ambientBody").hidden = !state.ambientOpen;
      $("btnAmbientToggle").setAttribute("aria-expanded", String(state.ambientOpen));
    });
    $("chatPane").addEventListener("click", (e) => {
      const demo = e.target.closest("[data-scenario]");
      if (!demo) return;
      triggerAgent(demo.textContent.trim(), { scenario: demo.dataset.scenario });
    });
    $("btnSendChat").addEventListener("click", () => {
      const val = $("chatInput").value.trim();
      if (!val) return;
      $("chatInput").value = "";
      triggerAgent(val);
    });
    $("chatInput").addEventListener("keydown", (e) => {
      if (e.key === "Enter" && !e.shiftKey) {
        e.preventDefault();
        $("btnSendChat").click();
      }
    });

    window.addEventListener("resize", () => {
      renderTimeline();
      renderStageOnly();
    });
  }

  // Boot
  const boot = api.getBootstrap();
  state.packs = boot.packs;
  state.stdAssets = boot.stdAssets;

  bindLayoutAndMockupBar();
  bindGlobalEvents();
  renderChatLog();
  loadClip("phone_check", { preservePlayhead: false });
  applyLayoutClasses();
})();
