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
      vrmaBuffer: item.vrmaBuffer || null, // preserved by reference (never cloned)
      dirty: !!item.dirty
    };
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
      rawEntry: item.rawEntry || null,
      clip: item.clip || null
    });
  }

  function cloneCalibrationSlice(cal) {
    return cloneJson(cal && typeof cal === "object" ? cal : { props: {} });
  }

  function serializeCalibration(cal) {
    return JSON.stringify(cal && typeof cal === "object" ? cal : { props: {} });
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

    function recordSavedItem(item) {
      if (!item || !item.key) return;
      savedItems.set(item.key, serializeItem(item));
      item.dirty = false;
    }

    function removeSavedItem(key) {
      if (key) savedItems.delete(key);
    }

    function recordSavedCalibration(cal) {
      savedCalibrationJson = serializeCalibration(cal);
      setCalibrationDirty?.(false);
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
      item.dirty = isItemDirty(item);
      return item.dirty;
    }

    function syncCalibrationDirty() {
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
      if (activeTx && activeTx.debounced) {
        commitTx();
      } else if (activeTx) {
        return false;
      }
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
      if (otherKey && otherKey !== targetKey) {
        items.delete(otherKey);
      }
      if (!targetSnap) {
        if (targetKey) items.delete(targetKey);
      } else {
        const restored = cloneItemSlice(targetSnap);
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
