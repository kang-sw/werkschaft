// Tier routing Global / Legacy Project Bundles 7-column matrix.
// Renders canonical harness (.hb.sm[data-h]), mode (.tag.bundle / .tag.mine),
// caller fallback (.tag.caller-pill), and neutral effort (.tag) badges.
(function () {
  "use strict";

  const M = window.WsTierModel;
  const G = window.WsTierGraph;
  const tr = (...args) => window.wsT(...args);
  const el = G.el, btn = G.btn, dispHarness = G.dispHarness;

  function harnessTarget(name) {
    if (M.harnessTarget) return M.harnessTarget(name);
    const s = String(name || "").trim().toLowerCase();
    return s === "pi" ? "werk" : s;
  }
  function disabledText(name) {
    return tr("js.settings.tier_routing.disabled.reference", dispHarness(harnessTarget(name) || name));
  }
  function harnessDisabled(view, name) {
    if (M.harnessDisabled) return Boolean(M.harnessDisabled(view, name));
    const target = harnessTarget(name);
    if (!target) return false;
    const list = view && Array.isArray(view.disabled_harnesses) ? view.disabled_harnesses : [];
    return list.some(function (item) { return harnessTarget(item) === target; });
  }
  function staleDisabledText(view, value) {
    return Array.isArray(view && view.disabled_harnesses) && String(value || "").indexOf("disabled_harness") >= 0;
  }
  function slotDisabledHarness(view, bundle, size) {
    const slot = size && bundle && bundle.slots ? bundle.slots[size] : bundle;
    const h = slot && slot.harness;
    return h && harnessDisabled(view, h) ? h : "";
  }
  function bundleDisabledHarness(view, bundle) {
    if (!bundle) return "";
    if (bundle.slots && typeof bundle.slots === "object") {
      for (const size of M.SIZES) {
        const slot = bundle.slots[size];
        if (slot && slot.harness && harnessDisabled(view, slot.harness)) return slot.harness;
      }
    }
    return bundle.harness && harnessDisabled(view, bundle.harness) ? bundle.harness : "";
  }

  // A Global badge stored for the bundle (flat lookup by name, or per-tier
  // slot override when size is passed) paints the same span; data-h keeps
  // naming the actual harness.
  function harnessBadge(slot, S, bundle, size) {
    if (M.isDynamicRoute && M.isDynamicRoute(slot)) {
      return el("span", "tag caller-pill", G.dynamicRouteText(slot));
    }
    const h = String((slot && slot.harness) || ""), label = dispHarness(h);
    const view = S && S.view;
    const disabled = h && harnessDisabled(view, h);
    const hb = el("span", "hb sm" + (disabled ? " hb-disabled" : ""));
    hb.dataset.h = h;
    if (disabled) {
      hb.dataset.harnessDisabled = "1";
      hb.dataset.tierDisabled = harnessTarget(h) || h;
      hb.title = disabledText(h);
      hb.setAttribute("aria-label", hb.title);
    } else {
      hb.title = label;
      hb.setAttribute("aria-label", label);
    }
    if (S && bundle && window.WsTierBadges) window.WsTierBadges.decorate(hb, S, bundle, h, size);
    return hb;
  }

  function routeIssue(bundle, size, view) {
    const disabled = slotDisabledHarness(view, bundle, size);
    if (disabled) return disabledText(disabled);
    const routes = bundle && bundle.routes;
    const route = size && Array.isArray(routes)
      ? routes.find(function (r) { return r && r.size === size; })
      : (bundle && bundle.route) || (Array.isArray(routes) && routes[0]) || null;
    if (!route) return "";
    if (route.error) return route.error;
    const routeDisabled = M.routeDisabledHarness ? M.routeDisabledHarness(view, route) : "";
    if (routeDisabled) return disabledText(routeDisabled);
    if (route.binding_error && !staleDisabledText(view, route.binding_error)) return route.binding_error;
    if (route.unavailable && !staleDisabledText(view, route.unavailable)) return route.unavailable;
    if (route.available === false) return tr("js.settings.combo.unavailable");
    return "";
  }

  function ensureRefsTip(root) {
    let tip = root.querySelector(".bm-refs-tip");
    if (!tip) {
      tip = el("div", "bm-refs-tip");
      tip.setAttribute("role", "tooltip");
      tip.hidden = true;
      root.append(tip);
    }
    return tip;
  }

  function showRefsTip(root, anchor, bundle, refCount) {
    const tip = ensureRefsTip(root);
    const inbound = bundle.inbound || [];
    tip.replaceChildren();
    if (refCount > 0 || inbound.length > 0) {
      tip.append(el("div", "bm-refs-tip-title", tr("js.settings.tier_routing.matrix.refs_title", bundle.name, refCount)));
      if (inbound.length) {
        const list = el("div", "bm-refs-tip-list");
        inbound.forEach(function (ref) {
          list.append(el("span", "bm-ref-chip", M.refsText([ref])));
        });
        tip.append(list);
      }
    } else {
      tip.append(el("div", "bm-refs-tip-empty", tr("js.settings.tier_routing.matrix.refs_none")));
    }
    tip.hidden = false;
    const rect = anchor.getBoundingClientRect ? anchor.getBoundingClientRect() : { left: 0, top: 0, width: 0, height: 0, bottom: 0 };
    const tipRect = tip.getBoundingClientRect ? tip.getBoundingClientRect() : { width: 0, height: 0 };
    const vw = window.innerWidth || 1024;
    const w = tipRect.width || tip.offsetWidth || 0;
    const h = tipRect.height || tip.offsetHeight || 0;
    const left = Math.max(12, Math.min(rect.left + rect.width / 2 - w / 2, vw - w - 12));
    const top = rect.top - h - 8 >= 12 ? rect.top - h - 8 : rect.bottom + 8;
    tip.style.left = Math.round(left) + "px";
    tip.style.top = Math.round(top) + "px";
  }

  function hideRefsTip(root) {
    const tip = root && root.querySelector(".bm-refs-tip");
    if (tip) tip.hidden = true;
  }

  // Built-in Harnesses: one row per fixed-identity harness showing its four
  // agents.tier slots at a glance. Clicking a row (or its Edit button) opens
  // the unified bundle modal in locked Harness Mode. Data comes from the
  // host's live agents.tier snapshot; empty slots read as unset.
  function renderHarnesses(host) {
    const S = host.S;
    const snap = typeof host.harnessTierSnapshot === "function" ? host.harnessTierSnapshot() : null;
    const card = el("section", "bm-card bm-harness-card");
    card.setAttribute("data-builtin-harnesses", "1");
    const head = el("div", "bm-hd");
    const titleWrap = el("div", "bm-hd-title");
    titleWrap.append(
      el("b", "", G.text ? G.text("js.settings.tier_routing.harness.matrix_title", "Built-in Harnesses") : "Built-in Harnesses"),
      el("span", "bm-count", String((M.BUILTIN_HARNESSES || []).length)),
      el("span", "tag", G.text ? G.text("js.settings.tier_routing.harness.mode_badge", "Harness mode") : "Harness mode")
    );
    head.append(titleWrap, el("span", "hint", G.text ? G.text("js.settings.tier_routing.harness.matrix_hint", "Click a row to edit (fixed S/M/L/XL, identity locked)") : ""));
    card.append(head);
    const scroll = el("div", "bm-scroll"), table = el("table", "bm-tbl bm-harness-tbl");
    const thead = el("thead"), header = el("tr"), tbody = el("tbody");
    [tr("js.settings.tier_routing.harness")].concat(M.SIZES.map(M.sh), [tr("js.settings.tier_routing.matrix.action")]).forEach(function (label) {
      const th = el("th", "", label);
      th.scope = "col";
      header.append(th);
    });
    thead.append(header);
    table.append(thead, tbody);
    (M.BUILTIN_HARNESSES || M.PALETTE).forEach(function (h) {
      const slots = (snap && snap[h]) || {};
      const disabled = M.harnessDisabled ? M.harnessDisabled(S.view, h) : false;
      const row = el("tr", "bm-row bm-harness-row" + (disabled ? " tr-disabled" : ""));
      row.tabIndex = 0;
      row.dataset.harnessRow = h;
      if (disabled) row.dataset.tierDisabled = h;
      function openThis() { if (host.openHarnessModal) host.openHarnessModal(h); }
      row.addEventListener("click", function (e) {
        if (e.target && e.target.closest && e.target.closest("button")) return;
        openThis();
      });
      row.addEventListener("keydown", function (e) {
        if (e.key !== "Enter" && e.key !== " ") return;
        if (e.target && e.target.closest && e.target.closest("button")) return;
        e.preventDefault();
        openThis();
      });
      const nameTd = el("td");
      const nameCell = el("div", "bm-name-cell");
      const idRow = el("div", "bm-harness-id");
      const harnessMark = G.harnessIcon ? G.harnessIcon(h, { title: dispHarness(h) }) : null;
      if (harnessMark) idRow.append(harnessMark);
      const nameBtn = btn("bm-name-btn", dispHarness(h), function (e) { if (e) e.stopPropagation(); openThis(); });
      nameBtn.dataset.harnessNameBtn = h;
      idRow.append(nameBtn);
      const tags = el("div", "bm-name-tags");
      tags.append(el("span", "tag", G.text ? G.text("js.settings.tier_routing.harness.builtin_tag", "Built-in") : "Built-in"));
      if (disabled) tags.append(el("span", "tag warn tr-warning", disabledText(h)));
      nameCell.append(idRow, tags);
      nameTd.append(nameCell);
      row.append(nameTd);
      M.SIZES.forEach(function (size) {
        const slot = slots[size] || {};
        const td = el("td", "bm-harness-cell");
        const model = slot.model || providerText(slot);
        const cell = el("div", "bm-harness-slot" + (model ? "" : " is-unset"));
        cell.append(el("span", "bm-harness-model", model || "—"));
        if (slot.effort) cell.append(el("span", "tag", slot.effort));
        if (slot.source) {
          const prov = el("span", "bm-prov-dot src-" + slot.source, "●");
          prov.title = slot.source;
          cell.append(prov);
        }
        td.append(cell);
        row.append(td);
      });
      const actTd = el("td");
      const acts = el("div", "bm-row-acts");
      const editLabel = G.text ? G.text("js.settings.tier_routing.harness.edit", "Edit") : "Edit";
      const editBtn = btn("bm-act-btn", editLabel, function (e) { if (e) e.stopPropagation(); openThis(); });
      editBtn.title = G.text ? G.text("js.settings.tier_routing.harness.edit_hint", "Edit built-in harness tiers") : "Edit built-in harness tiers";
      editBtn.setAttribute("aria-label", editLabel);
      acts.append(editBtn);
      actTd.append(acts);
      row.append(actTd);
      tbody.append(row);
    });
    scroll.append(table);
    card.append(scroll);
    return card;
  }
  function providerText(slot) { return slot && slot.provider ? slot.provider : ""; }

  function render(host, legacy) {
    const S = host.S, view = S.view, project = S.scope === "project";
    const bundles = legacy
      ? (view.bundles || []).filter(function (b) { return b.legacy_project; })
      : M.visibleBundles(view.global_bundles || view.bundles || []);
    const pendingRename = !legacy && S.scopes && S.scopes.global ? S.scopes.global.pendingRename : null;

    hideRefsTip(host.root);

    const card = el("section", "bm-card");
    card.setAttribute("data-bundle-matrix", legacy ? "legacy" : "global");

    const head = el("div", "bm-hd");
    const titleWrap = el("div", "bm-hd-title");
    titleWrap.append(
      el("b", "", tr(legacy ? "js.settings.tier_routing.matrix.legacy_project" : "js.settings.tier_routing.matrix.title")),
      el("span", "bm-count", String(bundles.length))
    );
    head.append(titleWrap);
    if (project || !host.editable) {
      head.append(el("span", "tag", tr("js.settings.tier_routing.matrix.read_only")));
    } else if (!legacy) {
      head.append(el("span", "hint", tr("js.settings.tier_routing.matrix.hint")));
    }
    head.append(el("span", "sp"));
    if (!legacy && project && host.canEditGlobal) {
      head.append(btn("btn ghost", tr("js.settings.tier_routing.matrix.edit_global"), function () {
        host.editGlobal(bundles[0] && bundles[0].name);
      }));
    }
    if (!project && host.editable) {
      head.append(btn("btn pri addb", tr("js.settings.tier_routing.add_bundle"), function () {
        if (host.openBundleNew) host.openBundleNew();
      }));
    }
    card.append(head);

    const scroll = el("div", "bm-scroll"), table = el("table", "bm-tbl");
    const thead = el("thead"), header = el("tr"), tbody = el("tbody");
    [
      tr("js.settings.tier_routing.matrix.bundle"),
      ...M.SIZES.map(M.sh),
      tr("js.settings.tier_routing.matrix.refs"),
      tr("js.settings.tier_routing.matrix.action")
    ].forEach(function (label) {
      const th = el("th", "", label);
      th.scope = "col";
      header.append(th);
    });
    thead.append(header);
    table.append(thead, tbody);

    const canEditGlobalRow = !project && !legacy && host.editable;

    bundles.forEach(function (b) {
      const effective = M.findBundle(view, b.name);
      // A valid Project pin that shadows this Global name is not legacy, but still shadows it.
      const shadowed = project && !legacy && (!effective || effective.legacy_project || effective.shadows_global_bundle);
      const isMulti = Boolean(b.slots);
      const isEditing = Boolean(host.isBundleEditing && host.isBundleEditing(b.name, Boolean(legacy)));
      const rowDisabled = bundleDisabledHarness(view, b);
      const row = el("tr", "bm-row" + (isEditing ? " bm-selected" : "") + (rowDisabled ? " unavail tr-disabled" : ""));
      row.tabIndex = 0;
      row.dataset.bundleRow = b.name;
      if (legacy) row.dataset.legacyProject = "1";
      if (rowDisabled) row.dataset.tierDisabled = harnessTarget(rowDisabled) || rowDisabled;

      function openThis() {
        hideRefsTip(host.root);
        if (host.openBundleModal) host.openBundleModal(b.name, { legacy: Boolean(legacy) });
      }

      row.addEventListener("click", function (e) {
        if (e.target && e.target.closest && e.target.closest("button") && !e.target.closest(".bm-name-btn")) return;
        openThis();
      });
      row.addEventListener("keydown", function (e) {
        if (e.key !== "Enter" && e.key !== " ") return;
        if (e.target && e.target.closest && e.target.closest("button") && !e.target.classList.contains("bm-name-btn")) return;
        e.preventDefault();
        openThis();
      });

      // Column 1: Bundle name, mode badge, staged rename & shadow tags
      const nameTd = el("td");
      const nameCell = el("div", "bm-name-cell");
      const nameBtn = btn("bm-name-btn", b.name, function (e) {
        e.stopPropagation();
        openThis();
      });
      nameBtn.dataset.bundle = b.name;
      if (legacy) nameBtn.dataset.legacyProject = "1";
      nameBtn.title = b.name;

      const tagsWrap = el("div", "bm-name-tags");
      const modeText = tr(isMulti ? "js.settings.tier_routing.matrix.multi" : "js.settings.tier_routing.matrix.single");
      const modeTag = el("span", "tag " + (isMulti ? "bundle" : "mine"), modeText);
      modeTag.title = modeText;
      tagsWrap.append(modeTag);

      if (pendingRename && pendingRename.to === b.name) {
        const renTag = el("span", "tag bm-draft-rename", pendingRename.from + " → " + pendingRename.to);
        renTag.title = tr("js.settings.tier_routing.modal.staged_rename_hint");
        tagsWrap.append(renTag);
      }
      if (shadowed || b.shadows_global_bundle) {
        tagsWrap.append(el("span", "tag tr-warning", tr(shadowed ? "js.settings.tier_routing.matrix.shadowed" : "js.settings.tier_routing.matrix.shadow")));
      }
      if (rowDisabled) {
        const warn = el("span", "tag warn tr-warning tr-disabled-tag", tr("js.settings.tier_routing.disabled.tag"));
        warn.title = disabledText(rowDisabled);
        tagsWrap.append(warn);
      }
      nameCell.append(nameBtn, tagsWrap);
      nameTd.append(nameCell);
      row.append(nameTd);

      // Columns 2..5: Single-model span or Multi-tier S/M/L/XL cells
      if (!isMulti) {
        const tdSpan = el("td");
        tdSpan.colSpan = M.SIZES.length;
        const spanBox = el("div", "bm-single-span");
        spanBox.append(
          el("span", "tag mine", tr("js.settings.tier_routing.matrix.all_tiers")),
          harnessBadge(b, S, b.name, ""),
          el("span", "bm-single-model", b.model || tr("js.settings.tier_routing.matrix.unset_model"))
        );
        if (b.provider) spanBox.append(el("span", "bm-single-meta", b.provider));
        if (b.effort) spanBox.append(el("span", "tag", b.effort));
        const issue = routeIssue(b, "", view);
        if (issue) {
          const errBadge = el("span", "bm-route-err", issue);
          errBadge.title = issue;
          spanBox.append(errBadge);
        }
        tdSpan.append(spanBox);
        row.append(tdSpan);
      } else {
        M.SIZES.forEach(function (size) {
          const slot = b.slots[size];
          const td = el("td");
          if (!slot) {
            const pill = el("span", "tag caller-pill", "→ caller." + M.sh(size));
            pill.title = tr("js.settings.tier_routing.matrix.caller_default", size);
            td.append(pill);
          } else {
            const cell = el("div", "bm-tier-cell");
            cell.title = [dispHarness(slot.harness), slot.provider, slot.model, slot.effort].filter(Boolean).join(" · ");
            if (harnessDisabled(view, slot.harness)) {
              cell.classList.add("tr-disabled");
              cell.dataset.tierDisabled = harnessTarget(slot.harness) || slot.harness;
            }
            const line1 = el("div", "bm-tier-line1");
            line1.append(
              harnessBadge(slot, S, b.name, size),
              el("span", "bm-tier-model", slot.model || tr("js.settings.tier_routing.matrix.unset_model"))
            );
            cell.append(line1);
            const issue = routeIssue(b, size, view);
            if (slot.provider || slot.effort || issue) {
              const meta = el("div", "bm-tier-meta");
              if (slot.provider) meta.append(el("span", "bm-tier-provider", slot.provider));
              if (slot.effort) meta.append(el("span", "tag", slot.effort));
              if (issue) {
                const errBadge = el("span", "bm-route-err", issue);
                errBadge.title = issue;
                meta.append(errBadge);
              }
              cell.append(meta);
            }
            td.append(cell);
          }
          row.append(td);
        });
      }

      // Column 6: Refs pill + .bm-refs-tip popover on hover/focus
      const refsTd = el("td", "bm-refs-cell");
      const inbound = b.inbound || [];
      const refCount = b.refs !== undefined && b.refs !== null ? b.refs : inbound.length;
      const refsPill = el("button", "bm-refs-pill" + (refCount > 0 ? " has-refs" : ""), String(refCount));
      refsPill.type = "button";
      refsPill.setAttribute("aria-label", refCount > 0
        ? tr("js.settings.tier_routing.inbound", M.refsText(inbound))
        : tr("js.settings.tier_routing.matrix.refs_none"));
      refsPill.addEventListener("mouseenter", function () { showRefsTip(host.root, refsPill, b, refCount); });
      refsPill.addEventListener("mouseleave", function () { hideRefsTip(host.root); });
      refsPill.addEventListener("focus", function () { showRefsTip(host.root, refsPill, b, refCount); });
      refsPill.addEventListener("blur", function () { hideRefsTip(host.root); });
      refsPill.addEventListener("click", function (e) { e.stopPropagation(); });
      refsTd.append(refsPill);
      row.append(refsTd);

      // Column 7: Quick row actions (Edit / View, Clone)
      const actTd = el("td");
      const acts = el("div", "bm-row-acts");
      const editableRow = canEditGlobalRow && !b.read_only;
      acts.append(btn("bm-act-btn", tr(editableRow ? "js.settings.tier_routing.matrix.edit" : "js.settings.tier_routing.matrix.view"), function (e) {
        e.stopPropagation();
        openThis();
      }));
      if (editableRow) {
        acts.append(btn("bm-act-btn", tr("js.settings.tier_routing.matrix.clone"), function (e) {
          e.stopPropagation();
          hideRefsTip(host.root);
          if (host.openBundleClone) host.openBundleClone(b.name);
        }));
      }
      actTd.append(acts);
      row.append(actTd);

      tbody.append(row);
    });

    if (!bundles.length) {
      const emptyRow = el("tr"), emptyTd = el("td", "dim", tr("js.settings.tier_routing.matrix.empty"));
      emptyTd.colSpan = 7;
      emptyRow.append(emptyTd);
      tbody.append(emptyRow);
    }

    scroll.append(table);
    card.append(scroll);
    if (!legacy) {
      const wrap = el("div", "bm-stack");
      wrap.append(renderHarnesses(host), card);
      return wrap;
    }
    return card;
  }

  window.WsTierBundleMatrix = { render: render, harnessBadge: harnessBadge };
})();
