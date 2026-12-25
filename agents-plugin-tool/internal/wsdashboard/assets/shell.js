(function () {
  // window.WsShell: the iframe shell's pure parts, loaded by the shell page
  // and by every page it frames (dashboard.js drives them).
  //
  // The shell (the "shell" template, served at / and /s/<reply-id>) keeps
  // the session rail and the top header across navigations and loads each
  // dashboard page it frames (the index and the session pages) in a
  // same-origin frame of its own: the page's path with ?frame=1, which the
  // daemon lets only its own origin frame.
  // Only the shown session page is kept (CACHE_LIMIT); the outgoing one is
  // destroyed once its successor shows. Unsafe/tool pages navigate fresh.
  // The address bar keeps the page's
  // own path (history.pushState). The frame streams its own regions from the
  // daemon; the shell streams the rail alone.
  //
  // Messages between the shell and its frames are UI control, plus the
  // few small answers a shell surface needs from its active frame (the
  // daemon bridge, the orphan terminals). Each is an object whose wsShell field names its kind; a receiver
  // takes one only from its own origin, the shell only from one of its
  // frames and a frame only from its parent (message, below, checks the
  // shape):
  //
  //   frame to shell
  //     head    {html, qs, pad, top, side?}  the header the shell shows for
  //             the frame: html its head region's markup (null when the page
  //             keeps its own header), qs its search slot's markup, pad its
  //             header's right padding, top its header's height (px), and side
  //             its centered-stage horizontal inset when any
  //     title   {title}               the frame's tab title
  //     nav     {href}                a page the shell frames was picked in
  //                                   the frame (a link, the palette, a
  //                                   spawn): the shell shows it
  //     key     {key}                 a key the shell acts on, pressed in
  //                                   the frame: "rail" (Ctrl+`), "esc"
  //     press   {}                    a pointer went down in the frame: the
  //                                   shell's open rail popover or menu
  //                                   closes (a click in a frame never
  //                                   reaches the shell's own listeners)
  //     layout  {pincol, dim, popover?, popoverOverlap?, toastOverlap?}
  //                                   the frame shows the pinned column,
  //                                   and the alpha of the backdrop it shows
  //                                   over the whole window (0: none), which
  //                                   the shell's rail and header take too;
  //                                   popover lifts the frame for its dropdown
  //     scroll  {y}                   the frame's page scrolled as a whole:
  //                                   the shell's header and rail move along
  //     hash    {hash}                the frame's hash route changed: the
  //                                   address bar takes it
  //     theme   {theme}               the frame's theme was picked
  //     companion-context              the active frame's companion observations
  //     term-list {seq, orphans}      the frame's terminals whose opening
  //                                   session is gone (WsTerm.list), for the
  //                                   shell's Holders popup; seq echoes the
  //                                   request's
  //     onboarding {op, params}       Home's setup and guide card asks the shell to
  //                                   start or stop its live tour, or to open
  //                                   the new-session popover
  //     ready   {hideAck?, swap?}     the frame's script runs; swap 1: it can
  //                                   take another session in place (swap)
  //     swapped {ok, rid}             the frame's answer to swap: ok, it now
  //                                   shows rid; else the shell reloads it
  //     camera-ack {captureId, requestId, rid, gen, ok, reason}
  //                                   outcome of a pinned Apply
  //   shell to frame
  //     shown   {shown}               the frame was shown or hidden: a
  //                                   hidden one holds its region updates,
  //                                   the clock, and tracker reads
  //     search  {}                    open the search palette
  //     overview {}                   toggle the visible board's Overview
  //     git     {}                    toggle the git drawer
  //     ticketmap {}                  toggle the ticket map overlay
  //     files   {}                    toggle the floating board files sheet
  //     menu    {}                    open the session menu (the head's
  //                                   harness chip, which the shell mirrors)
  //     rail-open {}                  the shell opened its rail overlay: close
  //                                   any open store drawer so the frame lowers
  //     sync    {}                    send the header, layout, and title
  //                                   again (the shell's script started)
  //     theme   {theme}               another page picked the theme
  //     settings {layout, input, stageFill?} shell's current choices, independent
  //                                   of whether browser persistence works
  //     rail-layout {width, collapsed} shell's live docked rail width and
  //                                   collapse state for stage/gallery math
  //     companion-gate {active}       enable or release companion observations
  //     companion-entry {float}       the companion entry floats bottom-left:
  //                                   inset the composer clear of it
  //     swap    {rid, path, hash, anchor} show session rid in this frame: the
  //                                   frame fetches its fragment
  //                                   (/s/<rid>/fragment) and swaps it in,
  //                                   one frame for every session (an empty
  //                                   rid cancels a swap in flight)
  //     term-list-req {seq}           list the frame's orphan terminals
  //                                   (answered by term-list)
  //     term-attach {term}            open this terminal (a term-list row) as
  //                                   a card on the frame's page (WsTerm.attach)
  //     onboarding-state {state, id}  the wizard's live tour started, moved,
  //                                   finished, ended, or is unavailable
  //     settings-closed {}            the Settings modal closed: read again
  //                                   what it may have changed (Home's card)
  //     camera-attach {captureId, requestId, rid, gen, spec}
  //                                   final PNG and note for one live composer
  // Frontend-only bound, not a persisted setting or manifest key. Zero keeps
  // the fresh-load path for diagnostics; one destination may be loading.
  // One: only the shown session page stays alive. A session page that
  // answers swap takes the next session in place (no second frame); any
  // other outgoing page stays painted and inert while the next cold-loads,
  // and shPrune destroys it on show.
  var CACHE_LIMIT = 1;
  var KINDS = {
    "rail-drop-drag": { active: "boolean", native: "boolean" },
    ready: {},
    head: { html: "?string", qs: "string", pad: "number", top: "number" },
    title: { title: "string" },
    nav: { href: "string" },
    "settings-close": {},
    "settings-navigate": { href: "string" },
    "settings-section": { section: "string" },
    key: { key: "string" },
    press: {},
    activity: {},
    layout: { pincol: "boolean", dim: "number" },
    scenery: { rid:"string", slotId:"string", op:"string", payload:"record" },
    "scenery-state": { rid:"string", slotId:"string", payload:"record" },
    "scenery-action": { rid:"string", slotId:"string", payload:"record" },
    scroll: { y: "number" },
    hash: { hash: "string" },
    theme: { theme: "string" },
    "badge-style": { badgeStyle: "string" },
    appearance: { fontMessenger: "string" },
    settings: { layout: "string", input: "string" },
    "rail-layout": { width: "number", collapsed: "boolean" },
    "companion-gate": { active: "boolean" },
    "companion-entry": { float: "boolean" },
    "companion-focus": {},
    "companion-packs-changed": {},
    "companion-stage-action": { action: "string" },
    "companion-phone": { state: "string", posture: "string" },
    "companion-context": {
      sessionId: "string", routeKind: "string", harness: "string", model: "string",
      activity: "string", openAskCount: "number", runningSubagents: "number",
      events: "array", landmarks: "record"
    },
    shown: { shown: "boolean" },
    "hidden-ack": { token: "number" },
    search: {},
    overview: {},
    git: {},
    ticketmap: {},
    files: {},
    menu: {},
    "rail-open": {},
    sync: {},
    "jank-stall": { stall: "record" },
    "jank-minor": { durMs: "number", topInvoker: "string" },
    "daemon-bridge-req": { id: "string", op: "string", params: "record" },
    "daemon-bridge-res": { id: "string", ok: "boolean", payload: "?record", error: "?string" },
    "term-list-req": { seq: "number" },
    "term-list": { seq: "number", orphans: "array" },
    "term-attach": { term: "record" },
    onboarding: { op: "string", params: "record" },
    "onboarding-state": { state: "string", id: "string" },
    "workflow-mode-state": { target: "string", worktree: "string", session: "string", effectiveMode: "string", configuredMode: "string", sourceScope: "string", fallback: "boolean", fallbackReason: "string" },
    "settings-closed": {},
    swap: { rid: "string", path: "string", hash: "string", anchor: "string" },
    swapped: { ok: "boolean", rid: "string" },
    "camera-attach": { captureId: "string", requestId: "string", rid: "string", gen: "number", spec: "record" },
    "camera-ack": { captureId: "string", requestId: "string", rid: "string", gen: "number", ok: "boolean", reason: "string" }
  };

  // message returns m when it is a shell message of a known kind whose
  // fields have their types (a "?" type also takes null), else null.
  function message(m) {
    if (!m || typeof m !== "object" || typeof m.wsShell !== "string" || !Object.prototype.hasOwnProperty.call(KINDS, m.wsShell)) return null;
    var want = KINDS[m.wsShell];
    for (var k in want) {
      var t = want[k], v = m[k];
      if (t.charAt(0) === "?") { if (v === null) continue; t = t.slice(1); }
      if (t === "array") { if (!Array.isArray(v)) return null; }
      else if (t === "record") { if (!v || typeof v !== "object" || Array.isArray(v)) return null; }
      else if (typeof v !== t) return null;
    }
    if ("badgeStyle" in m && (typeof m.badgeStyle !== "string" || !/^s[0-7]$/.test(m.badgeStyle))) return null;
    if (/^camera-/.test(m.wsShell) && !camera(m)) return null;
    if (m.wsShell === "layout" && ("toastOverlap" in m && typeof m.toastOverlap !== "boolean" || "popover" in m && typeof m.popover !== "boolean" || "popoverOverlap" in m && typeof m.popoverOverlap !== "boolean")) return null;
    if (m.wsShell === "scenery" || m.wsShell === "scenery-state" || m.wsShell === "scenery-action") {
      if (m.rid.length > 64 || !/^[a-zA-Z0-9_-]{1,96}$/.test(m.slotId)) return null;
      var p = m.payload;
      if (m.wsShell === "scenery") {
        if (!["presentation","weather","pointer","reseed","unregister","drag"].includes(m.op)) return null;
        if (m.op === "presentation") {
          if (typeof p.on !== "boolean" || typeof p.visible !== "boolean" || !sceneryRect(p.rect) || !sceneryRect(p.clip)) return null;
          if (p.theme !== "dark" && p.theme !== "light") return null;
          for (var key of ["dockHtml","barHtml","dropHtml","webValue","filesValue"]) if (typeof p[key] !== "string" || p[key].length > 131072) return null;
          for (var flag of ["dragging","dropOver","chipAbove","launch","activate"]) if (typeof p[flag] !== "boolean") return null;
          if ("groundId" in p && (typeof p.groundId !== "string" || !/^[a-z][a-z0-9-]{0,31}$/.test(p.groundId))) return null;
        } else if (m.op === "pointer") {
          if (![p.nx,p.ny].every(function (v) {return v === null || typeof v === "number" && Number.isFinite(v) && Math.abs(v) <= 1;})) return null;
        } else if (m.op === "weather" && p.weather !== null && (!p.weather || typeof p.weather !== "object" || Array.isArray(p.weather))) return null;
        else if (m.op === "drag" && typeof p.dragging !== "boolean") return null;
      } else if (m.wsShell === "scenery-action") {
        if (!["launch","toggle","reseed","target","form-open","form-submit","form-cancel","form-input","weather-hint","ground-menu","ground"].includes(p.action)) return null;
        if (p.action === "ground" && (typeof p.ground !== "string" || !/^[a-z][a-z0-9-]{0,31}$/.test(p.ground)) || "open" in p && typeof p.open !== "boolean" || p.menu != null && !["ground","city","weather","season"].includes(p.menu)) return null;
        if (["launch","form-open"].includes(p.action) && (typeof p.tool !== "string" || p.tool.length > 128)) return null;
        if (p.action === "target" && !["session","global"].includes(p.target)) return null;
        if (/^form-(submit|cancel|input)$/.test(p.action) && !["web","files"].includes(p.form)) return null;
        if ("value" in p && (typeof p.value !== "string" || p.value.length > 131072)) return null;
      } else if (!["loading","ready","context-lost","fallback"].includes(p.state) || typeof p.portalOwner !== "string" ||
        typeof p.ready !== "boolean" || typeof p.contextLost !== "boolean" || typeof p.yielded !== "boolean") return null;
    }
    return m;
  }
  // Bound the envelope before dispatch. The composer also validates the
  // complete context tree and projection with boundedWindowCapture.
  function camera(m) {
    if (!/^[a-zA-Z0-9_-]{1,128}$/.test(m.captureId) || !/^[a-zA-Z0-9_-]{1,128}$/.test(m.requestId) ||
        !/^[a-z0-9]{1,64}$/.test(m.rid) || !Number.isSafeInteger(m.gen) || m.gen < 0) return false;
    if (m.wsShell === "camera-ack") return m.ok ? !m.reason : m.reason.length > 0 && m.reason.length <= 128;
    var s = m.spec, r = s.rect, c = s.context, p = s.projection;
    if (s.card !== "window" || s.raster !== "ok" || s.lineage !== null || typeof s.note !== "string" || s.note.length > 65536 ||
        !["ok", "empty", "timeout", "unavailable"].includes(s.lineageState) ||
        typeof Blob === "undefined" || !(s.image instanceof Blob) || s.image.type !== "image/png" ||
        !s.image.size || s.image.size > 10 * 1024 * 1024) return false;
    if (!r || ![r.x, r.y, r.width, r.height].every(function (n) { return Number.isSafeInteger(n) && n >= 0 && n <= 16384; }) ||
        !r.width || !r.height || !c || c.v !== 1 || (c.source !== "main" && c.source !== "secondary") ||
        typeof c.partial !== "boolean" || typeof c.truncated !== "boolean" ||
        !Array.isArray(c.hits) || c.hits.length > 40 || !Array.isArray(c.nodes) || c.nodes.length > c.hits.length * 13) return false;
    if (s.lineageState !== "ok") return p === null;
    return !!p && p.v === 1 && p.method === "intersect" && Array.isArray(p.context) && p.context.length <= 6 &&
      Array.isArray(p.items) && p.items.length <= 5 && (p.center === null || typeof p.center === "string") &&
      typeof p.ancestorsTruncated === "boolean" && typeof p.itemsTruncated === "boolean" && typeof p.budgetTruncated === "boolean";
  }
  function sceneryRect(r) {
    return !!r && ["left","top","width","height"].every(function (k) {return typeof r[k] === "number" && Number.isFinite(r[k]);}) &&
      r.width >= 0 && r.height >= 0 && r.width <= 32768 && r.height <= 32768;
  }

  // sessionInactive is true only on a session page whose session is no longer
  // live (history mode, ended, stopped, archived); it rides companion-context as
  // an optional field, so an older frame that omits it still validates.
  function companionContext(routeKind) {
    return {
      sessionId: "", routeKind: routeKind || "home", harness: "", model: "",
      activity: "idle", openAskCount: 0, runningSubagents: 0, events: [], landmarks: {},
      rightColActive: false, drawerOpen: false, sessionInactive: false
    };
  }

  // SESSION is a session page's path; its reply-id is the daemon's
  // (registry.go ValidReplyID).
  var SESSION = /^\/s\/([a-z0-9]{1,64})$/;

  // framed reads a URL (u, a URL) the shell may frame: {path, hash, rid}
  // for a dashboard page the shell frames on origin (the index, a session
  // page), null for any other (another origin, another route, a query the
  // shell does not pass on). rid is the session's reply-id, empty on the
  // index.
  function framed(u, origin) {
    if (!u || u.origin !== origin) return null;
    var search = u.search || "";
    if (search && search !== "?" && search !== "?frame=1") return null;
    if (u.pathname === "/") return { path: "/", hash: u.hash || "", rid: "" };
    if (u.pathname.indexOf("/w/") === 0 && u.pathname.length > 3) return { path: u.pathname, hash: u.hash || "", rid: "" };
    if (u.pathname === "/insights") return { path: "/insights", hash: u.hash || "", rid: "" };
    var m = SESSION.exec(u.pathname);
    if (m) return { path: u.pathname, hash: u.hash || "", rid: m[1] };
    return null;
  }

  // src is the frame's path for a framed page: its path, ?frame=1, and its
  // hash.
  // anchor (srcAnchor) rides as &anchor=, the daemon's board window hint
  // (frame_window.go boardWindowStart).
  function src(f, anchor) {
    return f.path + (f.path.includes("?") ? "&" : "?") + "frame=1" + (anchor ? "&anchor=" + encodeURIComponent(anchor) : "") + (f.hash || "");
  }
  // srcAnchor is the topic f's session page last stood on: its board card
  // key in sessionStorage (dashboard-board-virtual.js ANCHOR_STORE,
  // "t:<topic>"), else the key kept beside its offset (memo ws.board-offset,
  // "t:<topic>\n<offset>"); "" for none, a non-topic card, or a bad value.
  function srcAnchor(f) {
    var v = null, m = memos["ws.board-offset"];
    if (!f || !f.rid) return "";
    try { v = window.sessionStorage.getItem("ws.dashboard.board-card." + src({ path: f.path })); } catch (e) { v = null; }
    if (typeof v !== "string" && m) {
      v = m.get(f.path);
      v = typeof v === "string" && v.lastIndexOf("\n") > 0 ? v.slice(0, v.lastIndexOf("\n")) : null;
    }
    if (typeof v !== "string" || v.indexOf("t:") !== 0) return "";
    v = v.slice(2);
    return v && v.length <= 256 && !/[\u0000-\u001f]/.test(v) ? v : "";
  }

  // Preserve settings context while leaving unrelated page queries, such
  // as a LAN token on the index URL, out of frames.
  function pagePath(loc) {
    if (loc.pathname !== "/settings") return loc.pathname;
    var query = new URLSearchParams(loc.search);
    query.delete("frame");
    query.delete("modal");
    return "/settings" + (query.size ? "?" + query.toString() : "");
  }

  function settingsFrame(u, origin) {
    if (u.origin !== origin || u.pathname !== "/settings") return null;
    var path = pagePath(u);
    var hash = u.hash || "";
    return {
      href: path + hash,
      src: path + (path.includes("?") ? "&" : "?") + "frame=1&modal=1" + hash
    };
  }

  // settingsHref carries the Settings section tab only when it is not the
  // default (account), so a plain gear link stays section-free.
  function settingsHref(scope, target, worktree, session, section) {
    var query = new URLSearchParams({scope: scope});
    if (target) query.set("target", target);
    if (worktree) query.set("worktree", worktree);
    if (session) query.set("session", session);
    if (section && section !== "account") query.set("section", section);
    return "/settings?" + query.toString();
  }

  // settingsSame reports whether the open /settings href (cur) already shows
  // dest: the same layer and context, and a section only when dest names one.
  // A dest without ?section= (a gear, a scope button on the active layer)
  // never reloads the frame off the tab in use.
  function settingsSame(cur, dest) {
    var a = new URL(cur, "http://x"), b = new URL(dest, "http://x");
    var want = b.searchParams.get("section");
    var have = a.searchParams.get("section") || "account";
    a.searchParams.delete("section");
    b.searchParams.delete("section");
    return a.pathname + a.search + a.hash === b.pathname + b.search + b.hash && (want === null || want === have);
  }

  // settingsSelect records the active Settings section tab: it replaces the
  // page URL's ?section= in place (no history entry, no reload) and tells
  // the hosting shell through post(kind, fields). It posts nothing when the
  // URL already names the section, an absent ?section= naming account.
  function settingsSelect(selection, section, post) {
    selection.section = section;
    var q;
    try { q = new URLSearchParams(location.search || ""); } catch (e) { return; } // no page URL to follow
    if ((q.get("section") || "account") === section) return;
    if (section === "account") q.delete("section");
    else q.set("section", section);
    var qs = q.toString();
    try { history.replaceState(history.state, "", location.pathname + (qs ? "?" + qs : "") + (location.hash || "")); } catch (e) { /* no history API */ }
    post("settings-section", {section: section});
  }

  // settingsView resolves the active dashboard view against a rail model
  // (workspaces: [{project, worktrees: [{path, id}], sessions: [{rid,
  // worktree, live}]}]): a rail-listed session view gives its project,
  // worktree and, while the session is live and bound to a worktree, the
  // session; a worktree view (/w/<path>) gives project and worktree; anything
  // else (home, an unlisted session) is empty. An archived session keeps only
  // its project and worktree, since the backend rejects a session context
  // without a live session.
  function settingsView(model, rid, pathname) {
    var view = {project: "", worktree: "", session: ""};
    (model || []).forEach(function (ws) {
      if (view.project) return;
      var row = rid && (ws.sessions || []).filter(function (s) { return s.rid === rid; })[0];
      if (row) {
        view = {project: ws.project || "", worktree: row.worktree || "", session: row.live && row.worktree ? rid : ""};
        return;
      }
      var path = "";
      if (pathname && pathname.indexOf("/w/") === 0) {
        try { path = decodeURIComponent(pathname.slice(3)); } catch (e) { path = ""; }
      }
      var wt = path && (ws.worktrees || []).filter(function (w) { return w.path === path && w.id; })[0];
      if (wt) view = {project: ws.project || "", worktree: wt.id, session: ""};
    });
    return view;
  }

  // settingsContext picks the {worktree, session} a settings entry (scope,
  // target, worktree, session; a gear's own data or a link's query) opens
  // with. The entry chooses only the initial scope: the active view's context
  // is merged so every scope tab stays reachable, but only when the entry
  // belongs to that view's project and worktree. A foreign entry keeps just
  // its own worktree, never the view's worktree or session.
  function settingsContext(entry, view) {
    var scope = entry.scope || "global", worktree = entry.worktree || "";
    if (entry.session) return {worktree: worktree || (entry.session === view.session ? view.worktree : ""), session: entry.session};
    var project = scope === "project" ? entry.target || "" : "";
    if (scope === "repo" && !worktree) worktree = entry.target || "";
    var ok = (!project || project === view.project) && (!worktree || worktree === view.worktree);
    if (!ok) return {worktree: worktree, session: ""};
    return {worktree: worktree || view.worktree, session: view.session};
  }

  // settingsMerge adds the active view's context to a /settings link that
  // names none (a gear-less entry such as the menu's settings page link or a
  // section shortcut). A link naming a worktree or session is left alone.
  function settingsMerge(u, view) {
    if (u.pathname !== "/settings" || u.searchParams.has("worktree") || u.searchParams.has("session")) return u;
    var scope = u.searchParams.get("scope") || "global", target = u.searchParams.get("target") || "";
    var ctx = settingsContext({scope: scope, target: target, session: scope === "session" ? target : ""}, view);
    var out = new URL(u.href);
    if (ctx.worktree) out.searchParams.set("worktree", ctx.worktree);
    if (ctx.session) out.searchParams.set("session", ctx.session);
    return out;
  }

  function settingsScopeHref(scope, selection, projectForWorktree, rememberedProject) {
    var ctx = selection.context;
    var project = ctx.worktree ? projectForWorktree(ctx.worktree) :
      selection.scope === "project" ? selection.target : rememberedProject;
    var target = {project: project, repo: ctx.worktree, session: ctx.session}[scope];
    if (scope === selection.scope && selection.target) target = selection.target;
    if (["project", "repo", "session"].includes(scope) && !target) return "";
    var href = settingsHref(scope, target, ctx.worktree, ctx.session, selection.section);
    // A project-origin selection carries no inspection context. Its edit
    // target stays in browser history until the next rail entry replaces it.
    if (project && !ctx.worktree && scope !== "project") {
      href += "#" + new URLSearchParams({project: project}).toString();
    }
    return href;
  }

  function railDoc(doc) {
    if (doc && typeof doc.querySelector === "function") return doc;
    try { return window.parent && window.parent.document; } catch (e) { return null; }
  }

  function railProjectForWorktree(doc, worktree) {
    var root = railDoc(doc);
    if (!root || !worktree) return "";
    var gears = root.querySelectorAll('.rail [data-settings-worktree], .rail [data-scope-entry="repo"][data-settings-target]');
    for (var i = 0; i < gears.length; i++) {
      var g = gears[i];
      var wt = g.dataset && (g.dataset.settingsWorktree || g.dataset.settingsTarget) || "";
      if (wt !== worktree) continue;
      var ws = g.closest && g.closest(".rws");
      var proj = ws && ws.querySelector('.wsbar [data-scope-entry="project"]');
      if (proj && proj.dataset && proj.dataset.settingsTarget) return proj.dataset.settingsTarget;
    }
    return "";
  }

  function railWorkspaceFromSection(ws, worktree) {
    if (!ws) return {target: "", name: "", worktree: worktree || ""};
    var proj = ws.querySelector('.wsbar [data-scope-entry="project"]');
    var target = proj && proj.dataset && proj.dataset.settingsTarget || "";
    var nm = ws.querySelector(".wsbar .nm");
    var name = nm && nm.textContent ? nm.textContent.trim() : "";
    var wt = worktree || "";
    if (!wt) {
      var repo = ws.querySelector('.rwt [data-scope-entry="repo"][data-settings-target]');
      if (repo && repo.dataset && repo.dataset.settingsTarget) wt = repo.dataset.settingsTarget;
    }
    if (!wt) {
      var bound = ws.querySelector("[data-settings-worktree]");
      if (bound && bound.dataset && bound.dataset.settingsWorktree) wt = bound.dataset.settingsWorktree;
    }
    return {target: target, name: name, worktree: wt};
  }

  function railWorkspaceInfo(doc, target, worktree) {
    var root = railDoc(doc);
    if (!root) return {target: target || "", name: "", worktree: worktree || ""};
    var projTarget = target || (worktree ? railProjectForWorktree(root, worktree) : "");
    if (!projTarget) return {target: "", name: "", worktree: worktree || ""};
    var sections = root.querySelectorAll(".rail .rws");
    for (var i = 0; i < sections.length; i++) {
      var proj = sections[i].querySelector('.wsbar [data-scope-entry="project"]');
      if (proj && proj.dataset && proj.dataset.settingsTarget === projTarget) {
        return railWorkspaceFromSection(sections[i], worktree);
      }
    }
    return {target: projTarget, name: "", worktree: worktree || ""};
  }

  function railActiveWorkspace(doc) {
    var root = railDoc(doc);
    if (!root) return {target: "", name: "", worktree: ""};
    var activeRow = root.querySelector('.rail .rws .rs.cur, .rail .rws .rs[data-active="1"]');
    var activeWt = !activeRow ? root.querySelector(".rail .rws .wthd.worktree-selected") : null;
    var anchor = activeRow || activeWt;
    var ws = anchor && anchor.closest ? anchor.closest(".rws") : root.querySelector(".rail .rws");
    return railWorkspaceFromSection(ws, "");
  }

  // alpha reads a computed CSS colour's alpha: 1 when opaque, the fourth /
  // slash-separated alpha component when present (including CSS Color 4
  // color(srgb ... / 0.88) from color-mix()), and 0 for anything else
  // (transparent, none).
  function alpha(c) {
    var s = String(c || "").trim();
    var m = /^rgba?\(([^)]*)\)$/.exec(s);
    if (m) {
      var parts = m[1].split(/[\s,/]+/).filter(Boolean);
      if (parts.length < 4) return 1;
      var a = parts[3], v = a.charAt(a.length - 1) === "%" ? parseFloat(a) / 100 : parseFloat(a);
      return isFinite(v) ? Math.max(0, Math.min(1, v)) : 0;
    }
    var fn = /^(color|oklab|oklch|lab|lch)\(([^)]*)\)$/i.exec(s);
    if (!fn) return 0;
    var slash = fn[2].split("/");
    if (slash.length > 2) return 0;
    var chans = slash[0].trim().split(/\s+/).filter(Boolean);
    var minChans = fn[1].toLowerCase() === "color" ? 4 : 3;
    if (chans.length < minChans) return 0;
    if (slash.length < 2) return 1;
    var ca = slash[1].trim();
    if (!/^[+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?%?$/i.test(ca)) return 0;
    var cv = ca.charAt(ca.length - 1) === "%" ? parseFloat(ca) / 100 : parseFloat(ca);
    return isFinite(cv) ? Math.max(0, Math.min(1, cv)) : 0;
  }

  // memo(name, maxEntries, maxSize) is a named in-memory LRU on this
  // window, never persisted. A framed session page uses its top shell's
  // (window.top.WsShell), so what it holds outlives a frame the shell
  // evicts past CACHE_LIMIT: hydrated topic history and board card
  // heights. Values are strings or numbers, or tables made here (table),
  // so nothing keeps an evicted frame's realm alive. size(value) weighs an
  // entry against maxSize (a string's length by default).
  var memos = {};
  function memo(name, maxEntries, maxSize) {
    if (memos[name]) return memos[name];
    var map = new Map(), total = 0;
    function weigh(v) { return typeof v === "string" ? v.length : 1; }
    function drop(k) { if (map.has(k)) { total -= map.get(k).size; map.delete(k); } }
    var m = {
      get: function (k) {
        if (!map.has(k)) return undefined;
        var e = map.get(k);
        map.delete(k); map.set(k, e);
        return e.value;
      },
      set: function (k, v) {
        var size = weigh(v);
        drop(k);
        if (maxSize && size > maxSize) return;
        map.set(k, { value: v, size: size }); total += size;
        while (map.size > maxEntries || maxSize && total > maxSize) drop(map.keys().next().value);
      },
      delete: drop,
      // table returns the Map stored under k, made in this realm when absent.
      table: function (k) {
        var t = m.get(k);
        if (!(t instanceof Map)) { t = new Map(); m.set(k, t); }
        return t;
      },
      size: function () { return map.size; }
    };
    memos[name] = m;
    return m;
  }

  window.WsShell = { message: message, companionContext: companionContext, framed: framed, src: src, srcAnchor: srcAnchor, pagePath: pagePath, settingsFrame: settingsFrame, settingsHref: settingsHref, settingsSame: settingsSame, settingsSelect: settingsSelect, settingsView: settingsView, settingsContext: settingsContext, settingsMerge: settingsMerge, settingsScopeHref: settingsScopeHref, railProjectForWorktree: railProjectForWorktree, railWorkspaceInfo: railWorkspaceInfo, railActiveWorkspace: railActiveWorkspace, alpha: alpha, cacheLimit: CACHE_LIMIT, memo: memo };
})();
