// Tier routing custom Global bundle badges for the settings page.
//
// The page draft keeps the badges beside the routing draft on the Global scope
// (S.scopes.global.badges / .savedBadges), seeded from the tier-routing GET.
// The bundle modal stages a badge only through host.edit on Apply, so undo,
// discard and the page Save treat it like any other routing edit. A save sends
// the complete badges map only when the draft differs from what the daemon's
// own sync would keep (saved badges, moved by the staged rename and pruned to
// the drafted bundles); otherwise it omits the field so the daemon keeps the
// stored entries as raw JSON, with any fields a newer binary added (T0).
//
// Painting, validation and contrast come from window.WsBundleBadge (the
// frontend/src/bundle-badge.ts classic build). Without it the editor hides
// and every bundle keeps its default harness badge.
(function () {
  "use strict";

  const tr = (...args) => window.wsT(...args);
  const BB = () => window.WsBundleBadge || null;
  const copy = (value) => JSON.parse(JSON.stringify(value || {}));
  const hasOwn = (obj, key) => Boolean(obj && typeof obj === "object" && Object.prototype.hasOwnProperty.call(obj, key));
  function setOwn(obj, key, value) {
    if (key === "__proto__") {
      Object.defineProperty(obj, key, { value: value, enumerable: true, configurable: true, writable: true });
    } else {
      obj[key] = value;
    }
  }
  function shallowCopyExcept(obj, omitKey) {
    const out = {};
    if (!obj || typeof obj !== "object") return out;
    for (const k of Object.keys(obj)) {
      if (k !== omitKey) setOwn(out, k, obj[k]);
    }
    return out;
  }
  function sameSlotMapExact(a, b) {
    if (a === b) return true;
    if (!a || !b || typeof a !== "object" || typeof b !== "object") return false;
    const ka = Object.keys(a), kb = Object.keys(b);
    if (ka.length !== kb.length) return false;
    return ka.every(function (k) {
      if (!hasOwn(b, k)) return false;
      const xa = a[k], xb = b[k];
      return Boolean(xa && xb && xa.mode === xb.mode && (xa.color || "") === (xb.color || ""));
    });
  }
  // Literal keys keep every lookup visible to the translation key sweep.
  const PRESET_KEYS = {
    red: "js.settings.tier_routing.badge.preset.red",
    orange: "js.settings.tier_routing.badge.preset.orange",
    amber: "js.settings.tier_routing.badge.preset.amber",
    green: "js.settings.tier_routing.badge.preset.green",
    teal: "js.settings.tier_routing.badge.preset.teal",
    blue: "js.settings.tier_routing.badge.preset.blue",
    violet: "js.settings.tier_routing.badge.preset.violet",
    plum: "js.settings.tier_routing.badge.preset.plum"
  };

  // ---- page draft (the Global scope state)
  function bundleMap(s) {
    return s && s.cur && s.cur.bundles && typeof s.cur.bundles === "object" ? s.cur.bundles : {};
  }
  // seed runs after s.cur restarts from the stored value. A stored badge whose
  // bundle is gone is not drafted, so it never reads as an unsaved change.
  function seed(s, json) {
    const B = BB();
    s.badges = B ? B.read(json && json.badges) : {};
    s.tierBadges = B && B.readTiers ? B.readTiers(json && json.tier_badges) : {};
    reconcile(s);
    s.savedBadges = copy(s.badges);
    s.savedTierBadges = copy(s.tierBadges);
  }
  // reconcile drops badges whose bundle left the draft: a delete, a reset, or
  // an undo-free path that removed the bundle. The daemon prunes the same way.
  // Delegates to WsBundleBadge's copy-on-write helpers so unchanged maps keep
  // identity and prior undo snapshots are never mutated.
  function reconcile(s) {
    const B = BB();
    if (!s || !B) return;
    const bundles = bundleMap(s);
    if (s.badges && B.expectedBadges) {
      const nextBadges = B.expectedBadges(s.badges, bundles);
      if (nextBadges !== s.badges) s.badges = nextBadges;
    }
    if (s.tierBadges && B.expectedTiers) {
      const nextTiers = B.expectedTiers(s.tierBadges, bundles);
      if (nextTiers !== s.tierBadges) s.tierBadges = nextTiers;
    }
  }
  function dirtyBadges(s) {
    const B = BB();
    if (!B || !B.expectedBadges || !B.sameBadges || !s || !s.badges) return false;
    return !B.sameBadges(s.badges, B.expectedBadges(s.savedBadges, bundleMap(s), s.pendingRename));
  }
  function dirtyTiers(s) {
    const B = BB();
    if (!B || !B.expectedTiers || !B.sameTiers || !s || !s.tierBadges) return false;
    return !B.sameTiers(s.tierBadges, B.expectedTiers(s.savedTierBadges, bundleMap(s), s.pendingRename));
  }
  function dirty(s) { return dirtyBadges(s) || dirtyTiers(s); }
  function saveBody(s) { return dirtyBadges(s) ? copy(s.badges) : undefined; }
  function saveTierBody(s) { return dirtyTiers(s) ? copy(s.tierBadges) : undefined; }
  // stage applies the modal's badge and optional per-tier map to the draft
  // inside its host.edit: values follow a rename; null clears; undefined
  // preserves/moves the existing entry across renames. Both maps and entries
  // are treated immutably; unchanged maps keep identity so undo refs stay intact.
  function stage(s, orig, finalName, badge, tiers) {
    if (!s) return;
    const B = BB();

    const curBadges = s.badges && typeof s.badges === "object" ? s.badges : null;
    const hasOrigBadge = Boolean(orig && curBadges && hasOwn(curBadges, orig));
    const priorBadge = hasOrigBadge ? curBadges[orig] : undefined;
    const nextBadge = badge === undefined
      ? priorBadge
      : (badge && typeof badge === "object" ? { text: badge.text, color: badge.color } : null);
    const finalBadge = finalName && curBadges && hasOwn(curBadges, finalName) ? curBadges[finalName] : undefined;
    const badgeSameEntry = Boolean(
      (!finalBadge && !nextBadge) ||
      (finalBadge && nextBadge && finalBadge.text === nextBadge.text && finalBadge.color === nextBadge.color)
    );
    const badgeUnchanged = Boolean(curBadges) && (!hasOrigBadge || orig === finalName) && badgeSameEntry;
    if (!badgeUnchanged) {
      const nextBadges = shallowCopyExcept(curBadges, orig);
      if (nextBadge) setOwn(nextBadges, finalName, nextBadge);
      else if (finalName && hasOwn(nextBadges, finalName)) delete nextBadges[finalName];
      s.badges = nextBadges;
    } else if (!s.badges) {
      s.badges = {};
    }

    const curTiers = s.tierBadges && typeof s.tierBadges === "object" ? s.tierBadges : null;
    const hasOrigTiers = Boolean(orig && curTiers && hasOwn(curTiers, orig));
    const priorTiers = hasOrigTiers ? curTiers[orig] : undefined;
    let nextTiersEntry = null;
    if (tiers === undefined) {
      nextTiersEntry = priorTiers || null;
    } else if (tiers && typeof tiers === "object" && B && B.readTiers) {
      const readMap = B.readTiers({ [finalName]: tiers });
      const normalized = readMap && hasOwn(readMap, finalName) ? readMap[finalName] : null;
      if (normalized && Object.keys(normalized).length) {
        if (priorTiers && typeof priorTiers === "object") {
          const merged = {};
          let reusedAll = Object.keys(priorTiers).length === Object.keys(normalized).length;
          for (const sz of Object.keys(normalized)) {
            const prevSlot = hasOwn(priorTiers, sz) ? priorTiers[sz] : null;
            const nextSlot = normalized[sz];
            if (prevSlot && prevSlot.mode === nextSlot.mode && (prevSlot.color || "") === (nextSlot.color || "")) {
              merged[sz] = prevSlot;
            } else {
              merged[sz] = nextSlot;
              reusedAll = false;
            }
          }
          nextTiersEntry = reusedAll ? priorTiers : merged;
        } else {
          nextTiersEntry = normalized;
        }
      }
    }
    const finalTiers = finalName && curTiers && hasOwn(curTiers, finalName) ? curTiers[finalName] : undefined;
    const tiersSameEntry = Boolean(
      (!finalTiers && !nextTiersEntry) ||
      (finalTiers && nextTiersEntry && sameSlotMapExact(finalTiers, nextTiersEntry))
    );
    const tiersUnchanged = Boolean(curTiers) && (!hasOrigTiers || orig === finalName) && tiersSameEntry;
    if (!tiersUnchanged) {
      const nextTiers = shallowCopyExcept(curTiers, orig);
      if (nextTiersEntry) setOwn(nextTiers, finalName, nextTiersEntry);
      else if (finalName && hasOwn(nextTiers, finalName)) delete nextTiers[finalName];
      s.tierBadges = nextTiers;
    } else if (!s.tierBadges) {
      s.tierBadges = {};
    }
  }

  // ---- display
  function lookup(S, slug, size, harness) {
    const B = BB(), g = S && S.scopes && S.scopes.global;
    if (!B || !g) return null;
    if (B.resolveTier) return B.resolveTier(g.badges, g.tierBadges, slug, size, harness);
    return B.resolve(g.badges, slug);
  }
  function isHarness(S, slug, size, harness) {
    const B = BB(), g = S && S.scopes && S.scopes.global;
    return Boolean(B && B.isHarness && g && B.isHarness(g.tierBadges, slug, size, harness));
  }
  function paint(span, slug, harness, badge, size) {
    const B = BB();
    if (!B || !span) return span;
    const h = String(harness || "");
    const opts = badge ? { slug: slug, text: badge.text, color: badge.color, harness: h, title: tr("js.hb.bundle.title", slug, h) } : null;
    if (opts && size) opts.tier = size;
    if (opts && B.apply(span, opts)) {
      span.setAttribute("aria-label", span.getAttribute("title") || h);
    } else {
      B.clear(span);
      span.setAttribute("title", h);
      span.setAttribute("aria-label", h);
    }
    return span;
  }
  // decorate paints the Global badge stored for (slug, size, harness) on a
  // canonical span.hb; a Project bundle sharing a Global slug inherits it.
  function decorate(span, S, slug, harness, size) {
    return paint(span, slug, harness, lookup(S, slug, size, harness), size);
  }

  // ---- reference carriers
  // A native <option> cannot hold a span, so a bundle reference <select> (an
  // inspector pointer row, a bare size row) and a bundle terminal carry one
  // span.hb beside them. It shows the Global badge resolved for (slug, size)
  // from the draft, or the canonical harness emblem for explicit harness mode,
  // and hides for any other target or a bundle without a resolved badge.
  function refHarness(b, size) {
    if (!b) return "";
    if (!b.slots) return b.harness || "";
    if (size) return b.slots[size] ? (b.slots[size].harness || "") : "";
    return Object.keys(b.slots).map(function (k) { return b.slots[k] && b.slots[k].harness; })
      .filter(function (h, i, all) { return h && all.indexOf(h) === i; }).join(" / ");
  }
  function refCarrier() {
    const span = el("span", "hb tr-ref-badge");
    span.hidden = true;
    return span;
  }
  function syncRef(span, S, slug, size, bundle) {
    if (!span) return span;
    const view = S && S.view;
    const b = slug
      ? (bundle && typeof bundle === "object"
        ? bundle
        : ((view && view.bundles) || []).find(function (x) { return x && x.name === slug; }) || null)
      : null;
    const effectiveSize = size && b && b.slots && hasOwn(b.slots, size) && b.slots[size] ? size : "";
    const h = slug ? refHarness(b, effectiveSize) : "";
    const concrete = h && h.indexOf(" ") < 0 ? h : "";
    const badge = slug ? lookup(S, slug, effectiveSize, concrete) : null;
    const showHarness = Boolean(slug && !badge && concrete && isHarness(S, slug, effectiveSize, concrete));
    const show = Boolean(badge || showHarness);
    if (show && concrete) span.dataset.h = concrete;
    else span.removeAttribute("data-h");
    paint(span, slug, show ? h : "", badge, effectiveSize);
    span.hidden = !show;
    return span;
  }

  // ---- bundle modal editor
  function visible(host, state) {
    return Boolean(BB() && host.editable && host.S.scope === "global" && !state.legacy && !state.readOnly);
  }
  function suggest(name) {
    const B = BB(), parts = String(name || "").split("-").filter(Boolean);
    let text = parts.length >= 2 ? (parts[0][0] + parts[1][0]).toUpperCase() : String(parts[0] || "").slice(0, 2);
    if (parts.length < 2) text = text.charAt(0).toUpperCase() + text.slice(1);
    return B && B.validText(text) ? text : "";
  }
  function sizesList() {
    const B = BB();
    return (window.WsTierModel && window.WsTierModel.SIZES) || (B && B.TIER_SIZES) || ["small", "medium", "large", "xlarge"];
  }
  function tierShort(size) {
    return window.WsTierModel && window.WsTierModel.sh ? window.WsTierModel.sh(size) : String(size || "");
  }
  function defaultTierEntry() {
    const B = BB();
    return { mode: "inherit", color: B ? B.PRESETS[0].color : "#000000" };
  }
  function ensureTierEntry(state, size) {
    state.tierBadges = state.tierBadges || {};
    if (!hasOwn(state.tierBadges, size) || !state.tierBadges[size]) {
      state.tierBadges[size] = defaultTierEntry();
    }
    return state.tierBadges[size];
  }
  function seedModal(host, state) {
    const B = BB();
    state.badgeSeeded = true;
    state.badgeEditor = visible(host, state);
    const fallback = B ? B.PRESETS[0].color : "#000000";
    const found = !state.isNew ? lookup(host.S, state.originalName) : null;
    state.badge = found
      ? { on: true, text: found.text, color: found.color, hex: found.color }
      : { on: false, text: "", color: fallback, hex: fallback };
    state.tierBadges = {};
    const g = host && host.S && host.S.scopes && host.S.scopes.global;
    const storedTiers = !state.isNew && g && g.tierBadges && hasOwn(g.tierBadges, state.originalName)
      ? g.tierBadges[state.originalName]
      : null;
    sizesList().forEach(function (size) {
      const src = storedTiers && hasOwn(storedTiers, size) ? storedTiers[size] : null;
      const def = defaultTierEntry();
      if (src && src.mode === "harness") {
        state.tierBadges[size] = { mode: "harness", color: def.color };
      } else if (src && src.mode === "custom" && B && B.validColor(src.color)) {
        state.tierBadges[size] = { mode: "custom", color: src.color };
      } else {
        state.tierBadges[size] = def;
      }
    });
  }
  function errors(state) {
    const B = BB(), b = state && state.badge;
    if (!B || !state.badgeEditor || !b || !b.on) return { text: "", hex: "" };
    return {
      text: B.validText(b.text) ? "" : tr("js.settings.tier_routing.badge.text_invalid"),
      hex: B.validColor(b.hex) ? "" : tr("js.settings.tier_routing.badge.hex_invalid")
    };
  }
  function bundleBadgeOk(state) {
    const e = errors(state);
    return !e.text && !e.hex;
  }
  function tierErrors(state) {
    const out = {}, B = BB();
    if (!B || !state || !state.badgeEditor || state.mode !== "multi" || !state.slots || !state.tierBadges) return out;
    sizesList().forEach(function (size) {
      if (!state.slots[size]) return;
      const entry = hasOwn(state.tierBadges, size) ? state.tierBadges[size] : null;
      if (!entry || entry.mode !== "custom") return;
      if (!B.validColor(entry.color)) out[size] = tr("js.settings.tier_routing.badge.hex_invalid");
    });
    return out;
  }
  function editorOk(state) {
    return bundleBadgeOk(state) && Object.keys(tierErrors(state)).length === 0;
  }
  function firstError(state) {
    const e = errors(state);
    if (e.text || e.hex) return e.text || e.hex;
    const te = tierErrors(state);
    for (const size of Object.keys(te)) {
      if (te[size]) return te[size];
    }
    return "";
  }
  // take reads the modal's badge before Apply closes it: undefined when the
  // editor is not shown, null for no badge, else the badge to store.
  function take(state) {
    if (!state || !state.badgeEditor || !state.badge) return undefined;
    return state.badge.on ? { text: state.badge.text, color: state.badge.color } : null;
  }
  // takeTiers reads only active configured multi-tier overrides before Apply:
  // undefined when hidden, null when single or all slots inherit, else map.
  function takeTiers(state) {
    const B = BB();
    if (!state || !state.badgeEditor) return undefined;
    if (state.mode !== "multi" || !state.slots) return null;
    const out = {};
    let count = 0;
    sizesList().forEach(function (size) {
      if (!state.slots[size]) return;
      const entry = state.tierBadges && hasOwn(state.tierBadges, size) ? state.tierBadges[size] : null;
      if (!entry) return;
      if (entry.mode === "harness") {
        out[size] = { mode: "harness" };
        count++;
      } else if (entry.mode === "custom" && B && B.validColor(entry.color)) {
        out[size] = { mode: "custom", color: entry.color };
        count++;
      }
    });
    return count ? out : null;
  }
  function clearTierSlot(state, size) {
    if (state && state.tierBadges) delete state.tierBadges[size];
  }
  function clearAllTierSlots(state) {
    if (state) state.tierBadges = {};
  }
  function stateHarness(state) {
    if (state.mode !== "multi") return (state.single && state.single.harness) || "";
    const sizes = (window.WsTierModel && window.WsTierModel.SIZES) || [];
    for (const size of sizes) {
      if (state.slots && state.slots[size] && state.slots[size].harness) return state.slots[size].harness;
    }
    return "";
  }
  function modalBadge(host, state) {
    if (state.badgeEditor && state.badge) return state.badge.on && bundleBadgeOk(state) ? state.badge : null;
    return state.isNew ? null : lookup(host.S, state.originalName);
  }
  function resolveModalSlotBadge(host, state, size, harness) {
    const B = BB();
    const base = modalBadge(host, state);
    if (!B || !B.resolveTier) return base;
    const entry = state.tierBadges && hasOwn(state.tierBadges, size) ? state.tierBadges[size] : null;
    if (!entry || entry.mode === "inherit") return base;
    const key = "preview";
    const badgesMap = base ? { [key]: { text: base.text, color: base.color } } : {};
    const tiersMap = {};
    if (entry.mode === "harness") {
      tiersMap[key] = { [size]: { mode: "harness" } };
    } else if (entry.mode === "custom" && B.validColor(entry.color)) {
      tiersMap[key] = { [size]: { mode: "custom", color: entry.color } };
    }
    return B.resolveTier(badgesMap, tiersMap, key, size, harness);
  }
  // decorateModal paints the modal's own previews from the live editor state.
  function decorateModal(span, host, state, harness) {
    if (!state) return span;
    return paint(span, String(state.draftName || state.originalName || "").trim(), harness, modalBadge(host, state));
  }

  function el(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function mount(bodyEl, host, state, onChange) {
    if (!state) return;
    if (!state.badgeSeeded) seedModal(host, state);
    if (!state.badgeEditor) return;
    const B = BB(), b = state.badge;
    const box = el("div", "bm-badge");
    box.setAttribute("role", "group");
    box.setAttribute("aria-label", tr("js.settings.tier_routing.badge.label"));
    const preview = el("span", "hb bm-badge-preview");
    const text = el("input", "inp mono bm-badge-text");
    text.type = "text";
    text.maxLength = 2;
    text.setAttribute("maxlength", "2");
    text.setAttribute("autocomplete", "off");
    text.setAttribute("spellcheck", "false");
    text.setAttribute("aria-label", tr("js.settings.tier_routing.badge.text"));
    text.placeholder = suggest(state.draftName || state.originalName) || "AB";
    text.value = b.on ? b.text : "";
    const swatches = el("div", "bm-badge-swatches");
    swatches.setAttribute("role", "group");
    swatches.setAttribute("aria-label", tr("js.settings.tier_routing.badge.presets"));
    B.PRESETS.forEach(function (p) {
      const sw = el("button", "bm-badge-swatch");
      sw.type = "button";
      sw.dataset.color = p.color;
      sw.style.setProperty("--sw", p.color);
      const name = PRESET_KEYS[p.id] ? tr(PRESET_KEYS[p.id]) : p.id;
      sw.title = name + " " + p.color;
      sw.setAttribute("aria-label", name);
      sw.addEventListener("click", function () { setColor(p.color); });
      swatches.append(sw);
    });
    const picker = el("input", "bm-badge-picker");
    picker.type = "color";
    picker.setAttribute("aria-label", tr("js.settings.tier_routing.badge.color"));
    picker.value = String(b.color).toLowerCase();
    const hex = el("input", "inp mono bm-badge-hex");
    hex.type = "text";
    hex.maxLength = 7;
    hex.setAttribute("maxlength", "7");
    hex.setAttribute("autocomplete", "off");
    hex.setAttribute("spellcheck", "false");
    hex.setAttribute("aria-label", tr("js.settings.tier_routing.badge.hex"));
    hex.placeholder = "#RRGGBB";
    hex.value = b.on ? b.hex : "";
    const reset = el("button", "btn sm ghost bm-badge-reset", tr("js.settings.tier_routing.badge.reset"));
    reset.type = "button";
    reset.title = tr("js.settings.tier_routing.badge.reset_hint");
    const err = el("p", "ierr bm-badge-err");
    err.setAttribute("role", "alert");
    err.hidden = true;

    function turnOn() {
      if (b.on) return;
      b.on = true;
      if (!b.text) b.text = suggest(state.draftName || state.originalName);
      text.value = b.text;
    }
    function setColor(color) {
      turnOn();
      b.color = color;
      b.hex = color;
      hex.value = color;
      picker.value = color.toLowerCase();
      onChange();
    }
    text.addEventListener("input", function () {
      b.on = true;
      b.text = String(text.value || "");
      onChange();
    });
    picker.addEventListener("input", function () { setColor(String(picker.value || "")); });
    hex.addEventListener("input", function () {
      turnOn();
      let raw = String(hex.value || "").trim();
      if (/^[0-9a-fA-F]{6}$/.test(raw)) raw = "#" + raw;
      b.hex = raw;
      // Stored colors are lowercase, as the presets and the native picker emit.
      if (B.validColor(raw)) {
        b.color = raw.toLowerCase();
        picker.value = b.color;
      }
      onChange();
    });
    reset.addEventListener("click", function () {
      b.on = false;
      b.text = "";
      b.hex = b.color;
      text.value = "";
      hex.value = "";
      onChange();
    });

    const lbl = el("span", "bm-badge-lbl", tr("js.settings.tier_routing.badge.label"));
    const row = el("div", "bm-badge-row");
    row.append(lbl, preview, text, swatches, picker, hex, reset);
    box.append(row, err);
    bodyEl.append(box);
    sync(bodyEl, host, state);
  }

  function syncSlot(rowEl, host, state, size) {
    const editor = rowEl && state && state.badgeEditor && rowEl.querySelector(".bm-tier-badge-editor");
    if (!editor) return;
    const B = BB(), entry = ensureTierEntry(state, size), isCustom = entry.mode === "custom";
    const preview = editor.querySelector(".bm-tier-badge-preview");
    const modeSel = editor.querySelector(".bm-tier-badge-mode");
    const color = editor.querySelector(".bm-tier-badge-color");
    const err = editor.querySelector(".bm-tier-badge-err");

    const slug = String(state.draftName || state.originalName || "").trim();
    const harness = (state.slots && state.slots[size] && state.slots[size].harness) || "";
    if (preview) {
      preview.setAttribute("data-h", harness);
      paint(preview, slug, harness, resolveModalSlotBadge(host, state, size, harness), size);
    }
    if (modeSel) {
      if (modeSel.value !== entry.mode) modeSel.value = entry.mode;
      modeSel.disabled = Boolean(state.readOnly);
    }
    if (color) {
      color.hidden = !isCustom;
      color.disabled = Boolean(state.readOnly);
      if (B && B.validColor(entry.color)) {
        const lower = String(entry.color).toLowerCase();
        if (color.value !== lower) color.value = lower;
      }
    }
    const msg = isCustom ? (tierErrors(state)[size] || "") : "";
    if (color) color.classList.toggle("is-invalid", isCustom && Boolean(msg));
    if (err) {
      err.textContent = msg;
      err.hidden = !msg;
    }
    if (msg) rowEl.classList.add("is-invalid-row");
  }

  function mountSlot(rowEl, host, state, size, onChange) {
    if (!rowEl || !state) return;
    if (!state.badgeSeeded) seedModal(host, state);
    if (!state.badgeEditor || state.mode !== "multi" || !state.slots || !state.slots[size]) return;
    const B = BB(), entry = ensureTierEntry(state, size), sh = tierShort(size);
    const box = el("div", "bm-tier-badge-editor");
    box.setAttribute("role", "group");
    box.setAttribute("aria-label", tr("js.settings.tier_routing.badge.mode.label") + " " + sh);

    const lbl = el("span", "bm-tier-badge-lbl", tr("js.settings.tier_routing.badge.mode.label"));
    const preview = el("span", "hb sm bm-tier-badge-preview");

    const modeSel = el("select", "sel bm-tier-badge-mode");
    modeSel.setAttribute("aria-label", tr("js.settings.tier_routing.badge.mode.label") + " " + sh);
    [
      { value: "inherit", label: tr("js.settings.tier_routing.badge.mode.inherit") },
      { value: "harness", label: tr("js.settings.tier_routing.badge.mode.harness") },
      { value: "custom", label: tr("js.settings.tier_routing.badge.mode.custom") }
    ].forEach(function (opt) {
      const o = el("option", "", opt.label);
      o.value = opt.value;
      modeSel.append(o);
    });
    modeSel.value = entry.mode;

    const color = el("input", "bm-tier-badge-color");
    color.type = "color";
    color.setAttribute("aria-label", tr("js.settings.tier_routing.badge.color") + " " + sh);
    color.value = (B && B.validColor(entry.color) ? String(entry.color) : (B ? B.PRESETS[0].color : "#000000")).toLowerCase();

    const err = el("span", "bm-row-err bm-tier-badge-err");
    err.setAttribute("role", "alert");
    err.hidden = true;

    modeSel.addEventListener("change", function () {
      const next = modeSel.value;
      entry.mode = next === "harness" || next === "custom" ? next : "inherit";
      if (entry.mode === "custom" && B && !B.validColor(entry.color)) {
        entry.color = B.PRESETS[0].color;
        color.value = entry.color;
      }
      onChange();
    });
    function onColorChange() {
      entry.mode = "custom";
      modeSel.value = "custom";
      entry.color = String(color.value || "").trim().toLowerCase();
      onChange();
    }
    color.addEventListener("input", onColorChange);
    color.addEventListener("change", onColorChange);

    box.append(lbl, preview, modeSel, color, err);
    rowEl.append(box);
    syncSlot(rowEl, host, state, size);
  }

  // sync refreshes the editor's preview, validation and swatch state after any
  // modal change (badge input, rename, harness change).
  function sync(bodyEl, host, state) {
    const box = bodyEl && state && state.badgeEditor && bodyEl.querySelector(".bm-badge");
    if (!box) return;
    const b = state.badge, e = errors(state), h = stateHarness(state);
    const preview = box.querySelector(".bm-badge-preview");
    preview.setAttribute("data-h", h);
    decorateModal(preview, host, state, h);
    const text = box.querySelector(".bm-badge-text"), hex = box.querySelector(".bm-badge-hex");
    text.classList.toggle("is-invalid", Boolean(e.text));
    hex.classList.toggle("is-invalid", Boolean(e.hex));
    const msg = e.text || e.hex;
    const err = box.querySelector(".bm-badge-err");
    err.textContent = msg;
    err.hidden = !msg;
    box.querySelector(".bm-badge-reset").disabled = !b.on;
    box.querySelectorAll(".bm-badge-swatch").forEach(function (sw) {
      sw.setAttribute("aria-pressed", b.on && String(sw.dataset.color).toLowerCase() === String(b.color).toLowerCase() ? "true" : "false");
    });
    if (state.mode === "multi" && state.slots) {
      sizesList().forEach(function (size) {
        if (!state.slots[size]) return;
        const row = bodyEl.querySelector('[data-editor-row="' + size + '"]');
        if (row) syncSlot(row, host, state, size);
      });
    }
  }

  window.WsTierBadges = {
    seed: seed, reconcile: reconcile, dirty: dirty, saveBody: saveBody, saveTierBody: saveTierBody, stage: stage,
    lookup: lookup, isHarness: isHarness, decorate: decorate, decorateModal: decorateModal, refCarrier: refCarrier, syncRef: syncRef,
    mount: mount, mountSlot: mountSlot, sync: sync, editorOk: editorOk, firstError: firstError,
    take: take, takeTiers: takeTiers, clearTierSlot: clearTierSlot, clearAllTierSlots: clearAllTierSlots, suggest: suggest
  };
})();
