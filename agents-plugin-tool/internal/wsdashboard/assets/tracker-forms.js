  // ------------------------------------------------------- the markdown editor

  // One editor serves the item body edit (iw-ebody), the comment box (cbox), and a comment's
  // edit in place (tkcedit): a Write / Preview toggle over the textarea, which carries the @ / #
  // suggestion popup (data-mention), and a preview pane in its place while previewing. Each
  // place keeps its own save and cancel keys (the keydown handler goes by the textarea id).
  // The preview is the adapter's render of the text, the renderer the saved view uses, drawn
  // like the saved block (o.pv: its class); without render, the plain text. The textarea stays
  // in the page while hidden, so a save reads it as before.
  // o: { value, rows, label, placeholder, cls (the wrapper's extra class), pv, foot (HTML after
  // the text, inside the wrapper), src (source only: no Write / Preview toggle, no preview pane,
  // no @/# suggestions; edImages refuses images for it) }
  function editorHtml(id, o) {
    var on = !o.src && !!ui.edpv[id];
    // HTML consumes the first line feed after a textarea start tag.
    var value = esc(o.value || '').replace(/^\n/, '\n\n');
    if (o.src) {
      return '<div class="tked' + (o.cls ? ' ' + o.cls : '') + '"' + attr('ed', id) + ' data-src>' +
        '<textarea id="' + id + '" data-keep rows="' + (o.rows || 3) + '" spellcheck="false"' + (o.label ? ' aria-label="' + o.label + '"' : '') + (o.placeholder ? ' placeholder="' + o.placeholder + '"' : '') + '>' + value + '</textarea>' +
        (o.foot || '') + '</div>';
    }
    return '<div class="tked' + (o.cls ? ' ' + o.cls : '') + '"' + attr('ed', id) + '>' +
      '<div class="tked-tabs" role="group" aria-label="' + wsT("js.tk.ed.mode") + '">' +
      ['write', 'preview'].map(function (m) {
        return '<button type="button" class="tked-tab"' + attr('act', 'ed-mode') + attr('ed', id) + attr('mode', m) + ' aria-pressed="' + ((m === 'preview') === on) + '">' + (m === 'write' ? wsT("js.tk.ed.write") : wsT("js.tk.ed.preview")) + '</button>';
      }).join('') + '</div>' +
      '<textarea id="' + id + '" data-keep data-mention rows="' + (o.rows || 3) + '" aria-autocomplete="list" aria-controls="tkmpop" aria-expanded="false"' +
      (o.label ? ' aria-label="' + o.label + '"' : '') + (o.placeholder ? ' placeholder="' + o.placeholder + '"' : '') + (on ? ' hidden' : '') + '>' + value + '</textarea>' +
      '<div id="' + id + '-pv" class="' + pvClass(id, o.pv) + '"' + attr('pv', o.pv || '') + ' aria-live="polite"' + (on ? '' : ' hidden') + '>' + pvHtml(id) + '</div>' +
      (o.foot || '') + '</div>';
  }
  function pvClass(id, cls) { var st = ui.edpv[id]; return 'tked-pv' + (cls ? ' ' + cls : '') + (st && st.html != null && !st.err ? ' md' : ''); }
  function pvHtml(id) {
    var st = ui.edpv[id];
    if (!st) return '';
    if (!st.text.trim()) return '<span class="muted">' + wsT("js.tk.ed.empty") + '</span>';
    if (st.err != null) return '<span class="muted">' + wsT("js.tk.ed.failed", esc(st.err)) + '</span>';
    if (st.busy) return '<span class="muted">' + wsT("js.tk.ed.loading") + '</span>';
    return st.html != null ? refLinksHtml(st.html) : refLinks(esc(st.text));
  }
  // Switches editor id to mode ('write' or 'preview') in place, so the toggle keeps focus and a
  // re-render is not needed; a render that lands meanwhile draws the same state from ui.edpv.
  function edMode(id, mode) {
    var box = $(id), wrap = box && box.closest('.tked');
    if (!wrap || (mode === 'preview') === !!ui.edpv[id]) return;
    if (mode === 'preview') {
      if (MP) mentionClose();
      var st = ui.edpv[id] = { text: box.value, html: null, err: null, busy: false };
      if (AD.render && st.text.trim()) {
        st.busy = true;
        AD.render(ui.store, { text: st.text, attachments: edAtts(id), wiki: id === 'wk-ebody' ? wkRenderName() : undefined }, function (res) {
          if (ui.edpv[id] !== st) return; // back to write, or the editor closed
          st.busy = false;
          if (res && res.ok) st.html = String(res.html || ''); else st.err = String((res && res.error) || '');
          pvPaint(id);
        });
      }
    } else delete ui.edpv[id];
    var on = !!ui.edpv[id];
    box.hidden = on;
    $(id + '-pv').hidden = !on;
    Array.prototype.forEach.call(wrap.querySelectorAll('.tked-tab'), function (b) { b.setAttribute('aria-pressed', String((b.getAttribute('data-mode') === 'preview') === on)); });
    pvPaint(id);
    if (!on) box.focus();
  }
  function pvPaint(id) {
    var p = $(id + '-pv');
    if (!p) return;
    p.className = pvClass(id, p.getAttribute('data-pv'));
    p.innerHTML = pvHtml(id);
  }
  // An editor textarea's text kept in ui, so a re-render draws it back (the comment box keeps
  // its own draft across a render instead).
  function edKeep(t) {
    if (t.id === 'tkcedit' && ui.cedit) ui.cedit.body = t.value;
    else if (/^iw-e(title|body|proj)$/.test(t.id) && ui.iedit) { ui.iedit[{ 'iw-etitle': 'title', 'iw-ebody': 'body', 'iw-eproj': 'project' }[t.id]] = t.value; keepItemDraft(); }
    else if (t.id === 'wk-ebody' && wk().edit) wk().edit.text = t.value;
    else if (t.id === 'wk-epath' && wk().edit) wkPathKind(wk().edit, t.value);
  }

  // An image pasted or dropped into an editor (png, jpeg, gif, or webp, within the view's
  // attachments.max_bytes, checked here before any request) is uploaded at once through the
  // adapter's upload, which stages it until a write names it, then written into the text at the
  // caret as ![name](attachment:<oid>) and kept in ui.eatt[editor id]. A save sends the entries
  // whose attachment:<oid> is still in the text (savedAtts), and the preview's render request
  // carries them, so a pasted image shows before it is saved. Any other file, an oversized
  // image, and every image without upload (the mockup) get a notice and nothing else. An upload
  // that lands after its editor ended is dropped; its staged copy expires on the server.
  var IMG_TYPES = { 'image/png': 1, 'image/jpeg': 1, 'image/gif': 1, 'image/webp': 1 };
  function edImages(id, files, named) {
    var max = VS && VS.attachments ? VS.attachments.max_bytes : 0, store = ui.store;
    if (id === 'wk-ebody' && wkEditHtml(wk().edit)) return toast(wsT("js.tk.ed.img.off")); // an HTML page cannot show images
    files.forEach(function (f) {
      var label = esc((named && f.name) || wsT("js.tk.ed.img.this"));
      if (!AD.upload) return toast(wsT("js.tk.ed.img.off"));
      if (!IMG_TYPES[f.type]) return toast(wsT("js.tk.ed.img.type", label));
      if (max && f.size > max) return toast(wsT("js.tk.ed.img.big", label, fmtSize(max)));
      var list = ui.eatt[id] || (ui.eatt[id] = []);
      toast(wsT("js.tk.ed.img.busy", label));
      AD.upload(store, f, named ? f.name || '' : '', function (res) {
        var box = $(id);
        if (ui.store !== store || ui.eatt[id] !== list || !box) return; // the editor ended meanwhile
        if (!res || !res.ok || !res.attachment || !res.attachment.oid) return toast(wsT("js.tk.ed.img.fail", label, esc((res && res.error) || '')));
        var a = res.attachment;
        if (!list.some(function (x) { return x.oid === a.oid; })) list.push({ oid: a.oid, name: a.name, size: a.size, mime: a.mime });
        if (ui.edpv[id]) edMode(id, 'write');
        var alt = String(a.name || 'image').replace(/[\r\n]+/g, ' ').replace(/[\\\[\]]/g, '\\$&');
        edInsert(box, '![' + alt + '](attachment:' + a.oid + ')');
      });
    });
  }
  // Puts s at box's caret (its selection while it is not focused), spaced from the words around it.
  function edInsert(box, s) {
    var v = box.value, a = box.selectionStart, b = box.selectionEnd;
    if (a > 0 && !/\s/.test(v.charAt(a - 1))) s = ' ' + s;
    if (b < v.length && !/\s/.test(v.charAt(b))) s += ' ';
    box.setRangeText(s, a, b, 'end');
    edKeep(box); // setRangeText fires no input event
    if (box.id === 'cbox' || document.activeElement !== box) box.focus();
  }
  // The attachments editor id's text already had: an edit's stored ones, the composer's
  // hand-drafted ones (caps.attach, the mockup).
  function edBase(id) {
    var o = id === 'iw-ebody' ? ui.iedit && VS.items[ui.iedit.item] : id === 'tkcedit' ? ui.cedit && VS.comments[ui.cedit.cid] : null;
    return id === 'cbox' ? ui.adraft : o ? listOf(o.attachments) : [];
  }
  // edBase plus the editor's uploads, each oid once: the list a preview renders against.
  function edAtts(id) {
    var out = edBase(id).slice();
    listOf(ui.eatt[id]).forEach(function (a) { if (!out.some(function (x) { return x.oid === a.oid; })) out.push(a); });
    return out;
  }
  // The attachments a save of editor id with text sends: those whose attachment:<oid> is still in
  // the text, as a mention lasts while its @id does. Under caps.attach the base entries are
  // metadata drafted by hand, which no text names, so they stay as before.
  function savedAtts(id, text) {
    var base = edBase(id);
    return edAtts(id).filter(function (a) { return String(text).indexOf('attachment:' + a.oid) >= 0 || (CAPS.attach && base.indexOf(a) >= 0); });
  }

  // ------------------------------------------ @-mention and #-reference suggestion popup

  // An @ or a # at the start or after whitespace in an editor's textarea opens a list anchored at it,
  // filtered by the text after it: members for @, items (by alias and title) for #. It is driven
  // by input events, which fire during an IME composition as well, so a Hangul name or title
  // filters while it is still being composed.
  var MP = null; // the open popup: { box: the textarea id, ch: '@' or '#', start: index of ch, q: the text after it, idx: highlighted row, ids }
  // the focused editor textarea t, when it is one
  function mentionBox(t) { return t && t.hasAttribute && t.hasAttribute('data-mention') && own(t) ? t : null; }
  function mentionMatches(q) {
    q = q.toLowerCase();
    var pre = [], sub = [];
    Object.keys(VS.members).forEach(function (id) {
      var m = VS.members[id], pr = m.profile || {};
      if (m.removed) return;
      var keys = [id, m.name, pr.given, pr.family].filter(Boolean).map(function (x) { return String(x).toLowerCase(); });
      if (keys.some(function (x) { return x.indexOf(q) === 0; })) pre.push(id);
      else if (keys.some(function (x) { return x.indexOf(q) >= 0; })) sub.push(id);
    });
    return pre.concat(sub);
  }
  // items for a # token: alias prefix, then title prefix, then either containing it; hidden items
  // and the open item itself left out
  function refMatches(q) {
    q = q.toLowerCase();
    var a = [], b = [], c = [];
    VS.itemOrder.forEach(function (id) {
      var it = VS.items[id], al = it.alias.toLowerCase(), ti = it.title.toLowerCase();
      if (it.hidden || id === ui.item) return;
      if (al.indexOf(q) === 0) a.push(id); else if (ti.indexOf(q) === 0) b.push(id); else if (ti.indexOf(q) >= 0 || al.indexOf(q) >= 0) c.push(id);
    });
    return a.concat(b, c).slice(0, 30);
  }
  function mentionToken(box) {
    if (box.selectionStart !== box.selectionEnd) return null;
    var m = /(^|\s)([@#])([^\s@#]*)$/.exec(box.value.slice(0, box.selectionStart));
    return m ? { ch: m[2], start: box.selectionStart - m[3].length - 1, q: m[3] } : null;
  }
  // Opens, refilters, re-places, or closes the popup after the box's text or caret changed.
  function mentionSync() {
    var box = mentionBox(document.activeElement), tok = box && mentionToken(box);
    if (!tok || (MP && MP.box !== box.id)) mentionClose();
    if (!tok) return;
    var same = MP && MP.ch === tok.ch && MP.start === tok.start && MP.q === tok.q;
    MP = { box: box.id, ch: tok.ch, start: tok.start, q: tok.q, idx: same ? MP.idx : 0, ids: tok.ch === '#' ? refMatches(tok.q) : mentionMatches(tok.q) };
    if (MP.idx >= MP.ids.length) MP.idx = 0;
    trackerActivity();
    mentionDraw(box); mentionPlace(box);
  }
  function mentionDraw(box) {
    var p = $('tkmpop');
    var ref = MP.ch === '#';
    p.innerHTML = MP.ids.map(function (id, i) {
      var it = ref && VS.items[id];
      return '<li class="mopt' + (i === MP.idx ? ' on' : '') + '" role="option" id="tkmopt-' + i + '" aria-selected="' + (i === MP.idx) + '"' + attr('mp', i) + '>' +
        (ref ? '<span class="sti">' + SI.svg(stKey(it)) + '</span><span class="mn">' + esc(it.title) + '</span><span class="muted">' + esc(it.alias) + '</span>' :
          avHtml(id) + '<span class="mn">' + whoName(id) + '</span><span class="muted">' + esc(id) + '</span>') + '</li>';
    }).join('') || '<li class="qnone" role="presentation">' + (ref ? wsT("js.tk.ref.none") : wsT("js.tk.mention.none")) + '</li>';
    p.setAttribute('aria-label', ref ? wsT("js.tk.ref.tip") : wsT("js.tk.composer.mention.tip"));
    p.hidden = false;
    box.setAttribute('aria-expanded', 'true');
    box.setAttribute('aria-activedescendant', MP.ids.length ? 'tkmopt-' + MP.idx : '');
    var on = p.querySelector('.mopt.on');
    if (on) on.scrollIntoView({ block: 'nearest' });
  }
  // The @'s (or #'s) position in the viewport, measured on a hidden copy of the box laid out alike.
  function mentionAnchor(box) {
    var cs = getComputedStyle(box), d = document.createElement('div'), mark = document.createElement('span');
    ['boxSizing', 'width', 'paddingTop', 'paddingRight', 'paddingBottom', 'paddingLeft', 'borderTopWidth', 'borderRightWidth', 'borderBottomWidth', 'borderLeftWidth',
      'fontFamily', 'fontSize', 'fontWeight', 'fontStyle', 'letterSpacing', 'lineHeight', 'textTransform', 'wordSpacing', 'tabSize'].forEach(function (k) { d.style[k] = cs[k]; });
    d.style.cssText += ';position:absolute;visibility:hidden;top:0;left:-9999px;white-space:pre-wrap;overflow-wrap:break-word;border-style:solid';
    d.textContent = box.value.slice(0, MP.start);
    mark.textContent = MP.ch; d.appendChild(mark);
    box.parentNode.appendChild(d);
    var r = box.getBoundingClientRect(), x = r.left + mark.offsetLeft - box.scrollLeft, y = r.top + mark.offsetTop - box.scrollTop, lh = mark.offsetHeight;
    MP.anchor = { x: mark.offsetLeft, y: mark.offsetTop, height: lh };
    d.remove();
    return { x: x, top: y, bottom: y + lh };
  }
  // above the @ when it fits, so the box's text and send button stay visible; else below it
  function mentionPlace(box) {
    var p = $('tkmpop'), a = mentionAnchor(box), w = p.offsetWidth, h = p.offsetHeight;
    p.style.left = Math.max(8, Math.min(a.x - 4, innerWidth - w - 8)) + 'px';
    p.style.top = (a.top - h - 4 >= 8 ? a.top - h - 4 : Math.min(a.bottom + 4, innerHeight - h - 8)) + 'px';
  }
  function mentionScroll() {
    var mp = MP, box = $(mp.box), p = $('tkmpop');
    if (!box || document.activeElement !== box || !mentionToken(box)) {
      window.wsWritePhase(function () { if (MP === mp) mentionClose(); }, { owner: 'tracker', key: 'mention' });
      return;
    }
    // The caret's content offset is measured when its token is drawn. Scroll
    // only translates that content; it must not rebuild a hidden mirror.
    var anchor = mp.anchor;
    if (!anchor) return;
    var r = box.getBoundingClientRect(), x = r.left + anchor.x - box.scrollLeft, top = r.top + anchor.y - box.scrollTop;
    var w = p.offsetWidth, h = p.offsetHeight;
    var left = Math.max(8, Math.min(x - 4, innerWidth - w - 8));
    var y = top - h - 4 >= 8 ? top - h - 4 : Math.min(top + anchor.height + 4, innerHeight - h - 8);
    window.wsWritePhase(function () {
      if (MP !== mp) return;
      p.style.left = left + 'px'; p.style.top = y + 'px';
    }, { owner: 'tracker', key: 'mention' });
  }
  function mentionClose() {
    if (!MP) return;
    var box = $(MP.box);
    MP = null; $('tkmpop').hidden = true;
    trackerActivity();
    if (box) { box.setAttribute('aria-expanded', 'false'); box.removeAttribute('aria-activedescendant'); }
  }
  // Picking replaces the @query token with "@<id> " at the caret and records the id for the
  // editor's next write (the comment box's draft, or the edit's mpick); a #query token becomes
  // "#<alias> ", which the write reads back as a ref (refsIn).
  function mentionPick(i) {
    var box = MP && $(MP.box), id = MP && MP.ids[i];
    if (!box || !id) return;
    // The pick replaces the whole token, the part after the caret too (`@ma|ry`).
    var end = box.selectionStart + /^[^\s@#]*/.exec(box.value.slice(box.selectionStart))[0].length;
    var spaced = /\s/.test(box.value.charAt(end)), ref = MP.ch === '#';
    box.setRangeText((ref ? '#' + VS.items[id].alias : '@' + id) + (spaced ? '' : ' '), MP.start, end, 'end');
    if (spaced) box.selectionStart = box.selectionEnd = box.selectionEnd + 1;
    var picks = box.id === 'iw-ebody' ? ui.iedit && ui.iedit.mpick : box.id === 'tkcedit' ? ui.cedit && ui.cedit.mpick : ui.mdraft;
    if (!ref && picks && picks.indexOf(id) < 0) picks.push(id);
    edKeep(box); // setRangeText fires no input event
    mentionClose(); box.focus();
  }
  // The @ button: an @ at the caret (after a space when it would touch a word), then the popup.
  function mentionInsert() {
    var box = $('cbox');
    if (!box) return;
    edMode('cbox', 'write');
    box.focus();
    var s = box.selectionStart;
    box.setRangeText((s && !/\s/.test(box.value.charAt(s - 1)) ? ' ' : '') + '@', s, box.selectionEnd, 'end');
    mentionSync();
  }

