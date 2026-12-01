(function (C) {
  "use strict";

  // Pure in-memory slice-based Undo/Redo history manager for Control-Rig Studio.
  // Zero file I/O: stores only the changed slice ("item" or "calibration"), keeps
  // binary vrmaBuffer by reference without deep-cloning, supports gesture
  // coalescing (beginTx/commitTx) and debounced text edit bursts, and tracks
  // exact dirty state against savedJson baselines.

  const MAX_HISTORY = 100;
  const DEFAULT_TEXT_DEBOUNCE_MS = 400;

  function cloneJson(val) {
    return val === undefined ? undefined : JSON.parse(JSON.stringify(val));
  }

  function cloneItemSlice(item) {
    if (!item || typeof item !== "object") return null;
    return {
      key: item.key,
      isSentinel: !!item.isSentinel,
      saved: !!item.saved,
      kind: item.kind,
      file: item.file || "",
      description: item.description || "",
      expression: item.expression || "",
      prop: item.prop || "",
      expose_to_agent: !!item.expose_to_agent,
      loop: !!item.loop,
      duration_s: item.duration_s,
      rawEntry: item.rawEntry ? cloneJson(item.rawEntry) : null,
      clip: item.clip ? cloneJson(item.clip) : null,
      remoteEpoch: item.remoteEpoch || 0,
      v2Asset: item.v2Asset || null, // opaque compile context; never clone engines
      readOnly: !!item.readOnly,
      diskInvalid: !!item.diskInvalid,
      vrmaBuffer: item.vrmaBuffer || null, // preserved by reference (never cloned)
      dirty: !!item.dirty
    };
  }

  function num(v, fb) {
    return Number.isFinite(v) ? v : fb;
  }

  function canonicalizeVec3(arr, def) {
    return [
      num(arr?.[0], def[0]),
      num(arr?.[1], def[1]),
      num(arr?.[2], def[2])
    ];
  }

  function canonicalizePlainObj(obj) {
    if (!obj || typeof obj !== "object") return obj;
    if (Array.isArray(obj)) return obj.map(canonicalizePlainObj);
    const out = {};
    for (const k of Object.keys(obj).sort()) {
      if (obj[k] !== undefined) out[k] = canonicalizePlainObj(obj[k]);
    }
    return out;
  }

  function canonicalizeHand(hand, side) {
    const defIk = side === "left" ? [0.38, -0.42, 0.28] : [-0.38, -0.42, 0.28];
    const defPole = side === "left" ? [0.3, -0.4, -0.85] : [-0.3, -0.4, -0.85];
    const src = hand && typeof hand === "object" ? hand : {};
    const out = {};
    for (const k of Object.keys(src).sort()) {
      if (k !== "ik" && k !== "pole" && k !== "fingers" && src[k] !== undefined) {
        out[k] = canonicalizePlainObj(src[k]);
      }
    }
    out.ik = Array.isArray(src.ik) ? canonicalizeVec3(src.ik, defIk) : defIk;
    out.pole = Array.isArray(src.pole) ? canonicalizeVec3(src.pole, defPole) : defPole;
    out.fingers = src.fingers && typeof src.fingers === "object"
      ? canonicalizePlainObj(src.fingers)
      : { preset: "relaxed" };
    return out;
  }

  function canonicalizeKeyframe(kf) {
    if (!kf || typeof kf !== "object") return null;
    const out = {};
    for (const k of Object.keys(kf).sort()) {
      if (k !== "head" && k !== "hands" && k !== "expression" && k !== "target_attach" && kf[k] !== undefined) {
        out[k] = canonicalizePlainObj(kf[k]);
      }
    }
    const h = kf.head && typeof kf.head === "object" ? kf.head : {};
    const head = {};
    for (const k of Object.keys(h).sort()) {
      if (k !== "yaw_deg" && k !== "pitch_deg" && k !== "roll_deg" && k !== "lean_deg" && k !== "turn_deg" && h[k] !== undefined) {
        head[k] = canonicalizePlainObj(h[k]);
      }
    }
    head.lean_deg = num(h.lean_deg, 0);
    head.pitch_deg = num(h.pitch_deg, 0);
    head.roll_deg = num(h.roll_deg, 0);
    head.turn_deg = num(h.turn_deg, 0);
    head.yaw_deg = num(h.yaw_deg, 0);
    out.head = head;

    const hands = {};
    const srcHands = kf.hands && typeof kf.hands === "object" ? kf.hands : {};
    for (const k of Object.keys(srcHands).sort()) {
      if (k !== "left" && k !== "right" && srcHands[k] !== undefined) {
        hands[k] = canonicalizePlainObj(srcHands[k]);
      }
    }
    hands.left = canonicalizeHand(srcHands.left, "left");
    hands.right = canonicalizeHand(srcHands.right, "right");
    out.hands = hands;

    const expr = {};
    if (kf.expression && typeof kf.expression === "object") {
      for (const k of Object.keys(kf.expression).sort()) {
        const v = Number(kf.expression[k]);
        if (Number.isFinite(v) && v > 0.001) expr[k] = v;
      }
    }
    out.expression = expr;

    if (kf.target_attach && typeof kf.target_attach === "object") {
      const ta = {};
      for (const k of Object.keys(kf.target_attach).sort()) {
        const spec = kf.target_attach[k];
        if (spec && spec.space && spec.space !== "free") ta[k] = canonicalizePlainObj(spec);
      }
      if (Object.keys(ta).length) out.target_attach = ta;
    }
    return out;
  }

  function canonicalizeClip(clip) {
    if (!clip || typeof clip !== "object") return null;
    const out = {};
    for (const k of Object.keys(clip).sort()) {
      if (k !== "keyframes" && clip[k] !== undefined) out[k] = canonicalizePlainObj(clip[k]);
    }
    if (Array.isArray(clip.keyframes)) {
      out.keyframes = clip.keyframes.map(canonicalizeKeyframe);
    }
    return out;
  }

  function isDefaultPropCal(p) {
    if (!p || typeof p !== "object") return true;
    for (const k of Object.keys(p)) {
      if (k !== "offset" && k !== "rotation_deg" && k !== "scale" && p[k] !== undefined) return false;
    }
    const off = canonicalizeVec3(p.offset, [0, 0, 0]);
    const rot = canonicalizeVec3(p.rotation_deg, [0, 0, 0]);
    const sc = num(p.scale, 1);
    return off[0] === 0 && off[1] === 0 && off[2] === 0 &&
      rot[0] === 0 && rot[1] === 0 && rot[2] === 0 && sc === 1;
  }

  function canonicalizeCalibration(cal) {
    const src = cal && typeof cal === "object" ? cal : {};
    const out = {};
    for (const k of Object.keys(src).sort()) {
      if (k !== "props" && src[k] !== undefined) out[k] = canonicalizePlainObj(src[k]);
    }
    const props = {};
    if (src.props && typeof src.props === "object") {
      for (const pid of Object.keys(src.props).sort()) {
        const p = src.props[pid];
        if (isDefaultPropCal(p)) continue;
        const cp = {};
        for (const k of Object.keys(p).sort()) {
          if (k !== "offset" && k !== "rotation_deg" && k !== "scale" && p[k] !== undefined) {
            cp[k] = canonicalizePlainObj(p[k]);
          }
        }
        cp.offset = canonicalizeVec3(p.offset, [0, 0, 0]);
        cp.rotation_deg = canonicalizeVec3(p.rotation_deg, [0, 0, 0]);
        cp.scale = num(p.scale, 1);
        props[pid] = cp;
      }
    }
    out.props = props;
    return out;
  }

  function serializeItem(item) {
    if (!item || typeof item !== "object") return "null";
    return JSON.stringify({
      key: item.key,
      isSentinel: !!item.isSentinel,
      saved: !!item.saved,
      kind: item.kind,
      file: item.file || "",
      description: item.description || "",
      expression: item.expression || "",
      prop: item.prop || "",
      expose_to_agent: !!item.expose_to_agent,
      loop: !!item.loop,
      duration_s: Number.isFinite(item.duration_s) ? item.duration_s : null,
      diskInvalid: !!item.diskInvalid,
      clip: canonicalizeClip(item.clip)
    });
  }

  function cloneCalibrationSlice(cal) {
    return cloneJson(cal && typeof cal === "object" ? cal : { props: {} });
  }

  function serializeCalibration(cal) {
    return JSON.stringify(canonicalizeCalibration(cal));
  }

  function createHistoryManager(opts) {
    const getItems = opts.getItems;
    const getCalibration = opts.getCalibration;
    const setCalibration = opts.setCalibration;
    const setCalibrationDirty = opts.setCalibrationDirty;
    const getSelection = opts.getSelection || (() => ({ selectedKey: "", selectedKfIdx: 0 }));
    const onChange = opts.onChange || null;
    const maxHistory = Math.max(1, Number(opts.maxHistory) || MAX_HISTORY);
    const debounceMs = Math.max(0, Number.isFinite(opts.debounceMs) ? opts.debounceMs : DEFAULT_TEXT_DEBOUNCE_MS);
    const setTimer = opts.setTimer || ((fn, ms) => setTimeout(fn, ms));
    const clearTimer = opts.clearTimer || (id => clearTimeout(id));

    const undoStack = [];
    const redoStack = [];
    const savedItems = new Map(); // key -> canonical JSON string
    let savedCalibrationJson = serializeCalibration({ props: {} });

    let activeTx = null; // { kind, key, fieldTag, beforeSnap, beforeJson, beforeSel, debounced, timerId }

    function notify() {
      onChange?.({
        canUndo: undoStack.length > 0 || !!(activeTx && activeTx.debounced),
        canRedo: redoStack.length > 0,
        undoCount: undoStack.length,
        redoCount: redoStack.length
      });
    }

    function fenceSavedItemHistory(key) {
      if (!key) return;
      const isUnsafeAcrossSave = e => {
        if (e.kind !== "item") return false;
        if (e.beforeKey !== key && e.afterKey !== key) return false;
        if (!e.beforeSnap || !e.afterSnap) return true;
        if (e.beforeKey !== e.afterKey) return true;
        if (e.beforeSnap.kind === "builtin" || e.afterSnap.kind === "builtin") return true;
        return false;
      };
      for (let i = undoStack.length - 1; i >= 0; i--) if (isUnsafeAcrossSave(undoStack[i])) undoStack.splice(i, 1);
      for (let i = redoStack.length - 1; i >= 0; i--) if (isUnsafeAcrossSave(redoStack[i])) redoStack.splice(i, 1);
    }

    function recordSavedItem(item, acknowledged) {
      if (!item || !item.key) return;
      savedItems.set(item.key, serializeItem(acknowledged || item));
      item.dirty = isItemDirty(item);
      if (item.saved) {
        fenceSavedItemHistory(item.key);
        notify();
      }
    }

    function removeSavedItem(key) {
      if (key) savedItems.delete(key);
    }

    function recordSavedCalibration(cal) {
      savedCalibrationJson = serializeCalibration(cal);
      setCalibrationDirty?.(isCalibrationDirty(getCalibration()));
    }

    function isItemDirty(item) {
      if (!item) return false;
      const base = savedItems.get(item.key);
      if (base === undefined) return true;
      return serializeItem(item) !== base;
    }

    function isCalibrationDirty(cal) {
      return serializeCalibration(cal) !== savedCalibrationJson;
    }

    function syncItemDirty(item) {
      if (!item) return false;
      // Avoid synchronous JSON.stringify on every pointermove during active
      // gesture drags (gizmo/slider); exact savedJson equality is reconciled on commitTx.
      if (activeTx && !activeTx.debounced && activeTx.kind === "item" && activeTx.key === item.key) {
        item.dirty = true;
        return true;
      }
      item.dirty = isItemDirty(item);
      return item.dirty;
    }

    function syncCalibrationDirty() {
      if (activeTx && !activeTx.debounced && activeTx.kind === "calibration") {
        setCalibrationDirty?.(true);
        return true;
      }
      const d = isCalibrationDirty(getCalibration());
      setCalibrationDirty?.(d);
      return d;
    }

    function snapshotCurrentSlice(kind, key) {
      if (kind === "calibration") {
        const cal = getCalibration();
        return { snap: cloneCalibrationSlice(cal), json: serializeCalibration(cal) };
      }
      const items = getItems();
      const item = items ? items.get(key) : null;
      return { snap: cloneItemSlice(item), json: serializeItem(item) };
    }

    function clearTxTimer(tx) {
      if (tx && tx.timerId) {
        clearTimer(tx.timerId);
        tx.timerId = 0;
      }
    }

    function pushEntry(entry) {
      redoStack.length = 0;
      undoStack.push(entry);
      while (undoStack.length > maxHistory) undoStack.shift();
      notify();
    }

    function commitTx(commitOpts) {
      if (!activeTx) return false;
      const tx = activeTx;
      activeTx = null;
      clearTxTimer(tx);

      const afterKey = tx.kind === "item" ? (commitOpts?.nextKey || tx.key) : "";
      const afterState = snapshotCurrentSlice(tx.kind, afterKey);

      if (tx.kind === "item") {
        const items = getItems();
        const curItem = items?.get(afterKey);
        if (curItem) syncItemDirty(curItem);
      } else {
        syncCalibrationDirty();
      }

      if (afterState.json === tx.beforeJson && afterKey === tx.key) {
        notify();
        return false;
      }

      const sel = getSelection();
      const afterSel = {
        selectedKey: commitOpts?.selectedKey ?? sel.selectedKey,
        selectedKfIdx: commitOpts?.selectedKfIdx ?? sel.selectedKfIdx
      };

      pushEntry({
        kind: tx.kind,
        beforeKey: tx.key,
        afterKey,
        beforeSnap: tx.beforeSnap,
        afterSnap: afterState.snap,
        beforeSel: tx.beforeSel,
        afterSel
      });
      return true;
    }

    function cancelTx() {
      if (!activeTx) return;
      clearTxTimer(activeTx);
      activeTx = null;
      notify();
    }

    function flushPendingTx() {
      if (activeTx && activeTx.debounced) {
        return commitTx();
      }
      return false;
    }

    function beginTx(meta) {
      if (!meta || (meta.kind !== "item" && meta.kind !== "calibration")) return false;
      // Finalize any prior pending transaction (debounced or leaked gesture) so a
      // detached slider or thrown handler can never permanently lock out history.
      if (activeTx) commitTx();
      const key = meta.kind === "item" ? String(meta.key || "") : "";
      const cur = snapshotCurrentSlice(meta.kind, key);
      const sel = getSelection();
      activeTx = {
        kind: meta.kind,
        key,
        fieldTag: meta.fieldTag || "",
        beforeSnap: cur.snap,
        beforeJson: cur.json,
        beforeSel: {
          selectedKey: meta.selectedKey ?? sel.selectedKey,
          selectedKfIdx: meta.selectedKfIdx ?? sel.selectedKfIdx
        },
        debounced: false,
        timerId: 0
      };
      return true;
    }

    function touchDebouncedTx(meta) {
      if (!meta || (meta.kind !== "item" && meta.kind !== "calibration")) return false;
      const key = meta.kind === "item" ? String(meta.key || "") : "";
      const fieldTag = String(meta.fieldTag || "");
      const sameDebounced = activeTx && activeTx.debounced &&
        activeTx.kind === meta.kind && activeTx.key === key && activeTx.fieldTag === fieldTag;
      if (!sameDebounced) {
        if (activeTx) commitTx();
        const cur = snapshotCurrentSlice(meta.kind, key);
        const sel = getSelection();
        activeTx = {
          kind: meta.kind,
          key,
          fieldTag,
          beforeSnap: cur.snap,
          beforeJson: cur.json,
          beforeSel: {
            selectedKey: meta.selectedKey ?? sel.selectedKey,
            selectedKfIdx: meta.selectedKfIdx ?? sel.selectedKfIdx
          },
          debounced: true,
          timerId: 0
        };
      } else {
        clearTxTimer(activeTx);
      }
      const txRef = activeTx;
      const wait = Number.isFinite(meta.delayMs) ? Math.max(0, meta.delayMs) : debounceMs;
      txRef.timerId = setTimer(() => {
        if (activeTx === txRef) commitTx();
      }, wait);
      notify();
      return true;
    }

    function runTx(meta, fn) {
      const started = beginTx(meta);
      try {
        const res = fn();
        if (started) commitTx(typeof res === "object" && res && res._txCommit ? res._txCommit : undefined);
        return res;
      } catch (err) {
        if (started) cancelTx();
        throw err;
      }
    }

    function applyEntry(entry, direction) {
      const isUndo = direction === "undo";
      const targetSnap = isUndo ? entry.beforeSnap : entry.afterSnap;
      const targetKey = isUndo ? entry.beforeKey : entry.afterKey;
      const otherKey = isUndo ? entry.afterKey : entry.beforeKey;
      const targetSel = isUndo ? entry.beforeSel : entry.afterSel;

      if (entry.kind === "calibration") {
        const nextCal = cloneCalibrationSlice(targetSnap);
        setCalibration(nextCal);
        syncCalibrationDirty();
        return { kind: "calibration", key: "", selection: targetSel };
      }

      const items = getItems();
      const liveTarget = targetKey ? items.get(targetKey) : null;
      const liveOther = otherKey && otherKey !== targetKey ? items.get(otherKey) : null;

      // Never locally delete, rename, or revert to builtin an item already persisted on the server.
      if (liveOther && liveOther.saved) {
        syncItemDirty(liveOther);
        return { kind: "item", key: otherKey, selection: targetSel };
      }
      if (liveTarget && liveTarget.saved && (!targetSnap || targetSnap.kind === "builtin")) {
        syncItemDirty(liveTarget);
        return { kind: "item", key: targetKey, selection: targetSel };
      }

      if (otherKey && otherKey !== targetKey) {
        items.delete(otherKey);
      }
      if (!targetSnap) {
        if (targetKey) items.delete(targetKey);
      } else {
        const restored = cloneItemSlice(targetSnap);
        if (liveTarget && liveTarget.saved) {
          restored.saved = true;
          restored.remoteEpoch = liveTarget.remoteEpoch || 0;
          restored.rawEntry = liveTarget.rawEntry ? cloneJson(liveTarget.rawEntry) : null;
          restored.file = liveTarget.file || restored.file;
          if (!restored.vrmaBuffer && liveTarget.vrmaBuffer) restored.vrmaBuffer = liveTarget.vrmaBuffer;
        }
        syncItemDirty(restored);
        items.set(targetKey, restored);
      }
      return { kind: "item", key: targetKey, selection: targetSel };
    }

    function undo() {
      flushPendingTx();
      if (activeTx) commitTx();
      if (!undoStack.length) return null;
      const entry = undoStack.pop();
      redoStack.push(entry);
      const res = applyEntry(entry, "undo");
      notify();
      return res;
    }

    function redo() {
      flushPendingTx();
      if (activeTx) commitTx();
      if (!redoStack.length) return null;
      const entry = redoStack.pop();
      undoStack.push(entry);
      const res = applyEntry(entry, "redo");
      notify();
      return res;
    }

    function pruneKey(key) {
      if (!key) return;
      if (activeTx && activeTx.kind === "item" && activeTx.key === key) cancelTx();
      const keep = e => !(e.kind === "item" && (e.beforeKey === key || e.afterKey === key));
      for (let i = undoStack.length - 1; i >= 0; i--) if (!keep(undoStack[i])) undoStack.splice(i, 1);
      for (let i = redoStack.length - 1; i >= 0; i--) if (!keep(redoStack[i])) redoStack.splice(i, 1);
      notify();
    }

    function reset(optsReset) {
      cancelTx();
      undoStack.length = 0;
      redoStack.length = 0;
      if (optsReset?.clearSaved !== false) {
        savedItems.clear();
        savedCalibrationJson = serializeCalibration(getCalibration());
      }
      notify();
    }

    function syncSavedBaselinesFromCurrent() {
      savedItems.clear();
      const items = getItems();
      if (items) {
        for (const it of items.values()) {
          if (!it.dirty) savedItems.set(it.key, serializeItem(it));
        }
      }
      savedCalibrationJson = serializeCalibration(getCalibration());
    }

    return {
      MAX_HISTORY: maxHistory,
      beginTx,
      commitTx,
      cancelTx,
      touchDebouncedTx,
      flushPendingTx,
      runTx,
      undo,
      redo,
      pruneKey,
      reset,
      recordSavedItem,
      removeSavedItem,
      recordSavedCalibration,
      syncSavedBaselinesFromCurrent,
      isItemDirty,
      isCalibrationDirty,
      syncItemDirty,
      syncCalibrationDirty,
      canUndo: () => undoStack.length > 0 || !!(activeTx && activeTx.debounced),
      canRedo: () => redoStack.length > 0,
      isTxActive: () => !!activeTx,
      isGestureTxActive: () => !!(activeTx && !activeTx.debounced),
      getDebugState: () => ({
        undoCount: undoStack.length,
        redoCount: redoStack.length,
        txActive: !!activeTx,
        txDebounced: !!(activeTx && activeTx.debounced)
      })
    };
  }

  Object.assign(C, {
    rigStudioHistory: {
      MAX_HISTORY,
      DEFAULT_TEXT_DEBOUNCE_MS,
      cloneItemSlice,
      serializeItem,
      cloneCalibrationSlice,
      serializeCalibration,
      createHistoryManager
    }
  });
})(window.WsCompanion);
