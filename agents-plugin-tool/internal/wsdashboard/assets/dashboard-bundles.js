  // Client-local views of server-canonical selection text. The Go parser is
  // authoritative: this reader accepts only its canonical serialization, and
  // keeps every failed envelope opaque. No request or inbox metadata is added.
  function selectionEscape(text, attr) {
    var out = String(text).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
    if (attr) out = out.replace(/"/g, "&quot;");
    return out.replace(/\[Image #([1-9][0-9]{0,5})\]/g, "&#91;Image #$1]");
  }
  function selectionUnescape(text) {
    var entities = { "&lt;": "<", "&gt;": ">", "&quot;": '"', "&amp;": "&", "&#91;": "[" };
    return text.replace(/&lt;|&gt;|&quot;|&amp;|&#91;/g, function (s) { return entities[s]; });
  }
  function selectionBlock(s) {
    var lines = ["<wb:selection>"].concat(s.mentions.map(function (m) {
      return '<wb:mention topic="' + selectionEscape(m.topic, true) + '"' + (m.id ? ' id="' + m.id + '"' : "") +
        (m.entry ? ' entry="' + m.entry + '"' : "") + ">" + selectionEscape(m.text) + "</wb:mention>";
    }));
    lines.push("<wb:comment>" + selectionEscape(s.comment) + "</wb:comment>");
    (s.images || []).forEach(function (n) { lines.push("[Image #" + n + "]"); });
    return lines.concat(["</wb:selection>"]).join("\n");
  }
  function readSelectionBlock(raw) {
    var text = raw.replace(/\r\n/g, "\n"), body = text.slice(15, -16), ms = [], m;
    if (text.slice(0, 15) !== "<wb:selection>\n" || text.slice(-16) !== "\n</wb:selection>") return null;
    var head = /^<wb:mention topic="([^"]*)"(?: id="([0-9]{1,6})")?(?: entry="(e[1-9][0-9]*)")?>([^<]*)<\/wb:mention>\n/;
    while ((m = head.exec(body))) {
      var mention = { topic: selectionUnescape(m[1]), text: selectionUnescape(m[4]) };
      if (!mention.topic.trim() || /[\r\n]/.test(mention.topic) || new TextEncoder().encode(mention.topic).length > 200 || !mention.text.trim()) return null;
      if (m[2]) mention.id = m[2];
      if (m[3]) mention.entry = m[3];
      ms.push(mention); body = body.slice(m[0].length);
    }
    m = /^<wb:comment>([^<]*)<\/wb:comment>([\s\S]*)$/.exec(body);
    if (!ms.length || ms.length > 50 || !m) return null;
    var s = { mentions: ms, comment: selectionUnescape(m[1]), images: [] }, tail = m[2];
    if (tail) {
      var lines = tail.split("\n");
      if (lines.shift() !== "") return null;
      for (var i = 0; i < lines.length; i++) {
        var image = /^\[Image #([1-9][0-9]{0,5})\]$/.exec(lines[i]);
        if (!image || s.images.indexOf(+image[1]) >= 0) return null;
        s.images.push(+image[1]);
      }
    }
    return selectionBlock(s) === text ? s : null;
  }
  // Locate envelopes with the same opacity boundary as the server lexer:
  // quoted attributes/comments/CDATA/instructions cannot expose nested groups.
  function selectionTags(text) {
    var tags = [], depth = 0, pos = 0;
    while (pos < text.length) {
      var start = text.indexOf("<", pos);
      if (start < 0) break;
      var body = text.slice(start), term = body.indexOf("<!--") === 0 ? "-->" : body.indexOf("<![CDATA[") === 0 ? "]]>" : body.indexOf("<?") === 0 ? "?>" : "";
      if (!term && body.indexOf("<!") === 0) return tags;
      if (term) {
        var stop = body.indexOf(term);
        if (stop < 0) return tags;
        pos = start + stop + term.length; continue;
      }
      var candidate = /^<\/?wb:selection(?:[^A-Za-z0-9_.:-]|$)/.test(body), quote = "", end = start + 1;
      for (; end < text.length; end++) {
        var ch = text.charAt(end);
        if (quote) { if (ch === quote) quote = ""; continue; }
        if (ch === '"' || ch === "'") quote = ch;
        else if (ch === ">" || ch === "<") break;
      }
      if (end === text.length || text.charAt(end) !== ">") {
        if (candidate) { tags.push([start, text.length]); return tags; }
        if (depth > 0) return tags;
        pos = start + 1; continue;
      }
      pos = end + 1;
      if (candidate) {
        tags.push([start, pos]);
        if (text.charAt(start + 1) !== "/") depth++;
        else if (depth > 0) depth--;
      }
    }
    return tags;
  }
  function splitSelectionText(text) {
    var tags = selectionTags(text), groups = [], cuts = [], out = "", last = 0;
    for (var i = 0; i < tags.length; i++) {
      var start = tags[i][0];
      if (text.charAt(start + 1) === "/") continue;
      var depth = 1, end = text.length;
      for (i++; i < tags.length; i++) {
        depth += text.charAt(tags[i][0] + 1) === "/" ? -1 : 1;
        if (!depth) { end = tags[i][1]; break; }
      }
      var s = (start === 0 || text.charAt(start - 1) === "\n") && (end === text.length || /^\r?\n/.test(text.slice(end))) ? readSelectionBlock(text.slice(start, end)) : null;
      if (!s) continue;
      groups.push(s);
      var separator = /^(?:\r?\n){1,2}/.exec(text.slice(end)), cutEnd = end + (separator ? separator[0].length : 0);
      out += text.slice(last, start); last = cutEnd; cuts.push([start, cutEnd]);
    }
    return { text: out + text.slice(last), groups: groups, cuts: cuts };
  }
  function selectionRanges(ranges, cuts) {
    return (Array.isArray(ranges) ? ranges : []).filter(function (r) {
      return r && !cuts.some(function (c) { return c[0] < r.end && c[1] > r.start; });
    }).map(function (r) {
      var shift = 0;
      cuts.forEach(function (c) { if (c[1] <= r.start) shift += c[1] - c[0]; });
      return Object.assign({}, r, { start: r.start - shift, end: r.end - shift });
    });
  }
  function selectionPrefix(groups) { return groups.length ? groups.map(selectionBlock).join("\n\n") + "\n\n" : ""; }

  // Canonical capture codec mirrors the inbox grammar and stored projection.
  // Decode once, then require identical serialization; never parse page HTML.
  var CAPTURE_DOM_BUDGET = 2048;
  var captureControls = /[\x00-\x1f\x7f-\x9f\u2028\u2029]/;
  var captureSpaces = /[\u0009-\u000d\u0020\u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]/;
  var captureLoneSurrogate = /[\ud800-\udbff](?![\udc00-\udfff])|(?<![\ud800-\udbff])[\udc00-\udfff]/;
  function escapeCaptureText(s) { return selectionEscape(s, false); }
  function escapeCaptureAttr(s) { return selectionEscape(s, true); }
  function captureValidSegment(s) {
    return typeof s === "string" && s.length > 0 && s.length <= 120 &&
      !captureSpaces.test(s) && !captureControls.test(s) && !captureLoneSurrogate.test(s);
  }
  function captureValidSelector(s) {
    return typeof s === "string" && s.length <= 120 && s.split(" > ").every(captureValidSegment);
  }
  function captureExact(raw, keys) {
    if (raw === null || typeof raw !== "object" || Array.isArray(raw)) return false;
    var proto = Object.getPrototypeOf(raw);
    return (proto === Object.prototype || proto === null) && Reflect.ownKeys(raw).length === keys.length &&
      keys.every(function (k) { return Object.prototype.hasOwnProperty.call(raw, k); });
  }
  function captureList(raw, max) {
    return Array.isArray(raw) && raw.length <= max && Reflect.ownKeys(raw).length === raw.length + 1 &&
      Array.from({ length: raw.length }, function (_, i) { return Object.prototype.hasOwnProperty.call(raw, i); }).every(Boolean);
  }
  function captureCut(s, units) {
    var end = s.slice(0, units);
    return /[\ud800-\udbff]$/.test(end) ? end.slice(0, -1) : end;
  }
  function serializeCaptureDOM(p) {
    var lines = ['<ws:dom untrusted="page-data" method="' + p.method + '" incomplete="true"' +
      (p.itemsTruncated ? ' items-truncated="true"' : "") + (p.budgetTruncated ? ' budget-truncated="true"' : "") + ">"];
    if (p.context.length) lines.push("<ws:context" + (p.ancestorsTruncated ? ' ancestors-truncated="true"' : "") + ">" +
      escapeCaptureText(p.context.join(" > ")) + "</ws:context>");
    if (p.center !== null) lines.push('<ws:center selector="' + escapeCaptureAttr(p.center) + '"/>');
    p.items.forEach(function (item) { lines.push('<ws:item selector="' + escapeCaptureAttr(item.selector) + '">' +
      escapeCaptureText(item.text) + "</ws:item>"); });
    return lines.concat("</ws:dom>").join("\n");
  }
  function captureProjectionFits(p) {
    return new TextEncoder().encode(serializeCaptureDOM(p)).length <= CAPTURE_DOM_BUDGET;
  }
  function fitCaptureProjection(p) {
    var out = Object.assign({}, p, { context: p.context.slice(), items: p.items.map(function (item) { return Object.assign({}, item); }) });
    for (var i = out.items.length - 1; i >= 0 && !captureProjectionFits(out); i--) {
      var item = out.items[i];
      while (item.text && !captureProjectionFits(out)) {
        out.budgetTruncated = true;
        item.text = captureCut(item.text, item.text.length - 1);
      }
    }
    while (out.context.length && !captureProjectionFits(out)) {
      out.context.shift();
      // The ancestor flag belongs to the optional context element.
      out.ancestorsTruncated = out.context.length > 0;
      out.budgetTruncated = true;
    }
    while (out.items.length > 1 && !captureProjectionFits(out)) {
      out.items.pop();
      out.itemsTruncated = out.budgetTruncated = true;
    }
    return out;
  }
  function validCaptureProjection(raw) {
    if (!captureExact(raw, ["v", "method", "context", "ancestorsTruncated", "center", "items", "itemsTruncated", "budgetTruncated"]) ||
        raw.v !== 1 || (raw.method !== "intersect" && raw.method !== "center") ||
        !captureList(raw.context, 6) || !raw.context.every(captureValidSegment) || typeof raw.ancestorsTruncated !== "boolean" ||
        (raw.ancestorsTruncated && !raw.context.length) || !(raw.center === null || captureValidSelector(raw.center)) ||
        !captureList(raw.items, 5) || (!raw.items.length && raw.center === null) ||
        typeof raw.itemsTruncated !== "boolean" || typeof raw.budgetTruncated !== "boolean") return null;
    var items = [];
    for (var i = 0; i < raw.items.length; i++) {
      var item = raw.items[i];
      if (!captureExact(item, ["selector", "text"]) || !captureValidSelector(item.selector) ||
          typeof item.text !== "string" || item.text.length > 80 || captureControls.test(item.text) || captureLoneSurrogate.test(item.text)) return null;
      items.push({ selector: item.selector, text: item.text });
    }
    return fitCaptureProjection({ v: 1, method: raw.method, context: raw.context.slice(),
      ancestorsTruncated: raw.ancestorsTruncated, center: raw.center, items: items,
      itemsTruncated: raw.itemsTruncated, budgetTruncated: raw.budgetTruncated });
  }
  function legacyLineageProjection(lineage) {
    if (!lineage || !captureValidSelector(lineage.target)) return null;
    var context = lineage.chain.slice(-6), invalid = -1;
    // Invalid roots cannot anchor a selector. Keep only the contiguous valid tail.
    for (var i = 0; i < context.length; i++) if (!captureValidSegment(context[i])) invalid = i;
    context = context.slice(invalid + 1);
    return validCaptureProjection({ v: 1, method: "center", context: context,
      ancestorsTruncated: context.length > 0 && (lineage.chain.length > 6 || invalid >= 0), center: null,
      items: [{ selector: lineage.target, text: captureCut(lineage.text, 80) }], itemsTruncated: false, budgetTruncated: false });
  }
  function captureEnvelope(c) {
    if (!c || ["frame", "image", "window"].indexOf(c.card) < 0) return "";
    if (c.card === "window") {
      if (c.path !== undefined && c.path !== "" || ["attached", "image-removed"].indexOf(c.raster) < 0) return "";
    } else if (typeof c.path !== "string" || !/^(?:\/|[A-Za-z]:[\\/]|\\\\)/.test(c.path) ||
        c.path.length > 4096 || captureControls.test(c.path) || captureLoneSurrogate.test(c.path)) return "";
    if (!c.rect || !["x", "y", "width", "height"].every(function (k) {
      return Number.isSafeInteger(c.rect[k]) && c.rect[k] >= (k === "width" || k === "height" ? 1 : 0);
    })) return "";
    if (["attached", "older-shell", "secondary-window", "unavailable", "capture-failed", "image-removed"].indexOf(c.raster) < 0 ||
        (c.raster === "attached") !== (c.image !== null) ||
        (c.image !== null && (!Number.isSafeInteger(c.image) || c.image < 1 || c.image > 999999))) return "";
    if (c.card === "image") {
      if (c.lineageState !== null || c.dom !== null) return "";
    } else if (["ok", "empty", "timeout", "unavailable"].indexOf(c.lineageState) < 0 ||
        (c.lineageState === "ok") !== (c.dom !== null)) return "";
    if (typeof c.note !== "string" || /\r/.test(c.note) || captureLoneSurrogate.test(c.note)) return "";
    var r = c.rect, open = "<ws:capture";
    if (c.path) open += ' path="' + escapeCaptureAttr(c.path) + '"';
    open += ' card="' + c.card + '" rect="' + r.x + "," + r.y + "," + r.width + "x" + r.height + '" raster="' + c.raster + '"';
    if (c.image !== null) open += ' image="' + c.image + '"';
    if (c.lineageState !== null) open += ' lineage-state="' + c.lineageState + '"';
    var lines = [open + ">"];
    if (c.dom !== null) {
      if (!captureExact(c.dom, ["method", "context", "ancestorsTruncated", "center", "items", "itemsTruncated", "budgetTruncated"])) return "";
      var p = Object.assign({ v: 1 }, c.dom);
      if (!validCaptureProjection(p) || !captureProjectionFits(p)) return "";
      lines.push(serializeCaptureDOM(p));
    }
    if (c.note) lines.push("<ws:note>" + escapeCaptureText(c.note) + "</ws:note>");
    return lines.concat("</ws:capture>").join("\n");
  }
  function readCaptureEnvelope(raw) {
    var openEnd = raw.indexOf("\n");
    if (openEnd < 0 || raw.slice(-14) !== "\n</ws:capture>") return null;
    var m = /^<ws:capture(?: path="([^"<]*)")? card="([^"<]*)" rect="([0-9]+),([0-9]+),([0-9]+)x([0-9]+)" raster="([^"<]*)"(?: image="([0-9]+)")?(?: lineage-state="([^"<]*)")?>$/.exec(raw.slice(0, openEnd));
    if (!m) return null;
    var c = { card: m[2], rect: { x: +m[3], y: +m[4], width: +m[5], height: +m[6] },
      raster: m[7], image: m[8] ? +m[8] : null, lineageState: m[9] || null, dom: null, note: "" };
    if (m[1] !== undefined) c.path = selectionUnescape(m[1]);
    var body = raw.slice(openEnd + 1, -13);
    if (body.indexOf("<ws:dom ") === 0) {
      var end = body.indexOf("\n</ws:dom>\n");
      if (end < 0) return null;
      var lines = body.slice(0, end).split("\n");
      var dm = /^<ws:dom untrusted="page-data" method="(intersect|center)" incomplete="true"( items-truncated="true")?( budget-truncated="true")?>$/.exec(lines[0]);
      if (!dm) return null;
      var d = { method: dm[1], context: [], ancestorsTruncated: false, center: null, items: [], itemsTruncated: !!dm[2], budgetTruncated: !!dm[3] }, pos = 1, cm;
      if (pos < lines.length && (cm = /^<ws:context( ancestors-truncated="true")?>([^<]*)<\/ws:context>$/.exec(lines[pos]))) {
        d.context = selectionUnescape(cm[2]).split(" > "); d.ancestorsTruncated = !!cm[1]; pos++;
      }
      if (pos < lines.length && (cm = /^<ws:center selector="([^"<]*)"\/>$/.exec(lines[pos]))) {
        d.center = selectionUnescape(cm[1]); pos++;
      }
      for (; pos < lines.length; pos++) {
        var im = /^<ws:item selector="([^"<]*)">([^<]*)<\/ws:item>$/.exec(lines[pos]);
        if (!im) return null;
        d.items.push({ selector: selectionUnescape(im[1]), text: selectionUnescape(im[2]) });
      }
      c.dom = d;
      body = body.slice(end + 11);
    }
    if (body !== "") {
      if (body.indexOf("<ws:note>") !== 0 || body.slice(-11) !== "</ws:note>\n") return null;
      var note = body.slice(9, -11);
      if (note.indexOf("<") >= 0) return null;
      c.note = selectionUnescape(note);
    }
    return captureEnvelope(c) === raw ? c : null;
  }
  function captureTags(text) {
    var tags = [], depth = 0, pos = 0;
    while (pos < text.length) {
      var start = text.indexOf("<", pos);
      if (start < 0) break;
      var body = text.slice(start), term = body.indexOf("<!--") === 0 ? "-->" : body.indexOf("<![CDATA[") === 0 ? "]]>" : body.indexOf("<?") === 0 ? "?>" : "";
      if (!term && body.indexOf("<!") === 0) return tags;
      if (term) {
        var stop = body.indexOf(term);
        if (stop < 0) return tags;
        pos = start + stop + term.length; continue;
      }
      var candidate = /^<\/?ws:capture(?:[^A-Za-z0-9_.:-]|$)/.test(body), quote = "", end = start + 1;
      for (; end < text.length; end++) {
        var ch = text.charAt(end);
        if (quote) { if (ch === quote) quote = ""; continue; }
        if (ch === '"' || ch === "'") quote = ch;
        else if (ch === ">" || ch === "<") break;
      }
      if (end === text.length || text.charAt(end) !== ">") {
        if (candidate) { tags.push([start, text.length]); return tags; }
        if (depth > 0) return tags;
        pos = start + 1; continue;
      }
      pos = end + 1;
      if (candidate) {
        tags.push([start, pos]);
        if (text.charAt(start + 1) !== "/") depth++;
        else if (depth > 0) depth--;
      }
    }
    return tags;
  }
  function parseCaptures(text) {
    var tags = captureTags(text), parts = [], last = 0;
    function append(raw, capture, opaque) {
      if (!raw) return;
      var prev = parts[parts.length - 1];
      if (capture === null && prev && prev.capture === null) { prev.text += raw; prev.opaque = prev.opaque || opaque; }
      else parts.push({ text: raw, capture: capture, opaque: opaque });
    }
    for (var i = 0; i < tags.length; i++) {
      var start = tags[i][0];
      if (text.charAt(start + 1) === "/") continue;
      append(text.slice(last, start), null, false);
      var depth = 1, end = text.length, nested = false;
      for (i++; i < tags.length; i++) {
        if (text.charAt(tags[i][0] + 1) === "/") depth--;
        else { depth++; nested = true; }
        if (!depth) { end = tags[i][1]; break; }
      }
      var raw = text.slice(start, end);
      var c = !nested && (start === 0 || text.charAt(start - 1) === "\n") &&
        (end === text.length || text.charAt(end) === "\n") ? readCaptureEnvelope(raw) : null;
      append(raw, c, c === null);
      last = end;
    }
    append(text.slice(last), null, false);
    return parts;
  }
  // Selection groups, including failed groups, own their complete source.
  // Only the plain gaps may expose a capture to the next codec.
  function parseCaptureMessage(text) {
    var tags = selectionTags(text), parts = [], last = 0;
    function plain(raw) {
      parts = parts.concat(parseCaptures(raw));
    }
    for (var i = 0; i < tags.length; i++) {
      var start = tags[i][0];
      if (text.charAt(start + 1) === "/") continue;
      plain(text.slice(last, start));
      var depth = 1, end = text.length;
      for (i++; i < tags.length; i++) {
        depth += text.charAt(tags[i][0] + 1) === "/" ? -1 : 1;
        if (!depth) { end = tags[i][1]; break; }
      }
      parts.push({ text: text.slice(start, end), capture: null, opaque: true });
      last = end;
    }
    plain(text.slice(last));
    return parts;
  }
  if (typeof window !== "undefined") window.WsCaptureCodec = {
    captureEnvelope: captureEnvelope, parseCaptures: parseCaptures, parseCaptureMessage: parseCaptureMessage,
    escapeCaptureText: escapeCaptureText, escapeCaptureAttr: escapeCaptureAttr, serializeCaptureDOM: serializeCaptureDOM,
    validCaptureProjection: validCaptureProjection, fitCaptureProjection: fitCaptureProjection,
    legacyLineageProjection: legacyLineageProjection, CAPTURE_DOM_BUDGET: CAPTURE_DOM_BUDGET
  };
