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
  function bpNewState() { return { card: null, busy: false, again: false, againFresh: false, sending: false, muted: false, answer: null, timer: 0, wantFresh: false, lastFresh: 0 }; }
  var bpState = bpNewState(), bpEpoch = 0, bpObservers = [];
  function bpCurrent() {
    var originRid = rid, epoch = bpEpoch;
    return function () { return originRid === rid && epoch === bpEpoch; };
  }
  function bpStoreKey(originRid) { return "wsBootstrapPrompt:" + originRid; }
  function bpMuted() {
    if (bpState.muted) return true;
    try { return window.sessionStorage.getItem(bpStoreKey(rid)) === "1"; } catch (e) { return false; }
  }
  function bpMute(originRid) {
    if (originRid !== rid) return;
    bpState.muted = true;
    try { window.sessionStorage.setItem(bpStoreKey(originRid), "1"); } catch (e) { /* in-memory mute still holds */ }
  }
  function bpRemove() {
    if (bpState.card && bpState.card.parentNode) bpState.card.remove();
    bpState.card = null;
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
    if (!hostedPage || !window.fetch || bpMuted()) { bpRemove(); return; }
    if (bpState.busy) { bpState.again = true; bpState.againFresh = bpState.againFresh || Boolean(fresh); return; }
    bpState.busy = true;
    bpFetch(fresh, function (v) {
      bpState.busy = false;
      if (v) bpState.answer = v;
      if (v && v.show && !bpMuted()) bpShow();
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
  function bpButton(cls, key, onClick) {
    var b = doc.createElement("button");
    b.type = "button";
    b.className = cls;
    b.textContent = wsT(key);
    var current = bpCurrent();
    b.addEventListener("click", function () { if (current()) onClick(); });
    return b;
  }
  function bpShow() {
    var convo = $("convo");
    if (!convo || (bpState.card && bpState.card.parentNode)) return;
    var card = doc.createElement("div"), head = doc.createElement("div"), body = doc.createElement("div"), acts = doc.createElement("div");
    card.className = "bpcard";
    card.setAttribute("role", "region");
    card.setAttribute("aria-label", wsT("js.bootstrap.title"));
    head.className = "bph";
    head.textContent = wsT("js.bootstrap.title");
    body.className = "bpb";
    body.textContent = wsT("js.bootstrap.body");
    acts.className = "bpa";
    acts.appendChild(bpButton("bp-go", "js.bootstrap.start", bpStart));
    acts.appendChild(bpButton("bp-later", "js.bootstrap.later", bpLater));
    acts.appendChild(bpButton("bp-hide", "js.bootstrap.dismiss", bpDismiss));
    card.appendChild(head);
    card.appendChild(body);
    card.appendChild(acts);
    bpState.card = card;
    convo.insertBefore(card, $("qcbox") || null);
  }
  function bpLater() { bpMute(rid); bpRemove(); }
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
      if (sent) { bpMute(originRid); bpRemove(); return; }
      if (bpState.card) bpBusy(bpState.card, false);
      noteWarn(wsT("js.send.fail", wsT("js.post.unreachable")));
    });
  }
  function bpDismiss() {
    if (bpState.sending) return;
    var card = bpState.card, originRid = rid, current = bpCurrent();
    bpState.sending = true;
    if (card) bpBusy(card, true);
    fetch("/s/" + originRid + "/bootstrap-prompt/dismiss", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: "{}"
    }).then(function (r) {
      if (!current()) return;
      bpState.sending = false;
      if (r.ok) { bpMute(originRid); bpRemove(); return; }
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
