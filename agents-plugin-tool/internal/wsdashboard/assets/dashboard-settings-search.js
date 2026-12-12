/* Cross-section live search, subgroup headers, and jump highlight for /settings.
 * Loaded immediately before dashboard-settings.js. */
(function () {
  "use strict";

  var subgroupLabels = {
    "basic": "js.settings.subgroup.basic",
    "whiteboard": "js.settings.subgroup.whiteboard",
    "worktree": "js.settings.subgroup.worktree",
    "merge-guard": "js.settings.subgroup.merge_guard",
    "review-policy": "js.settings.subgroup.review_policy",
    "ticket-policy": "js.settings.subgroup.ticket_policy",
    "delegation": "js.settings.subgroup.delegation",
    "supervisor": "js.settings.subgroup.supervisor",
    "werk-search": "js.settings.subgroup.werk_search",
    "claude-compaction": "js.settings.subgroup.claude_compaction",
    "claude-terminal": "js.settings.subgroup.claude_terminal",
    "claude-conn": "js.settings.subgroup.claude_conn",
    "agy-wait": "js.settings.subgroup.agy_wait",
    "agy-subagent": "js.settings.subgroup.agy_subagent",
    "dash-net": "js.settings.subgroup.dash_net",
    "dash-notify": "js.settings.subgroup.dash_notify",
    "dash-audit": "js.settings.subgroup.dash_audit",
    "dash-harness": "js.settings.subgroup.dash_harness"
  };

  var panelKeywords = {
    account: "js.settings.search.panel.account",
    voice: "js.settings.search.panel.voice",
    extensions: "js.settings.search.panel.extensions",
    companion_avatars: "js.settings.search.panel.companion_avatars",
    companion_soul: "js.settings.search.panel.companion_soul",
    scenery: "js.settings.search.panel.scenery"
  };

  var compactionRoleByKey = {
    "compaction.lead_advisory": "lead",
    "compaction.lead_hard": "lead",
    "compaction.worker_advisory": "worker",
    "compaction.worker_hard": "worker"
  };

  var companionSectionByKey = {
    "dashboard.companion_pack": "companion_avatars",
    "dashboard.companion_sources": "companion_avatars",
    "dashboard.companion_soul": "companion_soul",
    "dashboard.companion_soul_dir": "companion_soul",
    "dashboard.companion_stage_scene": "scenery",
    "dashboard.companion_window_mode": "scenery",
    "dashboard.companion_stage_scene_view": "scenery",
    "dashboard.companion_stage_scene_tod": "scenery",
    "dashboard.companion_stage_scene_quality": "scenery"
  };

  function subgroupLabelKey(id) {
    return (id && subgroupLabels[id]) || "";
  }

  function appendHighlighted(parent, text, query) {
    var raw = String(text || "");
    var q = String(query || "").trim();
    if (!q) {
      parent.textContent = raw;
      return;
    }
    var lower = raw.toLocaleLowerCase();
    var needle = q.toLocaleLowerCase();
    var idx = 0;
    var hit = lower.indexOf(needle, idx);
    if (hit < 0) {
      parent.textContent = raw;
      return;
    }
    while (hit >= 0) {
      if (hit > idx) parent.append(document.createTextNode(raw.slice(idx, hit)));
      var mark = document.createElement("mark");
      mark.className = "qhit";
      mark.textContent = raw.slice(hit, hit + needle.length);
      parent.append(mark);
      idx = hit + needle.length;
      hit = lower.indexOf(needle, idx);
    }
    if (idx < raw.length) parent.append(document.createTextNode(raw.slice(idx)));
  }

  function create(ctx) {
    var search = ctx.search;
    var view = ctx.view;
    var content = ctx.content;
    var tr = ctx.tr;
    var el = ctx.el;
    var button = ctx.button;
    var append = ctx.append;
    var wasSearching = false;
    var jumpTimer = null;
    var jumpedNode = null;
    var activeJumpItem = null;
    var lazyJump = null;
    var clearBtn = null;

    if (search && search.parentElement) {
      clearBtn = search.parentElement.querySelector("[data-search-clear]");
      if (!clearBtn) {
        clearBtn = button("search-clear", "\u00d7", function () {
          clear(false);
          if (search.focus) search.focus();
        });
        clearBtn.dataset.searchClear = "1";
        clearBtn.hidden = !search.value.trim();
        clearBtn.setAttribute("aria-label", tr("js.settings.search.clear"));
        clearBtn.title = tr("js.settings.search.clear");
        search.parentElement.append(clearBtn);
      }
    }

    function syncClearButton() {
      if (clearBtn) clearBtn.hidden = !search.value.trim();
    }

    function query() {
      return search ? search.value.trim() : "";
    }

    function restoreNav() {
      var nav = view.querySelector("[data-settings-sections]");
      if (nav) {
        var active = ctx.getActiveSection();
        nav.querySelectorAll("[data-settings-section]").forEach(function (item) {
          item.classList.remove("is-match", "is-dimmed");
          item.setAttribute("aria-current", String(item.dataset.settingsSection === active));
        });
      }
      ctx.renderCounts();
    }

    function clear(silent) {
      if (search) search.value = "";
      syncClearButton();
      if (wasSearching) {
        wasSearching = false;
        restoreNav();
      }
      if (!silent) ctx.renderContent();
    }

    window.addEventListener("keydown", function (event) {
      if (event.key !== "Escape" || event.isComposing || event.defaultPrevented) return;
      if (!query()) return;
      if (document.querySelector("dialog[open]")) return;
      var combo = window.WsSettingsCombobox;
      if (combo && combo.closeActive && combo.closeActive()) {
        event.preventDefault();
        event.stopPropagation();
        return;
      }
      event.preventDefault();
      event.stopPropagation();
      clear(false);
    }, true);

    function groupMap() {
      var map = new Map();
      window.WsSettingsNav.groups.forEach(function (group) {
        var label = tr(group.label);
        group.items.forEach(function (item) { map.set(item[0], label); });
      });
      return map;
    }

    function entryMatchesFilter(entry, spec, filterName) {
      if (filterName === "overridden") return ctx.rows.selected(entry) !== undefined;
      if (filterName === "shadowed") return ctx.rows.shadowed(entry);
      if (filterName === "editable") return ctx.editable(entry, spec);
      return true;
    }

    function matches(entry, spec) {
      var term = query().toLocaleLowerCase();
      if (term) {
        var text = [entry.key, tr(spec.label), tr(spec.description)].join(" ").toLocaleLowerCase();
        if (!text.includes(term)) return false;
      }
      return entryMatchesFilter(entry, spec, ctx.getFilter());
    }

    function buildCorpus() {
      var groups = groupMap();
      var snap = ctx.getSnapshot();
      var filterName = ctx.getFilter();
      var byKey = new Map();
      var bySpec = new Map();
      if (snap && Array.isArray(snap.entries)) {
        snap.entries.forEach(function (entry) {
          if (!byKey.has(entry.key)) byKey.set(entry.key, []);
          byKey.get(entry.key).push(entry);
          var sp = ctx.specFor(entry.key);
          if (sp) {
            if (!bySpec.has(sp)) bySpec.set(sp, []);
            bySpec.get(sp).push(entry);
          }
        });
      }

      var items = [];
      ctx.catalog.forEach(function (spec) {
        if (spec.section === "appearance") return;
        if (spec.surface === "deprecated" || spec.surface === "unimplemented" || spec.surface === "tier_routing") return;
        var visibleSection = "";
        var adapterTab = "";
        if (!spec.surface) {
          if (ctx.adapters.includes(spec.section)) {
            visibleSection = "adapters";
            adapterTab = spec.section;
          } else if (spec.section === "companion" && companionSectionByKey[spec.key]) {
            visibleSection = companionSectionByKey[spec.key];
          } else {
            visibleSection = spec.section;
          }
        } else if (spec.surface === "voice") {
          visibleSection = "voice";
        } else if (spec.surface === "extensions") {
          visibleSection = "extensions";
        } else {
          return;
        }
        if (!ctx.visible(visibleSection)) return;

        var groupLabel = groups.get(visibleSection) || "";
        var sectionTitle = ctx.sectionName(visibleSection);
        var sectionNote = ctx.sectionNotes[visibleSection] ? tr(ctx.sectionNotes[visibleSection]) : "";
        var adapterLabel = adapterTab ? ctx.sectionName(adapterTab) : "";
        var sgKey = subgroupLabelKey(spec.subgroup);
        var subgroupLabel = sgKey ? tr(sgKey) : "";
        var specLabel = tr(spec.label);
        var specDesc = tr(spec.description);

        if (spec.key.endsWith(".*") && spec.control !== "tier") {
          var familyEntries = bySpec.get(spec) || [];
          var seenKeys = new Set();
          if (familyEntries.length) {
            familyEntries.forEach(function (entry) {
              if (seenKeys.has(entry.key)) return;
              seenKeys.add(entry.key);
              var keyEntries = byKey.get(entry.key) || [entry];
              if (filterName !== "all" && !keyEntries.some(function (e) { return entryMatchesFilter(e, spec, filterName); })) return;
              items.push({
                kind: "key",
                key: entry.key,
                section: visibleSection,
                adapterTab: adapterTab,
                groupLabel: groupLabel,
                sectionTitle: sectionTitle,
                sectionNote: sectionNote,
                subgroupLabel: subgroupLabel,
                adapterLabel: adapterLabel,
                label: specLabel,
                description: specDesc,
                keywords: spec.control === "harness_instructions" ? instructionKeywords(entry.key, keyEntries) : ""
              });
            });
            return;
          }
          if (filterName !== "all") return;
        } else {
          var matchedEntries = spec.control === "tier" ? (bySpec.get(spec) || []) : (byKey.get(spec.key) || []);
          if (filterName !== "all") {
            if (!matchedEntries.length) return;
            if (!matchedEntries.some(function (e) { return entryMatchesFilter(e, spec, filterName); })) return;
          }
        }

        items.push({
          kind: "key",
          key: spec.key,
          section: visibleSection,
          adapterTab: adapterTab,
          groupLabel: groupLabel,
          sectionTitle: sectionTitle,
          sectionNote: sectionNote,
          subgroupLabel: subgroupLabel,
          adapterLabel: adapterLabel,
          label: specLabel,
          description: specDesc,
          keywords: ""
        });
      });

      if (filterName === "all") {
        Object.keys(panelKeywords).forEach(function (secId) {
          if (!ctx.visible(secId)) return;
          var sectionTitle = ctx.sectionName(secId);
          var sectionNote = ctx.sectionNotes[secId] ? tr(ctx.sectionNotes[secId]) : "";
          items.push({
            kind: "panel",
            key: "",
            section: secId,
            adapterTab: "",
            groupLabel: groups.get(secId) || "",
            sectionTitle: sectionTitle,
            sectionNote: sectionNote,
            subgroupLabel: "",
            adapterLabel: "",
            label: sectionTitle,
            description: sectionNote,
            keywords: tr(panelKeywords[secId])
          });
        });
        if (typeof ctx.extraSearchEntries === "function") {
          ctx.extraSearchEntries({groups: groups}).forEach(function (extra) {
            if (!extra || !extra.section || !ctx.visible(extra.section)) return;
            var secTitle = ctx.sectionName(extra.section);
            items.push({
              kind: extra.kind || "static",
              key: extra.key || "",
              target: extra.target || "",
              section: extra.section,
              adapterTab: "",
              groupLabel: groups.get(extra.section) || "",
              sectionTitle: secTitle,
              sectionNote: "",
              subgroupLabel: extra.subgroupLabel || "",
              adapterLabel: "",
              label: extra.label || "",
              description: extra.description || "",
              keywords: extra.keywords || ""
            });
          });
        }
      }

      return items;
    }

    function matchesQuery(item, needle) {
      var haystack = [
        item.key,
        item.label,
        item.description,
        item.groupLabel,
        item.sectionTitle,
        item.sectionNote,
        item.subgroupLabel,
        item.adapterLabel,
        item.keywords
      ].join(" ").toLocaleLowerCase();
      return haystack.includes(needle);
    }

    function searchMatches(rawQuery) {
      var needle = rawQuery.trim().toLocaleLowerCase();
      return buildCorpus().filter(function (item) { return matchesQuery(item, needle); });
    }

    function syncNav(hits) {
      syncClearButton();
      var q = query();
      if (q) {
        activeJumpItem = null;
        lazyJump = null;
      }
      if (!q) {
        if (wasSearching) {
          wasSearching = false;
          restoreNav();
        }
        return;
      }
      wasSearching = true;
      var counts = new Map();
      (hits || searchMatches(q)).forEach(function (item) {
        counts.set(item.section, (counts.get(item.section) || 0) + 1);
      });
      var nav = view.querySelector("[data-settings-sections]");
      if (!nav) return;
      nav.querySelectorAll("[data-settings-section]").forEach(function (item) {
        var sec = item.dataset.settingsSection;
        var n = counts.get(sec) || 0;
        item.classList.toggle("is-match", n > 0);
        item.classList.toggle("is-dimmed", n === 0);
        item.setAttribute("aria-current", "false");
        var cnt = item.querySelector(".cnt");
        if (cnt) cnt.textContent = String(n);
        var dot = item.querySelector(".dot");
        if (dot) dot.classList.toggle("none", n === 0);
      });
    }

    function applyJumpHighlight(target) {
      if (!target) return;
      if (jumpedNode && jumpedNode !== target) jumpedNode.classList.remove("krow-jump");
      if (jumpTimer) {
        clearTimeout(jumpTimer);
        jumpTimer = null;
      }
      target.classList.remove("krow-jump");
      if (target.scrollIntoView) target.scrollIntoView({block: "center"});
      target.classList.add("krow-jump");
      jumpedNode = target;
      jumpTimer = setTimeout(function () {
        target.classList.remove("krow-jump");
        if (jumpedNode === target) jumpedNode = null;
        if (!lazyJump) activeJumpItem = null;
        jumpTimer = null;
      }, 1600);
    }

    // Harness instruction rows: the harness name and every exact model ID the
    // card shows (shipped, effective, or Global override) are searchable.
    var instructionKeyPrefix = "agent.harness_instructions.";
    function instructionKeywords(key, keyEntries) {
      var words = new Set([key.startsWith(instructionKeyPrefix) ? key.slice(instructionKeyPrefix.length) : key]);
      keyEntries.forEach(function (entry) {
        var sources = [entry.value, entry.default].concat((entry.layers || []).map(function (layer) { return layer.selected; }));
        sources.forEach(function (source) {
          var models = source && typeof source === "object" && source.models;
          if (models && typeof models === "object") Object.keys(models).forEach(function (id) { words.add(id); });
        });
      });
      return Array.from(words).join(" ");
    }

    function findTarget(item, allowSwitch) {
      if (item.target) {
        var byTarget = Array.from(content.querySelectorAll("[data-settings-search-target]")).find(function (node) {
          return node.dataset.settingsSearchTarget === item.target;
        });
        if (byTarget) return byTarget;
      }
      if (allowSwitch && item.section === "prompts" && item.key) {
        var pointKey = item.key.startsWith("preference.") ? "preference.*" : item.key;
        var pointBtn = Array.from(content.querySelectorAll("[data-settings-prompt-point]")).find(function (node) {
          return node.dataset.settingsPromptPoint === pointKey;
        });
        if (pointBtn) pointBtn.click();
        if (pointKey === "preference.*") {
          var prefCard = content.querySelector("[data-settings-prompt-card]");
          if (prefCard) return prefCard;
        }
      }
      if (allowSwitch && item.key === "dashboard.companion_soul_dir") {
        var syncTab = content.querySelector("[data-companion-memory-tab='sync']");
        if (syncTab && syncTab.getAttribute("aria-selected") !== "true") syncTab.click();
      }
      if (item.key) {
        if (item.key === "agents.tier" || item.key === "agents.tier.*") {
          var tierCard = content.querySelector("[data-bucket-key='agents.tier']") || content.querySelector(".tier-group");
          if (tierCard) return tierCard.closest(".sgroup") || tierCard;
        }
        var byAttr = Array.from(content.querySelectorAll("[data-config-key]")).find(function (node) {
          return node.dataset.configKey === item.key;
        });
        if (byAttr) return byAttr;
        if (item.key === "dashboard.companion_sources") {
          var srcGroup = content.querySelector("[data-companion-group='sources']") || content.querySelector("[data-companion-settings-panel]");
          if (srcGroup) return srcGroup;
        }
        if (item.key === "dashboard.companion_pack") {
          var heroCard = content.querySelector("[data-companion-avatar-hero='1']") || content.querySelector("[data-companion-settings-panel]");
          if (heroCard) return heroCard;
        }
      }
      return content.querySelector(".sec-head") || content.firstElementChild;
    }

    // The harness instruction card mounts after a lazy module import, so the
    // jump lands on the section head first and scrolls to the real article on
    // the first rerender that contains it (expanding a collapsed article).
    function settleLazyJump(item) {
      var target = findTarget(item, false);
      if (!target || target.dataset.configKey !== item.key) {
        if (!content.querySelector("[data-settings-harness-instructions]")) return;
        lazyJump = null;
        if (!jumpTimer) activeJumpItem = null;
        return;
      }
      lazyJump = null;
      if (target.dataset.hinstrExpanded === "false") {
        var head = target.querySelector("[data-hinstr-toggle]");
        if (head) {
          head.click();
          target = findTarget(item, false);
        }
      }
      applyJumpHighlight(target);
    }

    function reapplyJump() {
      if (!activeJumpItem) return;
      if (ctx.getActiveSection() !== activeJumpItem.section) {
        activeJumpItem = null;
        lazyJump = null;
        return;
      }
      if (lazyJump === activeJumpItem) {
        settleLazyJump(lazyJump);
        return;
      }
      var target = findTarget(activeJumpItem, false);
      if (target && !target.classList.contains("krow-jump")) {
        if (jumpedNode && jumpedNode !== target) jumpedNode.classList.remove("krow-jump");
        target.classList.add("krow-jump");
        jumpedNode = target;
      }
    }

    function ensureMatchingBucket(item) {
      if (!item || !item.key || !ctx.buckets) return;
      var filterName = ctx.getFilter();
      if (filterName === "all") return;
      var spec = ctx.specFor(item.key);
      if (!spec) return;
      var snap = ctx.getSnapshot();
      if (!snap || !Array.isArray(snap.entries)) return;
      var harnessRows = snap.entries.filter(function (entry) {
        return entry.key === item.key && entry.selectors && entry.selectors.harness &&
          (spec.control !== "tier" || entry.selectors.harness !== "default");
      });
      if (!harnessRows.length) return;
      var matching = harnessRows.filter(function (entry) {
        return entryMatchesFilter(entry, spec, filterName);
      });
      if (!matching.length) return;
      var groupKey = item.section === "compaction" ? "compaction" : item.key;
      var order = spec.control === "tier"
        ? ["claude", "codex", "agy", "werk", "pi-rpc"]
        : ["*", "default", "claude", "codex", "agy", "werk", "pi-rpc"];
      var current = "";
      if (spec.control === "tier") {
        var tierSet = new Set(harnessRows.map(function (entry) { return entry.selectors.harness; }));
        var tierChoices = order.filter(function (h) { return tierSet.has(h); }).concat(
          [...tierSet].filter(function (h) { return !order.includes(h); }).sort()
        );
        var saved = ctx.buckets.get(groupKey);
        var sessionH = window.WsSettingsRows ? window.WsSettingsRows.sessionHarness(snap) : "";
        current = tierChoices.includes(saved) ? saved : (tierChoices.includes(sessionH) ? sessionH : (tierChoices[0] || ""));
      } else {
        var bucketPool = item.section === "compaction" ? ctx.sectionEntries("compaction") : harnessRows;
        current = ctx.rows.activeBucket(groupKey, bucketPool);
      }
      if (current && matching.some(function (entry) { return entry.selectors.harness === current; })) return;
      matching.sort(function (a, b) {
        var ah = a.selectors.harness;
        var bh = b.selectors.harness;
        var ai = order.indexOf(ah);
        var bi = order.indexOf(bh);
        return (ai < 0 ? order.length : ai) - (bi < 0 ? order.length : bi) || ah.localeCompare(bh);
      });
      ctx.buckets.set(groupKey, matching[0].selectors.harness);
    }

    function jumpTo(item) {
      activeJumpItem = null;
      lazyJump = null;
      if (item.adapterTab) ctx.setAdapter(item.adapterTab);
      ensureMatchingBucket(item);
      var cmpRole = item.key && compactionRoleByKey[item.key];
      if (cmpRole) ctx.setCompactionRole(cmpRole);
      clear(true);
      ctx.selectSection(item.section);
      if (cmpRole) {
        var widget = content.querySelector("[data-cmp-widget]");
        if (widget && widget.setRole) widget.setRole(cmpRole);
      }
      var target = findTarget(item, true);
      activeJumpItem = item;
      if (item.key && item.key.startsWith(instructionKeyPrefix) && !(target && target.dataset.configKey === item.key)) lazyJump = item;
      applyJumpHighlight(target);
      if (target && item.target && typeof target.focus === "function") {
        target.focus({preventScroll: true});
      }
    }

    function openSection(sectionId, adapterTab) {
      if (adapterTab) ctx.setAdapter(adapterTab);
      clear(true);
      ctx.selectSection(sectionId);
    }

    function renderResults() {
      var q = query();
      var hits = searchMatches(q);
      syncNav(hits);
      content.replaceChildren();

      var buckets = [];
      window.WsSettingsNav.groups.forEach(function (group) {
        var groupLabel = tr(group.label);
        group.items.forEach(function (pair) {
          var secId = pair[0];
          if (!ctx.visible(secId)) return;
          if (secId === "adapters") {
            ctx.adapters.forEach(function (ad) {
              var adHits = hits.filter(function (h) { return h.section === "adapters" && h.adapterTab === ad; });
              if (adHits.length) {
                buckets.push({
                  id: "adapters:" + ad,
                  section: "adapters",
                  adapterTab: ad,
                  groupLabel: groupLabel,
                  title: ctx.sectionName("adapters") + " \u00b7 " + ctx.sectionName(ad),
                  items: adHits
                });
              }
            });
          } else {
            var secHits = hits.filter(function (h) { return h.section === secId; });
            if (secHits.length) {
              buckets.push({
                id: secId,
                section: secId,
                adapterTab: "",
                groupLabel: groupLabel,
                title: ctx.sectionName(secId),
                items: secHits
              });
            }
          }
        });
      });

      var summary = el("div", "search-summary");
      summary.dataset.searchResults = "1";
      var summaryLeft = el("div", "search-summary-left");
      summaryLeft.append(
        el("span", "search-summary-text", tr("js.settings.search.summary", hits.length, buckets.length)),
        el("code", "search-summary-query", q)
      );
      var activeFilter = ctx.getFilter();
      if (activeFilter !== "all") {
        summaryLeft.append(el("span", "tag bucket search-filter-pill", tr(ctx.filterLabels[activeFilter])));
      }
      var clearAction = button("btn search-summary-clear", tr("js.settings.search.clear_esc"), function () {
        clear(false);
        if (search.focus) search.focus();
      });
      summary.append(summaryLeft, clearAction);
      content.append(summary);

      if (!buckets.length) {
        content.append(el("p", "info-note search-empty", tr("js.settings.search.empty")));
        return;
      }

      buckets.forEach(function (bucket) {
        var secNode = el("section", "search-sec");
        secNode.dataset.searchSection = bucket.id;

        var head = el("div", "search-sec-hd");
        var titleWrap = el("div", "search-sec-title");
        titleWrap.append(
          el("span", "search-grp-chip", bucket.groupLabel),
          el("span", "search-sec-chip", bucket.title),
          el("span", "search-sec-cnt", tr("js.settings.search.hit_count", bucket.items.length))
        );
        var jumpBtn = button("search-sec-jump", tr("js.settings.search.open_section"), function () {
          openSection(bucket.section, bucket.adapterTab);
        });
        head.append(titleWrap, jumpBtn);
        secNode.append(head);

        var group = el("div", "sgroup");
        bucket.items.forEach(function (item) {
          var row = el("div", "search-hit krow");
          row.setAttribute("role", "button");
          row.setAttribute("tabindex", "0");
          if (item.key) row.dataset.searchHitKey = item.key;
          if (item.target) row.dataset.searchHitTarget = item.target;
          row.dataset.searchHitSection = item.section;

          var meta = el("div", "kmeta");
          var line = el("div", "klabel-line");
          var lbl = el("span", "klabel");
          appendHighlighted(lbl, item.label, q);
          line.append(lbl);
          if (item.key) {
            var code = el("code", "skey");
            appendHighlighted(code, item.key, q);
            line.append(code);
          }
          if (item.subgroupLabel) line.append(el("span", "tag", item.subgroupLabel));
          if (item.adapterLabel) line.append(el("span", "tag bucket", item.adapterLabel));
          meta.append(line);
          if (item.description) {
            var desc = el("p", "kdesc");
            appendHighlighted(desc, item.description, q);
            meta.append(desc);
          }
          var go = el("span", "search-hit-go", "\u2192");
          go.setAttribute("aria-hidden", "true");
          row.append(meta, go);

          row.addEventListener("click", function () { jumpTo(item); });
          row.addEventListener("keydown", function (event) {
            if (event.key === "Enter" || event.key === " ") {
              event.preventDefault();
              jumpTo(item);
            }
          });
          group.append(row);
        });
        secNode.append(group);
        content.append(secNode);
      });
    }

    function createGrouper(list) {
      var blocks = new Map();
      var plainRowGroup = null;

      function add(spec, node, mode) {
        var sg = spec && spec.subgroup;
        var labelKey = subgroupLabelKey(sg);
        if (!labelKey) {
          if (mode === "block") {
            plainRowGroup = null;
            list.append(node);
          } else {
            if (!plainRowGroup) {
              plainRowGroup = el("div", "sgroup");
              list.append(plainRowGroup);
            }
            plainRowGroup.append(node);
          }
          return;
        }
        plainRowGroup = null;
        var state = blocks.get(sg);
        if (!state) {
          var block = el("div", "subgroup-block");
          block.dataset.subgroup = sg;
          var head = el("div", "sgroup-head");
          var cntNode = el("span", "sgroup-cnt", "0");
          head.append(el("span", "sgroup-title", tr(labelKey)), cntNode);
          block.append(head);
          list.append(block);
          state = {block: block, cntNode: cntNode, count: 0, rowGroup: null};
          blocks.set(sg, state);
        }
        if (mode !== "note") {
          state.count += 1;
          state.cntNode.textContent = String(state.count);
        }
        if (mode === "block") {
          state.rowGroup = null;
          state.block.append(node);
        } else {
          if (!state.rowGroup) {
            state.rowGroup = el("div", "sgroup");
            state.block.append(state.rowGroup);
          }
          state.rowGroup.append(node);
        }
      }

      return {add: add};
    }

    return {
      query: query,
      clear: clear,
      syncNav: syncNav,
      reapplyJump: reapplyJump,
      matches: matches,
      renderResults: renderResults,
      createGrouper: createGrouper,
      searchMatches: searchMatches,
      subgroupLabelKey: subgroupLabelKey
    };
  }

  window.WsSettingsSearch = {
    create: create,
    subgroupLabelKey: subgroupLabelKey,
    subgroupLabels: subgroupLabels
  };
})();
