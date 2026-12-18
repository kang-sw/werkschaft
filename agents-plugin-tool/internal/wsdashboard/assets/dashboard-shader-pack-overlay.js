// ShaderPack status overlay shared by the Left companion stage and the gallery
// scenery. The host owns placement; this module owns state and DOM. It writes
// the DOM only when an event changes what it shows, never per frame.
;(function () {
  "use strict";

  var EXCERPT = 2, MAX_ISSUES = 24;

  function translator(win, t) {
    if (typeof t === "function") return t;
    return function (key) {
      return win && typeof win.wsT === "function" ? win.wsT.apply(win, arguments) : key;
    };
  }

  function issueKey(issue) {
    return (issue.file || "") + "\u0000" + (issue.line || "") + "\u0000" + issue.message;
  }

  function create(options) {
    var opts = options || {};
    var win = opts.window || (typeof window !== "undefined" ? window : null);
    var D = opts.document || win.document;
    var t = translator(win, opts.t);
    var reload = typeof opts.reload === "function" ? opts.reload : function () {};
    // Quarantine outlives a new load, so a commit or a pack change hides the
    // banner only when the host reports the engine is drawing again.
    var stillQuarantined = typeof opts.quarantined === "function" ? opts.quarantined : function () { return false; };
    var tracked = null, attempted = null, issues = [], issueRev = null, hidden = false;
    var banner = null, busy = false, disposed = false;

    function el(tag, cls, text) {
      var node = D.createElement(tag);
      if (cls) node.className = cls;
      if (text !== undefined) node.textContent = text;
      return node;
    }

    var root = el("div", "ws-sp-overlay" + (opts.className ? " " + opts.className : ""));
    root.setAttribute("data-shader-pack-overlay", "");
    root.setAttribute("role", "region");
    root.setAttribute("aria-label", t("js.shader_pack.overlay.region"));
    root.hidden = true;
    var frame = el("div", "ws-sp-overlay-frame");
    var card = el("section", "ws-sp-error");
    card.hidden = true;
    var head = el("div", "ws-sp-error-head");
    var summary = el("p", "ws-sp-error-summary");
    summary.setAttribute("role", "alert");
    var hide = el("button", "ws-sp-btn ws-sp-error-hide", t("js.shader_pack.overlay.hide"));
    hide.type = "button";
    hide.addEventListener("click", function () { hidden = true; render(); });
    head.append(summary, hide);
    var list = el("ol", "ws-sp-error-list");
    list.tabIndex = 0;
    list.setAttribute("aria-label", t("js.shader_pack.overlay.issues"));
    card.append(head, list);
    var strip = el("div", "ws-sp-banner");
    strip.hidden = true;
    var note = el("p", "ws-sp-banner-text");
    note.setAttribute("role", "status");
    var button = el("button", "ws-sp-btn ws-sp-banner-reload", t("js.shader_pack.overlay.reload"));
    button.type = "button";
    button.addEventListener("click", function () {
      if (busy || !banner) return;
      busy = true; render();
      try { reload(); } catch (_) { busy = false; render(); }
    });
    strip.append(note, button);
    frame.append(card, strip);
    root.append(frame);

    function isDev() { return !!tracked && tracked.layer === "dev"; }
    function matches(id) { return !tracked || id === undefined || id === tracked.id; }

    function excerpt(issue) {
      var src = attempted, file = issue.file, line = Number(issue.line);
      if (!src || !file || !(line >= 1) || issue.rev === undefined || src.rev !== issue.rev) return null;
      if (tracked && (src.id !== tracked.id || src.layer !== tracked.layer)) return null;
      var text = src.text && Object.prototype.hasOwnProperty.call(src.text, file) ? src.text[file] : null;
      if (typeof text !== "string") return null;
      var lines = text.split(/\r?\n/);
      if (lines.length > 1 && lines[lines.length - 1] === "") lines.pop();
      if (line > lines.length) return null;
      var pre = el("pre", "ws-sp-excerpt");
      pre.setAttribute("aria-label", t("js.shader_pack.overlay.excerpt", file, line));
      var from = Math.max(1, line - EXCERPT), to = Math.min(lines.length, line + EXCERPT);
      var width = String(to).length;
      for (var n = from; n <= to; n++) {
        var row = el("span", "ws-sp-line" + (n === line ? " is-error" : ""));
        if (n === line) row.setAttribute("data-error-line", "");
        var gutter = el("span", "ws-sp-gutter", String(n).padStart(width, " "));
        gutter.setAttribute("aria-hidden", "true");
        row.append(gutter, el("span", "ws-sp-code", lines[n - 1]));
        pre.append(row);
      }
      return pre;
    }

    function render() {
      if (disposed) return;
      var showErrors = isDev() && issues.length > 0 && !hidden;
      card.hidden = !showErrors;
      if (showErrors) {
        summary.textContent = t("js.shader_pack.overlay.error_summary", tracked.id, issues.length);
        var rows = issues.map(function (issue) {
          var item = el("li", "ws-sp-issue");
          var where = issue.file ? issue.file + (issue.line ? ":" + issue.line : "") : "";
          if (where) item.append(el("span", "ws-sp-issue-at", where));
          item.append(el("span", "ws-sp-issue-msg", issue.message));
          var code = excerpt(issue);
          if (code) item.append(code);
          return item;
        });
        list.replaceChildren.apply(list, rows);
      } else list.replaceChildren();
      strip.hidden = !banner;
      if (banner) {
        note.textContent = t(busy ? "js.shader_pack.overlay.reloading"
          : banner === "slow-frames" ? "js.shader_pack.overlay.quarantine_slow" : "js.shader_pack.overlay.quarantine_context");
      }
      button.disabled = busy;
      button.setAttribute("aria-busy", busy ? "true" : "false");
      root.hidden = !showErrors && !banner;
    }

    function addIssues(next, rev) {
      if (rev !== undefined && rev !== issueRev) { issues = []; issueRev = rev; }
      var seen = new Set(issues.map(issueKey)), added = false;
      next.forEach(function (issue) {
        if (!issue || typeof issue.message !== "string" || issues.length >= MAX_ISSUES) return;
        var entry = { file: issue.file, line: issue.line, message: issue.message, rev: rev };
        var key = issueKey(entry);
        if (seen.has(key)) return;
        seen.add(key); issues.push(entry); added = true;
      });
      if (added) hidden = false;
    }

    function reset() {
      issues = []; issueRev = null; hidden = false; banner = null; busy = false; attempted = null;
    }

    return {
      element: root,
      // Identity is {id, layer, rev} or null. A new id or layer drops all state;
      // a new revision keeps errors visible until that revision commits.
      track: function (identity) {
        var next = identity ? { id: identity.id, layer: identity.layer, rev: identity.rev } : null;
        if (disposed || (next && tracked && next.id === tracked.id && next.layer === tracked.layer && next.rev === tracked.rev)) return;
        if (!next || !tracked || next.id !== tracked.id || next.layer !== tracked.layer) {
          var kept = banner && stillQuarantined() ? banner : null;
          reset(); banner = kept;
        }
        tracked = next;
        render();
      },
      // The source handed to the engine, kept for line excerpts of its errors.
      source: function (src) { attempted = src || null; },
      event: function (event) {
        if (disposed || !event) return;
        if (event instanceof Error || (typeof event.message === "string" && !event.type)) {
          if (isDev()) { addIssues([{ message: String(event.message) }]); render(); }
          return;
        }
        if (event.type === "error" && event.event) {
          var feed = event.event;
          if (isDev() && feed.id === tracked.id && typeof feed.message === "string") {
            addIssues([{ file: feed.file, message: feed.message }]); render();
          }
          return;
        }
        if (!matches(event.id)) return;
        if (event.type === "reload-no-source") {
          busy = false; banner = null;
        } else if (event.type === "committed") {
          issues = []; issueRev = null; hidden = false; busy = false;
          if (banner && !stillQuarantined()) banner = null;
        } else if (event.type === "error") {
          busy = false;
          if (isDev() && event.layer === "dev") addIssues(event.issues || [], event.rev);
        } else if (event.type === "quarantine") {
          banner = event.reason === "slow-frames" ? "slow-frames" : "context-loss"; busy = false;
        } else return;
        render();
      },
      state: function () {
        return { tracked: tracked, issues: issues.length, errorVisible: !card.hidden, banner: banner, busy: busy };
      },
      clear: function () { tracked = null; reset(); render(); },
      dispose: function () {
        if (disposed) return;
        tracked = null; reset(); render(); disposed = true;
        if (root.remove) root.remove();
      }
    };
  }

  var api = { create: create };
  if (typeof window !== "undefined") window.WsShaderPackOverlay = api;
  if (typeof module !== "undefined" && module.exports) module.exports = api;
})();
