  // --- unbootstrapped-repository prompt -----------------------------------------
  // An inline card in #convo offers the lead-bootstrap playbook when this
  // hosted lead's git repository holds no ws workflow. The daemon decides
  // (GET bootstrap-prompt: lead gate, repo, dismissal, cached file check) and
  // names how a start is sent: the playbook command where the host adapter
  // lists it, else a plain message (Codex lists no playbook commands). The page
  // asks on load, after a git region swap (a bootstrap changes the badge), and
  // when the tab becomes visible: it never polls, and the daemon answers from
  // memory unless its file cache was dropped. "Later" and a start mute the
  // card for this tab only (sessionStorage, keyed by the session); "Don't ask
  // for this repo" is the daemon's persisted dismissal.
  var bpState = { card: null, busy: false, again: false, sending: false, muted: false, answer: null, timer: 0 };
  function bpStoreKey() { return "wsBootstrapPrompt:" + rid; }
  function bpMuted() {
    if (bpState.muted) return true;
    try { return window.sessionStorage.getItem(bpStoreKey()) === "1"; } catch (e) { return false; }
  }
  function bpMute() {
    bpState.muted = true;
    try { window.sessionStorage.setItem(bpStoreKey(), "1"); } catch (e) { /* in-memory mute still holds */ }
  }
  function bpRemove() {
    if (bpState.card && bpState.card.parentNode) bpState.card.remove();
    bpState.card = null;
  }
  function bpFetch(fresh, done) {
    fetch("/s/" + rid + "/bootstrap-prompt" + (fresh ? "?fresh=1" : ""), { credentials: "same-origin", cache: "no-store" })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (v) { done(v); }, function () { done(null); });
  }
  // bpCheck asks the daemon and draws or removes the card; a failed read
  // changes nothing, and a check asked for during one runs once after it.
  function bpCheck(fresh) {
    if (!hostedPage || !window.fetch || bpMuted()) { bpRemove(); return; }
    if (bpState.busy) { bpState.again = true; return; }
    bpState.busy = true;
    bpFetch(fresh, function (v) {
      bpState.busy = false;
      if (v) bpState.answer = v;
      if (v && v.show && !bpMuted()) bpShow();
      else if (v) bpRemove();
      if (bpState.again) { bpState.again = false; bpCheck(false); }
    });
  }
  function bpSchedule() {
    clearTimeout(bpState.timer);
    bpState.timer = setTimeout(function () { bpCheck(false); }, 400);
  }
  function bpButtons(card) { return card.querySelectorAll("button"); }
  function bpBusy(card, on) { bpButtons(card).forEach(function (b) { b.disabled = on; }); }
  function bpButton(cls, key, onClick) {
    var b = doc.createElement("button");
    b.type = "button";
    b.className = cls;
    b.textContent = wsT(key);
    b.addEventListener("click", onClick);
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
  function bpLater() { bpMute(); bpRemove(); }
  // bpStart mutes at once so a second click cannot send twice, asks the
  // daemon afresh (the repo may have been bootstrapped, or the command list
  // changed, since the card drew), and sends by the way it names.
  function bpStart() {
    if (bpState.sending) return;
    bpState.sending = true;
    if (bpState.card) bpBusy(bpState.card, true);
    bpMute();
    bpFetch(true, function (v) {
      bpState.sending = false;
      bpRemove();
      v = v || bpState.answer;
      if (!v || !v.show) return;
      if (v.mode === "command" && window.wsComposerRunCommand) window.wsComposerRunCommand(v.command);
      else if (v.message && window.wsComposerSendPlain) window.wsComposerSendPlain(v.message);
    });
  }
  function bpDismiss() {
    if (bpState.sending) return;
    var card = bpState.card;
    if (card) bpBusy(card, true);
    fetch("/s/" + rid + "/bootstrap-prompt/dismiss", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: "{}"
    }).then(function (r) {
      if (r.ok) { bpMute(); bpRemove(); return; }
      return r.text().then(function (s) { throw new Error(s.trim() || "HTTP " + r.status); });
    }).catch(function (e) {
      if (card) bpBusy(card, false);
      noteWarn(wsT("js.send.fail", e && e.message ? e.message : wsT("js.post.unreachable")));
    });
  }
  if (hostedPage && window.fetch) {
    var bpGit = region("git");
    if (bpGit && window.MutationObserver) new MutationObserver(bpSchedule).observe(bpGit, { childList: true });
    doc.addEventListener("visibilitychange", function () { if (!doc.hidden) bpSchedule(); });
    bpSchedule();
  }
