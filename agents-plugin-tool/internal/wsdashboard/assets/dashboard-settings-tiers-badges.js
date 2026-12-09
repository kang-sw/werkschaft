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
  function bundleNames(s) {
    return s && s.cur && s.cur.bundles && typeof s.cur.bundles === "object" ? Object.keys(s.cur.bundles) : [];
  }
  // seed runs after s.cur restarts from the stored value. A stored badge whose
  // bundle is gone is not drafted, so it never reads as an unsaved change.
  function seed(s, json) {
    const B = BB();
    s.badges = B ? B.read(json && json.badges) : {};
    reconcile(s);
    s.savedBadges = copy(s.badges);
  }
  // reconcile drops badges whose bundle left the draft: a delete, a reset, or
  // an undo-free path that removed the bundle. The daemon prunes the same way.
  function reconcile(s) {
    if (!s || !s.badges) return;
    const names = bundleNames(s);
    for (const slug of Object.keys(s.badges)) {
      if (names.indexOf(slug) < 0) delete s.badges[slug];
    }
  }
  // expected is what the daemon keeps when a save omits badges.
  function expected(s) {
    const out = {}, saved = s.savedBadges || {}, names = bundleNames(s), pr = s.pendingRename;
    for (const slug of Object.keys(saved)) {
      if (pr && slug === pr.from) continue;
      if (names.indexOf(slug) >= 0) out[slug] = saved[slug];
    }
    if (pr && saved[pr.from] && names.indexOf(pr.to) >= 0) out[pr.to] = saved[pr.from];
    return out;
  }
  function same(a, b) {
    const ka = Object.keys(a || {}).sort(), kb = Object.keys(b || {}).sort();
    if (ka.join("\n") !== kb.join("\n")) return false;
    return ka.every(function (k) { return a[k].text === b[k].text && a[k].color === b[k].color; });
  }
  function dirty(s) { return Boolean(s && s.badges) && !same(s.badges, expected(s)); }
  function saveBody(s) { return dirty(s) ? copy(s.badges) : undefined; }
  // stage applies the modal's badge to the draft inside its host.edit: the
  // badge follows a rename; badge null removes it; undefined (no editor) only
  // moves an existing badge with the rename.
  function stage(s, orig, finalName, badge) {
    if (!s) return;
    s.badges = s.badges || {};
    const prior = orig ? s.badges[orig] : undefined;
    if (orig) delete s.badges[orig];
    const next = badge === undefined ? prior : badge;
    if (next) s.badges[finalName] = { text: next.text, color: next.color };
    else delete s.badges[finalName];
  }

  // ---- display
  function lookup(S, slug) {
    const B = BB(), g = S && S.scopes && S.scopes.global;
    return B && g ? B.resolve(g.badges, slug) : null;
  }
  function paint(span, slug, harness, badge) {
    const B = BB();
    if (!B || !span) return span;
    const h = String(harness || "");
    if (badge && B.apply(span, { slug: slug, text: badge.text, color: badge.color, harness: h, title: tr("js.hb.bundle.title", slug, h) })) {
      span.setAttribute("aria-label", span.getAttribute("title") || h);
    } else {
      B.clear(span);
      span.setAttribute("title", h);
      span.setAttribute("aria-label", h);
    }
    return span;
  }
  // decorate paints the Global badge stored for slug on a canonical span.hb;
  // a Project bundle sharing a Global slug shows that badge (flat lookup).
  function decorate(span, S, slug, harness) { return paint(span, slug, harness, lookup(S, slug)); }

  // ---- reference carriers
  // A native <option> cannot hold a span, so a bundle reference <select> (an
  // inspector pointer row, a bare size row) and a bundle terminal carry one
  // span.hb beside them. It shows the Global badge resolved by flat slug (also
  // in Project scope) from the draft, so staged badge edits show at once, and
  // hides for any other target or a bundle without a custom badge.
  function refHarness(view, slug, size) {
    const b = view && (view.bundles || []).find(function (x) { return x.name === slug; });
    if (!b) return "";
    if (!b.slots) return b.harness || "";
    if (size && b.slots[size]) return b.slots[size].harness || "";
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
    const badge = slug ? lookup(S, slug) : null;
    const h = badge ? refHarness(S && S.view, slug, size) : "";
    if (h && h.indexOf(" ") < 0) span.dataset.h = h;
    else span.removeAttribute("data-h");
    paint(span, slug, h, badge);
    span.hidden = !badge;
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
  function seedModal(host, state) {
    const B = BB();
    state.badgeSeeded = true;
    state.badgeEditor = visible(host, state);
    const fallback = B ? B.PRESETS[0].color : "#000000";
    const found = !state.isNew ? lookup(host.S, state.originalName) : null;
    state.badge = found
      ? { on: true, text: found.text, color: found.color, hex: found.color }
      : { on: false, text: "", color: fallback, hex: fallback };
  }
  function errors(state) {
    const B = BB(), b = state && state.badge;
    if (!B || !state.badgeEditor || !b || !b.on) return { text: "", hex: "" };
    return {
      text: B.validText(b.text) ? "" : tr("js.settings.tier_routing.badge.text_invalid"),
      hex: B.validColor(b.hex) ? "" : tr("js.settings.tier_routing.badge.hex_invalid")
    };
  }
  function editorOk(state) {
    const e = errors(state);
    return !e.text && !e.hex;
  }
  // take reads the modal's badge before Apply closes it: undefined when the
  // editor is not shown, null for no badge, else the badge to store.
  function take(state) {
    if (!state || !state.badgeEditor || !state.badge) return undefined;
    return state.badge.on ? { text: state.badge.text, color: state.badge.color } : null;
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
    if (state.badgeEditor && state.badge) return state.badge.on && editorOk(state) ? state.badge : null;
    return state.isNew ? null : lookup(host.S, state.originalName);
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
  }

  window.WsTierBadges = {
    seed: seed, reconcile: reconcile, dirty: dirty, saveBody: saveBody, stage: stage,
    lookup: lookup, decorate: decorate, decorateModal: decorateModal, refCarrier: refCarrier, syncRef: syncRef,
    mount: mount, sync: sync, editorOk: editorOk, take: take, suggest: suggest
  };
})();
