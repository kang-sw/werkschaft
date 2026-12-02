// Cue Inspector, S-expr numeric chip scrub/stepper/inline-edit, and JSON Source drawer.
(function (global) {
  "use strict";

  function createInspector(ctx) {
    const {
      $, state, groupStepsByAt, serializeClipV2,
      getByPath, setByPath, pathKey, clone,
      pushUndo, persistClip, renderStageOnly, syncAmbientContext, updateUndoButtons
    } = ctx;

    function inferUnitHint(op, path, keyName) {
      if (keyName === "dur" || keyName === "at") return { step: 0.05, decimals: 2, min: 0 };
      if (keyName === "w" || keyName === "split" || op === "expr") return { step: 0.05, decimals: 2, min: 0, max: 1 };
      if (op === "bone" || op === "pose" || keyName === "rot") return { step: 1, decimals: 1 };
      if (op === "ik" || op === "prop" || op === "look" || keyName === "arc" || keyName === "pos" || keyName === "offset") {
        return { step: 0.01, decimals: 3 };
      }
      return { step: 0.05, decimals: 2 };
    }

    function renderNumChip(val, path, hint) {
      const pk = pathKey(path);
      const mod = state.modifiedPaths.has(pk);
      const ro = state.readonly;
      const fmt = Number(val).toFixed(hint.decimals).replace(/\.?0+$/, (m) => (m.includes(".") ? "" : m));
      const display = Number.isInteger(val) && hint.decimals >= 2 && hint.step >= 1 ? String(val) : (fmt === "-0" ? "0" : fmt);
      const dataAttrs = `data-path='${JSON.stringify(path)}' data-step='${hint.step}' data-dec='${hint.decimals}' ${hint.min !== undefined ? `data-min='${hint.min}'` : ""} ${hint.max !== undefined ? `data-max='${hint.max}'` : ""}`;
      return `<span class="rs-nchip ${mod ? "modified" : ""} ${ro ? "ro" : ""}" ${dataAttrs}>
        <button type="button" class="rs-nchip-step" data-dir="-1" tabindex="-1" title="-${hint.step}">−</button>
        <span class="rs-nchip-val" title="좌우 드래그 또는 더블클릭 입력">${display}</span>
        <button type="button" class="rs-nchip-step" data-dir="1" tabindex="-1" title="+${hint.step}">+</button>
      </span>`;
    }

    function renderExprNode(node, path, op, keyName) {
      if (typeof node === "number") {
        return renderNumChip(node, path, inferUnitHint(op, path, keyName));
      }
      if (typeof node === "string") {
        return `<span class="rs-sx-str">${JSON.stringify(node)}</span>`;
      }
      if (typeof node === "boolean") {
        return `<span class="rs-sx-op">${String(node)}</span>`;
      }
      if (Array.isArray(node)) {
        const hasSexprOp = typeof node[0] === "string";
        const inner = node.map((item, idx) => {
          if (idx === 0 && hasSexprOp) {
            return `<span class="rs-sx-op">${item}</span>`;
          }
          return renderExprNode(item, [...path, idx], op, keyName);
        }).join(`<span class="rs-sx-br">,</span>`);
        return `<span class="rs-sx-br">[</span>${inner}<span class="rs-sx-br">]</span>`;
      }
      if (node && typeof node === "object") {
        return Object.entries(node).map(([k, v]) => (
          `<span class="rs-sx-key">${k}:</span>${renderExprNode(v, [...path, k], op, k)}`
        )).join(" ");
      }
      return "";
    }

    function opClass(op) {
      if (op === "prop") return "prop";
      if (op === "look") return "look";
      if (op === "expr") return "expr";
      if (op === "blend" || op === "blend_off") return "blend";
      if (op === "ik_off") return "off";
      return "";
    }

    function renderJsonDrawer() {
      if (!state.clip) return;
      $("jsonPathLabel").textContent = state.sourceRef;
      $("jsonEtagTag").textContent = state.readonly ? "read-only" : `If-Match: "${state.etag}"`;
      $("jsonPre").textContent = serializeClipV2(state.clip);
    }

    function renderInspector() {
      if (!state.clip) return;
      const groups = groupStepsByAt(state.clip);
      const gIdx = Math.max(0, Math.min(groups.length - 1, state.selectedAtIdx));
      state.selectedAtIdx = gIdx;
      const g = groups[gIdx];
      const cues = g ? g.cues : [];

      $("inspAtLabel").textContent = g ? `at ${g.at.toFixed(2)}s` : "at 0.00s";
      $("btnPrevAt").disabled = gIdx <= 0;
      $("btnNextAt").disabled = gIdx >= groups.length - 1;

      const markBadge = $("inspMarkBadge");
      if (g && g.marks.length) {
        markBadge.hidden = false;
        markBadge.textContent = g.marks[0].name;
      } else {
        markBadge.hidden = true;
      }

      $("inspCueCount").textContent = `${cues.length} cues`;
      $("b2CueCnt").textContent = String(cues.length);

      const body = $("inspBody");
      body.setAttribute("data-density", state.density);

      if (!cues.length) {
        body.innerHTML = `<div class="rs-note" style="padding:12px;">이 타임스탬프에 큐가 없습니다.</div>`;
      } else {
        body.innerHTML = cues.map((cue) => {
          const isSel = cue.stepIndex === state.selectedStepIndex;
          const targetLbl = typeof cue.args[0] === "string"
            ? cue.args[0]
            : (cue.op === "pose" ? `${Object.keys(cue.args[0] || {}).length} bones` : "");

          let innerHtml = "";
          if (state.density === "compact") {
            const argNodes = cue.args.map((arg, i) => {
              if (i === 0 && typeof arg === "string") return "";
              return renderExprNode(arg, ["steps", cue.stepIndex, 1 + i], cue.op, "");
            }).filter(Boolean).join(" ");

            const optsIdx = 1 + cue.args.length;
            const optNodes = cue.opts ? Object.entries(cue.opts).map(([ok, ov]) => {
              return `<span class="rs-sx-key">${ok}:</span>${renderExprNode(ov, ["steps", cue.stepIndex, optsIdx, ok], cue.op, ok)}`;
            }).join(" ") : "";

            innerHtml = `<div class="rs-sexpr-flow">${argNodes} ${optNodes}</div>`;
          } else {
            const rows = [];
            if (cue.op === "pose" && cue.args[0] && typeof cue.args[0] === "object") {
              for (const [bName, vec] of Object.entries(cue.args[0])) {
                rows.push(`<div class="rs-prow"><span class="rs-prow-lbl">${bName}</span><div class="rs-prow-val">${renderExprNode(vec, ["steps", cue.stepIndex, 1, bName], "pose", bName)}</div></div>`);
              }
            } else {
              cue.args.forEach((arg, i) => {
                if (i === 0 && typeof arg === "string") return;
                const lbl = cue.op === "bone" ? ["x", "y", "z"][i - 1] || `arg${i}` : (cue.op === "expr" ? "weight" : "target");
                rows.push(`<div class="rs-prow"><span class="rs-prow-lbl">${lbl}</span><div class="rs-prow-val">${renderExprNode(arg, ["steps", cue.stepIndex, 1 + i], cue.op, lbl)}</div></div>`);
              });
            }
            if (cue.opts) {
              const optsIdx = 1 + cue.args.length;
              for (const [ok, ov] of Object.entries(cue.opts)) {
                rows.push(`<div class="rs-prow"><span class="rs-prow-lbl">${ok}</span><div class="rs-prow-val">${renderExprNode(ov, ["steps", cue.stepIndex, optsIdx, ok], cue.op, ok)}</div></div>`);
              }
            }
            innerHtml = `<div class="rs-param-rows">${rows.join("")}</div>`;
          }

          const optDur = cue.opts && cue.opts.dur !== undefined ? `dur ${cue.opts.dur}s` : "";
          return `
            <div class="rs-cue-card ${isSel ? "sel" : ""}" data-step-idx="${cue.stepIndex}">
              <div class="rs-cue-top">
                <span class="rs-op-tag ${opClass(cue.op)}">${cue.op}</span>
                <span class="rs-cue-target">${targetLbl}</span>
                <span class="rs-cue-opts-summary">${optDur}</span>
              </div>
              ${innerHtml}
            </div>
          `;
        }).join("");
      }

      renderJsonDrawer();
    }

    function clampRound(val, step, dec, min, max) {
      let v = Number(val);
      if (Number.isNaN(v)) return null;
      if (min !== undefined) v = Math.max(min, v);
      if (max !== undefined) v = Math.min(max, v);
      return Number(v.toFixed(dec));
    }

    function applyNumericChange(path, nextVal, recordUndoAndSave, label) {
      const prevVal = getByPath(state.clip, path);
      if (prevVal === nextVal) return;
      if (recordUndoAndSave) pushUndo(label || "수치 변경");
      setByPath(state.clip, path, nextVal);
      state.modifiedPaths.add(pathKey(path));
      renderStageOnly();
      if (recordUndoAndSave) {
        persistClip(label, { path: pathKey(path), from: prevVal, to: nextVal });
        renderInspector();
      }
    }

    function bindEvents() {
      const body = $("inspBody");
      let chipDrag = null;

      body.addEventListener("click", (e) => {
        const stepBtn = e.target.closest(".rs-nchip-step");
        if (stepBtn) {
          e.stopPropagation();
          const chip = stepBtn.closest(".rs-nchip");
          if (!chip || chip.classList.contains("ro")) return;
          const path = JSON.parse(chip.dataset.path);
          const step = Number(chip.dataset.step);
          const dec = Number(chip.dataset.dec);
          const min = chip.dataset.min !== undefined ? Number(chip.dataset.min) : undefined;
          const max = chip.dataset.max !== undefined ? Number(chip.dataset.max) : undefined;
          const dir = Number(stepBtn.dataset.dir);
          const cur = Number(getByPath(state.clip, path));
          const next = clampRound(cur + dir * step, step, dec, min, max);
          if (next !== null) applyNumericChange(path, next, true, `${pathKey(path)} → ${next}`);
          return;
        }

        const card = e.target.closest(".rs-cue-card");
        if (card) {
          state.selectedStepIndex = Number(card.dataset.stepIdx);
          body.querySelectorAll(".rs-cue-card").forEach((c) => c.classList.toggle("sel", c === card));
          syncAmbientContext();
        }
      });

      body.addEventListener("pointerdown", (e) => {
        const valEl = e.target.closest(".rs-nchip-val");
        if (!valEl) return;
        const chip = valEl.closest(".rs-nchip");
        if (!chip || chip.classList.contains("ro")) return;
        const path = JSON.parse(chip.dataset.path);
        chipDrag = {
          chip,
          valEl,
          path,
          step: Number(chip.dataset.step),
          dec: Number(chip.dataset.dec),
          min: chip.dataset.min !== undefined ? Number(chip.dataset.min) : undefined,
          max: chip.dataset.max !== undefined ? Number(chip.dataset.max) : undefined,
          startX: e.clientX,
          startVal: Number(getByPath(state.clip, path)),
          moved: false,
          snapshotClip: clone(state.clip),
          snapshotMods: Array.from(state.modifiedPaths)
        };
      });

      window.addEventListener("pointermove", (e) => {
        if (!chipDrag) return;
        const dx = e.clientX - chipDrag.startX;
        if (!chipDrag.moved && Math.abs(dx) < 3) return;
        chipDrag.moved = true;
        const mult = e.shiftKey ? 0.2 : (e.altKey ? 5 : 1);
        const deltaSteps = Math.round(dx / 5) * chipDrag.step * mult;
        const next = clampRound(chipDrag.startVal + deltaSteps, chipDrag.step, chipDrag.dec, chipDrag.min, chipDrag.max);
        if (next !== null) {
          setByPath(state.clip, chipDrag.path, next);
          state.modifiedPaths.add(pathKey(chipDrag.path));
          chipDrag.valEl.textContent = String(next);
          chipDrag.chip.classList.add("modified");
          renderStageOnly();
        }
      });

      window.addEventListener("pointerup", () => {
        if (!chipDrag) return;
        if (chipDrag.moved) {
          const finalVal = getByPath(state.clip, chipDrag.path);
          if (finalVal !== chipDrag.startVal) {
            state.undoStack.push({
              clipKey: state.clipRef,
              clip: chipDrag.snapshotClip,
              modifiedPaths: chipDrag.snapshotMods,
              label: `${pathKey(chipDrag.path)} 드래그`
            });
            state.redoStack = [];
            updateUndoButtons();
            persistClip("scrub", { path: pathKey(chipDrag.path), from: chipDrag.startVal, to: finalVal });
            renderInspector();
          }
        }
        chipDrag = null;
      });

      body.addEventListener("dblclick", (e) => {
        const valEl = e.target.closest(".rs-nchip-val");
        if (!valEl) return;
        const chip = valEl.closest(".rs-nchip");
        if (!chip || chip.classList.contains("ro")) return;
        const path = JSON.parse(chip.dataset.path);
        const step = Number(chip.dataset.step);
        const dec = Number(chip.dataset.dec);
        const min = chip.dataset.min !== undefined ? Number(chip.dataset.min) : undefined;
        const max = chip.dataset.max !== undefined ? Number(chip.dataset.max) : undefined;
        const cur = getByPath(state.clip, path);

        const inp = document.createElement("input");
        inp.type = "text";
        inp.className = "rs-nchip-inp";
        inp.value = String(cur);
        valEl.replaceWith(inp);
        inp.focus();
        inp.select();

        let done = false;
        const finish = (commit) => {
          if (done) return;
          done = true;
          if (commit) {
            const parsed = clampRound(parseFloat(inp.value), step, dec, min, max);
            if (parsed !== null) {
              applyNumericChange(path, parsed, true, `${pathKey(path)} → ${parsed}`);
              return;
            }
          }
          renderInspector();
        };
        inp.addEventListener("keydown", (ke) => {
          if (ke.key === "Enter") finish(true);
          if (ke.key === "Escape") finish(false);
        });
        inp.addEventListener("blur", () => finish(true));
      });
    }

    bindEvents();

    return {
      renderInspector,
      renderJsonDrawer
    };
  }

  global.MockRigInspector = { create: createInspector };
})(window);
