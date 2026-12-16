// Pure bundle modal operations; persisted values retain the existing two shapes.
(function () {
  "use strict";

  const M = window.WsTierModel || {};
  const SIZES = M.SIZES || ["small", "medium", "large", "xlarge"];
  const RESERVED_TIERS = M.RESERVED_TIERS || ["small", "light", "haiku", "medium", "core", "sonnet", "large", "deep", "opus", "xlarge"];
  const SLUG = M.SLUG || /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
  const clone = value => value === undefined ? undefined : JSON.parse(JSON.stringify(value));
  const text = value => String(value || "").trim();
  const validSize = size => SIZES.indexOf(size) >= 0;
  function contains(values, name) {
    if (!values) return false;
    if (typeof values === "function") return !!values(name);
    if (typeof values.has === "function") return values.has(name);
    if (typeof values[Symbol.iterator] === "function") return Array.from(values).indexOf(name) >= 0;
    return Object.prototype.hasOwnProperty.call(values, name);
  }
  function isMulti(bundle) { return Boolean(bundle && bundle.slots && typeof bundle.slots === "object"); }
  function cleanSlot(slot) {
    if (!slot) return null;
    const harness = text(slot.harness);
    return { harness: harness, provider: harness === "werk" ? text(slot.provider) : "", model: text(slot.model), effort: text(slot.effort) };
  }
  function emptySlots() { return { small: null, medium: null, large: null, xlarge: null }; }
  function cleanSlots(slots) {
    const out = emptySlots();
    SIZES.forEach(size => { out[size] = cleanSlot(slots && slots[size]); });
    return out;
  }
  function fromPersisted(bundle) {
    if (!bundle) return toMulti(null);
    if (isMulti(bundle)) return { mode: "multi", single: null, slots: cleanSlots(bundle.slots) };
    return { mode: "single", single: cleanSlot(bundle), slots: emptySlots() };
  }
  function persistedSlot(slot) {
    const s = cleanSlot(slot) || cleanSlot({});
    const out = { harness: s.harness, model: s.model };
    if (s.provider) out.provider = s.provider;
    if (s.effort) out.effort = s.effort;
    return out;
  }
  function toPersisted(state) {
    if (state.mode === "single" || (!state.slots && state.single)) return persistedSlot(state.single);
    const slots = {};
    configuredSizes(state.slots).forEach(size => { slots[size] = persistedSlot(state.slots[size]); });
    return { slots: slots };
  }
  function configuredSizes(slots) { return SIZES.filter(size => slots && slots[size]); }
  function defaultKeepTier(slots) {
    const configured = configuredSizes(slots);
    return configured.indexOf("large") >= 0 ? "large" : (configured[0] || "");
  }
  // permute moves the entry at size `from` to size `to` and shifts the entries
  // between them by one; it never swaps. Any size-keyed map works, so slots and
  // tier badges move by the same rule. A size without an entry moves as a gap.
  function permute(map, from, to) {
    const order = SIZES.slice(), out = {};
    if (validSize(from) && validSize(to)) order.splice(SIZES.indexOf(to), 0, order.splice(SIZES.indexOf(from), 1)[0]);
    SIZES.forEach((size, i) => {
      if (map && Object.prototype.hasOwnProperty.call(map, order[i])) out[size] = clone(map[order[i]]);
    });
    return out;
  }
  function insert(slots, from, to) { return cleanSlots(permute(slots, from, to)); }
  function clear(slots, size) {
    const out = cleanSlots(slots);
    if (validSize(size)) out[size] = null;
    return out;
  }
  function nearestConfigured(slots, size) {
    const idx = SIZES.indexOf(size);
    let nearest = "", distance = Infinity;
    if (idx < 0) return nearest;
    configuredSizes(slots).forEach(candidate => {
      const d = Math.abs(SIZES.indexOf(candidate) - idx);
      if (candidate !== size && d < distance) { nearest = candidate; distance = d; }
    });
    return nearest;
  }
  function toMulti(state, fallbackHarness) {
    const slots = emptySlots();
    slots.large = state && state.single && (state.single.harness || state.single.model)
      ? cleanSlot(state.single) : { harness: fallbackHarness || "claude", provider: "", model: "", effort: "" };
    return { mode: "multi", single: null, slots: slots };
  }
  function toSingle(state, keepSize) {
    const slots = state && state.slots;
    const size = slots && slots[keepSize] ? keepSize : defaultKeepTier(slots);
    return { mode: "single", single: cleanSlot(size && slots[size]) || cleanSlot({}), slots: emptySlots() };
  }
  function cloneName(baseName, taken) {
    const pins = window.WsTierPins, typed = text(baseName);
    const base = (pins && pins.unreservedBase ? pins.unreservedBase(typed) : typed) || "bundle";
    let candidate = base + "-copy", n = 2;
    while (contains(taken, candidate)) candidate = base + "-copy-" + n++;
    return candidate;
  }
  function validate(state, ctx) {
    ctx = ctx || {};
    const name = text(state.draftName), pending = ctx.pendingRename, pins = window.WsTierPins;
    let nameErrorCode = "", generalErrorCode = "";
    const slotErrors = {};
    if (!name) nameErrorCode = "empty";
    else if (!SLUG.test(name)) nameErrorCode = "slug";
    else if (Array.from(ctx.reservedTiers || RESERVED_TIERS).some(tier => String(tier).toLowerCase() === name.toLowerCase())) nameErrorCode = "reserved";
    else if (pins && pins.reservedNameError && pins.reservedNameError(name, { isNew: state.isNew, originalName: state.originalName, pendingRename: pending })) nameErrorCode = "reserved_prefix";
    else if (contains(ctx.nodeNames, name)) nameErrorCode = "taken_node";
    else if (pending && name === pending.from && (state.isNew || state.originalName !== pending.to)) nameErrorCode = "pending_rename_from_taken";
    else if (contains(ctx.bundleNames, name) && (state.isNew || name !== state.originalName)) nameErrorCode = "taken_bundle";
    else if (!state.isNew && name !== state.originalName && contains(ctx.savedBundleNames, state.originalName) && pending && pending.to !== state.originalName) nameErrorCode = "pending_rename_conflict";
    function check(slot, key) {
      if (!slot || !text(slot.harness)) slotErrors[key] = "missing_harness";
      else if (!text(slot.model)) slotErrors[key] = "missing_model";
    }
    if (state.mode === "single") check(state.single, "*");
    else {
      const configured = configuredSizes(state.slots);
      if (!configured.length) generalErrorCode = "no_slots";
      configured.forEach(size => check(state.slots[size], size));
    }
    return { ok: !nameErrorCode && !generalErrorCode && Object.keys(slotErrors).length === 0, nameErrorCode: nameErrorCode, generalErrorCode: generalErrorCode, slotErrors: slotErrors };
  }
  function rewriteBundleRefs(routing, from, to) {
    const out = clone(routing);
    if (!routing || !from || !to || from === to) return out;
    function rewrite(pointers) {
      Object.keys(pointers || {}).forEach(sel => {
        const ptr = pointers[sel];
        if (typeof ptr === "string" && (ptr === from || ptr.indexOf(from + ":") === 0)) pointers[sel] = to + ptr.slice(from.length);
      });
    }
    Object.keys(out.nodes || {}).forEach(name => rewrite(out.nodes[name]));
    rewrite(out.bare);
    return out;
  }
  function applyRenameToRouting(routing, from, to) {
    const out = rewriteBundleRefs(routing, from, to);
    if (out && out.bundles && from !== to && Object.prototype.hasOwnProperty.call(out.bundles, from)) {
      out.bundles[to] = out.bundles[from];
      delete out.bundles[from];
    }
    return out;
  }
  function applyRenameState(pendingRename, opts) {
    const original = opts.originalName, final = opts.finalName;
    if (!original || !final || original === final) return pendingRename ? clone(pendingRename) : null;
    if (pendingRename && pendingRename.to === original) return final === pendingRename.from ? null : { from: pendingRename.from, to: final };
    if (contains(opts.savedBundleNames, original)) return { from: original, to: final };
    return pendingRename ? clone(pendingRename) : null;
  }
  function dropRenameOnDelete(pendingRename, deletedName) {
    return pendingRename && pendingRename.to !== deletedName ? clone(pendingRename) : null;
  }
  function invertForSave(routing, pendingRename) {
    if (!routing || !pendingRename || !pendingRename.from || !pendingRename.to) return routing;
    return applyRenameToRouting(routing, pendingRename.to, pendingRename.from);
  }
  window.WsTierBundleOps = {
    SIZES: SIZES, isMulti: isMulti, cleanSlot: cleanSlot, emptySlots: emptySlots,
    fromPersisted: fromPersisted, toPersisted: toPersisted, configuredSizes: configuredSizes,
    defaultKeepTier: defaultKeepTier, permute: permute, insert: insert,
    clear: clear, nearestConfigured: nearestConfigured, toMulti: toMulti, toSingle: toSingle,
    cloneName: cloneName, validate: validate, rewriteBundleRefs: rewriteBundleRefs,
    applyRenameToRouting: applyRenameToRouting, applyRenameState: applyRenameState,
    dropRenameOnDelete: dropRenameOnDelete, invertForSave: invertForSave
  };
})();
