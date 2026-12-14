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
  function pruneTierSlots(bundles, slug, rawSlots) {
    const b = hasOwn(bundles, slug) ? bundles[slug] : null;
    if (!b || !b.slots || typeof b.slots !== "object") return null;
    const kept = {};
    for (const size of Object.keys(rawSlots || {})) {
      if (hasOwn(b.slots, size) && b.slots[size]) kept[size] = rawSlots[size];
    }
    return Object.keys(kept).length ? kept : null;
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
  function reconcile(s) {
    if (!s) return;
    const bundles = bundleMap(s);
    if (s.badges) {
      for (const slug of Object.keys(s.badges)) {
        if (!hasOwn(bundles, slug)) delete s.badges[slug];
      }
    }
    if (s.tierBadges) {
      for (const slug of Object.keys(s.tierBadges)) {
        const kept = pruneTierSlots(bundles, slug, s.tierBadges[slug]);
        if (kept) s.tierBadges[slug] = kept;
        else delete s.tierBadges[slug];
      }
    }
  }
  // expected is what the daemon keeps when a save omits badges.
  function expected(s) {
    const out = {}, saved = s.savedBadges || {}, bundles = bundleMap(s), pr = s.pendingRename;
    for (const slug of Object.keys(saved)) {
      if (pr && slug === pr.from) continue;
      if (hasOwn(bundles, slug)) out[slug] = saved[slug];
    }
    if (pr && hasOwn(saved, pr.from) && hasOwn(bundles, pr.to)) out[pr.to] = saved[pr.from];
    return out;
  }
  // expectedTiers is what the daemon keeps when a save omits tier_badges.
  function expectedTiers(s) {
    const out = {}, saved = s.savedTierBadges || {}, bundles = bundleMap(s), pr = s.pendingRename;
    for (const slug of Object.keys(saved)) {
      if (pr && slug === pr.from) continue;
      const kept = pruneTierSlots(bundles, slug, saved[slug]);
      if (kept) out[slug] = kept;
    }
    if (pr && hasOwn(saved, pr.from)) {
      const kept = pruneTierSlots(bundles, pr.to, saved[pr.from]);
      if (kept) out[pr.to] = kept;
    }
    return out;
  }
  function same(a, b) {
    const ka = Object.keys(a || {}).sort(), kb = Object.keys(b || {}).sort();
    if (ka.join("\n") !== kb.join("\n")) return false;
    return ka.every(function (k) { return a[k].text === b[k].text && a[k].color === b[k].color; });
  }
  function sameTiers(a, b) {
    const ka = Object.keys(a || {}).sort(), kb = Object.keys(b || {}).sort();
    if (ka.join("\n") !== kb.join("\n")) return false;
    return ka.every(function (slug) {
      const sa = a[slug] || {}, sb = b[slug] || {};
      const sza = Object.keys(sa).sort(), szb = Object.keys(sb).sort();
      if (sza.join("\n") !== szb.join("\n")) return false;
      return sza.every(function (sz) {
        const xa = sa[sz], xb = sb[sz];
        return xa.mode === xb.mode && (xa.text || "") === (xb.text || "") && (xa.color || "") === (xb.color || "");
      });
    });
  }
  function dirtyBadges(s) { return Boolean(s && s.badges) && !same(s.badges, expected(s)); }
  function dirtyTiers(s) { return Boolean(s && s.tierBadges) && !sameTiers(s.tierBadges, expectedTiers(s)); }
  function dirty(s) { return dirtyBadges(s) || dirtyTiers(s); }
  function saveBody(s) { return dirtyBadges(s) ? copy(s.badges) : undefined; }
  function saveTierBody(s) { return dirtyTiers(s) ? copy(s.tierBadges) : undefined; }
  // stage applies the modal's badge and optional per-tier map to the draft
  // inside its host.edit: values follow a rename; null clears; undefined
  // preserves/moves the existing entry across renames.
  function stage(s, orig, finalName, badge, tiers) {
    if (!s) return;
    const B = BB();
    s.badges = s.badges || {};
    const prior = orig && hasOwn(s.badges, orig) ? s.badges[orig] : undefined;
    if (orig) delete s.badges[orig];
    const next = badge === undefined ? prior : badge;
    if (next) s.badges[finalName] = { text: next.text, color: next.color };
    else delete s.badges[finalName];

    s.tierBadges = s.tierBadges || {};
    const priorTiers = orig && hasOwn(s.tierBadges, orig) ? s.tierBadges[orig] : undefined;
    if (orig) delete s.tierBadges[orig];
    if (tiers === undefined) {
      if (priorTiers) s.tierBadges[finalName] = copy(priorTiers);
      else delete s.tierBadges[finalName];
    } else if (tiers && typeof tiers === "object") {
      const readMap = B && B.readTiers ? B.readTiers({ [finalName]: tiers }) : null;
      const normalized = readMap && hasOwn(readMap, finalName) ? readMap[finalName] : null;
      if (normalized && Object.keys(normalized).length) s.tierBadges[finalName] = normalized;
      else delete s.tierBadges[finalName];
    } else {
      delete s.tierBadges[finalName];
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
  function refHarness(view, slug, size) {
    const b = view && (view.bundles || []).find(function (x) { return x.name === slug; });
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
  function syncRef(span, S, slug, size) {
    if (!span) return span;
    const h = slug ? refHarness(S && S.view, slug, size) : "";
    const concrete = h && h.indexOf(" ") < 0 ? h : "";
    const badge = slug ? lookup(S, slug, size, concrete) : null;
    const showHarness = Boolean(slug && !badge && concrete && isHarness(S, slug, size, concrete));
    const show = Boolean(badge || showHarness);
    if (show && concrete) span.dataset.h = concrete;
    else span.removeAttribute("data-h");
    paint(span, slug, show ? h : "", badge, size);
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
    return { mode: "inherit", text: "", color: B ? B.PRESETS[0].color : "#000000" };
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
        state.tierBadges[size] = { mode: "harness", text: "", color: def.color };
      } else if (src && src.mode === "custom" && B && B.valid(src)) {
        state.tierBadges[size] = { mode: "custom", text: src.text, color: String(src.color).toLowerCase() };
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
      const textErr = B.validText(entry.text) ? "" : tr("js.settings.tier_routing.badge.text_invalid");
      const colorErr = B.validColor(entry.color) ? "" : tr("js.settings.tier_routing.badge.hex_invalid");
      if (textErr || colorErr) out[size] = { text: textErr, color: colorErr };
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
      if (te[size].text || te[size].color) return te[size].text || te[size].color;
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
      } else if (entry.mode === "custom" && B && B.valid(entry)) {
        out[size] = { mode: "custom", text: entry.text, color: String(entry.color).toLowerCase() };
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
    } else if (entry.mode === "custom" && B.valid(entry)) {
      tiersMap[key] = { [size]: { mode: "custom", text: entry.text, color: String(entry.color).toLowerCase() } };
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
    const text = editor.querySelector(".bm-tier-badge-text");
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
    if (text) {
      text.hidden = !isCustom;
      text.disabled = Boolean(state.readOnly);
      text.placeholder = suggest(state.draftName || state.originalName) || "AB";
      if (text.value !== entry.text) text.value = entry.text;
    }
    if (color) {
      color.hidden = !isCustom;
      color.disabled = Boolean(state.readOnly);
      if (B && B.validColor(entry.color)) {
        const lower = String(entry.color).toLowerCase();
        if (color.value !== lower) color.value = lower;
      }
    }
    const te = tierErrors(state)[size] || { text: "", color: "" };
    if (text) text.classList.toggle("is-invalid", isCustom && Boolean(te.text));
    if (color) color.classList.toggle("is-invalid", isCustom && Boolean(te.color));
    const msg = isCustom ? (te.text || te.color) : "";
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

    const text = el("input", "inp mono bm-tier-badge-text");
    text.type = "text";
    text.maxLength = 2;
    text.setAttribute("maxlength", "2");
    text.setAttribute("autocomplete", "off");
    text.setAttribute("spellcheck", "false");
    text.setAttribute("aria-label", tr("js.settings.tier_routing.badge.text") + " " + sh);
    text.placeholder = suggest(state.draftName || state.originalName) || "AB";
    text.value = entry.text || "";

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
    function onTextChange() {
      entry.mode = "custom";
      modeSel.value = "custom";
      entry.text = String(text.value || "");
      onChange();
    }
    text.addEventListener("input", onTextChange);
    text.addEventListener("change", onTextChange);
    function onColorChange() {
      entry.mode = "custom";
      modeSel.value = "custom";
      entry.color = String(color.value || "").trim().toLowerCase();
      onChange();
    }
    color.addEventListener("input", onColorChange);
    color.addEventListener("change", onColorChange);

    box.append(lbl, preview, modeSel, text, color, err);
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
