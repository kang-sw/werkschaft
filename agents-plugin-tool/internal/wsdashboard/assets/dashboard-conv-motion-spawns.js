    // --- ws/do subagent spawn detection & decoration ---
    // A ws/do head (li.au-do-group > .au-do-head) owns the sibling
    // li.au-do-child rows sharing its data-do-id. Spawn children carry
    // data-sumi="spawn"; their ArgsPreview (pre.au-call-input) is raw input
    // JSON, possibly cut, or a one-line tool summary.

    function parseSpawnArgs(tool, text) {
      var src = String(text || "").trim();
      var info = { tool: String(tool || "").trim(), playbook: "", label: "", tier: "", count: 1, batch: false };
      var obj = null;
      if (src.charAt(0) === "{") {
        try { obj = JSON.parse(src); } catch (e) { obj = null; }
      }
      function pick(k) {
        if (obj && typeof obj[k] === "string") return obj[k].trim();
        var m = new RegExp('"' + k + '"\\s*:\\s*"((?:[^"\\\\]|\\\\.){1,160})').exec(src);
        return m ? m[1].replace(/\\(.)/g, "$1").trim() : "";
      }
      info.playbook = pick("playbook");
      info.label = pick("label");
      info.tier = pick("tier");
      if (/batch/i.test(info.tool) || /"agents"\s*:/.test(src)) {
        info.batch = true;
        var agents = obj && Array.isArray(obj.agents) ? obj.agents : null;
        info.count = agents ? Math.max(1, agents.length) : Math.max(1, (src.match(/"prompt"\s*:/g) || []).length);
        if (agents && agents[0] && typeof agents[0] === "object") {
          if (!info.playbook && typeof agents[0].playbook === "string") info.playbook = agents[0].playbook;
          if (!info.tier && typeof agents[0].tier === "string") info.tier = agents[0].tier;
        }
      }
      // A tool-summary preview is plain text (the label or playbook line).
      if (!obj && src && src.charAt(0) !== "{" && !info.label) info.label = src.slice(0, 80);
      return info;
    }
    function spawnInfoFromRow(row) {
      var det = row.parentNode;
      var pre = det && det.querySelector ? det.querySelector("pre.au-call-input") : null;
      var toolEl = row.querySelector(".au-tool"), pv = row.querySelector(".au-pv");
      var tool = toolEl ? (toolEl.getAttribute("title") || toolEl.textContent || "") : "";
      var text = pre ? pre.textContent : pv ? (pv.getAttribute("title") || pv.textContent || "") : "";
      var info = parseSpawnArgs(tool, text);
      info.call = row.getAttribute("data-call") || "";
      info.running = !!(row.classList && row.classList.contains("au-run"));
      info.failed = !!(row.classList && row.classList.contains("au-fail"));
      return info;
    }
    function indexDoHeads(root, headsById) {
      if (!root || !root.querySelectorAll) return;
      root.querySelectorAll(".au-do-head[data-do-group]").forEach(function (head) {
        var id = head.getAttribute("data-do-group");
        if (!id) return;
        var li = head.parentNode, list = li && li.parentNode;
        var byList = headsById.get(id);
        if (!byList) { byList = new Map(); headsById.set(id, byList); }
        if (list && !byList.has(list)) byList.set(list, head);
        if (!byList.has(null)) byList.set(null, head);
      });
    }
    function spawnEl(d, tag, cls, text, attrs) {
      var n = d.createElement(tag);
      n.className = cls;
      if (text != null) n.textContent = text;
      if (attrs) Object.keys(attrs).forEach(function (k) { if (attrs[k] != null) n.setAttribute(k, attrs[k]); });
      return n;
    }
    // ws/do tool names across harnesses: do, ws/do, ws.do, ws_do, Claude's
    // mcp__<srv>__do, and Gemini's single-underscore mcp_<srv>_do.
    function isDoToolName(name) {
      return /^(?:mcp__[a-z0-9_-]+__|mcp_[a-z0-9_-]+_|ws[/._]|wsflow[/._])?do$/.test(String(name || "").trim().toLowerCase());
    }
    var SPAWN_CALL_RE = /\bagent[._]spawn(?:_playbook|_batch)?\s*\(/g;
    // A flat (ungrouped) ws/do call row carries either raw input JSON with
    // the script in "code", or only its one-line tool summary. Script calls
    // are counted exactly; a summary that mentions spawning infers one.
    function flatDoSpawnInfo(row) {
      var det = row.parentNode;
      var pre = det && det.querySelector ? det.querySelector("pre.au-call-input") : null;
      var pv = row.querySelector(".au-pv");
      var src = String(pre ? pre.textContent : pv ? (pv.getAttribute("title") || pv.textContent || "") : "").trim();
      var info = { tool: "ws/do", playbook: "", label: "", tier: "", count: 0, batch: false, inferred: false };
      var exact = spawnCountAttr([row, det, det && det.parentNode]);
      var code = "";
      if (src.charAt(0) === "{") {
        try {
          var obj = JSON.parse(src);
          code = obj && typeof obj.code === "string" ? obj.code : "";
        } catch (e) {
          var m = /"code"\s*:\s*"((?:[^"\\]|\\.)*)/.exec(src);
          code = m ? m[1].replace(/\\n/g, "\n").replace(/\\(.)/g, "$1") : "";
        }
      }
      // A hydrated data-spawn-count is authoritative: 0 means no spawn.
      if (exact === 0) return null;
      if (code) {
        var calls = code.match(SPAWN_CALL_RE) || [];
        if (!calls.length && exact < 0) return null;
        info.count = calls.length;
        info.batch = calls.some(function (c) { return /_batch/.test(c); });
        var pick = function (k) {
          var r = new RegExp("\\b" + k + "\\s*:\\s*[\"'`]([^\"'`\\n]{1,80})[\"'`]").exec(code);
          return r ? r[1].trim() : "";
        };
        info.playbook = pick("playbook");
        info.label = pick("label");
        info.tier = pick("tier");
      } else if (/\bagent[._]spawn|\bspawn(?:s|ed|ing)?\b|\bsub-?agents?\b/i.test(src)) {
        info.count = 1;
        info.inferred = true;
      } else if (exact < 0) {
        return null;
      }
      if (exact > 0) {
        info.count = exact;
        info.inferred = false;
      }
      info.call = row.getAttribute("data-call") || "";
      info.running = !!(row.classList && row.classList.contains("au-run"));
      info.failed = !!(row.classList && row.classList.contains("au-fail"));
      return info;
    }
    // First positive-or-zero data-spawn-count on els (hydrated by the
    // backend later); -1 when none carries one.
    function spawnCountAttr(els) {
      for (var i = 0; i < els.length; i++) {
        var e = els[i];
        var v = e && e.getAttribute ? e.getAttribute("data-spawn-count") : null;
        var n = v == null || v === "" ? NaN : parseInt(v, 10);
        if (isFinite(n) && n >= 0) return n;
      }
      return -1;
    }

    var ROBOT_ICON = '<svg class="i" aria-hidden="true"><use href="#i-agents"></use></svg>';
    // One gutter robot per spawning row; the cluster title names the count
    // and who.
    function robotCluster(d, total, infos, inferred) {
      var who = [];
      infos.forEach(function (i) {
        var w = i.playbook || i.label;
        if (w && who.indexOf(w) < 0 && who.length < 3) who.push(w);
      });
      var label = inferred
        ? "Subagent spawn (count from the call summary)"
        : total + " subagent spawn" + (total === 1 ? "" : "s");
      if (who.length) label += ": " + who.join(", ");
      var wrap = spawnEl(d, "span", "d-wsdp-robots", null, { role: "img", title: label, "aria-label": label, "data-wsdp-count": String(total) });
      // One bare gutter icon; two or more agents add a session-rail-style
      // bottom-right count subscript.
      var bot = spawnEl(d, "span", "d-wsdp-robot", null, { "aria-hidden": "true" });
      bot.innerHTML = ROBOT_ICON;
      if (total >= 2) bot.appendChild(spawnEl(d, "span", "d-wsdp-robot-sub", String(total), { "aria-hidden": "true" }));
      wrap.appendChild(bot);
      return wrap;
    }
    function decorateSpawnGroup(head, infos, owner) {
      var d = head.ownerDocument, li = owner || head.parentNode;
      if (!d || !li) return;
      var exact = spawnCountAttr([li, head, head.parentNode]);
      var total = exact > 0 ? exact : infos.reduce(function (n, i) { return n + i.count; }, 0);
      var inferred = exact <= 0 && infos.every(function (i) { return i.inferred; });
      var sig = total + "#" + infos.map(function (i) {
        return [i.call, i.playbook, i.label, i.tier, i.count, i.running ? 1 : 0, i.failed ? 1 : 0, i.inferred ? 1 : 0].join("|");
      }).join(";");
      var chips = head.querySelector(".d-wsdp-chips");
      if (li.getAttribute("data-wsdp-sig") === sig && chips) return;
      li.setAttribute("data-wsdp-spawn", String(total));
      li.setAttribute("data-wsdp-sig", sig);
      var content = head.querySelector(".row-content"), tool = head.querySelector(".au-tool");
      if (!chips && content) {
        chips = spawnEl(d, "span", "d-wsdp-chips");
        if (tool && tool.nextSibling) content.insertBefore(chips, tool.nextSibling);
        else content.appendChild(chips);
      }
      // The robot hangs in the far-left gutter as a direct child of the
      // head (absolutely positioned; see dashboard-conv-motion.css).
      var oldBots = head.querySelectorAll ? head.querySelectorAll(".d-wsdp-robots") : [];
      for (var ob = 0; ob < oldBots.length; ob++) if (oldBots[ob].parentNode) oldBots[ob].parentNode.removeChild(oldBots[ob]);
      head.insertBefore(robotCluster(d, total, infos, inferred), head.firstChild || null);
      // Only the playbook names its spawns on the row.
      if (chips) {
        chips.textContent = "";
        infos.slice(0, 3).forEach(function (i) {
          if (i.playbook) chips.appendChild(spawnEl(d, "span", "d-wsdp-chip", i.playbook, { "data-wsdp-kind": "playbook", title: "playbook" }));
        });
      }
    }
    function decorateSpawnRow(row, info) {
      if (row.getAttribute("data-wsdp-spawn-row") && row.querySelector(".d-wsdp-rowchip")) return;
      var d = row.ownerDocument, content = row.querySelector(".row-content"), tool = row.querySelector(".au-tool");
      if (!d || !content) return;
      row.setAttribute("data-wsdp-spawn-row", info.batch ? "batch" : "1");
      var text = [info.playbook || info.label, info.tier, info.batch ? "\u00d7" + info.count : ""].filter(Boolean).join(" \u00b7 ");
      if (!text) return;
      var chip = spawnEl(d, "span", "d-wsdp-rowchip", text);
      if (tool && tool.nextSibling) content.insertBefore(chip, tool.nextSibling);
      else content.appendChild(chip);
    }
    var spawnSeen = new Set();
    // Decorates every spawning ws/do group or flat ws/do row under roots and
    // returns how many it decorated. Fresh arrivals of unseen spawn calls
    // fire one effect per group/row (at most two per sync).
    function scanSpawns(roots, fresh, eng) {
      var listRoots = Array.isArray(roots) ? roots : [];
      var headsById = new Map(), groups = new Map(), seenRows = new Set(), burst = [];
      var convoHeads = null;
      listRoots.forEach(function (root) { indexDoHeads(root, headsById); });
      listRoots.forEach(function (root) {
        if (!root || !root.querySelectorAll) return;
        root.querySelectorAll('.au-do-child[data-do-id] summary.au-row[data-sumi="spawn"]').forEach(function (row) {
          if (seenRows.has(row)) return;
          seenRows.add(row);
          var child = row.closest ? row.closest(".au-do-child") : null;
          if (!child) return;
          var id = child.getAttribute("data-do-id"), list = child.parentNode;
          if (!id) return;
          var byList = headsById.get(id);
          var head = byList ? (byList.get(list) || byList.get(null) || null) : null;
          if (!head && typeof document !== "undefined" && document && typeof document.getElementById === "function") {
            if (!convoHeads) {
              convoHeads = new Map();
              indexDoHeads(document.getElementById("convo"), convoHeads);
            }
            var cByList = convoHeads.get(id);
            head = cByList ? (cByList.get(list) || cByList.get(null) || null) : null;
          }
          if (!head) return;
          var rows = groups.get(head);
          if (!rows) { rows = []; groups.set(head, rows); }
          rows.push(row);
        });
      });
      groups.forEach(function (rows, head) {
        var infos = [], fresh0 = 0;
        rows.forEach(function (row) {
          var info = spawnInfoFromRow(row);
          infos.push(info);
          decorateSpawnRow(row, info);
          if (info.call && !spawnSeen.has(info.call)) {
            spawnSeen.add(info.call);
            fresh0 += info.count;
          }
        });
        if (!infos.length) return;
        decorateSpawnGroup(head, infos);
        if (fresh && fresh0) burst.push({ li: head.parentNode, count: fresh0 });
      });
      // Flat ws/do rows (no .au-do-group; e.g. Gemini mcp_ws_do) decorate
      // their own li and summary row.
      var flats = new Set(), flatCount = 0;
      listRoots.forEach(function (root) {
        if (!root || !root.querySelectorAll) return;
        root.querySelectorAll("summary.au-row[data-call]").forEach(function (row) {
          var det = row.parentNode, li = det && det.parentNode, list = li && li.parentNode;
          if (!det || !det.classList || !det.classList.contains("au-call-details")) return;
          if (!li || li.tagName !== "LI" || li.hasAttribute("data-do-id")) return;
          if (!list || !list.classList || !list.classList.contains("au-calls")) return;
          var toolEl = row.querySelector(".au-tool");
          if (!toolEl || !isDoToolName(toolEl.getAttribute("title") || toolEl.textContent)) return;
          if (flats.has(row)) return;
          flats.add(row);
          var call = row.getAttribute("data-call") || "";
          var running = !!(row.classList && row.classList.contains("au-run"));
          var exact = spawnCountAttr([row, det, li]);
          var doneState = row.classList && row.classList.contains("au-fail") ? "fail" : "done";
          if (!running && exact !== 0 &&
              li.getAttribute("data-wsdp-sig") &&
              li.getAttribute("data-wsdp-sc") === String(exact) &&
              li.getAttribute("data-wsdp-done") === doneState &&
              row.querySelector(".d-wsdp-chips") &&
              (!fresh || !call || spawnSeen.has(call))) {
            flatCount++;
            return;
          }
          var info = flatDoSpawnInfo(row);
          if (!info) return;
          flatCount++;
          li.setAttribute("data-wsdp-flat", "1");
          li.setAttribute("data-wsdp-sc", String(exact));
          if (!info.running) li.setAttribute("data-wsdp-done", info.failed ? "fail" : "done");
          else li.removeAttribute("data-wsdp-done");
          decorateSpawnGroup(row, [info], li);
          if (info.call && !spawnSeen.has(info.call)) {
            spawnSeen.add(info.call);
            if (fresh) burst.push({ li: li, count: info.count });
          }
        });
      });
      if (spawnSeen.size > 2048) {
        var drop = 512;
        spawnSeen.forEach(function (k) { if (drop-- > 0) spawnSeen.delete(k); });
      }
      if (eng && fresh) burst.slice(-2).forEach(function (b) { eng.spawnFX(b.li, { count: b.count }); });
      return groups.size + flatCount;
    }
    var subLast = { tree: -1, convlive: -1 };
    function readSubCount(name) {
      if (typeof document === "undefined" || !document || typeof document.querySelector !== "function") return -1;
      var el = document.querySelector(name === "tree" ? "#r-tree .ag-source[data-sub]" : "#r-convlive .clive[data-sub]");
      var n = el ? parseInt(el.getAttribute("data-sub"), 10) : NaN;
      return isFinite(n) ? n : -1;
    }
    function latestLiveSpawnGroup() {
      var live = typeof document !== "undefined" ? document.getElementById("r-convlive") : null;
      var g = live ? live.querySelectorAll("li[data-wsdp-spawn]") : [];
      return g.length ? g[g.length - 1] : null;
    }
    // Region hook: entries/convlive scan spawn rows; tree/convlive watch the
    // direct-subagent count for upward deltas. No name seeds silently.
    function syncSpawns(eng, name, rows, fresh) {
      var d = typeof document !== "undefined" ? document : null;
      if (!d) return;
      if (!name) {
        scanSpawns([d.getElementById("convo"), d.getElementById("r-convlive")], false, null);
        subLast.tree = readSubCount("tree");
        subLast.convlive = readSubCount("convlive");
        return;
      }
      if (name === "entries") scanSpawns(rows || [], fresh, eng);
      if (name === "convlive") scanSpawns([d.getElementById("r-convlive")], fresh, eng);
      if (name !== "tree" && name !== "convlive") return;
      var n = readSubCount(name), prev = subLast[name];
      subLast[name] = n;
      if (!eng || !fresh || prev < 0 || n <= prev) return;
      var last = eng.lastSpawnFxAt();
      if (last && Date.now() - last < 1600) return;
      eng.spawnFX(latestLiveSpawnGroup(), { count: n - prev });
    }
    // Session reset / conversation switch: forget seen spawns and drop
    // in-flight spawn butterflies and WAAPI pulses.
    function resetSpawns() {
      spawnSeen.clear();
      subLast.tree = -1;
      subLast.convlive = -1;
      if (singleton) singleton.cancelSpawnFx();
    }

    var singleton = null;
    function mount(opts) {
      if (singleton) singleton.destroy();
      singleton = createEngine(opts);
      singleton.syncFromDOM();
      return singleton;
    }
    function unmount() {
      if (singleton) singleton.destroy();
      singleton = null;
    }
    function getInstance() { return singleton; }

    // Public names: the adapter API plus the engine's pure helpers,
    // re-exported from the WsConvMotionCore bridge when it is loaded.
    var api = {
      classifyTool: classifyTool,
      createEngine: createEngine,
      mount: mount,
      unmount: unmount,
      getInstance: getInstance,
      parseSpawnArgs: parseSpawnArgs,
      isDoToolName: isDoToolName,
      scanSpawns: scanSpawns,
      syncSpawns: syncSpawns,
      resetSpawns: resetSpawns
    };
    if (Core) [
      "MOTION_REGISTRY", "PALETTES", "evalHermite2D", "SPAWN_MOTIONS", "shuffleMotionBag", "BUTTERFLY_DUR",
      "butterflyTime", "butterflyFlight", "butterflyGap", "flutterPoint", "butterflyPath", "butterflyPoint",
      "butterflyBeat", "butterflyWingFlap", "BFLY_FORE", "BFLY_HIND"
    ].forEach(function (k) { api[k] = Core[k]; });
    return api;
  })();

  if (typeof window !== "undefined") window.WsConvMotion = WsConvMotion;

  var convMotionEngine = null, convMotionSuspended = false;
  if (typeof onSessionReset === "function") onSessionReset(function () {
    convMotionSuspended = true;
    WsConvMotion.unmount();
    WsConvMotion.resetSpawns();
    convMotionEngine = null;
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    // Boot runs while swapping is still true, after incoming regions are bound.
    convMotionSuspended = false;
    convMotionSync();
  });
  function convMotionInit() {
    // Late syncs during fragment fetch must not remount the outgoing DOM.
    if (convMotionSuspended) return null;
    if (convMotionEngine) return convMotionEngine;
    if (typeof doc === "undefined" || !doc || !doc.getElementById("convo")) return null;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convMotion", "convMotionInit") : null;
    try {
      convMotionEngine = WsConvMotion.mount({});
      return convMotionEngine;
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  function convMotionSync(name, rows) {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convMotion", "convMotionSync") : null;
    try {
      var eng = convMotionInit();
      var fresh = !(typeof swapping !== "undefined" && swapping);
      if (eng) {
        if (name !== "tree") eng.syncFromDOM();
        if (name === "entries") eng.syncEntries(rows || [], fresh);
        if (name === "convlive") eng.syncEntries([doc.getElementById("r-convlive")], fresh);
      }
      // Spawn decoration does not depend on the engine; only the FX does.
      if (!convMotionSuspended) WsConvMotion.syncSpawns(eng, name, rows, fresh);
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  function convMotionRelayout() {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convMotion", "convMotionRelayout") : null;
    try {
      if (convMotionEngine) convMotionEngine.relayout();
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  if (typeof doc !== "undefined" && doc && doc.getElementById && doc.getElementById("convo")) {
    convMotionInit();
  }
