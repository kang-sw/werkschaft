/* Latest panel vs immediate prior version. Marks live outside the scrolling
   body; old content is server-sanitized, and overlays live on the page. */
(function () {
  function bind(api) {
    var previous = window.wbBindBoard;
    if (previous && !previous.wbPanelDiffBound) {
      window.wbBindBoard = function (root) { previous(root); api.init(root); };
      window.wbBindBoard.wbPanelDiffBound = true;
    }
  }
  if (window.wbPanelDiff) { bind(window.wbPanelDiff); window.wbPanelDiff.init(document); return; }
  var d = document, active = null, serial = 0, timer = 0, restoring = false, states = new Set();
  var framed = !!d.querySelector('meta[name="wb-doc-key"]'), awaitingBoard = false;
  function t(key) { return window.wsT.apply(window, arguments); }
  function nodes(root) {
    var out = [];
    function visit(n) {
      if (n.nodeType === 1 && (n.matches('script,style,template,.cb-copy,.cb-wrapbtn,.ln') || (root.tagName === 'LI' && n !== root && n.matches('ul,ol')))) return;
      if (n.nodeType === 3) out.push(n);
      for (var c = n.firstChild; c; c = c.nextSibling) visit(c);
    }
    visit(root);
    return out;
  }
  // Wrap only text nodes: emphasis, links, code, and authored markup survive.
  // A diagram or script that changed its own text is left alone.
  function words(root, edits, old) {
    var list = nodes(root), text = list.map(function (n) { return n.data; }).join('');
    var expected = edits.filter(function (e) { return e.k !== (old ? 'new' : 'del'); }).map(function (e) { return e.t; }).join('');
    if (text !== expected) return;
    var pos = 0, ops = [];
    edits.forEach(function (e) {
      if (e.k === 'del' && !old) ops.push({ start: pos, end: pos, text: e.t, tag: 'del' });
      else if (e.k !== (old ? 'new' : 'del')) {
        if (e.k !== 'equal') ops.push({ start: pos, end: pos + e.t.length, tag: old ? 'del' : 'ins' });
        pos += e.t.length;
      }
    });
    var offsets = [], offset = 0;
    list.forEach(function (n) { offsets.push(offset); offset += n.length; });
    ops.reverse().forEach(function (op) {
      for (var i = list.length - 1; i >= 0; i--) {
        var n = list[i], from = offsets[i], to = from + n.length;
        // Keep structural whitespace in the offsets, but never put phrasing
        // elements under a table or list container (they create layout boxes).
        if (n.parentNode.matches('table,thead,tbody,tfoot,tr,colgroup,ul,ol,dl')) continue;
        if (op.start === op.end) {
          if (op.start < from || op.start > to) continue;
          var at = n.splitText(op.start - from), gone = d.createElement('del');
          gone.className = 'pdg-w'; gone.textContent = op.text;
          at.parentNode.insertBefore(gone, at);
          break;
        }
        var a = Math.max(op.start, from), b = Math.min(op.end, to);
        if (a >= b) continue;
        var part = n.splitText(a - from); part.splitText(b - a);
        var wrap = d.createElement(op.tag); wrap.className = op.tag === 'ins' ? 'pdg-ins' : 'pdg-w';
        part.parentNode.insertBefore(wrap, part); wrap.appendChild(part);
      }
    });
  }
  function close(restore) {
    clearTimeout(timer); timer = 0;
    if (!active) return;
    var o = active; active = null;
    window.wsLayoutScheduler.cancelOwner(o);
    o.pop.remove(); o.hit.classList.remove('hot'); o.block.classList.remove('pdg-hot');
    o.hit.setAttribute('aria-expanded', 'false'); o.hit.removeAttribute('aria-controls');
    if (restore && o.hit.isConnected) {
      restoring = true; o.hit.focus(); restoring = false;
    }
  }
  function later(e) {
    var o = active;
    if (!o || (e && e.currentTarget !== o.hit && e.currentTarget !== o.pop)) return;
    clearTimeout(timer);
    timer = setTimeout(function () {
      if (active === o && !o.pinned && !o.pop.contains(d.activeElement) && o.hit !== d.activeElement) close(false);
    }, 160);
  }
  function place(o) {
    var job = { owner: o, key: 'place' };
    window.wsReadPhase(function () {
      if (active !== o || paused()) return;
      var r = o.hit.isConnected && o.hit.getBoundingClientRect();
      if (!r || !r.height) {
        window.wsWritePhase(function () { if (active === o) close(false); }, job);
        return;
      }
      var top = (o.change.k === 'del' ? r.top + r.height / 2 : o.block.getBoundingClientRect().bottom) + window.scrollY + 3;
      if (o.change.k === 'new') top = r.top + window.scrollY;
      var left = window.scrollX + Math.max(8, Math.min(r.right, window.innerWidth - o.pop.offsetWidth - 8));
      window.wsWritePhase(function () {
        if (active !== o || paused()) return;
        if (!o.hit.isConnected) { close(false); return; }
        o.pop.style.left = left + 'px';
        o.pop.style.top = top + 'px';
        o.pop.style.visibility = '';
      }, job);
    }, job);
  }
  function pin(o) {
    o.pinned = true; o.pop.classList.add('pinned');
    var b = o.pop.querySelector('.pin'); if (b) b.setAttribute('aria-pressed', 'true');
  }
  function el(tag, cls, text) {
    var n = d.createElement(tag); n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function button(cls, text, title) {
    var b = el('button', cls, text); b.type = 'button'; b.title = title; b.setAttribute('aria-label', title); return b;
  }
  function label(kind) { return t(kind === 'mod' ? "js.wb.diff.modified" : kind === 'del' ? "js.wb.diff.removed" : "js.wb.diff.added"); }
  function version(v) { return 'v' + v.Version + (v.Stamp ? ' · ' + v.Stamp : v.Clock ? ' ' + v.Clock : ''); }
  function versionNode(v) {
    var node = el('span', '', 'v' + v.Version);
    if (v.Clock) {
      node.append(d.createTextNode(' · '));
      var clock = el('time', 'entry-at', v.Clock);
      if (v.At) clock.setAttribute('datetime', v.At);
      if (v.Ms) clock.setAttribute('data-at', v.Ms);
      if (v.Stamp) { clock.title = v.Stamp; clock.setAttribute('data-stamp', v.Stamp); }
      node.append(clock);
    }
    return node;
  }
  function show(item, pinned) {
    if (!attached(item.state)) return;
    clearTimeout(timer);
    if (framed) return; // An opaque frame cannot place an unclipped overlay.
    if (active && active.hit === item.hit) { if (pinned && item.change.k !== 'new') pin(active); return; }
    if (active && active.pinned && !pinned) return;
    close(false);
    var change = item.change, data = item.state.data, pop;
    if (change.k === 'new') {
      pop = el('div', 'pdg-tip', label('new') + ' · ');
      pop.append(versionNode(data.current));
      pop.setAttribute('role', 'tooltip');
    } else {
      pop = el('div', 'pdg-pop ' + change.k); pop.setAttribute('role', 'dialog');
      var section = t(change.k === 'mod' ? "js.wb.diff.previous" : "js.wb.diff.deleted");
      pop.setAttribute('aria-label', section); pop.tabIndex = -1;
      var head = el('div', 'pdg-ph'), pb = button('pin', '', t("js.wb.diff.pin")), cb = button('close', '×', t("js.wb.diff.close"));
      pb.innerHTML = '<svg class="i" viewBox="0 0 16 16" aria-hidden="true"><path d="M9.8 2.4l3.8 3.8-1.7.8-2.2 2.2.3 2.9-.9.9-5.4-5.4.9-.9 2.9.3 2.2-2.2zM5.9 10.1l-3.3 3.3"/></svg>';
      pb.setAttribute('aria-pressed', 'false');
      var versions = el('span', 'v');
      versions.append(versionNode(data.prior), d.createTextNode(' → '), versionNode(data.current));
      head.append(el('span', 'k', label(change.k)), versions, el('span', 'sp'), pb, cb);
      var content = el('div', 'pdg-pb md'); content.innerHTML = change.old || '';
      if (change.k === 'mod') words(content.firstElementChild || content, change.words || [], true);
      else content.classList.add('wb-pdg-removed');
      if (content.firstElementChild && content.firstElementChild.tagName === 'LI') {
        var ul = d.createElement('ul'); while (content.firstChild) ul.appendChild(content.firstChild); content.appendChild(ul);
      }
      var footer = el('div', 'pdg-pf'), link = el('a', '', t("js.wb.diff.full", data.prior.Version)); link.href = '#' + data.prior.ID;
      footer.append(el('span', 'hint', t("js.wb.diff.hint")), el('span', 'sp'), link);
      pop.append(head, el('div', 'pdg-pl', section), content, footer);
      pb.addEventListener('click', function () {
        if (!active || active.pop !== pop) return;
        if (active.pinned) close(true); else pin(active);
      });
      cb.addEventListener('click', function () { if (active && active.pop === pop) close(true); });
      link.addEventListener('click', function (e) {
        e.preventDefault();
        if (!active || active.pop !== pop) return;
        var id = data.prior.ID; close(false);
        var target = window.wbHistory && window.wbHistory.loadTarget ? window.wbHistory.loadTarget(d, id) : null;
        if (!target) {
          target = d.getElementById(id);
          if (target) {
            var details = target.querySelector('.entry-panel');
            if (details && window.wbPanel) window.wbPanel.setOpen(details, true); else if (details) details.open = true;
            if (window.wbHistory && window.wbHistory.navigate) window.wbHistory.navigate(target, { behavior: "instant" });
            else {
              if (window.WsCards && window.WsCards.activate) window.WsCards.activate(target);
              var anchor = window.WsBoardAnchor, card = anchor && anchor.owner && anchor.owner(target);
              if (card) anchor.select(card, { smooth: false });
              if (target !== card) target.scrollIntoView({ block: 'start', behavior: 'instant' });
            }
          }
        }
        window.location.hash = id;
      });
    }
    pop.style.visibility = 'hidden';
    pop.id = 'pdg-pop-' + (++serial); d.body.appendChild(pop);
    if (window.wbAgo) window.wbAgo(pop);
    item.hit.setAttribute('aria-controls', pop.id); item.hit.setAttribute('aria-expanded', 'true');
    active = { pop: pop, hit: item.hit, block: item.block, change: change, pinned: false };
    item.hit.classList.add('hot'); item.block.classList.add('pdg-hot');
    function stay() { if (active && active.pop === pop) clearTimeout(timer); }
    pop.addEventListener('pointerenter', stay);
    pop.addEventListener('pointerleave', later);
    pop.addEventListener('focusin', stay);
    pop.addEventListener('focusout', later);
    if (pinned && change.k !== 'new') pin(active);
    place(active);
  }
  function isWsViewScript(el) {
    return el && el.tagName === 'SCRIPT' && el.type === 'text/ws-view';
  }
  function refreshEnd(body) {
    Array.from(body.children).forEach(function (el) { el.classList.remove('pdg-end'); });
    var end = body.lastElementChild;
    while (end && (end.classList.contains('pdg-gone') || isWsViewScript(end))) end = end.previousElementSibling;
    if (end) end.classList.add('pdg-end');
  }
  function rebind(sourceEl, mountEl) {
    var body = sourceEl && sourceEl.closest ? sourceEl.closest('.doc-body') : null;
    var state = body && body.wbPanelDiff;
    if (!state) return;
    state.items.forEach(function (item) {
      if (item.source !== sourceEl) return;
      item.block = mountEl; item.pendingMount = false;
      if (item.change.k !== 'del') {
        sourceEl.classList.remove('pdg-b', 'pdg-new', 'pdg-mod');
        mountEl.classList.add('pdg-b', item.change.k === 'mod' ? 'pdg-mod' : 'pdg-new');
      }
    });
    if (state.observer) state.observer.observe(mountEl);
    refreshEnd(state.body); layout(state);
  }
  function attachHit(state, item) {
    var change = item.change, data = state.data;
    var hit = button('pdg-hit ' + change.k, '', label(change.k) + ' · ' + version(data.current));
    hit.setAttribute('aria-label', label(change.k) + ' · ' + version(data.current));
    hit.setAttribute('aria-expanded', 'false');
    if (!framed) {
      hit.removeAttribute('title');
      if (change.k !== 'new') hit.setAttribute('aria-haspopup', 'dialog');
    }
    hit.appendChild(el('span', 'pdg-bar'));
    hit.hidden = true;
    item.hit = hit;
    state.items.push(item);
    state.layer.appendChild(hit);
    hit.addEventListener('pointerenter', function () { show(item, false); });
    hit.addEventListener('pointerleave', later);
    hit.addEventListener('focus', function () { if (!restoring) show(item, false); });
    hit.addEventListener('blur', later);
    hit.addEventListener('click', function () { if (active && active.hit === hit && active.pinned) close(true); else show(item, true); });
    hit.addEventListener('keydown', function (e) {
      if (e.key === 'Tab' && !e.shiftKey && active && active.hit === hit && active.pop.querySelector('button')) {
        e.preventDefault(); pin(active); active.pop.querySelector('button').focus();
      }
    });
    return hit;
  }
  function insertViewGone(entry) {
    var gone = d.createElement('template');
    gone.innerHTML = entry.change.old || '';
    var elements = Array.from(gone.content.children);
    var host = entry.insertHost || (entry.block && entry.block.parentNode);
    if (!host || !elements.length) return [];
    var after = !!entry.change.after;
    var anchor = after ? entry.insertAfter : entry.insertBefore;
    var ref = null;
    if (anchor && anchor.parentNode === host) {
      ref = after ? anchor.nextSibling : anchor;
    }
    var outerRef;
    if (host.matches && host.matches('ul,ol') && anchor && anchor.tagName === 'LI' && host.parentNode) {
      if (!after && anchor === host.firstElementChild) outerRef = host;
      else if (after && anchor === host.lastElementChild) outerRef = host.nextSibling;
    }
    var liList = null;
    elements.forEach(function (n) {
      n.classList.add('pdg-gone');
      if (n.tagName === 'LI') {
        if (host.matches && host.matches('ul,ol')) {
          host.insertBefore(n, ref);
        } else {
          if (!liList) {
            var prev = after && anchor && anchor.matches && anchor.matches('ul,ol') ? anchor : null;
            if (prev) {
              liList = prev;
            } else {
              liList = d.createElement('ul');
              liList.className = 'pdg-gone';
              host.insertBefore(liList, ref);
            }
          }
          liList.appendChild(n);
        }
        return;
      }
      liList = null;
      if (outerRef !== undefined) {
        host.parentNode.insertBefore(n, outerRef);
        return;
      }
      host.insertBefore(n, ref);
    });
    return elements;
  }
  function registerView(sourceEl, mountEl, entries) {
    if (!mountEl || !Array.isArray(entries) || !entries.length) return;
    var body = mountEl.closest ? mountEl.closest('.doc-body') : null;
    var state = body && body.wbPanelDiff;
    if (!state) return;
    if (!state.registeredViews) state.registeredViews = new Set();
    if (state.registeredViews.has(mountEl)) return;
    state.registeredViews.add(mountEl);
    entries.forEach(function (entry) {
      if (!entry || !entry.change || !entry.block) return;
      var change = entry.change, block = entry.block;
      var item = { state: state, change: change, block: block, hit: null, viewMount: mountEl };
      if (change.k !== 'del') {
        block.classList.add('pdg-b', change.k === 'mod' ? 'pdg-mod' : 'pdg-new');
        if (change.k === 'mod' && change.wd && change.words && change.words.length) {
          words(block, change.words, false);
        }
      } else {
        item.gone = insertViewGone(entry);
      }
      attachHit(state, item);
    });
    if (state.observer) state.observer.observe(mountEl);
    refreshEnd(state.body);
    layout(state);
  }
  function relayout(root) {
    var body = root && root.closest ? root.closest('.doc-body') : null;
    if (body) {
      if (body.wbPanelDiff) layout(body.wbPanelDiff);
      return;
    }
    states.forEach(function (state) { if (state.body.isConnected) layout(state); });
  }
  function resolveVisibleAnchor(item) {
    var block = item.block;
    if (!block || !block.isConnected || item.pendingMount) return { hidden: true };
    var r = block.getBoundingClientRect();
    if (isWsViewScript(block) && !r.width && !r.height) return { hidden: true };

    var gone = (item.gone || []).map(function (n) { return n.getBoundingClientRect(); }).filter(function (gr) { return gr.height > 0 && gr.width > 0; });
    var delblock = gone.length > 0;

    // A closed .wsv-drawer clips via grid-template-rows: 0fr + overflow: hidden,
    // so descendants keep non-zero rects while visually invisible.
    var hiddenWhen = block.closest ? block.closest('.wsv-when[hidden]') : null;
    var closedDrawer = block.closest ? block.closest('.wsv-drawer[data-ws-open="false"]') : null;
    var isClosedDrawer = !!(closedDrawer && (closedDrawer !== block || r.height <= 0.5));
    var hiddenTab = block.closest ? block.closest('.wsv-tab-panel[hidden]') : null;

    if (delblock && !hiddenWhen && !isClosedDrawer && !hiddenTab) {
      return { hidden: false, delblock: true, top: gone[0].top, h: gone[gone.length - 1].bottom - gone[0].top };
    }

    if (hiddenWhen) return { hidden: true };
    if (isClosedDrawer) {
      var dr = closedDrawer.getBoundingClientRect();
      if (dr.width > 0 && dr.height > 0.5 && !closedDrawer.closest('.wsv-when[hidden]')) {
        if (item.change.k === 'del') return { hidden: false, delblock: false, top: dr.top - 7, h: 14 };
        return { hidden: false, delblock: false, top: dr.top, h: dr.height };
      }
      return { hidden: true };
    }
    if (hiddenTab) {
      var tabsWrap = hiddenTab.closest('.wsv-tabs-wrap');
      if (tabsWrap && !tabsWrap.closest('.wsv-when[hidden]')) {
        var outerDrawer = tabsWrap.closest('.wsv-drawer[data-ws-open="false"]');
        if (!outerDrawer || outerDrawer.getBoundingClientRect().height > 0.5) {
          var wr = tabsWrap.getBoundingClientRect();
          if (wr.width > 0 && wr.height > 0) {
            if (item.change.k === 'del') return { hidden: false, delblock: false, top: wr.top - 7, h: 14 };
            return { hidden: false, delblock: false, top: wr.top, h: wr.height };
          }
        }
      }
      return { hidden: true };
    }
    if (!r.width && !r.height) return { hidden: true };

    var top = r.top, h = r.height;
    if (item.change.k === 'del') {
      top = (item.change.after ? r.bottom : r.top) - 7;
      h = 14;
    } else {
      var nested = block.tagName === 'LI' && block.querySelector(':scope > ul, :scope > ol');
      if (nested) h = nested.getBoundingClientRect().top - r.top;
    }
    return { hidden: false, delblock: false, top: top, h: h };
  }
  function paused() {
    return d.hidden || d.documentElement.hasAttribute('data-animation-paused');
  }
  function attached(state) {
    return state.body.wbPanelDiff === state && state.body.isConnected && state.layer.isConnected;
  }
  function stop(state) {
    window.wsLayoutScheduler.cancelOwner(state);
    if (state.observer) state.observer.disconnect();
    state.waiting = false;
    if (!attached(state)) states.delete(state);
  }
  function layout(state) {
    if (paused() || !attached(state) || state.waiting) return;
    if (!state.observer) { queueLayout(state); return; }
    // First layout and explicit invalidations (including a same-size tab
    // switch) need a browser layout before we can read anchor positions.
    state.waiting = true;
    state.observer.unobserve(state.body);
    state.observer.observe(state.body, { box: 'border-box' });
  }
  function queueLayout(state) {
    if (!attached(state)) { stop(state); return; }
    if (paused() || !state.items.length) return;
    var job = { owner: state, key: 'diff' };
    window.wsReadPhase(function () {
      if (!attached(state) || paused() || state.waiting) return;
      measure(state, job);
    }, job);
  }
  function measure(state, job) {
    var body = state.body, box = body.getBoundingClientRect(), origin = state.layer.getBoundingClientRect();
    if (!box.width) return;
    // In the host this is the existing 1px guide. In a frame its own guide
    // sits inside the document so the stable button hit boxes are not clipped.
    var gx = box.left + (framed ? parseFloat(window.getComputedStyle(body).paddingLeft || '0') - 7 : .5);
    // Batch all geometry reads before mutating hit classes/styles to avoid layout thrashing.
    var measured = state.items.map(function (item) {
      var anchor = resolveVisibleAnchor(item);
      return { item: item, hidden: !!anchor.hidden, delblock: !!anchor.delblock, top: anchor.top || 0, h: anchor.h || 0 };
    });
    var leftPx = (gx - origin.left - 7) + 'px';
    window.wsWritePhase(function () {
      if (!attached(state)) { stop(state); return; }
      if (paused() || state.waiting) return;
      measured.forEach(function (m) {
        var item = m.item;
        if (item.hit.hidden !== m.hidden) item.hit.hidden = m.hidden;
        if (m.hidden) return;
        item.hit.classList.toggle('delblock', m.delblock);
        item.hit.classList.toggle('del', item.change.k === 'del' && !m.delblock);
        item.hit.style.left = leftPx;
        item.hit.style.top = (m.top - origin.top) + 'px';
        item.hit.style.height = Math.max(12, m.h) + 'px';
      });
      if (active && state.layer.contains(active.hit)) place(active);
    }, job);
  }
  function initBody(body) {
    if (body.wbPanelDiff) {
      if (attached(body.wbPanelDiff)) states.add(body.wbPanelDiff);
      layout(body.wbPanelDiff);
      return;
    }
    var comments = [], walk = d.createTreeWalker(body, NodeFilter.SHOW_COMMENT), c, raw;
    while ((c = walk.nextNode())) {
      if (c.data.indexOf('wbpdg:') === 0) comments.push(c);
      else if (c.data.indexOf('wbpdg-data:') === 0) raw = c.data.slice(11);
    }
    if (!raw) return;
    var data; try { data = JSON.parse(raw); } catch (_) { return; }
    var state = { body: body, data: data, items: [], registeredViews: new Set(), layer: el('div', 'pdg-layer') };
    body.wbPanelDiff = state; body.parentNode.insertBefore(state.layer, body.nextSibling);
    comments.forEach(function (comment) {
      var change = data.changes[+comment.data.slice(6)]; if (!change) return;
      var block = change.after ? body : comment.nextElementSibling;
      if (!block) block = body;
      var item = { state: state, change: change, block: block, hit: null };
      if (isWsViewScript(block)) {
        item.source = block;
        if (block.nextElementSibling && block.nextElementSibling.classList.contains('wsv-mount')) {
          block = item.block = block.nextElementSibling;
        } else item.pendingMount = true;
      }
      if (change.k !== 'del') {
        if (!item.pendingMount) block.classList.add('pdg-b', change.k === 'mod' ? 'pdg-mod' : 'pdg-new');
        if (change.k === 'mod' && !item.source && !block.classList.contains('wsv-mount')) words(block, change.words || [], false);
      } else {
        var gone = d.createElement('template'); gone.innerHTML = change.old || '';
        var elements = Array.from(gone.content.children);
        elements.forEach(function (n) {
          n.classList.add('pdg-gone');
          if (n.tagName === 'LI' && !comment.parentNode.matches('ul,ol')) {
            // A trailing removed list item belongs to the preceding list;
            // elsewhere give it its own valid list container.
            var list = change.after && comment.previousElementSibling;
            if (!list || !list.matches('ul,ol')) {
              list = d.createElement('ul'); list.className = 'pdg-gone';
              comment.parentNode.insertBefore(list, comment);
            }
            list.appendChild(n);
          } else comment.parentNode.insertBefore(n, comment);
        });
        item.gone = elements;
      }
      attachHit(state, item);
    });
    // The current body's last block once the hidden deletions are in
    // (pdg-end, page-panel-diff.css).
    refreshEnd(body);
    body.classList.toggle('pdg-diffview', d.documentElement.getAttribute('data-pdg-compare') === 'true');
    if (window.ResizeObserver) {
      state.observer = new ResizeObserver(function () {
        state.waiting = false;
        queueLayout(state);
      });
      state.items.forEach(function (item) { if (item.source && !item.pendingMount) state.observer.observe(item.block); });
    }
    body.querySelectorAll('.wsv-mount').forEach(function (mount) {
      if (!mount.__wsvPanelDiff) return;
      var pending = mount.__wsvPanelDiff;
      delete mount.__wsvPanelDiff;
      registerView(pending.source, mount, pending.items);
    });
    states.add(state);
    layout(state);
  }
  function compare(panel, on) {
    close(false); panel.classList.toggle('pdg-on', on);
    panel.querySelector('.pdg-chip').setAttribute('aria-pressed', on ? 'true' : 'false');
    var body = panel.querySelector('.entry-body'), frame = body.querySelector('.doc-frame[data-srcdoc]');
    if (frame) {
      // Reuse the existing sandbox and mounting path; no new frame messages.
      // Both the placeholder and a mounted iframe retain their source document.
      var source = frame.getAttribute('data-srcdoc').replace(/ data-pdg-compare="(?:true|false)"/, '');
      source = source.replace('<html', '<html data-pdg-compare="' + on + '"');
      frame.setAttribute('data-srcdoc', source);
      // The host inlines the shared frame assets (dashboard-frame-inline.js);
      // a page without it sets the document as it is.
      if (frame.tagName === 'IFRAME') frame.setAttribute('srcdoc', window.wbFrameSrcdoc ? window.wbFrameSrcdoc(source) : source);
    } else {
      body.classList.toggle('pdg-diffview', on);
      if (body.wbPanelDiff) layout(body.wbPanelDiff);
    }
  }
  function init(root) {
    awaitingBoard = false;
    states.forEach(function (state) { if (!attached(state)) stop(state); });
    root.querySelectorAll('.doc-body:not(.framed)').forEach(initBody);
    root.querySelectorAll('.pdg-chip').forEach(function (chip) {
      // Rail probes copy the header without the panel body or its compare controls.
      if (chip.wbPanelDiff || chip.closest('[data-wb-rail-probe]')) return;
      chip.wbPanelDiff = true;
      var panel = chip.closest('.entry-panel');
      chip.addEventListener('click', function (e) { e.preventDefault(); e.stopPropagation(); compare(panel, chip.getAttribute('aria-pressed') !== 'true'); });
      panel.querySelector('.pdg-off').addEventListener('click', function () { compare(panel, false); });
    });
    if (active && !active.hit.isConnected) close(false);
  }
  function reset() {
    awaitingBoard = true;
    close(false);
    states.forEach(function (state) {
      // The old board is still connected. Revoke its identity before any
      // queued resize, geometry or interaction callback can reuse it.
      if (state.body.wbPanelDiff === state) delete state.body.wbPanelDiff;
      stop(state);
      state.observer = null;
      state.layer.remove();
    });
    states.clear();
  }
  window.wbPanelDiff = { init: init, rebind: rebind, relayout: relayout, registerView: registerView, reset: reset };
  bind(window.wbPanelDiff);
  d.addEventListener('wbhistoryload', function (e) { if (!awaitingBoard) init(e.detail.root); });
  d.addEventListener('keydown', function (e) { if (e.key === 'Escape') close(true); });
  d.addEventListener('toggle', function (e) {
    if (e.target.querySelectorAll) e.target.querySelectorAll('.doc-body').forEach(function (b) { if (b.wbPanelDiff) layout(b.wbPanelDiff); });
  }, true);
  function suspend() {
    if (active) window.wsLayoutScheduler.cancelOwner(active);
    states.forEach(stop);
  }
  function syncVisibility() {
    if (paused()) { suspend(); return; }
    states.forEach(function (state) {
      if (state.observer) {
        state.registeredViews.forEach(function (mount) { state.observer.observe(mount); });
        state.items.forEach(function (item) { if (item.source && !item.pendingMount) state.observer.observe(item.block); });
      }
      layout(state);
    });
  }
  d.addEventListener('visibilitychange', syncVisibility);
  d.addEventListener('ws-page-visibility', syncVisibility);
  window.addEventListener('pagehide', suspend);
  window.addEventListener('pageshow', function (e) { if (e.persisted) syncVisibility(); });
  function refresh() { if (!awaitingBoard) init(d); }
  window.addEventListener('resize', refresh);
  window.addEventListener('load', refresh);
  init(d);
})();
