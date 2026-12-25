/* Settings -> About: build identity from /api/about and the open-source
 * notices from /api/about/notices. Nothing is fetched at page load. The
 * small identity payload is fetched when the section opens; the notices text
 * (about half a megabyte) is fetched only when the user expands it and is
 * dropped again by teardown() when the section is left, so the page never
 * retains it while About is hidden. In-flight requests abort on teardown. */
(function () {
  "use strict";

  var ABOUT_URL = "/api/about";
  var NOTICES_URL = "/api/about/notices";
  var FILTER_DELAY_MS = 200;
  // One block per markdown heading (#, ##, ###): a filter match keeps the
  // whole package entry together with its license text. Heading-like lines
  // inside ``` fenced license bodies are not boundaries.
  var HEADING = /^#{1,3} /;
  var FENCE = /^ {0,3}```/;
  function splitBlocks(body) {
    var lines = body.split("\n"), blocks = [], cur = [], fenced = false;
    for (var i = 0; i < lines.length; i++) {
      var line = lines[i];
      if (!fenced && HEADING.test(line) && cur.length) {
        blocks.push(cur.join("\n") + "\n");
        cur = [];
      }
      cur.push(line);
      if (FENCE.test(line)) fenced = !fenced;
    }
    if (cur.length) blocks.push(cur.join("\n"));
    return blocks;
  }

  function create(ctx) {
    var el = ctx.el, button = ctx.button, append = ctx.append, tr = ctx.tr;

    var root = el("div", "about-panel");
    root.setAttribute("data-about-panel", "");
    var info = el("section", "about-card about-info");
    info.setAttribute("data-about-info", "");

    var notices = el("section", "about-card about-notices");
    var toggle = button("about-toggle", "", toggleNotices);
    toggle.setAttribute("data-about-notices-toggle", "");
    toggle.setAttribute("aria-controls", "about-notices-body");
    var size = el("span", "about-size");
    var head = append(el("div", "about-card-head"),
      append(el("div", "about-head-left"), el("h3", "about-card-title", tr("js.settings.about.notices_title")), size), toggle);
    var filter = el("input", "about-filter");
    filter.type = "search";
    filter.placeholder = tr("js.settings.about.filter_placeholder");
    filter.setAttribute("aria-label", tr("js.settings.about.filter_placeholder"));
    filter.setAttribute("data-about-filter", "");
    filter.addEventListener("input", scheduleFilter);
    var matchCount = el("span", "about-count");
    matchCount.setAttribute("aria-live", "polite");
    var noticeStatus = el("p", "about-status");
    var noticeRetry = button("about-retry", tr("js.settings.about.retry"), loadNotices);
    var text = el("pre", "about-text");
    text.setAttribute("data-about-notices-text", "");
    text.tabIndex = 0;
    var statusRow = append(el("div", "about-status-row"), noticeStatus, noticeRetry);
    var body = append(el("div", "about-notices-body"), append(el("div", "about-toolbar"), filter, matchCount), statusRow, text);
    body.id = "about-notices-body";
    append(notices, head, body);
    append(root, info, notices);

    var about = null, aboutError = false, aboutCtl = null;
    var fullText = null, blocks = null, lowerBlocks = null, noticeCtl = null, noticeError = false;
    var expanded = false, filterTimer = 0, destroyed = false;

    function isAbort(err) { return !!err && err.name === "AbortError"; }

    function renderInfo() {
      if (!about) {
        var status = el("p", "about-status", tr(aboutError ? "js.settings.about.error" : "js.settings.loading"));
        status.setAttribute("role", aboutError ? "alert" : "status");
        info.replaceChildren(status);
        if (aboutError) info.append(button("about-retry", tr("js.settings.about.retry"), loadAbout));
        return;
      }
      var pill = el("span", "about-pill", about.version ? "v" + about.version : "");
      pill.hidden = !about.version;
      var link = el("a", "about-link", String(about.repository_url || "").replace(/^https?:\/\//, ""));
      link.href = about.repository_url || "";
      link.target = "_blank";
      link.rel = "noopener noreferrer";
      info.replaceChildren(
        append(el("div", "about-title-row"), el("h3", "about-name", about.name || "Werkschaft"), pill),
        append(el("dl", "about-meta"),
          el("dt", "", tr("js.settings.about.version")), el("dd", "about-mono", about.version || "-"),
          el("dt", "", tr("js.settings.about.license")), append(el("dd", ""), el("span", "about-badge", about.license || "")),
          el("dt", "", tr("js.settings.about.repository")), append(el("dd", ""), link)),
        el("p", "about-note", tr("js.settings.about.license_note", about.license || "")));
      link.hidden = !about.repository_url;
    }

    function renderNotices() {
      toggle.textContent = tr(expanded ? "js.settings.about.notices_hide" : "js.settings.about.notices_show");
      toggle.setAttribute("aria-expanded", String(expanded));
      var bytes = about && Number(about.notices_bytes);
      size.textContent = bytes > 0 ? tr("js.settings.about.notices_size", Math.max(1, Math.round(bytes / 1024))) : "";
      size.hidden = !size.textContent;
      body.hidden = !expanded;
      var loading = expanded && !blocks && !noticeError;
      noticeStatus.textContent = noticeError ? tr("js.settings.about.notices_error") : loading ? tr("js.settings.about.notices_loading") : "";
      noticeStatus.setAttribute("role", noticeError ? "alert" : "status");
      statusRow.hidden = !noticeStatus.textContent;
      noticeRetry.hidden = !noticeError;
      filter.disabled = !blocks;
      text.hidden = !blocks;
    }

    async function loadAbout() {
      if (aboutCtl) aboutCtl.abort();
      var ctl = aboutCtl = new AbortController();
      aboutError = false;
      renderInfo();
      try {
        var response = await fetch(ABOUT_URL, {signal: ctl.signal, cache: "no-store"});
        if (!response.ok) throw new Error("about " + response.status);
        var payload = await response.json();
        if (ctl !== aboutCtl) return;
        about = payload || {};
      } catch (err) {
        if (ctl !== aboutCtl || isAbort(err)) return;
        aboutError = true;
      } finally {
        if (ctl === aboutCtl) aboutCtl = null;
      }
      renderInfo();
      renderNotices();
    }

    // The only caller paths are the expand toggle and the notices retry button.
    async function loadNotices() {
      if (noticeCtl) noticeCtl.abort();
      var ctl = noticeCtl = new AbortController();
      noticeError = false;
      renderNotices();
      try {
        var response = await fetch(NOTICES_URL, {signal: ctl.signal, cache: "no-store"});
        if (!response.ok) throw new Error("notices " + response.status);
        var body = await response.text();
        if (ctl !== noticeCtl) return;
        fullText = body;
        blocks = splitBlocks(body);
        lowerBlocks = null;
      } catch (err) {
        if (ctl !== noticeCtl || isAbort(err)) return;
        noticeError = true;
      } finally {
        if (ctl === noticeCtl) noticeCtl = null;
      }
      applyFilter();
      renderNotices();
    }

    function toggleNotices() {
      expanded = !expanded;
      renderNotices();
      if (expanded && !blocks && !noticeCtl) loadNotices();
    }

    function scheduleFilter() {
      clearTimeout(filterTimer);
      filterTimer = setTimeout(function () { filterTimer = 0; applyFilter(); }, FILTER_DELAY_MS);
    }

    function applyFilter() {
      if (!blocks) {
        text.textContent = "";
        matchCount.textContent = "";
        return;
      }
      var query = filter.value.trim().toLowerCase();
      if (!query) {
        if (text.textContent !== fullText) text.textContent = fullText;
        matchCount.textContent = tr("js.settings.about.filter_count", blocks.length, blocks.length);
        return;
      }
      if (!lowerBlocks) lowerBlocks = blocks.map(function (block) { return block.toLowerCase(); });
      var hits = blocks.filter(function (_, i) { return lowerBlocks[i].indexOf(query) >= 0; });
      text.textContent = hits.length ? hits.join("\n") : tr("js.settings.about.filter_empty");
      matchCount.textContent = tr("js.settings.about.filter_count", hits.length, blocks.length);
    }

    // Section opened: fetch the small identity payload once per page.
    function open() {
      if (destroyed) return;
      renderNotices();
      if (!about && !aboutCtl) loadAbout();
      else renderInfo();
    }

    // Section left: abort requests and drop the notices text.
    function teardown() {
      if (!expanded && !aboutCtl && !noticeCtl && fullText === null && !filterTimer) return;
      clearTimeout(filterTimer);
      filterTimer = 0;
      if (aboutCtl) { aboutCtl.abort(); aboutCtl = null; }
      if (noticeCtl) { noticeCtl.abort(); noticeCtl = null; }
      fullText = blocks = lowerBlocks = null;
      noticeError = false;
      expanded = false;
      filter.value = "";
      text.textContent = "";
      matchCount.textContent = "";
      renderNotices();
    }

    function destroy() {
      teardown();
      destroyed = true;
    }

    renderInfo();
    renderNotices();
    return {element: root, open: open, teardown: teardown, destroy: destroy};
  }

  window.WsSettingsAbout = {create: create};
})();
