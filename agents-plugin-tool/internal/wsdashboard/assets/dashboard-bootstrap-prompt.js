  // --- unbootstrapped-project prompt --------------------------------------------
  // An inline card in #convo offers the lead-bootstrap playbook when this
  // hosted lead's project folder (a git repository or a plain folder) holds no
  // ws workflow. The daemon decides
  // (GET bootstrap-prompt: lead gate, project, dismissal, cached file check) and
  // names how a start is sent: the playbook command where the host adapter
  // lists it, else a plain message (Codex lists no playbook commands). The page
  // asks on load, after a git region swap (a bootstrap changes the badge), when
  // the tab becomes visible, and, while the card shows, afresh after a
  // conversation change (r-entries / r-convlive, at most one per bpFreshGap):
  // it never polls, and the daemon answers from memory unless its file cache
  // was dropped. "Later" and a sent start mute the
  // card for this tab only (sessionStorage, keyed by the session); "Don't ask
  // for this project" is the daemon's persisted dismissal.
  function bpNewState() { return { card: null, cardSig: "", busy: false, again: false, againFresh: false, sending: false, muted: false, mutedScope: "", answer: null, timer: 0, wantFresh: false, lastFresh: 0 }; }
  var bpState = bpNewState(), bpEpoch = 0, bpObservers = [];
  function bpCurrent() {
    var originRid = rid, epoch = bpEpoch;
    return function () { return originRid === rid && epoch === bpEpoch; };
  }
  function bpStoreKey(originRid) { return "wsBootstrapPrompt:" + originRid; }
  function bpFormatVersion(v) {
    if (typeof v === "number" && isFinite(v) && v >= 0) {
      var s = String(Math.floor(v));
      while (s.length < 4) s = "0" + s;
      return "v" + s;
    }
    return v ? String(v) : "";
  }
  function bpNormScope(scope) {
    return scope === "1" ? "missing" : (scope || "");
  }
  function bpScopeKey(v) {
    return v && v.kind === "stale" ? "stale:" + (v.shipped_version || "") : "missing";
  }
  function bpReadStoredMute(originRid) {
    try { return window.sessionStorage.getItem(bpStoreKey(originRid)); } catch (e) { return null; }
  }
  function bpMuted(v) {
    if (!v) return false;
    var scope = bpScopeKey(v);
    return bpNormScope(bpState.mutedScope) === scope || bpNormScope(bpReadStoredMute(rid)) === scope;
  }
  function bpMute(originRid, scope) {
    if (originRid !== rid) return;
    bpState.muted = true;
    bpState.mutedScope = bpNormScope(scope) || "missing";
    try { window.sessionStorage.setItem(bpStoreKey(originRid), bpState.mutedScope); } catch (e) { /* in-memory mute still holds */ }
  }
  function bpRemove() {
    if (bpState.card && bpState.card.parentNode) bpState.card.remove();
    bpState.card = null;
    bpState.cardSig = "";
  }
  function bpFetch(fresh, done) {
    var originRid = rid, current = bpCurrent();
    fetch("/s/" + originRid + "/bootstrap-prompt" + (fresh ? "?fresh=1" : ""), { credentials: "same-origin", cache: "no-store" })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (v) { if (current()) done(v); }, function () { if (current()) done(null); });
  }
  // bpCheck asks the daemon and draws or removes the card; a failed read
  // changes nothing, and a check asked for during one runs once after it.
  function bpCheck(fresh) {
    if (!hostedPage || !window.fetch) { bpRemove(); return; }
    if (bpState.busy) { bpState.again = true; bpState.againFresh = bpState.againFresh || Boolean(fresh); return; }
    bpState.busy = true;
    bpFetch(fresh, function (v) {
      bpState.busy = false;
      if (v) bpState.answer = v;
      if (v && v.show && !bpMuted(v)) bpShow();
      else if (v) bpRemove();
      if (bpState.again) {
        var f = bpState.againFresh;
        bpState.again = false;
        bpState.againFresh = false;
        bpCheck(f);
      }
    });
  }
  // bpSchedule debounces a check. A fresh one (the daemon re-reads the disk)
  // is also spaced bpFreshGap apart, so a streaming turn cannot turn into a
  // file touch per update; a plain one rides on the daemon's cache.
  var bpFreshGap = 5000;
  function bpSchedule(fresh) {
    if (fresh === true) bpState.wantFresh = true;
    if (typeof sessionAuxiliaryReady === "function" && !sessionAuxiliaryReady("bootstrap", function () { bpSchedule(); }, !!bpState.card)) return;
    clearTimeout(bpState.timer);
    var wait = 400;
    if (bpState.wantFresh) wait = Math.max(wait, bpState.lastFresh + bpFreshGap - Date.now());
    var current = bpCurrent();
    bpState.timer = setTimeout(function () {
      if (!current()) return;
      bpState.timer = 0;
      var f = bpState.wantFresh;
      bpState.wantFresh = false;
      if (f) bpState.lastFresh = Date.now();
      bpCheck(f);
    }, wait);
  }
  // bpWatch runs on a conversation change (a new entry, a turn's live region):
  // while the card shows, a manual /lead-bootstrap or a finished turn may have
  // bootstrapped the repo without touching the git badge, so ask afresh.
  function bpWatch() { if (bpState.card && bpState.card.parentNode) bpSchedule(true); }
  function bpButtons(card) { return card.querySelectorAll("button"); }
  function bpBusy(card, on) { bpButtons(card).forEach(function (b) { b.disabled = on; }); }
  function bpButton(cls, label, onClick) {
    var b = doc.createElement("button");
    b.type = "button";
    b.className = cls;
    b.textContent = label;
    var current = bpCurrent();
    b.addEventListener("click", function () { if (current()) onClick(); });
    return b;
  }
  function bpShow() {
    var convo = $("convo"), v = bpState.answer;
    if (!convo) return;
    var stale = Boolean(v && v.kind === "stale");
    var inst = v && typeof v.installed_version === "number" ? String(v.installed_version) : "";
    var sig = bpScopeKey(v) + ":" + inst;
    if (bpState.card && bpState.card.parentNode) {
      if (bpState.cardSig === sig) return;
      bpRemove();
    }
    var installedTag = bpFormatVersion(v && v.installed_version);
    var shippedTag = bpFormatVersion(v && v.shipped_version);
    var titleText = stale ? wsT("js.bootstrap.stale.title") : wsT("js.bootstrap.title");
    var bodyText = stale ? wsT("js.bootstrap.stale.body", installedTag, shippedTag) : wsT("js.bootstrap.body");
    var startText = stale ? wsT("js.bootstrap.stale.start") : wsT("js.bootstrap.start");
    var dismissText = stale ? wsT("js.bootstrap.stale.dismiss", shippedTag) : wsT("js.bootstrap.dismiss");
    var card = doc.createElement("div"), head = doc.createElement("div"), body = doc.createElement("div"), acts = doc.createElement("div");
    card.className = "bpcard";
    card.setAttribute("role", "region");
    card.setAttribute("data-kind", stale ? "stale" : "missing");
    card.setAttribute("aria-label", titleText);
    head.className = "bph";
    head.textContent = titleText;
    body.className = "bpb";
    body.textContent = bodyText;
    acts.className = "bpa";
    acts.appendChild(bpButton("bp-go", startText, bpStart));
    acts.appendChild(bpButton("bp-later", wsT("js.bootstrap.later"), bpLater));
    acts.appendChild(bpButton("bp-hide", dismissText, bpDismiss));
    card.appendChild(head);
    card.appendChild(body);
    card.appendChild(acts);
    bpState.card = card;
    bpState.cardSig = sig;
    convo.insertBefore(card, $("qcbox") || null);
  }
  function bpLater() { bpMute(rid, bpScopeKey(bpState.answer)); bpRemove(); }
  // bpStart disables the buttons at once so a second click cannot send twice,
  // asks the daemon afresh (the repo may have been bootstrapped, or the
  // command list changed, since the card drew), and sends by the way it names.
  // Only a send that really ran mutes the tab and removes the card; when none
  // could run, the buttons come back, the user is told, and the card stays.
  function bpStart() {
    if (bpState.sending) return;
    var originRid = rid;
    bpState.sending = true;
    if (bpState.card) bpBusy(bpState.card, true);
    bpFetch(true, function (v) {
      bpState.sending = false;
      v = v || bpState.answer;
      if (v && !v.show) { bpRemove(); return; }
      var sent = false;
      try {
        if (v && v.mode === "command" && v.command && window.wsComposerRunCommand) { window.wsComposerRunCommand(v.command); sent = true; }
        else if (v && v.mode !== "command" && v.message && window.wsComposerSendPlain) { window.wsComposerSendPlain(v.message); sent = true; }
      } catch (e) { sent = false; }
      if (sent) { bpMute(originRid, bpScopeKey(v)); bpRemove(); return; }
      if (bpState.card) bpBusy(bpState.card, false);
      noteWarn(wsT("js.send.fail", wsT("js.post.unreachable")));
    });
  }
  function bpDismiss() {
    if (bpState.sending) return;
    var card = bpState.card, originRid = rid, current = bpCurrent(), v = bpState.answer;
    var scope = bpScopeKey(v);
    var payload = v && v.kind === "stale" ? JSON.stringify({ kind: "stale", shipped_version: v.shipped_version || 0 }) : "{}";
    bpState.sending = true;
    if (card) bpBusy(card, true);
    fetch("/s/" + originRid + "/bootstrap-prompt/dismiss", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: payload
    }).then(function (r) {
      if (!current()) return;
      bpState.sending = false;
      if (r.ok) { bpMute(originRid, scope); bpRemove(); return; }
      return r.text().then(function (s) { throw new Error(s.trim() || "HTTP " + r.status); });
    }).catch(function (e) {
      if (!current()) return;
      bpState.sending = false;
      if (card) bpBusy(card, false);
      noteWarn(wsT("js.send.fail", e && e.message ? e.message : wsT("js.post.unreachable")));
    });
  }
  function bpObserve(el, fn) {
    if (!el || !window.MutationObserver) return;
    var current = bpCurrent(), observer = new window.MutationObserver(function () { if (current()) fn(); });
    observer.observe(el, { childList: true });
    bpObservers.push(observer);
  }
  function bpBoot() {
    if (!hostedPage || !window.fetch) return;
    var bpGit = region("git");
    bpObserve(bpGit, bpSchedule);
    ["r-entries", "r-convlive"].forEach(function (id) {
      var el = $(id);
      bpObserve(el, bpWatch);
    });
    bpSchedule();
  }
  if (typeof onSessionReset === "function") onSessionReset(function () {
    bpEpoch++;
    clearTimeout(bpState.timer);
    bpObservers.forEach(function (observer) { observer.disconnect(); }); bpObservers = [];
    bpRemove();
    bpState = bpNewState();
  });
  if (typeof onSessionBoot === "function") onSessionBoot(bpBoot);
  doc.addEventListener("visibilitychange", function () { if (!doc.hidden) bpSchedule(); });
  bpBoot();
