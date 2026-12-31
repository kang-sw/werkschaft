    function boardOwner(scroller) {
      var b = win.WsBoardScroll;
      return b && b.owns(scroller) ? b : null;
    }
    // The dashboard supplies one reading rule for its document and pane
    // scrollers. Their input, lifetime and explicit jumps stay with viewKit.
    function readingOwner(scroller) {
      var b = win.WsBoardScroll;
      return b && b.readingOwner && b.readingOwner(scroller) ? b : null;
    }
    function owner(scroller, initialTop, initialMain) {
      var b = boardOwner(scroller);
      if (b) {
        var previous = owners.get(scroller);
        if (previous && previous.adopt) previous.adopt();
        return b;
      }
      var o = owners.get(scroller);
      if (o) return o;
      var main = initialMain === undefined ? scroller === docScroller() : initialMain, target = main ? win : scroller;
      o = { state: 'idle', until: 0, wrote: typeof initialTop === 'number' ? initialTop : scroller.scrollTop, transaction: null };
      owners.set(scroller, o);
      scroller.wbViewOwner = o;
      scroller.wbScrollOwner = true;
      var anchorStyle = (main ? doc.documentElement : scroller).style, oldAnchor = anchorStyle.overflowAnchor;
      function suppressAnchor() { if (!o.dead) anchorStyle.overflowAnchor = 'none'; }
      if (win.wsLayoutScheduler && /read/.test(win.wsLayoutScheduler.phase())) win.wsWritePhase(suppressAnchor, { owner: o, key: 'anchor' });
      else suppressAnchor();
      function clock() { return win.performance ? win.performance.now() : Date.now(); }
      var pressed = false;
      function intent(e) {
        if (o.dead) return;
        pressed = !!e && (e.type === 'pointerdown' || e.type === 'touchstart' || e.key === ' ' || e.key === 'Spacebar');
        o.state = 'user-scrolling'; o.until = clock() + 200; o.settle = null;
        if (o.transaction) o.transaction.cancel();
        if (o.pin) o.pin.end();
        var s = sessions.get(scroller);
        if (s && s.follow) {
          if (!s.follow.bottom) scroller.scrollTo({ top: scroller.scrollTop, left: scroller.scrollLeft, behavior: 'instant' });
          s.cancel();
        }
      }
      ['wheel', 'touchstart', 'touchmove', 'pointerdown'].forEach(function (type) { target.addEventListener(type, intent, { passive: true, capture: true }); });
      // A gap click completes the press that cancelled the previous keep.
      // Let even a fast response capture afresh unless a scroll, drag or
      // other input intervened. Subsequent input cancels the new keep.
      function gapClick(e) {
        if (!pressed) return;
        pressed = false;
        if (o.state !== 'user-scrolling' || !readingOwner(scroller)) return;
        var gap = e.target.closest && e.target.closest('.history-gap');
        if (gap && gap.closest('.gal-pbody, #bcol') === (main ? doc.getElementById('bcol') : scroller)) o.state = 'idle';
      }
      if (main || scroller.classList.contains('gal-pbody')) target.addEventListener('click', gapClick, true);
      function keyIntent(e) {
        if (!main && e.target && !scroller.contains(e.target) && doc.activeElement && !scroller.contains(doc.activeElement)) return;
        if (/^(ArrowUp|ArrowDown|ArrowLeft|ArrowRight|PageUp|PageDown|Home|End| |Spacebar)$/.test(e.key)) intent(e);
      }
      win.addEventListener('keydown', keyIntent, true);
      function scrolled() {
        if (o.dead) return;
        var s = sessions.get(scroller);
        if (s && s.follow) return; // Native initial smooth navigation is not input.
        var now = clock();
        if (o.state === 'user-scrolling' && !o.transaction && !o.pin && now < o.until) { pressed = false; o.until = now + 200; return; }
        var top = scroller.scrollTop;
        if (Math.abs(top - o.wrote) <= 1) return;
        intent();
        o.wrote = top;
      }
      target.addEventListener('scroll', scrolled, { passive: true });
      // Card/topic bodies are transient scrollers. Retiring their viewport
      // subscriptions must also release the window handler that retains them.
      o.off = function (adopting) {
        if (o.dead) return;
        o.dead = true;
        owners.delete(scroller);
        var s = sessions.get(scroller);
        if (s) { if (adopting && s.retire) s.retire(); else if (s.cancel) s.cancel(); }
        if (o.transaction) o.transaction.cancel();
        if (o.pin) o.pin.end();
        ['wheel', 'touchstart', 'touchmove', 'pointerdown'].forEach(function (type) { target.removeEventListener(type, intent, true); });
        target.removeEventListener('click', gapClick, true);
        target.removeEventListener('scroll', scrolled);
        win.removeEventListener('keydown', keyIntent, true);
        if (scroller.wbViewOwner === o) delete scroller.wbViewOwner;
        if (!adopting) {
          delete scroller.wbScrollOwner;
          anchorStyle.overflowAnchor = oldAnchor;
        }
      };
      o.adopt = function () {
        var s = sessions.get(scroller);
        if (s && s.follow && boardOwner(scroller)) boardOwner(scroller).adoptCancel();
        o.off(true);
      };
      o.ready = function () {
        if (o.dead) return false;
        if (o.state === 'user-scrolling' && clock() >= o.until) o.state = 'idle';
        return o.state === 'idle';
      };
      return o;
    }
    // pin(ref) holds ref's place in its scroller for a settle window: apply()
    // scrolls by however far ref moved since the call, and a ResizeObserver
    // re-applies it before paint while late content (images, panel frames)
    // sizes. The window ends at its non-renewing cap, on owner input, or when
    // a jump takes the scroller; after that apply() is a no-op and ordinary
    // keep() transactions own the scroller again. Writes go through the scroll
    // owner so they are not taken for user input. The board's center anchor
    // already holds every change to its own scroller, so a pin there is inert.
    var pins = new Set(), PIN_MS = 1500;
    // settleWrite reads where a scroll by delta lands (clamped to the
    // scroller's range) and returns the write that puts it there, recording
    // it as the owner's own write without reading geometry back.
    function settleWrite(o, scroller, delta) {
      var from = scroller.scrollTop, to = from;
      if (Math.abs(delta) >= 0.5) to = Math.max(0, Math.min(from + delta, Math.max(from, scroller.scrollHeight - scroller.clientHeight)));
      return function () {
        if (o.dead) return;
        if (to !== from) scroller.scrollTop = to;
        o.wrote = to;
      };
    }
    function armPin(o, p) {
      if (o.pin) o.pin.end();
      p.end = function () {
        if (p.done) return;
        p.done = true; pins.delete(p);
        if (p.reading) win.wsLayoutScheduler.cancelOwner(p);
        if (o.pin === p) o.pin = null;
        if (p.ro) p.ro.disconnect();
        win.clearTimeout(p.cap);
      };
      o.pin = p; pins.add(p);
      p.cap = win.setTimeout(p.end, PIN_MS);
    }
    function pin(ref) {
      var scroller = scrollerOf(ref);
      if (boardOwner(scroller) || readingOwner(scroller)) return { done: true, apply: function () {}, measure: function () { return null; }, end: function () {} };
      var o = owner(scroller), top = layoutTop(ref, scroller) - scrollerTop(scroller);
      var p = { done: false, ro: null, cap: 0 };
      p.apply = function () {
        if (p.done) return;
        if (!ref.isConnected) { p.end(); return; }
        var delta = layoutTop(ref, scroller) - scrollerTop(scroller) - top;
        if (Math.abs(delta) >= 0.5) scroller.scrollTop += delta;
        o.wrote = scroller.scrollTop;
      };
      // measure() is apply() split for a layout scheduler: it only reads, in
      // a read phase, and returns the scroll write for a later write phase
      // (null when the window is over or nothing is owed).
      p.measure = function () {
        if (p.done) return null;
        if (!ref.isConnected) { p.end(); return null; }
        return settleWrite(o, scroller, layoutTop(ref, scroller) - scrollerTop(scroller) - top);
      };
      armPin(o, p);
      if (win.ResizeObserver) {
        p.ro = new win.ResizeObserver(p.apply);
        var content = scroller === docScroller() ? [doc.body] : Array.prototype.slice.call(scroller.children);
        content.concat([ref.parentElement]).forEach(function (el) { if (el) p.ro.observe(el); });
      }
      return p;
    }
    function pinning() { return pins.size; }
    // idle(scroller): no owner input in the last 200 ms, no jump following
    // and no pin holding the scroller, so a keep() transaction would write
    // without cutting a settle window short.
    function idle(scroller) { var o = owner(scroller); return o.ready() && !sessions.get(scroller) && (!!boardOwner(scroller) || !o.pin); }
    function keep(node, opt) {
      opt = opt || {};
      var scroller = opt.scroller || scrollerOf(node), o = owner(scroller), s = sessions.get(scroller);
      var inspect = { scroller: scroller, visible: function (n) { return exposed(n, scroller); }, viewport: function () { return viewport(scroller); }, apply: function () {}, measure: function () { return null; }, end: function () {} };
      // The board's keep is one center-anchor batch: apply() or end() closes it.
      if (boardOwner(scroller)) return boardOwner(scroller).keep(node, opt, inspect);
      if (opt.capture === false) return inspect;
      var board = readingOwner(scroller);
      if (board && s && s.follow) return inspect;
      // The free canvas lays every card out from the anchor card's own place,
      // so only a unit inside the anchor card (scope) keeps the reader's
      // place: another card's unit moves with each relayout, and following it
      // would throw the scroll by however far a half-built card moved it.
      var free = false, scope = null;
      if (scroller && scroller.hasAttribute && scroller.hasAttribute('data-board-free') &&
          win.WsBoardAnchor && win.WsBoardAnchor.windowInfo) {
        var wi = win.WsBoardAnchor.windowInfo();
        if (wi && wi.active) {
          var ownerCard = node && node !== scroller && (win.WsBoardAnchor.owner ? win.WsBoardAnchor.owner(node) : (node.closest && node.closest('section.topic[data-topic], .bcard[data-card]')));
          if (ownerCard) {
            var cardIdx = wi.indexOf(ownerCard);
            if (cardIdx >= 0 && cardIdx !== wi.anchorIdx) return inspect;
          }
          free = true; scope = wi.list && wi.list[wi.anchorIdx] || null;
        }
      }
      if (s && s.follow) return s.handle;
      if (!o.ready()) return inspect;
      var t = o.transaction;
      if (!t) {
        o.settle = null;
        if (o.pin && o.pin.reading) o.pin.end();
        var generation = board && board.generation();
        var anchor = board && board.captureReading(scroller);
        var ref = board ? null : typeof opt.offset === 'number' ? node : !free ? reading(scroller) : scope && reading(scroller, scope);
        var id = ref && ref.id, topic = ref && ref.closest('.topic'), name = topic && topic.getAttribute('data-topic');
        var key = ref && ref.getAttribute('data-doc-key');
        var offset = ref && (typeof opt.offset === 'number' ? opt.offset : layoutTop(ref, scroller) - scrollerTop(scroller));
        t = o.transaction = { depth: 0, done: false };
        t.cancel = function () { t.done = true; o.transaction = null; sessions.delete(scroller); };
        function current() {
          return o.ready() && scroller.isConnected !== false && (!opt.readingVisible || opt.readingVisible()) &&
            board === readingOwner(scroller) && generation === board.generation();
        }
        // Synchronous mutations share the same capture through the last
        // apply. A history page can also request the split measurement.
        t.apply = function () {
          if (!board) { var write = t.measure(); if (write) write(); return; }
          if (t.done || --t.depth > 0) return;
          var job = { owner: t, key: 'keep' };
          win.wsReadPhase(function () {
            if (t.done || t.depth) return;
            var write = measureBoard();
            if (write) win.wsWritePhase(write, job);
          }, job);
        };
        function measureBoard() {
          // Release even if a range host cancels the returned write.
          // A later keep, input or explicit jump invalidates the marker.
          t.cancel();
          if (!anchor || !current()) return null;
          var write = settleWrite(o, scroller, board.readingDelta(anchor, scroller));
          var marker = o.settle = {};
          return function () {
            if (o.settle !== marker || !current()) return;
            o.settle = null;
            write();
            if (opt.readingVisible && win.ResizeObserver) watchReading();
            if (opt.onEnd) opt.onEnd('settled');
          };
        }
        // History admission and ask bars can resize the board after the
        // first correction. Keep its original center until the next capture,
        // input, jump or pin expiry. Observe only the growing content boxes.
        function watchReading() {
          var p = { reading: true }, job = { owner: p, key: 'reading' };
          armPin(o, p);
          p.ro = new win.ResizeObserver(function () {
            if (!p.done) win.wsReadPhase(measure, job);
          });
          if (scroller === docScroller()) p.ro.observe(doc.getElementById('bcol'));
          else {
            var stream = scroller.querySelector(':scope > .topic-stream');
            var asks = scroller.querySelector(':scope > .wb-asks');
            if (stream) p.ro.observe(stream);
            if (asks) p.ro.observe(asks);
          }
          function measure() {
            if (p.done || !current()) { p.end(); return; }
            var write = settleWrite(o, scroller, board.readingDelta(anchor, scroller));
            win.wsWritePhase(function () { if (!p.done && current()) write(); }, job);
          }
        }
        t.measure = function () {
          if (t.done || --t.depth > 0) return null;
          if (board) return measureBoard();
          t.cancel();
          if (!o.ready() || !ref) return null;
          if (!ref.isConnected) {
            ref = id ? doc.getElementById(id) : null;
            if (!ref && key) ref = Array.from(doc.querySelectorAll('.doc-frame[data-doc-key]')).find(function (n) {
              var p = n.closest('.topic'); return n.getAttribute('data-doc-key') === key && p && p.getAttribute('data-topic') === name;
            });
          }
          if (!ref || !ref.isConnected || scrollerOf(ref) !== scroller || (name && (!ref.closest('.topic') || ref.closest('.topic').getAttribute('data-topic') !== name))) return null;
          var write = settleWrite(o, scroller, layoutTop(ref, scroller) - scrollerTop(scroller) - offset);
          return function () { write(); if (!o.dead && opt.onEnd) opt.onEnd('settled'); };
        };
        sessions.set(scroller, { handle: inspect });
      }
      t.depth++;
      var used = false;
      inspect.apply = function () { if (!used) { used = true; t.apply(); } };
      inspect.measure = function () { if (used) return null; used = true; return t.measure(); };
      inspect.end = function () { if (!used) { used = true; if (!t.done && --t.depth === 0) t.cancel(); } };
      return inspect;
    }
    // Explicit Overview placement uses the navigation owner, including its
    // late-layout follow and input cancellation, never an ordinary capture.
    // readingOffset follows the sticky reading line as a reloaded board mounts;
    // ordinary offset stays relative to the scroller. Both use the same jump.
    function place(node, opt) {
      return jump(node, { offset: opt && typeof opt.offset === 'number' ? opt.offset : 0,
        readingOffset: opt && opt.readingOffset, behavior: 'instant' });
    }
    function centeredTop(scroller, r, clip, clearance, alignTop) {
      var view = viewport(scroller, function () { return clip; }, true);
      var edge = clip ? clip.top + (scroller.clientTop || 0) : 0;
      var top = Math.max(view.top, edge + clearance);
      var height = Math.max(0, view.bottom - top);
      var desired = alignTop || r.height > height ? top : top + (height - r.height) / 2;
      return Math.max(0, Math.min(scroller.scrollHeight - scroller.clientHeight, scroller.scrollTop + r.top - desired));
    }
    function jump(node, opt) {
      var scroller = opt && opt.scroller || scrollerOf(node), s = sessions.get(scroller);
      if (scroller && win.WsPanelFreeze && win.WsPanelFreeze.clearSavedOffset) win.WsPanelFreeze.clearSavedOffset(scroller);
      var anchor = win.WsBoardAnchor;
      if (opt && opt.centerVisible && scroller.id === 'bcol' && anchor && anchor.land && anchor.free()) {
        var clearance = typeof opt.clearance === 'function' ? opt.clearance() : opt.clearance || 0;
        var r = node.getBoundingClientRect(), clip = scroller.getBoundingClientRect();
        var offset = r.top - clip.top - (scroller.clientTop || 0);
        var recheck = typeof opt.clearance === 'function' ? function () {
          var destination = opt.clearance();
          if (Math.abs(destination - clearance) >= 0.5) {
            return centeredTop(scroller, node.getBoundingClientRect(), scroller.getBoundingClientRect(), destination, opt.alignTop);
          }
        } : null;
        if (anchor.land(node, centeredTop(scroller, r, clip, clearance, opt.alignTop), opt.behavior === 'smooth', offset, recheck)) {
          if (s && s.cancel) s.cancel();
          return keep(node, { scroller: scroller, capture: false });
        }
      }
      var b = boardOwner(scroller);
      if (b) {
        opt = opt || {};
        if (opt.prepare) opt.prepare();
        var r = node.getBoundingClientRect(), edge = scrollerTop(scroller);
        var offset = typeof opt.readingOffset === "number" ? viewport(scroller).top + 1 - edge + opt.readingOffset :
          typeof opt.offset === "number" ? opt.offset : opt.block === "start" ? 0 : (scroller.clientHeight - r.height) / 2;
        var destination = typeof opt.top === "number" ? opt.top : opt.centerVisible ?
          centeredTop(scroller, r, scroller.getBoundingClientRect(), typeof opt.clearance === "function" ? opt.clearance() : opt.clearance || 0, opt.alignTop) :
          scroller.scrollTop + r.top - edge - offset;
        b.jump(destination, { behavior: opt.behavior === 'smooth' && win.matchMedia && win.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : opt.behavior, knownTop: scroller.scrollTop, max: scroller.scrollHeight - scroller.clientHeight, onEnd: opt.onEnd });
        return keep(node, { scroller: scroller, capture: false });
      }
      if (opt && opt.prepare && s) {
        if (s.cancel) s.cancel(); else s.handle.end();
        s = null;
      }
      if (!s || !s.follow) s = start(scroller, opt && opt.alignBottom === true);
      if (opt && opt.onEnd) s.ends.push(opt.onEnd);
      if (opt && opt.prepare) opt.prepare();
      s.jump(node, opt || {});
      return s.handle;
    }
    function start(scroller, bottom) {
      // Document selects may arrive in a scheduler write. Claim input now,
      // then sample the initial position in the first landing read.
      var o = owner(scroller, bottom ? 0 : undefined);
      if (o.transaction) o.transaction.cancel();
      if (o.pin) o.pin.end();
      o.state = 'explicit-jump-follow'; o.settle = null;
      var s = { ends: [], ro: null, done: false };
      var main = scroller === docScroller();
      function apply() {
        if (s.done) return;
        if (s.follow) s.follow.align();
        if (!s.follow || !s.follow.bottom) o.wrote = scroller.scrollTop;
      }
      function end(reason) {
        if (s.done) return;
        s.done = true;
        if (s.follow) s.follow.off();
        sessions.delete(scroller);
        if (s.ro) s.ro.disconnect();
        if (o.state === 'explicit-jump-follow') o.state = 'idle';
        if (!s.follow || !s.follow.bottom) o.wrote = scroller.scrollTop;
        if (s.transient) o.off();
        s.ends.forEach(function (fn) { fn(reason); });
      }
      s.retire = function () {
        if (s.done) return;
        s.done = true;
        if (s.follow) s.follow.off();
        if (s.ro) s.ro.disconnect();
        sessions.delete(scroller);
      };
      s.cancel = function () { end('user'); };
      // An explicit topic landing follows layout events for one bounded
      // window. It never polls frames or follows a new revision of the topic.
      function followBottom(node, opt) {
        var job = { owner: s, key: 'topic-bottom' }, parent = node.parentElement;
        var revision = node.getAttribute('data-th'), board = win.WsBoardViewport;
        var generation = board && board.generation(), stage, detached;
        var fragment = main && !board ? win.location.hash : null;
        if (node === scroller) {
          s.transient = true;
          if (node.matches('.overview-preview-stage > section.topic[data-overview-live]')) stage = parent;
        }
        function current() {
          if (s.done || s.follow !== follow || doc.hidden || !node.isConnected || !scroller.isConnected ||
              node.parentElement !== parent || node.getAttribute('data-th') !== revision ||
              (board && generation !== board.generation())) return false;
          if (main) return (fragment === null || fragment === win.location.hash) &&
            !node.matches('section.topic[data-max], .overview-preview-stage > section.topic');
          if (node !== scroller) return scroller.parentElement === node;
          return node.hasAttribute(stage ? 'data-overview-live' : 'data-max');
        }
        function measure() {
          if (!current()) {
            win.wsWritePhase(function () { if (s.follow === follow) end('ended'); }, job);
            return;
          }
          // The sheet, preview and gallery each clip their own content. Their
          // client height already excludes insets and includes the in-flow
          // footer once. A document instead lands at the topic's actual edge.
          var from = scroller.scrollTop, max = Math.max(0, scroller.scrollHeight - scroller.clientHeight);
          var to = max;
          if (main) {
            var edge = opt.bandBottom ? opt.bandBottom() : scroller.clientHeight;
            to = Math.min(max, Math.max(0, from + node.getBoundingClientRect().bottom - edge));
          }
          win.wsWritePhase(function () {
            if (!current()) { if (s.follow === follow) end('ended'); return; }
            if (Math.abs(to - from) > 0.5) scroller.scrollTo({ top: to, behavior: 'instant' });
            o.wrote = to;
          }, job);
        }
        function align() { if (!s.done) win.wsReadPhase(measure, job); }
        function off() {
          win.wsLayoutScheduler.cancelOwner(s);
          win.clearTimeout(cap);
          if (detached) detached.disconnect();
          if (s.ro) s.ro.unobserve(node);
        }
        var follow = s.follow = { bottom: true, align: align, off: off };
        if (s.ro) s.ro.observe(node);
        if (stage) {
          detached = new win.MutationObserver(function () { if (!current()) end('ended'); });
          detached.observe(stage, { childList: true });
        }
        var cap = win.setTimeout(function () { end('settled'); }, PIN_MS);
        align();
      }
      s.jump = function (node, opt) {
        if (s.follow) s.follow.off();
        if (opt.alignBottom === true) return followBottom(node, opt);
        var block = opt.block || "center", raf = 0, cap = 0, stable = 0, quiet = 0, last, position, held, rechecked = false, behavior;
        function off() {
          win.cancelAnimationFrame(raf);
          win.clearTimeout(cap);
        }
        // Centered navigation re-measures every frame, so what it clears must
        // not follow the scroll it issues, or the two alternate: a sticky head
        // crossing the line where it counts, rail capsules above, the top pill
        // hiding at the scroller's home. It clears the scroller's own top
        // (clip and scroll padding), never a sticky head's rect, and the
        // caller's clearance as it stood when the jump started; later layout
        // still moves the target and is followed. The rail's offsets at the
        // destination differ from the origin's, so once the landing settles
        // the clearance is read once more, and a change lands once, the way
        // the jump began; then it holds.
        function clearance() {
          if (held === undefined) held = typeof opt.clearance === "function" ? opt.clearance() : opt.clearance || 0;
          return held;
        }
        function recheck() {
          if (!opt.centerVisible || rechecked || typeof opt.clearance !== "function") return false;
          rechecked = true;
          var was = held;
          held = undefined;
          if (Math.abs(clearance() - was) < 0.5) return false;
          position = measure();
          land(behavior);
          return true;
        }
        function measure() {
          if (typeof opt.top === 'number') return opt.top;
          var r = node.getBoundingClientRect();
          if (opt.centerVisible) return centeredTop(scroller, r, main ? null : scroller.getBoundingClientRect(), clearance(), opt.alignTop);
          var offset = typeof opt.readingOffset === 'number' ? viewport(scroller).top + 1 - scrollerTop(scroller) + opt.readingOffset :
            typeof opt.offset === 'number' ? opt.offset : block === "center" ? (scroller.clientHeight - r.height) / 2 : 0;
          return r.top - scrollerTop(scroller) + scroller.scrollTop - offset;
        }
        function align() {
          // A board morph may replace the item but retain its stable ID.
          if (!node.isConnected && node.id) node = doc.getElementById(node.id) || node;
          if (!node.isConnected || scrollerOf(node) !== scroller) { end("ended"); return; }
          var next = measure();
          // Smooth scrolling changes the viewport rect, not this content-space
          // destination. Only layout movement interrupts it with an instant fix.
          // A thaw can reset an instant gallery landing without moving the
          // target in content space. centeredTop already clamps the position.
          // Allow a pixel of rounding and leave smooth jumps to the browser.
          var displaced = behavior === 'instant' && opt.centerVisible && scroller.classList &&
            scroller.classList.contains('gal-pbody') && Math.abs(scroller.scrollTop - position) > 1;
          if (displaced || Math.abs(next - position) >= 0.5) {
            land('instant');
            stable = 0; quiet = 0;
            position = next;
          }
        }
        function frame(t) {
          if (s.done) return;
          raf = 0;
          align();
          if (s.done) return;
          var current = scroller.scrollTop;
          if (last !== undefined && Math.abs(current - last) < 0.5) {
            if (!stable++) quiet = t;
            if (stable >= 5 && t - quiet >= 150) {
              if (recheck()) { stable = 0; quiet = t; last = undefined; raf = win.requestAnimationFrame(frame); return; }
              end("settled"); return;
            }
          } else { stable = 0; quiet = t; }
          last = current;
          raf = win.requestAnimationFrame(frame);
        }
        function land(behavior) {
          if (opt.centerVisible || typeof opt.top === 'number' || typeof opt.offset === 'number' || typeof opt.readingOffset === 'number') scroller.scrollTo({ top: measure(), behavior: behavior });
          else scroller.scrollTo({ top: measure(), behavior: behavior });
          o.wrote = scroller.scrollTop;
        }
        s.follow = { align: align, off: off };
        position = measure();
        var reduced = win.matchMedia && win.matchMedia("(prefers-reduced-motion: reduce)").matches;
        behavior = reduced ? "instant" : opt.behavior || "instant";
        land(behavior);
        cap = win.setTimeout(function () { end("cap"); }, 2000);
        raf = win.requestAnimationFrame(frame);
      };
      // A swap settling on another anchor must not end explicit navigation.
      // A following navigation re-aligns from its own observer and frames,
      // so a scheduler settle owes it no write.
      s.handle = { scroller: scroller, apply: apply, measure: function () { return null; }, end: function () { if (!s.follow) end("ended"); } };
      if (win.ResizeObserver) {
        s.ro = new win.ResizeObserver(function () { if (!s.done) apply(); });
        (main ? [doc.body] : Array.prototype.slice.call(scroller.children)).forEach(function (el) { if (el) s.ro.observe(el); });
      }
      sessions.set(scroller, s);
      return s;
    }
    // own(scrollers) creates the scroll owners together (each one writes
    // overflow-anchor), so a capture's reads that follow share one layout.
    function own(list) { list.forEach(function (s) { owner(s); }); }
    function keeping(scroller) { var b = boardOwner(scroller); if (b) return b.keeping(); var s = sessions.get(scroller); return s ? s.handle : null; }
    // snapshot() is a read-only exposure view for one synchronous pass with
    // no DOM write inside it: each scroller's viewport and each ancestor's
    // scroller are measured once. Per-node keep(capture:false).visible
    // rescans every sticky head, which over a whole board's panels froze
    // every board update for ~1 s (100 topics).
    function snapshot() {
      var views = new Map(), under = new Map(), rects = new Map(), visibility = new Map();
      function read(node) { if (!rects.has(node)) rects.set(node, node.getBoundingClientRect()); return rects.get(node); }
      var overview = inOverviewMode();
      function scroller(node) {
        var parent = node && node.parentElement;
        if (parent && under.has(parent)) return under.get(parent).scroller;
        var cached = scrollerCacheLookup(node, overview);
        if (cached) return cached.scroller;
        var chain = [], parents = [], states = [], found = null, speculative = false, hitTerminal = false, localHit = false;
        for (var p = parent; p && p !== doc.body && p !== doc.documentElement; p = p.parentElement) {
          if (under.has(p)) {
            localHit = true;
            var hit = under.get(p);
            found = hit.scroller;
            if (hit.speculative) speculative = true;
            if (hit.hitTerminal) hitTerminal = true;
            break;
          }
          var state = scrollerAncestorState(p, overview);
          chain.push(p);
          parents.push(p);
          states.push(state);
          if (state & SCROLLER_DOCUMENT_FLOW) { found = docScroller(); hitTerminal = true; break; }
          if (state & SCROLLER_FAST) { found = p; hitTerminal = true; break; }
          if (isNonScrollWrapper(p) || isOverviewClippedTopic(p, overview)) continue;
          var oy = overflowYOf(p);
          if (oy === "auto" || oy === "scroll" || oy === "overlay") {
            if (ownsBody(p) || p.scrollHeight > p.clientHeight) { found = p; hitTerminal = true; break; }
            speculative = true;
          }
        }
        if (!found) found = docScroller();
        var entry = { scroller: found, speculative: speculative, hitTerminal: hitTerminal };
        chain.forEach(function (c) { under.set(c, entry); });
        if (scrollerCache && node && typeof node === "object" && !speculative && !localHit && parents.length) {
          scrollerCache.set(node, { scroller: found, parents: parents, states: states, overview: overview, gen: layoutGen, hitTerminal: hitTerminal });
        }
        return found;
      }
      // rendered() reads style (checkVisibility): once per node per pass.
      var shown = new Map();
      function cachedRendered(node) {
        if (!shown.has(node)) shown.set(node, rendered(node));
        return shown.get(node);
      }
      function visible(node) {
        if (visibility.has(node)) return visibility.get(node);
        if (!cachedRendered(node)) { visibility.set(node, false); return false; }
        var s = scroller(node), v = views.get(s);
        if (!v) { v = viewport(s, read); views.set(s, v); }
        var result = exposed(node, s, v, read);
        visibility.set(node, result);
        return result;
      }
      return { scroller: scroller, visible: visible, rendered: cachedRendered };
    }
    return { invalidate: invalidate, watch: subscribe, unwatch: unwatch, sweep: sweep, dispose: dispose, seen: seen, keep: keep, pin: pin, pinning: pinning, idle: idle, place: place, keeping: keeping, jump: jump, bands: bands, snapshot: snapshot, rendered: rendered, own: own, owner: owner };
  }
