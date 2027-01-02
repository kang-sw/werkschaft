  // Build the held bubble from the accepted send.
  function outboxBubble(m) {
    var el = doc.createElement("div"), mh = doc.createElement("div"), bub = doc.createElement("div");
    var canSteer = doc.querySelector("#r-convlive .clive")?.getAttribute("data-can-steer") !== "0";
    var steered = canSteer && (m.steered === true || (m.steered === undefined && !!(m.body && m.body.steer)));
    var tpl = doc.querySelector("#heldacts");
    var src = doc.querySelector("#convo .msg .src.wb");
    var tag = steered
      ? (doc.querySelector("#r-convlive .steertag") || (tpl && tpl.content && tpl.content.querySelector(".steertag")))
      : (doc.querySelector("#r-convlive .heldtag:not(.steertag)") || (tpl && tpl.content && tpl.content.querySelector(".heldtag:not(.steertag)")));
    if (tag) tag = tag.cloneNode(true);
    else {
      tag = doc.createElement("span");
      tag.className = steered ? "heldtag steertag" : "heldtag";
      if (typeof wsT === "function") {
        var labelKey = steered ? "held.steer" : "held.held";
        var titleKey = steered ? "held.steer.title" : "held.held.title";
        var stLabel = wsT(labelKey);
        if (stLabel && stLabel !== labelKey) tag.textContent = stLabel;
        var stTitle = wsT(titleKey);
        if (stTitle && stTitle !== titleKey) tag.title = stTitle;
      }
    }
    var steer = canSteer && !steered && !m.steerDeclined ? heldAct("steer", m.id) : null, cancel = heldAct("cancel", m.id);
    el.className = "msg user held";
    el.setAttribute("data-entry", m.id);
    mh.className = "mh";
    if (src) mh.appendChild(src.cloneNode(true));
    if (tag) mh.appendChild(tag);
    if (steer) mh.appendChild(steer);
    if (cancel) mh.appendChild(cancel);
    el.appendChild(mh);
    bub.className = "bub";
    // Match the server's inline capsule hydration & achips deduplication using only escaped DOM text.
    var chips = doc.createElement("div"), back = m.back;
    chips.className = "hchips";
    function singleLine(s) { return String(s || "").replace(/\s+/g, " ").trim(); }
    function attachSource(cap, build) {
      var tpl = doc.createElement("template");
      tpl.className = "icapsule-source";
      var root = tpl.content || tpl;
      build(root);
      cap.appendChild(tpl);
    }
    function appendDetailHeader(root, title, mono) {
      var hd = doc.createElement("div"), b = doc.createElement("b");
      hd.className = "icapsule-pop-hd";
      b.className = "icapsule-pop-title" + (mono ? " icapsule-mono" : "");
      b.textContent = title;
      hd.appendChild(b);
      root.appendChild(hd);
    }
    function makePill(kind, headText, valText, subText, titleText, monoHead) {
      var cap = doc.createElement("span"), hd = doc.createElement("b");
      cap.className = "icapsule icapsule-" + kind;
      hd.className = "icapsule-head" + (monoHead ? " icapsule-mono" : "");
      hd.textContent = headText;
      cap.appendChild(hd);
      if (valText) {
        appendText(cap, " ");
        var val = doc.createElement("span");
        val.className = "icapsule-val";
        val.textContent = valText;
        cap.appendChild(val);
      }
      if (subText) {
        var sub = doc.createElement("span");
        sub.className = "icapsule-sub";
        sub.textContent = subText;
        cap.appendChild(sub);
      }
      if (titleText) cap.setAttribute("title", titleText);
      return cap;
    }
    function makeInteractive(cap) {
      cap.setAttribute("data-icapsule", "1");
      cap.setAttribute("role", "button");
      cap.setAttribute("tabindex", "0");
      cap.setAttribute("aria-haspopup", "dialog");
      cap.setAttribute("aria-expanded", "false");
    }
    function appendText(parent, str) {
      if (!str) return;
      if (typeof doc.createTextNode === "function") { parent.appendChild(doc.createTextNode(str)); return; }
      var span = doc.createElement("span");
      span.textContent = str;
      parent.appendChild(span);
    }
    function appendImageTags(parent, text) {
      var re = /\[Image #([1-9][0-9]{0,5})\]/g, last = 0, match;
      while ((match = re.exec(text))) {
        if (match.index > last) appendText(parent, text.slice(last, match.index));
        var tagEl = doc.createElement("span");
        tagEl.className = "imgtag";
        tagEl.setAttribute("title", wsT("js.imgtag.title", match[1]));
        tagEl.textContent = "#" + match[1];
        parent.appendChild(tagEl);
        last = match.index + match[0].length;
      }
      if (last < text.length) appendText(parent, text.slice(last));
    }
    var backChips = (back.chips || []).slice(), usedChip = [];
    var backTopics = (back.topics || []).slice(), usedTopic = [];
    var backMentions = (back.mentions || []).slice(), usedMention = [];
    var backPicks = (back.picks || []).slice(), usedPick = [];
    var backConsoles = (back.consoles || []).slice(), usedConsole = [];
    var strippedText = typeof stripTextBlocks === "function" ? stripTextBlocks(m.back.text || "") : (typeof stripTextRefs === "function" ? Object.assign({ files: [] }, stripTextRefs(m.back.text || "")) : { text: m.back.text || "", refs: [], files: [] });
    var bubbleTextRefs = strippedText.refs || [], backTextRefs = {};
    bubbleTextRefs.forEach(function (r) { if (!backTextRefs[r.n]) backTextRefs[r.n] = r; });
    var bubbleTextFiles = (strippedText.files || []).slice(), backTextFiles = {};
    var bubbleBinFiles = [], backBinFiles = {};
    bubbleTextFiles.forEach(function (f) { if (!backTextFiles[f.n]) backTextFiles[f.n] = f; });
    (m.tfiles || []).forEach(function (f) {
      if (f.binary) addBinFile(f);
      else if (!backTextFiles[f.n]) { backTextFiles[f.n] = f; bubbleTextFiles.push(f); }
    });
    var fileMarker = bubbleBinFiles.length && new RegExp("^" + BIN_MARKER);
    function addBinFile(f) {
      if (!backBinFiles[f.n]) { backBinFiles[f.n] = f; bubbleBinFiles.push(f); }
    }
    function hydrateProseInto(parent, prose) {
      if (!prose) return;
      var wsc = window.WsCapsules;
      var hasMailbox = prose.indexOf("<mailbox ") >= 0 && !!(wsc && typeof wsc.parseMailboxTag === "function");
      if (!backChips.length && !backTopics.length && !backMentions.length && !backPicks.length && !backConsoles.length && !bubbleTextRefs.length && !bubbleTextFiles.length && !bubbleBinFiles.length && prose.indexOf("<") < 0) {
        appendImageTags(parent, prose);
        return;
      }
      var last = 0, i = 0, mbCtx = null;
      function isWord(ch) { return /[A-Za-z0-9_]/.test(ch); }
      while (i < prose.length) {
        var ch = prose.charAt(i);
        if (ch === "<") {
          var end = wsc.skipAttachment(prose, i);
          if (end > i) {
            if (i > last) appendImageTags(parent, prose.slice(last, i));
            appendText(parent, prose.slice(i, end));
            i = last = end;
            continue;
          }
          if (hasMailbox && prose.slice(i, i + 9) === "<mailbox ") {
            var mb = wsc.parseMailboxTag(prose, i);
            if (mb) {
              if (i > last) appendImageTags(parent, prose.slice(last, i));
              if (!mbCtx) mbCtx = wsc.viewingContext(doc);
              var mbEl = doc.createElement("span");
              mbEl.className = "icapsule icapsule-mailbox";
              mbEl.setAttribute("title", wsc.formatMailboxTooltip(mb.tag));
              mbEl.textContent = wsc.formatMailboxLabel(mb.tag, mbCtx);
              parent.appendChild(mbEl);
              i = mb.end; last = i; continue;
            }
          }
        } else if (ch === "(" && (i === 0 || !isWord(prose.charAt(i - 1)))) {
          var am = /^\(([0-9]{1,6})\)=([A-Za-z0-9]{1,16})/.exec(prose.slice(i));
          if (am) {
            var ci = -1;
            for (var k = 0; k < backChips.length; k++) {
              if (usedChip[k]) continue;
              var c = backChips[k], want = c.answer || "note";
              if (String(c.id) === am[1] && want === am[2]) { ci = k; break; }
            }
            if (ci >= 0) {
              if (i > last) appendImageTags(parent, prose.slice(last, i));
              var ac = backChips[ci], aval = ac.answer || "note", anote = String(ac.note || "");
              var apill = makePill("answer", "(" + ac.id + ")", aval, anote.trim() ? singleLine(anote) : "", anote);
              if (anote.trim()) {
                makeInteractive(apill);
                attachSource(apill, function (root) {
                  appendDetailHeader(root, "(" + ac.id + ") " + aval);
                  var body = doc.createElement("div"); body.className = "icapsule-pop-text"; body.textContent = anote;
                  root.appendChild(body);
                });
              }
              parent.appendChild(apill);
              usedChip[ci] = true;
              i += am[0].length; last = i; continue;
            }
          }
        } else if (ch === "{" && prose.slice(i, i + 2) === "{{") {
          var pm = /^\{\{(p[1-9][0-9]*)\}\}/.exec(prose.slice(i));
          if (pm) {
            var pid = pm[1], mi = -1;
            for (var mk = 0; mk < backMentions.length; mk++) {
              if (usedMention[mk]) continue;
              var mt = backMentions[mk].text || "";
              if (mt === pid || mt.indexOf(pid + " · ") === 0) { mi = mk; break; }
            }
            if (mi >= 0) {
              if (i > last) appendImageTags(parent, prose.slice(last, i));
              var mn = backMentions[mi], sub = (mn.text || "").indexOf(pid + " · ") === 0 ? mn.text.slice(pid.length + 3) : mn.text;
              var mpill = makePill("mention", pid, "", singleLine(sub), mn.text);
              makeInteractive(mpill);
              attachSource(mpill, function (root) {
                appendDetailHeader(root, "[" + mn.topic + "] " + pid);
                var qEl = doc.createElement("pre"); qEl.className = "icapsule-pop-quote"; qEl.textContent = mn.text || "";
                root.appendChild(qEl);
              });
              parent.appendChild(mpill);
              usedMention[mi] = true;
              i += pm[0].length; last = i; continue;
            }
          }
        } else if (ch === "[") {
          if (prose.slice(i, i + 6) === "[note:") {
            var ti = -1, tlen = -1;
            for (var tk = 0; tk < backTopics.length; tk++) {
              if (usedTopic[tk]) continue;
              var tn = backTopics[tk].topic || "";
              if (tn.length > tlen && prose.slice(i, i + 7 + tn.length) === "[note:" + tn + "]") { ti = tk; tlen = tn.length; }
            }
            if (ti >= 0) {
              if (i > last) appendImageTags(parent, prose.slice(last, i));
              var tc = backTopics[ti];
              var tpill = makePill("topic", "[" + tc.topic + "]", "", singleLine(tc.note), tc.note);
              makeInteractive(tpill);
              attachSource(tpill, function (root) {
                appendDetailHeader(root, "[" + tc.topic + "]");
                var body = doc.createElement("div"); body.className = "icapsule-pop-text"; body.textContent = tc.note || "";
                root.appendChild(body);
              });
              parent.appendChild(tpill);
              usedTopic[ti] = true;
              i += 7 + tlen; last = i; continue;
            }
          } else if (prose.slice(i, i + 9) === "[mention:") {
            var mni = -1, mnlen = -1;
            for (var mnk = 0; mnk < backMentions.length; mnk++) {
              if (usedMention[mnk]) continue;
              var mtop = backMentions[mnk].topic || "";
              if (mtop.length > mnlen && prose.slice(i, i + 10 + mtop.length) === "[mention:" + mtop + "]") { mni = mnk; mnlen = mtop.length; }
            }
            if (mni >= 0) {
              if (i > last) appendImageTags(parent, prose.slice(last, i));
              var mm = backMentions[mni], mhead = "[" + mm.topic + "]" + (mm.id ? " (" + mm.id + ")" : "");
              var mnpill = makePill("mention", mhead, "", singleLine(mm.text), mm.text);
              makeInteractive(mnpill);
              attachSource(mnpill, function (root) {
                appendDetailHeader(root, mhead);
                var qEl = doc.createElement("pre"); qEl.className = "icapsule-pop-quote"; qEl.textContent = mm.text || "";
                root.appendChild(qEl);
              });
              parent.appendChild(mnpill);
              usedMention[mni] = true;
              i += 10 + mnlen; last = i; continue;
            }
          } else if (prose.slice(i, i + 6) === "[pick:") {
            var pki = -1, pklen = -1;
            for (var pk = 0; pk < backPicks.length; pk++) {
              if (usedPick[pk]) continue;
              var psel = backPicks[pk].selector || "";
              if (psel.length > pklen && prose.slice(i, i + 7 + psel.length) === "[pick:" + psel + "]") { pki = pk; pklen = psel.length; }
            }
            if (pki >= 0) {
              if (i > last) appendImageTags(parent, prose.slice(last, i));
              var pp = backPicks[pki], ptitle = pp.url + "\n" + pp.selector + (pp.text ? "\n" + pp.text : "");
              var ppill = makePill("pick", pp.selector, "", singleLine(pp.text), ptitle, true);
              makeInteractive(ppill);
              attachSource(ppill, function (root) {
                appendDetailHeader(root, pp.selector, true);
                var urlEl = doc.createElement("div"); urlEl.className = "icapsule-pop-url"; urlEl.textContent = pp.url || "";
                root.appendChild(urlEl);
                if (pp.text) { var tx = doc.createElement("div"); tx.className = "icapsule-pop-text"; tx.textContent = pp.text; root.appendChild(tx); }
              });
              parent.appendChild(ppill);
              usedPick[pki] = true;
              i += 7 + pklen; last = i; continue;
            }
          } else if (prose.slice(i, i + 9) === "[console:") {
            var cni = -1, cnlen = -1;
            for (var ck = 0; ck < backConsoles.length; ck++) {
              if (usedConsole[ck]) continue;
              var curl = backConsoles[ck].url || "";
              if (curl.length > cnlen && prose.slice(i, i + 10 + curl.length) === "[console:" + curl + "]") { cni = ck; cnlen = curl.length; }
            }
            if (cni >= 0) {
              if (i > last) appendImageTags(parent, prose.slice(last, i));
              var cc = backConsoles[cni], chead = "console ×" + (cc.lines || []).length;
              var ctitle = cc.url + "\n" + (cc.lines || []).join("\n");
              var cpill = makePill("console", chead, "", cc.url, ctitle);
              makeInteractive(cpill);
              attachSource(cpill, function (root) {
                appendDetailHeader(root, chead);
                var urlEl = doc.createElement("div"); urlEl.className = "icapsule-pop-url"; urlEl.textContent = cc.url || "";
                var linesEl = doc.createElement("pre"); linesEl.className = "icapsule-pop-lines"; linesEl.textContent = (cc.lines || []).join("\n");
                root.appendChild(urlEl); root.appendChild(linesEl);
              });
              parent.appendChild(cpill);
              usedConsole[cni] = true;
              i += 10 + cnlen; last = i; continue;
            }
          } else if (fileMarker && prose.startsWith("[File #", i)) {
            var fm = fileMarker.exec(prose.slice(i));
            if (fm && backBinFiles[+fm[1]]) {
              if (i > last) appendImageTags(parent, prose.slice(last, i));
              parent.appendChild(makeBinFileTag(backBinFiles[+fm[1]]));
              i += fm[0].length; last = i; continue;
            }
          } else if ((bubbleTextRefs.length || bubbleTextFiles.length) && prose.slice(i, i + 7) === "[Text #") {
            var tm = /^\[Text #([1-9][0-9]{0,5})\]/.exec(prose.slice(i));
            if (tm && backTextRefs[+tm[1]] && typeof makeTextTag === "function") {
              if (i > last) appendImageTags(parent, prose.slice(last, i));
              parent.appendChild(makeTextTag(backTextRefs[+tm[1]]));
              i += tm[0].length; last = i; continue;
            }
            if (tm && backTextFiles[+tm[1]] && typeof makeTextFileTag === "function") {
              if (i > last) appendImageTags(parent, prose.slice(last, i));
              parent.appendChild(makeTextFileTag(backTextFiles[+tm[1]]));
              i += tm[0].length; last = i; continue;
            }
          }
        }
        i++;
      }
      if (last < prose.length) appendImageTags(parent, prose.slice(last));
    }
    function buildSelectionPill(s) {
      var first = s.mentions[0], head = "[" + first.topic + "]" + (first.id ? " (" + first.id + ")" : first.entry ? " " + first.entry : "");
      var titles = s.mentions.map(function (x) { return x.text; });
      if (s.comment && s.comment.trim()) titles.push(s.comment);
      var pill = makePill("selection", head, "", singleLine(first.text), titles.join("\n"));
      if (s.mentions.length > 1) {
        var cnt = doc.createElement("span"); cnt.className = "icapsule-count"; cnt.textContent = "+" + (s.mentions.length - 1);
        pill.insertBefore(cnt, pill.querySelector ? pill.querySelector(".icapsule-sub") : null);
      }
      if (s.comment && s.comment.trim()) {
        var mk = doc.createElement("span"); mk.className = "icapsule-note-mk"; mk.setAttribute("aria-hidden", "true"); mk.textContent = "\u270e";
        pill.appendChild(mk);
      }
      (s.images || []).forEach(function (n) {
        var imk = doc.createElement("span"); imk.className = "icapsule-img-mk"; imk.textContent = "#" + n;
        pill.appendChild(imk);
      });
      makeInteractive(pill);
      attachSource(pill, function (root) {
        var quotes = doc.createElement("div"); quotes.className = "icapsule-pop-quotes";
        s.mentions.forEach(function (sm) {
          var item = doc.createElement("div"), meta = doc.createElement("div"), b = doc.createElement("b"), qEl = doc.createElement("pre");
          item.className = "icapsule-pop-item"; meta.className = "icapsule-pop-meta";
          b.textContent = "[" + sm.topic + "]" + (sm.id ? " (" + sm.id + ")" : "") + (sm.entry ? " " + sm.entry : "");
          qEl.className = "icapsule-pop-quote"; qEl.textContent = sm.text;
          meta.appendChild(b); item.appendChild(meta); item.appendChild(qEl); quotes.appendChild(item);
        });
        root.appendChild(quotes);
        if (s.comment) {
          var com = doc.createElement("div"); com.className = "icapsule-pop-comment"; com.textContent = s.comment;
          root.appendChild(com);
        }
        if (s.images && s.images.length) {
          var imgsEl = doc.createElement("div"); imgsEl.className = "icapsule-pop-imgs";
          s.images.forEach(function (n) {
            var it = doc.createElement("span"); it.className = "imgtag"; it.textContent = "#" + n;
            imgsEl.appendChild(it);
          });
          root.appendChild(imgsEl);
        }
      });
      return pill;
    }
    // Mirrors pageview_capture.go renderCaptureInlineHTML. Full keys stay literal
    // for the shared translation sweep; every page value enters via textContent.
    var captureKeys = {
      "label": "js.capture.badge.label", "path": "js.capture.badge.path", "rect": "js.capture.badge.rect",
      "raster": "js.capture.badge.raster", "lineage-state": "js.capture.badge.lineage-state", "context": "js.capture.badge.context",
      "center": "js.capture.badge.center", "items": "js.capture.badge.items", "image": "js.capture.badge.image",
      "note": "js.capture.badge.note", "window": "js.capture.badge.window",
      "raster.attached": "js.capture.badge.raster.attached", "raster.older-shell": "js.capture.badge.raster.older-shell",
      "raster.secondary-window": "js.capture.badge.raster.secondary-window", "raster.unavailable": "js.capture.badge.raster.unavailable",
      "raster.capture-failed": "js.capture.badge.raster.capture-failed", "raster.image-removed": "js.capture.badge.raster.image-removed",
      "lineage.ok": "js.capture.badge.lineage.ok", "lineage.empty": "js.capture.badge.lineage.empty",
      "lineage.timeout": "js.capture.badge.lineage.timeout", "lineage.unavailable": "js.capture.badge.lineage.unavailable",
      "ancestors-truncated": "js.capture.badge.ancestors-truncated", "items-truncated": "js.capture.badge.items-truncated",
      "budget-truncated": "js.capture.badge.budget-truncated", "incomplete": "js.capture.badge.incomplete",
      "untrusted": "js.capture.badge.untrusted"
    };
    function captureLabel(key) { return captureKeys[key] ? wsT(captureKeys[key]) : ""; }
    var usedImage = {}, boundImage = {};
    function messagePic(n) {
      for (var pi = 0; pi < m.pics.length; pi++) if (m.pics[pi].n === n) return m.pics[pi];
      return null;
    }
    // bindCaptureImage is the client's used[n]: one badge owns one attachment.
    function bindCaptureImage(c) {
      var n = c.image;
      if (n === null || n === undefined || usedImage[n]) return 0;
      usedImage[n] = true;
      boundImage[n] = true;
      return n;
    }
    function buildCapturePill(c, imageN) {
      var rect = c.rect.x + "," + c.rect.y + "," + c.rect.width + "x" + c.rect.height;
      var head = captureLabel(c.card === "window" ? "window" : "label");
      var pill = makePill("capture", head, "", c.path || rect, head);
      if (imageN) {
        var imk = doc.createElement("span");
        imk.className = "icapsule-img-mk";
        imk.textContent = "#" + imageN;
        pill.appendChild(imk);
      }
      makeInteractive(pill);
      attachSource(pill, function (root) {
        var quotes = doc.createElement("div");
        quotes.className = "icapsule-pop-quotes";
        function item(titleText, value) {
          var it = doc.createElement("div"), meta = doc.createElement("div"), b = doc.createElement("b"), pre = doc.createElement("pre");
          it.className = "icapsule-pop-item";
          meta.className = "icapsule-pop-meta";
          b.textContent = titleText;
          pre.className = "icapsule-pop-quote";
          pre.textContent = value;
          meta.appendChild(b);
          it.appendChild(meta);
          it.appendChild(pre);
          quotes.appendChild(it);
        }
        function field(key, value) { item(captureLabel(key), value); }
        if (c.path) field("path", c.path);
        field("rect", rect);
        field("raster", captureLabel("raster." + c.raster));
        if (c.lineageState !== null && c.lineageState !== undefined) field("lineage-state", captureLabel("lineage." + c.lineageState));
        var d = c.dom;
        if (d) {
          var dim = doc.createElement("div");
          dim.className = "icapsule-pop-meta-dim";
          dim.textContent = captureLabel("untrusted");
          quotes.appendChild(dim);
          field("incomplete", captureLabel("incomplete"));
          if (d.context && d.context.length) field("context", d.context.join(" > "));
          if (d.ancestorsTruncated) field("ancestors-truncated", captureLabel("ancestors-truncated"));
          if (d.center !== null && d.center !== undefined) field("center", d.center);
          if (d.items && d.items.length) {
            var hd = doc.createElement("div"), hb = doc.createElement("b");
            hd.className = "icapsule-pop-meta";
            hb.textContent = captureLabel("items");
            hd.appendChild(hb);
            quotes.appendChild(hd);
            d.items.forEach(function (it) { item(it.selector, it.text); });
          }
          if (d.itemsTruncated) field("items-truncated", captureLabel("items-truncated"));
          if (d.budgetTruncated) field("budget-truncated", captureLabel("budget-truncated"));
        }
        root.appendChild(quotes);
        if (imageN) {
          var imgs = doc.createElement("div"), ihd = doc.createElement("div"), ib = doc.createElement("b"), pic = messagePic(imageN);
          imgs.className = "icapsule-pop-imgs";
          ihd.className = "icapsule-pop-meta";
          ib.textContent = captureLabel("image");
          ihd.appendChild(ib);
          imgs.appendChild(ihd);
          if (pic && pic.url) {
            var a = doc.createElement("a"), im = doc.createElement("img"), num = doc.createElement("span");
            a.className = "thumb";
            a.setAttribute("href", pic.url);
            a.setAttribute("target", "_blank");
            a.setAttribute("rel", "noopener noreferrer");
            a.setAttribute("title", pic.path || pic.name || "");
            im.className = "icapsule-pop-img";
            im.setAttribute("src", pic.url);
            im.setAttribute("alt", pic.name || "");
            im.setAttribute("loading", "lazy");
            num.className = "tnum";
            num.textContent = "#" + imageN;
            a.appendChild(im);
            a.appendChild(num);
            imgs.appendChild(a);
          } else {
            var ip = doc.createElement("span");
            ip.className = "ipath";
            ip.textContent = "[Image #" + imageN + "]";
            imgs.appendChild(ip);
          }
          root.appendChild(imgs);
        }
      });
      return pill;
    }
    function appendCapture(parent, c) {
      parent.appendChild(buildCapturePill(c, bindCaptureImage(c)));
      if (c.note) {
        var note = doc.createElement("span");
        note.className = "icapsule-capture-note";
        note.setAttribute("aria-label", captureLabel("note"));
        note.textContent = c.note;
        parent.appendChild(note);
      }
    }
    function buildUcmdCard(cmd) {
      var card = doc.createElement("div"), hd = doc.createElement("div");
      card.className = cmd.add ? "ucmd-req is-add" : "ucmd-req";
      hd.className = "ucmd-req-hd";
      var ico = doc.createElement("span");
      ico.className = "ucmd-req-ico";
      ico.setAttribute("aria-hidden", "true");
      if (typeof doc.createElementNS === "function") {
        var svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
        svg.setAttribute("class", "li");
        svg.setAttribute("aria-hidden", "true");
        var use = doc.createElementNS("http://www.w3.org/2000/svg", "use");
        use.setAttribute("href", "#l-square-terminal");
        svg.appendChild(use);
        ico.appendChild(svg);
      }
      hd.appendChild(ico);
      if (cmd.add) {
        var badge = doc.createElement("span");
        badge.className = "ucmd-req-badge";
        badge.textContent = wsT("js.ucmd.agent.badge");
        hd.appendChild(badge);
        var tool = doc.createElement("code");
        tool.className = "ucmd-req-tool-pill";
        tool.textContent = "session.register_user_command";
        hd.appendChild(tool);
        card.appendChild(hd);
        var req = doc.createElement("div");
        req.className = "ucmd-req-prompt";
        req.textContent = cmd.request;
        card.appendChild(req);
        return card;
      }
      var lbl = doc.createElement("span");
      lbl.className = "ucmd-req-label";
      lbl.textContent = cmd.label || wsT("js.ucmd.ask.header");
      hd.appendChild(lbl);
      if (cmd.edited) {
        var edText = String(wsT("js.ucmd.ask.edited") || "").trim().replace(/^\(+|\)+$/g, "");
        if (edText) {
          var ed = doc.createElement("span");
          ed.className = "ucmd-req-edited";
          ed.textContent = edText;
          hd.appendChild(ed);
        }
      }
      if (cmd.cwd) {
        var cwdEl = doc.createElement("span");
        cwdEl.className = "ucmd-req-cwd";
        cwdEl.setAttribute("title", cmd.cwd);
        cwdEl.textContent = cmd.cwd;
        hd.appendChild(cwdEl);
      }
      card.appendChild(hd);
      var pre = doc.createElement("pre"), code = doc.createElement("code");
      pre.className = "ucmd-req-cmd";
      code.textContent = cmd.cmd;
      pre.appendChild(code);
      card.appendChild(pre);
      if (cmd.prompt) {
        var pr = doc.createElement("div");
        pr.className = "ucmd-req-prompt";
        pr.textContent = cmd.prompt;
        card.appendChild(pr);
      }
      return card;
    }
    function hydrateUcmdOrProseInto(parent, text, prevS, nextS) {
      var uparts = text && text.indexOf("<ws:ucmd") >= 0 ? splitUcmdParts(text) : [{ text: text || "" }];
      uparts.forEach(function (up, idx) {
        if (up.ucmd) { parent.appendChild(buildUcmdCard(up.ucmd)); return; }
        var ps = idx === 0 && !!prevS, ns = idx === uparts.length - 1 && !!nextS;
        var t = up.text, hp = false, hn = false;
        if (ps) { var t1 = t.replace(/^(?:\r?\n){1,2}/, ""); hp = t1 !== t; t = t1; }
        if (ns) { var t2 = t.replace(/(?:\r?\n){1,2}$/, ""); hn = t2 !== t; t = t2; }
        if (idx > 0 && uparts[idx - 1].ucmd) t = t.replace(/^(?:\r?\n){1,2}/, "");
        if (idx + 1 < uparts.length && uparts[idx + 1].ucmd) t = t.replace(/(?:\r?\n){1,2}$/, "");
        if (!t) { if (ps && ns) appendText(parent, " "); return; }
        if (hp && !/^\s/.test(t)) t = " " + t;
        if (hn && !/\s$/.test(t)) t = t + " ";
        hydrateProseInto(parent, t);
      });
    }
    var part = null;
    if (strippedText.text) {
      part = doc.createElement("div");
      part.className = "hpart";
      var raw = strippedText.text, segs = [];
      if (raw.indexOf("<wb:selection") >= 0 && typeof selectionTags === "function" && typeof readSelectionBlock === "function") {
        var tags = selectionTags(raw), pos = 0;
        for (var ti = 0; ti < tags.length; ti++) {
          var start = tags[ti][0];
          if (raw.charAt(start + 1) === "/") continue;
          if (start > pos) segs.push({ text: raw.slice(pos, start) });
          var depth = 1, end = raw.length;
          for (ti++; ti < tags.length; ti++) {
            depth += raw.charAt(tags[ti][0] + 1) === "/" ? -1 : 1;
            if (!depth) { end = tags[ti][1]; break; }
          }
          var block = raw.slice(start, end);
          var sel = (start === 0 || raw.charAt(start - 1) === "\n") && (end === raw.length || /^\r?\n/.test(raw.slice(end))) ? readSelectionBlock(block) : null;
          if (sel) segs.push({ selection: sel });
          else segs.push({ text: block, plain: true });
          pos = end;
        }
        if (pos < raw.length) segs.push({ text: raw.slice(pos) });
      } else {
        segs.push({ text: raw });
      }
      // Selection groups keep their own source; only plain gaps may hold captures.
      if (raw.indexOf("<ws:capture") >= 0 && typeof parseCaptures === "function") {
        var expanded = [];
        segs.forEach(function (sg) {
          if (sg.selection || sg.plain || sg.text.indexOf("<ws:capture") < 0) { expanded.push(sg); return; }
          parseCaptures(sg.text).forEach(function (cp) {
            if (cp.capture) expanded.push({ capture: cp.capture });
            else if (cp.opaque) expanded.push({ text: cp.text, plain: true });
            else expanded.push({ text: cp.text });
          });
        });
        segs = expanded;
      }
      function badgeAt(i) { return i >= 0 && i < segs.length && !!(segs[i].selection || segs[i].capture); }
      segs.forEach(function (sg, idx) {
        if (sg.selection) {
          (sg.selection.images || []).forEach(function (n) { usedImage[n] = true; });
          part.appendChild(buildSelectionPill(sg.selection));
          return;
        }
        if (sg.capture) { appendCapture(part, sg.capture); return; }
        if (sg.plain) { appendText(part, sg.text); return; }
        hydrateUcmdOrProseInto(part, sg.text, badgeAt(idx - 1), badgeAt(idx + 1));
      });
    }
    function chip(cls, label, value, note, title) {
      var el = doc.createElement("span"), head = doc.createElement("b");
      el.className = "achip" + (cls ? " " + cls : "");
      head.textContent = label;
      el.appendChild(head);
      if (value) {
        var answer = doc.createElement("span");
        answer.textContent = " " + value;
        el.appendChild(answer);
      }
      if (note) {
        var detail = doc.createElement("span");
        detail.className = "anote";
        detail.textContent = note;
        el.appendChild(detail);
      }
      if (title || note) el.setAttribute("title", title || note);
      chips.appendChild(el);
    }
    backChips.forEach(function (c, i) { if (!usedChip[i]) chip("", "(" + c.id + ")", c.answer || "note", c.note); });
    backTopics.forEach(function (n, i) { if (!usedTopic[i]) chip("tchip", "[" + n.topic + "]", "", n.note); });
    backMentions.forEach(function (n, i) { if (!usedMention[i]) chip("mchip", "[" + n.topic + "]" + (n.id ? " (" + n.id + ")" : ""), "", n.text); });
    (back.closeRequests || []).forEach(function (r) { chip("close-request-chip", wsT("js.closerequest.label", r.topic), "", r.reason); });
    backPicks.forEach(function (p, i) { if (!usedPick[i]) chip("mchip pchip", p.selector, "", p.text, p.url + "\n" + p.selector + (p.text ? "\n" + p.text : "")); });
    backConsoles.forEach(function (c, i) { if (!usedConsole[i]) chip("mchip cchip", "console ×" + c.lines.length, "", c.url, c.url + "\n" + c.lines.join("\n")); });
    // dashboard.tmpl's held and userentry put the same badge first in .bub.
    if (back && back.voiceInput && typeof voiceBadge === "function") bub.appendChild(voiceBadge());
    if (back.stagedActions?.length && m.body.boardIncarnation === boardIncarnation) {
      validStagedActions(back.stagedActions).forEach(function (a) { chips.appendChild(stagedActionChip(a, false)); });
    }
    if (chips.firstChild) bub.appendChild(chips);
    if (part && part.firstChild) bub.appendChild(part);
    var loosePics = m.pics.filter(function (p) { return !boundImage[p.n]; });
    if (loosePics.length || bubbleTextRefs.length || bubbleTextFiles.length || bubbleBinFiles.length) {
      var th = doc.createElement("div");
      th.className = "thumbs";
      loosePics.forEach(function (p) {
        var a = doc.createElement("span"), im = doc.createElement("img"), num = doc.createElement("span");
        a.className = "thumb";
        im.src = p.url;
        im.alt = p.name;
        num.className = "tnum";
        num.textContent = "#" + p.n;
        a.appendChild(im);
        a.appendChild(num);
        th.appendChild(a);
      });
      if (typeof makeTextRefThumb === "function") {
        bubbleTextRefs.forEach(function (r) { th.appendChild(makeTextRefThumb(r)); });
      }
      if (typeof makeTextFileThumb === "function") {
        bubbleTextFiles.forEach(function (f) { th.appendChild(makeTextFileThumb(f)); });
      }
      bubbleBinFiles.forEach(function (f) { th.appendChild(makeBinFileThumb(f)); });
      bub.appendChild(th);
    }
    if (bub.firstChild) el.appendChild(bub);
    return el;
  }
