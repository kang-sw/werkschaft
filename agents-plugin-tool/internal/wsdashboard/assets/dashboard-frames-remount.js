  // A swap re-creates a changed topic's frame (or loads its next one beside
  // the old one, frameGraft), which starts at no height until it posts one;
  // it takes the old frame of the same topic's height meanwhile. A pending
  // next frame's height is not the topic's. A placeholder (mountFrame) keeps
  // and takes a height as its frame does.
  function frameHeights(el) {
    var h = {};
    q(".doc-frame:not(.doc-frame-next)", el).forEach(function (f) {
      if (f.closest && f.closest('.bcard[data-kind="panel"]')) return;
      if (f.style.height) h[f.getAttribute("data-doc")] = f.style.height;
    });
    return h;
  }
  function setFrameHeights(el, h) {
    if (!h) return;
    q(".doc-frame", el).forEach(function (f) {
      if (f.closest && f.closest('.bcard[data-kind="panel"]')) return;
      var k = f.getAttribute("data-doc");
      if (Object.prototype.hasOwnProperty.call(h, k)) f.style.height = h[k];
    });
  }
  function mockupReloadUrl(raw) {
    var s = typeof raw === "string" ? raw.trim() : "";
    if (!s || /[\x00-\x1f\x7f]/.test(s)) return "";
    if (/^https?:\/\//i.test(s) || (s.charAt(0) === "/" && s.charAt(1) !== "/")) return s;
    return "";
  }
  function reloadFrameInPlace(f, url) {
    if (f.getAttribute("src") === url && typeof f.removeAttribute === "function") f.removeAttribute("src");
    f.setAttribute("src", url);
  }
  function remountMockupFrame(f) {
    if (!f || f.nodeType !== 1 || f.tagName !== "IFRAME" || f.isConnected === false) return false;
    var isDocMockup = !!(f.classList && f.classList.contains("doc-frame") && f.classList.contains("mockup-frame") && f.hasAttribute && f.hasAttribute("data-mockup-src"));
    if (isDocMockup) {
      var mockupUrl = mockupReloadUrl(f.getAttribute("data-mockup-src"));
      if (!mockupUrl) return false;
      if (f.wbNext || f.wbOut) {
        reloadFrameInPlace(f, mockupUrl);
        return true;
      }
      var p = unmountFrame(f);
      if (!p) {
        reloadFrameInPlace(f, mockupUrl);
        return true;
      }
      var mounted = mountFrame(p, { manual: true });
      if (mounted && mounted !== p && mounted.tagName === "IFRAME") return true;
      if (p.isConnected && p.parentNode) {
        if (mockupObserver) mockupObserver.unobserve(p);
        if (typeof frameCapRelease === "function") frameCapRelease(p);
        if (typeof frameCapReleasePaused === "function") frameCapReleasePaused(p);
        if (p.style && p.style.height && f.style) f.style.height = p.style.height;
        p.wbScrollCard = null;
        if (f.getAttribute("src") === mockupUrl && typeof f.removeAttribute === "function") f.removeAttribute("src");
        f.setAttribute("src", mockupUrl);
        p.parentNode.replaceChild(f, p);
        convoFrameSwap(p, f);
        if (window.WsPanelCard) window.WsPanelCard.frameLifecycle(f, false);
        trackMockup(f);
        if (window.WsCards && window.WsCards.syncMockupElement) window.WsCards.syncMockupElement(f);
        if (f.contentWindow) {
          frameWins.set(f.contentWindow, f);
          if (typeof virtualStats !== "undefined") virtualStats.frameIndexes++;
        }
        frameCapMount(f);
      } else if (f.isConnected) {
        reloadFrameInPlace(f, mockupUrl);
      }
      return true;
    }
    var isFullscreen = !!(f.classList && f.classList.contains("wsv-fullscreen-frame"));
    if (isFullscreen) {
      var rawFs = f.hasAttribute && f.hasAttribute("data-mockup-src")
        ? f.getAttribute("data-mockup-src")
        : (!f.hasAttribute || !f.hasAttribute("srcdoc") ? f.getAttribute("src") : "");
      var fsUrl = mockupReloadUrl(rawFs);
      if (!fsUrl) return false;
      reloadFrameInPlace(f, fsUrl);
      return true;
    }
    return false;
  }

