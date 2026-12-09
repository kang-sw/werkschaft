  // Closed pages remain nested across board morphs. Every committed prefix
  // carries a tail cursor, including while a later batch is still staged.
  function boardTopicPresent(name) {
    return boardQ("section.topic[data-topic], .closed-slot[data-slot]").some(function (shown) {
      return (shown.getAttribute("data-topic") || shown.getAttribute("data-slot")) === name;
    }) || !!(window.WsCards && window.WsCards.pinnedTopic(name));
  }
  function boardImageStamp() {
    var marker = doc.querySelector('template[data-history-images]');
    return marker && marker.getAttribute('data-history-images');
  }
  function decorateClosed(scope) {
    watchBoard(scope);
    bandBoard(scope);
    if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(scope);
    restoreOpen(scope);
    if (window.wbBindBoard) window.wbBindBoard(scope);
    bindCapsuleNotes(scope);
    if (window.wbAgo) window.wbAgo(scope);
    mermaid(scope);
    math(scope);
  }
  function loadClosed(btn, attempt) {
    if (attempt && attempt.cancelled) return Promise.resolve(false);
    if (!window.fetch || btn.disabled) return;
    btn.disabled = true;
    var from = +btn.getAttribute("data-closed-next"), images = boardImageStamp(), gen = boardSwapGen, session = rid;
    var activeTail = btn;
    var loading = fetch("/s/" + session + "/closed?from=" + from, { credentials: "same-origin", signal: attempt && attempt.controller ? attempt.controller.signal : undefined, cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (res) {
      if ((attempt && attempt.cancelled) || !btn.isConnected || gen !== boardSwapGen || session !== rid || +btn.getAttribute("data-closed-next") !== from) {
        btn.disabled = false; return false;
      }
      if (images !== boardImageStamp()) { btn.disabled = false; return attempt ? false : loadClosed(btn); }
      var page = frag(res.html || "").firstElementChild;
      if (!page) { btn.disabled = false; return false; }
      var pending = q("section.topic[data-topic], .closed-slot[data-slot]", page);
      var tailBtn = q("button.closed-more[data-closed-next]", page).pop() || btn;
      var finalMore = tailBtn === btn ? 0 : (+tailBtn.getAttribute("data-closed-more") || 0);
      pending.forEach(function (t) { t.parentNode.removeChild(t); });
      var committed = 0, mounted = false;
      tailBtn.disabled = true;
      activeTail = tailBtn;
      tailBtn.wbClosedLoad = loading;
      function cursor() {
        var more = finalMore + pending.length;
        tailBtn.setAttribute("data-closed-next", String(from + committed));
        tailBtn.setAttribute("data-closed-more", String(more));
        if (window.wsT) tailBtn.textContent = window.wsT("wb.closed.showmore", more);
      }
      return new Promise(function (resolve, reject) {
        function batch() {
          if ((attempt && attempt.cancelled) || gen !== boardSwapGen || session !== rid || (mounted ? !page.isConnected : !btn.isConnected)) {
            btn.disabled = false; tailBtn.disabled = false; resolve(false); return;
          }
          var kept = boardKeep(), jank = window.WsJank;
          var tok = jank ? jank.begin("board", { op: "closed-topics:batch", count: Math.min(2, pending.length) }, true) : null;
          try {
            if (!mounted) {
              btn.parentNode.replaceChild(page, btn);
              if (tailBtn === btn) page.appendChild(tailBtn);
              mounted = true;
            }
            var scopes = [];
            for (var i = 0; i < 2 && pending.length; i++) {
              var t = pending.shift(), name = t.getAttribute("data-topic") || t.getAttribute("data-slot");
              if (boardTopicPresent(name)) {
                t = doc.createElement("span"); t.className = "closed-slot"; t.hidden = true;
                t.setAttribute("data-slot", name);
              } else if (t.matches("section.topic")) boardPaged[name] = t.cloneNode(true);
              page.insertBefore(t, tailBtn);
              scopes.push(t); committed++;
            }
            cursor();
            scopes.forEach(decorateClosed);
          } catch (e) { tailBtn.disabled = false; reject(e); return; }
          finally { if (kept) kept.h.apply(); if (tok) jank.end(tok); }
          if (pending.length) { requestAnimationFrame(batch); return; }
          tailBtn.disabled = false;
          if (!finalMore) tailBtn.parentNode.removeChild(tailBtn);
          if (window.WsCards) {
            if (window.WsCards.countTopics) window.WsCards.countTopics();
            if (window.WsCards.syncUnheldAsks) window.WsCards.syncUnheldAsks();
          }
          if (window.WsBoardAnchor && window.WsBoardAnchor.settle) window.WsBoardAnchor.settle();
          if (typeof boardDialSync === "function") boardDialSync();
          if (typeof syncWbUpdateItems === "function") syncWbUpdateItems();
          resolve(true);
        }
        requestAnimationFrame(batch);
      });
    }).catch(function () { btn.disabled = false; return false; });
    btn.wbClosedLoad = loading;
    loading.then(function () {
      if (btn.wbClosedLoad === loading) delete btn.wbClosedLoad;
      if (activeTail.wbClosedLoad === loading) delete activeTail.wbClosedLoad;
    });
    return loading;
  }
