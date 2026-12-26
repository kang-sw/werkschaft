  // --- audit view: floating window / bottom sheet renderer & body formatting ---
  var AU_TABS = ["in", "out", "meta", "raw", "events"];
  var AU_RANGE_CHUNK = 65536;

  function auEsc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function auFmtBytes(n) {
    if (typeof n !== "number" || !isFinite(n) || n < 0) return "0 B";
    if (n < 1024) return Math.round(n) + " B";
    if (n < 1048576) return (n / 1024).toFixed(1) + " KB";
    return (n / 1048576).toFixed(1) + " MB";
  }

  function auFmtSpan(ms) {
    if (typeof ms !== "number" || !isFinite(ms) || ms <= 0) return "";
    if (ms < 100) return "<0.1s";
    if (ms < 10000) return (ms / 1000).toFixed(1) + "s";
    var s = Math.round(ms / 1000);
    if (s < 60) return s + "s";
    var m = Math.floor(s / 60);
    if (m < 60) return m + "m " + (s % 60) + "s";
    return Math.floor(m / 60) + "h " + (m % 60) + "m";
  }

  function auFmtCompactTok(n) {
    var abs = Math.abs(n);
    var sign = n < 0 ? "-" : "+";
    if (abs < 1000) return (n === 0 ? "0" : sign + String(Math.round(abs)));
    if (abs < 99950) return sign + (abs / 1000).toFixed(1) + "k";
    if (abs < 999500) return sign + Math.round(abs / 1000) + "k";
    return sign + (abs / 1e6).toFixed(1) + "M";
  }

  // Decision (610): token growth shows ctx_after - ctx_before on the first call
  // of a request, "·" on parallel siblings sharing request_id, and blank if null.
  function auTokenGrowthDisplay(summary, seenRequests) {
    if (!summary) return { text: "", sibling: false, delta: null };
    var cb = summary.ctx_before, ca = summary.ctx_after;
    if (typeof cb !== "number" || typeof ca !== "number" || !isFinite(cb) || !isFinite(ca)) {
      return { text: "", sibling: false, delta: null };
    }
    var reqId = typeof summary.request_id === "string" ? summary.request_id : "";
    if (reqId && seenRequests) {
      if (seenRequests[reqId]) return { text: "\u00b7", sibling: true, delta: null };
      seenRequests[reqId] = true;
    }
    var delta = ca - cb;
    return { text: auFmtCompactTok(delta), sibling: false, delta: delta };
  }

  // Estimated context tokens added by a tool call: (in_bytes + out_bytes) / 4,
  // floored at 1 when any bytes were transferred, 0 when both are zero.
  function auEstContextTokens(inBytes, outBytes) {
    var inB = typeof inBytes === "number" && isFinite(inBytes) && inBytes > 0 ? inBytes : 0;
    var outB = typeof outBytes === "number" && isFinite(outBytes) && outBytes > 0 ? outBytes : 0;
    var total = inB + outB;
    if (total <= 0) return 0;
    return Math.max(1, Math.round(total / 4));
  }

  function auEstContextText(inBytes, outBytes) {
    var est = auEstContextTokens(inBytes, outBytes);
    return est > 0 ? auFmtCompactTok(est) : "";
  }

  function auKnownNum(v) { return typeof v === "number" && isFinite(v) && v >= 0; }

  function auHasCtx(s) {
    return !!s && typeof s.ctx_before === "number" && typeof s.ctx_after === "number" &&
      isFinite(s.ctx_before) && isFinite(s.ctx_after);
  }

  // "in X \u00b7 out Y" over the known sides only; "" when neither is known.
  function auBytesSides(inB, outB, sep) {
    var parts = [];
    if (auKnownNum(inB)) parts.push("in " + auFmtBytes(inB));
    if (auKnownNum(outB)) parts.push("out " + auFmtBytes(outB));
    return parts.join(sep || " \u00b7 ");
  }

  // ws/do inner pre-preview sizes, from envelopes (meta) or summaries.
  function auInnerSides(sources) {
    var inB, outB;
    sources.forEach(function (src) {
      [src, src && src.meta].forEach(function (o) {
        if (!o) return;
        if (inB === undefined && auKnownNum(o.orig_in_bytes)) inB = o.orig_in_bytes;
        if (outB === undefined && auKnownNum(o.orig_out_bytes)) outB = o.orig_out_bytes;
      });
    });
    return auBytesSides(inB, outB);
  }

  function auInnerBadge(events) {
    var sides = auInnerSides(events);
    return sides ? '<span class="au-evmeta">' + auEsc(wsT("js.audit.bytes.inner", sides)) + "</span>" : "";
  }

  function auEstContextTitle(inBytes, outBytes, summary) {
    var inB = typeof inBytes === "number" && isFinite(inBytes) && inBytes > 0 ? inBytes : 0;
    var outB = typeof outBytes === "number" && isFinite(outBytes) && outBytes > 0 ? outBytes : 0;
    var est = auEstContextTokens(inB, outB);
    var parts = [];
    // Real usage is per request, so parallel calls share it.
    if (auHasCtx(summary)) {
      parts.push(wsT("js.audit.tok.ctx", auFmtCompactTok(summary.ctx_after - summary.ctx_before), summary.ctx_before, summary.ctx_after));
    }
    if (est > 0) {
      var tok = auFmtCompactTok(est).replace(/^\+/, "");
      parts.push(wsT("js.audit.tok.est.title", tok, auFmtBytes(inB), auFmtBytes(outB)));
    }
    return parts.join(" \u00b7 ");
  }

  function auUtf8Len(ch, code) {
    if (code <= 0x7f) return 1;
    if (code <= 0x7ff) return 2;
    if (code >= 0xd800 && code <= 0xdbff) return 4; // surrogate pair -> 4 UTF-8 bytes
    return 3;
  }

  function auUtf8ByteToCharIndex(str, byteOffset) {
    if (!str || byteOffset <= 0) return 0;
    var b = 0, i = 0, len = str.length;
    while (i < len && b < byteOffset) {
      var code = str.charCodeAt(i);
      var step = auUtf8Len(str, code);
      b += step;
      i += (step === 4 ? 2 : 1);
    }
    return i;
  }

  function auSplitLinesWithBytes(text, baseByte) {
    var src = String(text || "");
    var rawLines = src ? src.split("\n") : [];
    if (src.endsWith("\n")) rawLines.pop();
    var out = [], off = baseByte || 0;
    for (var i = 0; i < rawLines.length; i++) {
      var line = rawLines[i];
      var bytes = 0;
      for (var k = 0; k < line.length; k++) {
        var c = line.charCodeAt(k);
        var step = auUtf8Len(line, c);
        bytes += step;
        if (step === 4) k++;
      }
      out.push({ text: line.replace(/\r$/, ""), startByte: off, endByte: off + bytes });
      off += bytes + 1; // +1 for '\n'
    }
    return out;
  }

  function auRedChipHtml(rule, length, count) {
    var extra = count && count > 1 ? " \u00d7" + count : "";
    return '<span class="au-red" title="' + auEsc(wsT("js.audit.redacted.title", rule || "secret", length || 0)) + '">\ud83d\udd12 ' + auEsc(rule || "secret") + " \u00b7 " + auEsc(String(length || 0)) + "B" + auEsc(extra) + "</span>";
  }

  // Encoded payloads (data: URL bodies of 128+ chars, bare Base64 runs of
  // 1024+) as UTF-16 ranges. One linear pass; keep in step with
  // frontend/src/lib/ephemeral-audit-popup.ts (shared test vectors).
  function auB64Code(c) {
    return (c >= 48 && c <= 57) || (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || c === 43 || c === 47 || c === 45 || c === 95;
  }

  // Where the payload starts when colon ends the "data" of a base64 data: URL.
  function auDataPayload(s, colon) {
    if (s.slice(Math.max(0, colon - 4), colon).toLowerCase() !== "data") return -1;
    var head = s.slice(colon + 1, colon + 257), comma = head.indexOf(",");
    head = head.slice(0, comma);
    if (comma < 0 || /[\s"'`]/.test(head) || head.slice(-7).toLowerCase() !== ";base64") return -1;
    var parts = head.slice(0, -7).split(";");
    if (!/^[\w!#$&^.+-]+\/[\w!#$&^.+-]+$/.test(parts[0])) return -1;
    for (var i = 1; i < parts.length; i++) if (parts[i].indexOf("=") < 1) return -1;
    return colon + comma + 2;
  }

  function auEncodedRanges(s) {
    var out = [], n = s.length, i = 0, url = false;
    if (n < 128) return out;
    while (i < n) {
      var c = s.charCodeAt(i);
      if (auB64Code(c)) {
        var j = i, upper = 0, lower = 0, digit = 0, plus = 0, slash = 0, dash = 0, under = 0;
        for (; j < n && auB64Code(c = s.charCodeAt(j)); j++) {
          if (c >= 65 && c <= 90) upper++;
          else if (c >= 97 && c <= 122) lower++;
          else if (c <= 57 && c >= 48) digit++;
          else if (c === 43) plus++;
          else if (c === 47) slash++;
          else if (c === 45) dash++;
          else under++;
        }
        var end = j;
        while (s.charCodeAt(end) === 61) end++;
        // "=" followed by more payload characters is a separator, not padding.
        var pad = auB64Code(s.charCodeAt(end)) ? 0 : Math.min(end - j, 2), len = j - i + pad;
        if (!url && len >= 1024 && upper && lower && digit) {
          var sep = dash + under;
          // Paths and word-separated identifiers stay readable.
          var path = (slash >= 4 && !plus && !pad) || (s.charAt(i) === "/" && /[.~]/.test(s.charAt(i - 1)));
          var name = sep && (plus || slash || sep * 16 > len || ((!dash || !under) && sep * 32 > len));
          if (!path && !name) out.push({ start: i, end: i + len, kind: "bare" });
        }
        i = end;
        continue;
      }
      if (c === 58) {
        var p = auDataPayload(s, i);
        if (p >= 0) {
          var q = p;
          while (q < n && auB64Code(s.charCodeAt(q))) q++;
          var stop = q;
          while (stop < q + 2 && s.charCodeAt(stop) === 61) stop++;
          if (stop - p >= 128) {
            out.push({ start: p, end: stop, kind: "data" });
            url = false;
            i = stop;
            continue;
          }
        }
        if (s.charCodeAt(i + 1) === 47 && s.charCodeAt(i + 2) === 47) url = true;
      } else if (c === 92 && /[nrt]/.test(s.charAt(i + 1))) {
        url = false;
        i += 2;
        continue;
      } else if (c <= 32 || "\"'`<>()[]{},|".indexOf(s.charAt(i)) >= 0) {
        url = false;
      }
      i++;
    }
    return out;
  }

  function auB64Label(len, open) {
    var key = open ? "js.audit.b64.hide" : "js.audit.b64.show", size = auFmtBytes(len);
    var label = String(wsT(key, size));
    return label.indexOf(key) === 0 ? "base64 \u00b7 " + size + " \u00b7 " + (open ? "hide" : "show") : label;
  }

  // Display only: render(a, b) draws a slice, isOpen(a, b) expands a run.
  function auCollapseHtml(text, render, isOpen) {
    render = typeof render === "function" ? render : function (a, b) { return auEsc(text.slice(a, b)); };
    var runs = auEncodedRanges(text), html = "", at = 0;
    for (var i = 0; i < runs.length; i++) {
      var r = runs[i], open = !!isOpen && isOpen(r.start, r.end);
      html += render(at, r.start) +
        '<span class="au-b64" data-au-b64="' + (open ? "expanded" : "collapsed") + '">' +
        '<button type="button" class="au-red au-b64-chip" data-au-b64-toggle aria-expanded="' + open + '" data-au-b64-alt="' + auEsc(auB64Label(r.end - r.start, !open)) + '">' +
        auEsc(auB64Label(r.end - r.start, open)) + "</button>" +
        '<span class="au-b64-raw"' + (open ? "" : " hidden") + ">" + render(r.start, r.end) + "</span></span>";
      at = r.end;
    }
    return html + render(at, text.length);
  }

  // The inspector's match marks are the server's spans (the event route's
  // "matches", see dashboard-audit.js): each is {line, start, end} with the
  // line's number in the server's numbering and start/end in UTF-16 code units
  // within that line, so this renderer only slices. It runs no matcher of its
  // own: RE2 syntax, rune width and the stored_trunc seam rule are the
  // server's.
  function auSpansByLine(spans) {
    var byLine = Object.create(null);
    for (var i = 0; i < (spans ? spans.length : 0); i++) {
      var sp = spans[i];
      if (!sp || typeof sp.line !== "number" || typeof sp.start !== "number" || typeof sp.end !== "number" || sp.end <= sp.start) continue;
      (byLine[sp.line] = byLine[sp.line] || []).push(sp);
    }
    return byLine;
  }

  // Applies highlight spans AND literal redacted markers onto a plain line.
  // lineSpans are the server's spans on this line, sorted, in UTF-16 units of
  // text. A span is drawn around redaction chips, never inside a mask; one
  // wholly inside a mask draws nothing and is not counted. Pieces of one span
  // share its hit index.
  function auRenderLineText(text, lineStartByte, lineRedactions, lineSpans, matchState) {
    // 1. Replace stored "***" redactions whose byte offset falls inside this line,
    // and any inline ⟦REDACTED:rule:len⟧ markers if present.
    var segments = [];
    if (lineRedactions && lineRedactions.length) {
      var sorted = lineRedactions.slice().sort(function (a, b) { return a.localChar - b.localChar; });
      var pos = 0;
      for (var i = 0; i < sorted.length; i++) {
        var r = sorted[i];
        if (r.localChar < pos || r.localChar >= text.length) continue;
        if (text.slice(r.localChar, r.localChar + 3) === "***") {
          if (r.localChar > pos) segments.push({ type: "text", value: text.slice(pos, r.localChar), off: pos });
          segments.push({ type: "red", rule: r.rule, length: r.length, count: r.count });
          pos = r.localChar + 3;
        }
      }
      if (pos < text.length) segments.push({ type: "text", value: text.slice(pos), off: pos });
    } else {
      segments.push({ type: "text", value: text, off: 0 });
    }
    // Expand inline ⟦REDACTED:kind:len⟧ tokens if emitted directly.
    var expanded = [];
    var litRe = /\u27e6REDACTED:([^:\u27e7]+):(\d+)\u27e7/g;
    for (var s = 0; s < segments.length; s++) {
      var seg = segments[s];
      if (seg.type !== "text") { expanded.push(seg); continue; }
      var last = 0, m;
      litRe.lastIndex = 0;
      while ((m = litRe.exec(seg.value)) !== null) {
        if (m.index > last) expanded.push({ type: "text", value: seg.value.slice(last, m.index), off: seg.off + last });
        expanded.push({ type: "red", rule: m[1], length: Number(m[2]), count: 1 });
        last = m.index + m[0].length;
      }
      if (last < seg.value.length) expanded.push({ type: "text", value: seg.value.slice(last), off: seg.off + last });
    }
    var html = "", hitIdx = [], first = 0, spIdx = 0;
    function draw(from, to) {
      var out = "", cursor = from;
      if (lineSpans && matchState) {
        while (first < lineSpans.length && lineSpans[first].end <= from) first++;
        for (var k = first; k < lineSpans.length && lineSpans[k].start < to; k++) {
          var a = Math.max(lineSpans[k].start, cursor), b = Math.min(lineSpans[k].end, to);
          if (b <= a) continue;
          if (hitIdx[k] == null) hitIdx[k] = matchState.total++;
          var isCur = hitIdx[k] === matchState.activeIndex;
          out += auEsc(text.slice(cursor, a)) +
            '<mark class="au-hit' + (isCur ? " au-hit-cur" : "") + '" data-au-hit="' + hitIdx[k] + '">' + auEsc(text.slice(a, b)) + "</mark>";
          cursor = b;
        }
      }
      return out + auEsc(text.slice(cursor, to));
    }
    for (var e = 0; e < expanded.length; e++) {
      var part = expanded[e];
      if (part.type === "red") {
        html += auRedChipHtml(part.rule, part.length, part.count);
        continue;
      }
      // A run holding a search hit starts expanded so the mark is visible.
      html += auCollapseHtml(part.value,
        function (a, b) { return draw(part.off + a, part.off + b); },
        function (a, b) {
          if (!lineSpans) return false;
          // Runs ascend along the line, so one cursor walks the sorted spans.
          while (spIdx < lineSpans.length && lineSpans[spIdx].end <= part.off + a) spIdx++;
          return spIdx < lineSpans.length && lineSpans[spIdx].start < part.off + b;
        });
    }
    return html;
  }

  function auBuildRedactionsIndex(ev, field, storedTrunc) {
    var all = Array.isArray(ev && ev.redactions) ? ev.redactions : [];
    var matching = [];
    for (var i = 0; i < all.length; i++) {
      if (all[i] && all[i].field === field) matching.push(all[i]);
    }
    var head = [], tail = [], omitted = [];
    if (!storedTrunc) {
      for (var j = 0; j < matching.length; j++) {
        if (matching[j].count > 1) omitted.push(matching[j]);
        else head.push({ byteOffset: matching[j].offset, rule: matching[j].rule, length: matching[j].length, count: matching[j].count });
      }
      return { head: head, tail: tail, omitted: omitted };
    }
    var orig = storedTrunc.original_bytes || 0;
    var hb = storedTrunc.head_bytes || 0;
    var tb = storedTrunc.tail_bytes || 0;
    var tailStartOrig = orig - tb;
    for (var k = 0; k < matching.length; k++) {
      var r = matching[k];
      if (r.count > 1) { omitted.push(r); continue; }
      if (r.offset < hb) {
        head.push({ byteOffset: r.offset, rule: r.rule, length: r.length, count: r.count });
      } else if (r.offset >= tailStartOrig) {
        tail.push({ byteOffset: r.offset - tailStartOrig, rule: r.rule, length: r.length, count: r.count });
      } else {
        omitted.push(r);
      }
    }
    return { head: head, tail: tail, omitted: omitted };
  }

  function auRenderLinesBlock(lines, startLineNo, redactionsList, seenLocalByte, wholeUnseen, spansByLine, matchState, gap, jsonLines) {
    var html = gap && gap.line === 0 ? gap.html : "", seenDrawn = false;
    for (var i = 0; i < lines.length; i++) {
      var ln = lines[i], no = startLineNo + i;
      if (!seenDrawn && seenLocalByte != null && seenLocalByte >= 0 && ln.startByte >= seenLocalByte) {
        html += '<div class="au-seencut">' + auEsc(wsT("js.audit.seen.cut")) + "</div>";
        seenDrawn = true;
      }
      var lineReds = [];
      for (var r = 0; r < redactionsList.length; r++) {
        var rd = redactionsList[r];
        if (rd.byteOffset >= ln.startByte && rd.byteOffset <= ln.endByte) {
          var charIdx = auUtf8ByteToCharIndex(ln.text, rd.byteOffset - ln.startByte);
          lineReds.push({ localChar: charIdx, rule: rd.rule, length: rd.length, count: rd.count });
        }
      }
      var unseen = wholeUnseen || (seenLocalByte != null && seenLocalByte >= 0 && ln.startByte >= seenLocalByte);
      var lineHtml = jsonLines ? jsonLines[i] : auRenderLineText(ln.text, ln.startByte, lineReds, spansByLine && spansByLine[no], matchState);
      html += '<div class="au-line' + (unseen ? " au-unseen" : "") + '" data-line="' + no + '"><span class="au-lnum">' + no + '</span><span class="au-ltxt">' + (lineHtml || " ") + "</span></div>";
      if (gap && gap.line === no) html += gap.html;
      if (!seenDrawn && seenLocalByte != null && seenLocalByte > ln.startByte && seenLocalByte <= ln.endByte) {
        html += '<div class="au-seencut">' + auEsc(wsT("js.audit.seen.cut")) + "</div>";
        seenDrawn = true;
      }
    }
    return html;
  }

  // JSON.parse validates grammar only: emit original tokens so audit numbers,
  // duplicate keys and string escapes survive both display and Copy unchanged.
  function auPrettyJSON(source, highlight) {
    if (source.length > 262144) return source;
    try {
      var text = source.trim();
      if (text.charAt(0) === '"') text = JSON.parse(text);
      if (typeof text !== "string" || !/^[\[{]/.test(text.trim())) return source;
      text = text.trim();
      var tokens = /\s+|"(?:[^"\\\x00-\x1f]|\\(?:["\\/bfnrt]|u[0-9a-fA-F]{4}))*"|-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?|true|false|null|[{}\[\],:]/y;
      var parts = [], html = [], length = 0, depth = 0, previous = "", pos = 0;
      function emit(value, kind) {
        if (length + value.length > 524288) throw new Error("JSON output budget");
        length += value.length;
        parts.push(value);
        if (highlight) {
          var shown = kind === "string" ? auCollapseHtml(value) : auEsc(value);
          html.push(kind ? '<span class="au-json-' + kind + '">' + shown + "</span>" : shown);
        }
      }
      function newline() { emit("\n" + "  ".repeat(depth)); }
      while (pos < text.length) {
        tokens.lastIndex = pos;
        var match = tokens.exec(text);
        if (!match) return source;
        pos = tokens.lastIndex;
        var token = match[0];
        if (/^\s/.test(token)) continue;
        if (token === "}" || token === "]") {
          if (--depth < 0) return source;
          if (previous !== "{" && previous !== "[") newline();
        } else if (previous === "{" || previous === "[" || previous === ",") {
          newline();
        }
        var kind = /^[{}\[\],:]$/.test(token) ? "punct" :
          token.charAt(0) === '"' ? (/^\s*:/.test(text.slice(pos)) ? "key" : "string") :
          /^(true|false|null)$/.test(token) ? "literal" : "number";
        emit(token, kind);
        if (token === "{" || token === "[") {
          if (++depth > 64) return source;
        } else if (token === ":") emit(" ");
        previous = token;
      }
      JSON.parse(text);
      if (highlight) highlight.lines = html.join("").split("\n");
      return parts.join("");
    } catch (_) { return source; }
  }

  function auRenderBodyContent(ev, field, opts) {
    opts = opts || {};
    var body = typeof (ev && ev[field]) === "string" ? ev[field] : "";
    var storedTrunc = ev && ev.stored_trunc && ev.stored_trunc[field];
    var rangeInfo = ev && ev.truncated && ev.range && ev.range[field];
    var modelSeen = ev ? ev.model_seen !== false : true;
    var seenBound = field === "in" ? (ev && ev.seen && ev.seen.in) : field === "out" ? (ev && ev.seen && ev.seen.out) : null;
    if (seenBound != null && typeof seenBound !== "number") seenBound = null;

    var isEstimatedCompaction = !!(ev && ev.kind === "compaction" && ev.meta && ev.meta.estimated);
    var estBanner = isEstimatedCompaction
      ? '<div class="au-banner"><strong>' + auEsc(wsT("js.audit.compaction.estimated.title")) + "</strong> " + auEsc(wsT("js.audit.compaction.estimated.note")) + "</div>"
      : "";

    if (!body && !storedTrunc && !rangeInfo) {
      return {
        html: estBanner + '<div class="au-state"><strong>' + auEsc(wsT("js.audit.part.empty")) + "</strong></div>",
        matchCount: 0,
        plainText: ""
      };
    }

    var reds = auBuildRedactionsIndex(ev, field, storedTrunc);
    // The server's spans for this body (opts.matches[field]); none while they
    // are pending, refused or not asked for.
    var bodyMatches = opts.matches && opts.matches[field];
    var spansByLine = bodyMatches ? auSpansByLine(bodyMatches.spans) : null;
    var matchState = { total: 0, activeIndex: typeof opts.activeMatch === "number" ? opts.activeMatch : 0 };
    var outHtml = estBanner;

    if (!modelSeen) {
      outHtml += '<div class="au-banner"><strong>' + auEsc(wsT("js.audit.unseen.title")) + "</strong> " + auEsc(wsT("js.audit.unseen.note")) + "</div>";
    }
    if (reds.omitted.length) {
      outHtml += '<div class="au-red-summary">';
      for (var ri = 0; ri < reds.omitted.length; ri++) {
        outHtml += auRedChipHtml(reds.omitted[ri].rule, reds.omitted[ri].length, reds.omitted[ri].count);
      }
      outHtml += "</div>";
    }

    var jsonHighlight = {};
    // Formatting changes coordinates. Keep source lines whenever server byte
    // offsets or search spans are in use, and always keep the Raw tab verbatim.
    if (field !== "raw" && !storedTrunc && !rangeInfo && seenBound == null &&
        !reds.head.length && !reds.omitted.length && !opts.search && !bodyMatches &&
        body.length <= 262144) {
      body = auPrettyJSON(body, jsonHighlight);
    }

    outHtml += '<div class="au-code' + (opts.wrap !== false ? " au-wrap" : "") + '">';
    if (storedTrunc && typeof storedTrunc.head_bytes === "number") {
      // Number the concatenation exactly as the server does, including a line
      // spanning the stored head/tail seam (the server's spans never cross
      // it). Keep the gap as a separate row.
      var lines = auSplitLinesWithBytes(body, 0);
      var hb = storedTrunc.head_bytes;
      var seam = auUtf8ByteToCharIndex(body, hb);
      var gapLine = hb === 0 ? 0 : Math.max(1, (body.slice(0, seam).match(/\n/g) || []).length + (body.charAt(seam - 1) === "\n" ? 0 : 1));
      var combinedReds = reds.head.concat(reds.tail.map(function (r) {
        return { byteOffset: hb + r.byteOffset, rule: r.rule, length: r.length, count: r.count };
      }));
      var omitted = Math.max(0, (storedTrunc.original_bytes || 0) - hb - (storedTrunc.tail_bytes || 0));
      var gap = '<div class="au-trunc-row"><span>' + auEsc(wsT("js.audit.stored.trunc", auFmtBytes(omitted))) + "</span>" + (modelSeen && seenBound === hb ? '<span class="au-seencut-badge">' + auEsc(wsT("js.audit.seen.cut")) + "</span>" : "") + "</div>";
      outHtml += auRenderLinesBlock(lines, 1, combinedReds, modelSeen ? seenBound : null, !modelSeen, spansByLine, matchState, { line: gapLine, html: gap });
      if (!lines.length && hb !== 0) outHtml += gap;
    } else {
      var lines = auSplitLinesWithBytes(body, 0);
      outHtml += auRenderLinesBlock(lines, 1, reds.head, modelSeen ? seenBound : null, !modelSeen, spansByLine, matchState, null, jsonHighlight.lines);
    }
    outHtml += "</div>";

    if (rangeInfo && typeof rangeInfo.offset === "number") {
      var remaining = Math.max(0, (rangeInfo.total || 0) - rangeInfo.offset);
      outHtml += '<button type="button" class="au-loadmore" data-au-more="' + auEsc(field) + '" data-au-offset="' + auEsc(String(rangeInfo.offset)) + '">' +
        auEsc(wsT("js.audit.loadmore", auFmtBytes(remaining))) + "</button>";
    }

    return { html: outHtml, matchCount: matchState.total, matchCapped: !!(bodyMatches && bodyMatches.capped), plainText: body };
  }

  function auEnvelopeHasError(ev) {
    return !!(ev && ((ev.meta && (ev.meta.is_error || ev.meta.error)) || ev.subkind === "error"));
  }

  function auRenderMetaGrid(win) {
    var ev = win.activeEnvelope;
    var resEv = !win.inspectEventId ? win.resultEnvelope : null;
    var summary = win.inspectEventId ? win.activeSummary : win.callSummary;
    var rows = [];
    var push = function (k, v) {
      if (v == null || v === "") return;
      rows.push([k, String(v)]);
    };
    if (ev) {
      push(wsT("js.audit.meta.kind"), ev.kind + (ev.subkind ? " (" + ev.subkind + ")" : ""));
      push(wsT("js.audit.meta.id"), ev.id);
      push(wsT("js.audit.meta.call"), ev.call_id);
      push(wsT("js.audit.meta.harness"), ev.harness);
      push(wsT("js.audit.meta.at"), ev.at);
      push(wsT("js.audit.meta.model_seen"), ev.model_seen ? wsT("js.audit.meta.yes") : wsT("js.audit.meta.no"));
    }
    if (summary) {
      if (summary.duration_ms != null) push(wsT("js.audit.meta.duration"), summary.duration_ms + " ms");
      if (summary.request_id) push(wsT("js.audit.meta.request"), summary.request_id);
      if (summary.ctx_before != null || summary.ctx_after != null) {
        var cb = summary.ctx_before != null ? summary.ctx_before : "\u2014";
        var ca = summary.ctx_after != null ? summary.ctx_after : "\u2014";
        push(wsT("js.audit.meta.ctx_real"), auHasCtx(summary)
          ? wsT("js.audit.meta.ctx_delta", auFmtCompactTok(ca - cb), cb, ca)
          : cb + " \u2192 " + ca);
      }
    }
    var mergedMeta = Object.create(null);
    if (ev && ev.meta) {
      Object.keys(ev.meta).forEach(function (k) { mergedMeta[k] = ev.meta[k]; });
    }
    if (resEv && resEv.meta) {
      Object.keys(resEv.meta).forEach(function (k) {
        if (!(k in mergedMeta) || ((k === "is_error" || k === "error") && resEv.meta[k])) {
          mergedMeta[k] = resEv.meta[k];
        }
      });
    }
    if (mergedMeta.signature_only != null) push(wsT("js.audit.meta.sigonly"), String(mergedMeta.signature_only));
    if (mergedMeta.estimated != null) push(wsT("js.audit.meta.estimated"), mergedMeta.estimated ? wsT("js.audit.meta.yes") : wsT("js.audit.meta.no"));
    var keys = Object.keys(mergedMeta).sort();
    for (var i = 0; i < keys.length; i++) {
      var k = keys[i];
      if (/^(signature_only|estimated|orig_in_bytes|orig_out_bytes|image_count|image_bytes)$/.test(k)) continue;
      var val = mergedMeta[k];
      push("meta." + k, typeof val === "object" ? JSON.stringify(val) : String(val));
    }
    var outerId = (ev && ev.call_id) || (summary && summary.call_id) || win.callId;
    var resSummary = !win.inspectEventId && outerId
      ? (win.linkedEvents || []).find(function (x) { return auIsResultSummary(x, outerId); }) || null
      : null;
    if (ev || resEv || resSummary) {
      var inBytes = ev ? ev.in_bytes : undefined;
      // A tool_call envelope's out_bytes is 0 until its result is known.
      var outBytes = resEv ? resEv.out_bytes
        : (resSummary ? resSummary.out_bytes : (ev && ev.kind !== "tool_call" ? ev.out_bytes : undefined));
      var est = auEstContextTokens(inBytes, outBytes);
      if (est > 0) {
        push(wsT("js.audit.meta.tok_est"), wsT("js.audit.tok.est", auFmtCompactTok(est)) + " (" + auBytesSides(inBytes, outBytes, " + ") + ")");
      }
      var outer = auBytesSides(inBytes, outBytes);
      if (ev && auKnownNum(ev.raw_bytes)) outer += (outer ? " \u00b7 " : "") + "raw " + auFmtBytes(ev.raw_bytes);
      push(wsT("js.audit.meta.outer_bytes"), outer);
    }
    // Inner sizes are never added to the outer payload. An outer call shows
    // only those of events that name it as parent, one row per inner call.
    var own = auInnerSides([ev, resEv, summary, resSummary]);
    if (own) push(wsT("js.audit.meta.inner_bytes"), own);
    else if (!win.inspectEventId && outerId) {
      var inner = new Map();
      (win.linkedEvents || []).forEach(function (x) {
        if (!x || x.parent_id !== outerId) return;
        var key = x.call_id || x.id;
        if (!inner.has(key)) inner.set(key, []);
        inner.get(key).push(x);
      });
      inner.forEach(function (list, key) {
        var sides = auInnerSides(list);
        if (sides) push(wsT("js.audit.meta.inner_bytes"), (list[0].subkind || key) + ": " + sides);
      });
    }
    var img = [ev && ev.meta, resEv && resEv.meta, summary, resSummary].find(function (o) {
      return o && auKnownNum(o.image_count) && o.image_count > 0;
    });
    if (img) {
      push(wsT("js.audit.meta.images"), auKnownNum(img.image_bytes)
        ? wsT("js.audit.meta.images_bytes", img.image_count, auFmtBytes(img.image_bytes))
        : img.image_count);
    }
    if (!rows.length) return '<div class="au-state">' + auEsc(wsT("js.audit.part.empty")) + "</div>";
    return '<div class="au-meta">' + rows.map(function (r) {
      var val = r[1];
      var vHtml = /^\/s\/[^"'<>\s]+$/.test(val)
        ? '<a class="au-v au-meta-link" href="' + auEsc(val) + '">' + auEsc(val) + "</a>"
        : '<span class="au-v">' + auEsc(val) + "</span>";
      return '<div class="au-kv"><span class="au-k">' + auEsc(r[0]) + "</span>" + vHtml + "</div>";
    }).join("") + "</div>";
  }

  function auRenderRawTab(ev, opts) {
    if (!ev) return { html: '<div class="au-state">' + auEsc(wsT("js.audit.part.empty")) + "</div>", matchCount: 0, plainText: "" };
    if (ev.kind === "other") {
      var banner = '<div class="au-banner"><strong>' + auEsc(wsT("js.audit.raw.other.title")) + "</strong> " + auEsc(wsT("js.audit.raw.other.sub")) + "</div>";
      var res = auRenderBodyContent(ev, "raw", opts);
      return { html: banner + res.html, matchCount: res.matchCount, matchCapped: res.matchCapped, plainText: res.plainText };
    }
    var clone = Object.assign({}, ev);
    delete clone.raw;
    var normJson = JSON.stringify(clone, null, 2);
    var synthetic = { in: normJson, model_seen: true };
    var normBanner = '<div class="au-banner"><strong>' + auEsc(wsT("js.audit.raw.normalized.title")) + "</strong> " + auEsc(wsT("js.audit.raw.normalized.sub")) + "</div>";
    // The normalized view is built here, not stored: the server has no text to
    // match, so it carries no marks.
    var bodyRes = auRenderBodyContent(synthetic, "in", Object.assign({}, opts, { matches: null }));
    return { html: normBanner + bodyRes.html, matchCount: bodyRes.matchCount, plainText: normJson };
  }

  function auRenderLinkedEventsTab(win) {
    var evs = Array.isArray(win.linkedEvents) ? win.linkedEvents : [];
    if (!evs.length) {
      return '<div class="au-state"><strong>' + auEsc(wsT("js.audit.events.empty")) + "</strong></div>";
    }
    return '<ul class="au-evlist">' + evs.map(function (ev) {
      var title = ev.title || ev.subkind || ev.kind || ev.id;
      var meta = (ev.in_bytes || ev.out_bytes) ? auFmtBytes((ev.in_bytes || 0) + (ev.out_bytes || 0)) : "";
      return '<li><button type="button" class="au-evrow" data-au-ev="' + auEsc(ev.id) + '">' +
        '<span class="au-evkind">' + auEsc(ev.kind + (ev.subkind ? ":" + ev.subkind : "")) + "</span>" +
        '<span class="au-evtitle" title="' + auEsc(title) + '">' + auEsc(title) + "</span>" +
        (meta ? '<span class="au-evmeta">' + auEsc(meta) + "</span>" : "") + auInnerBadge([ev]) +
        "</button></li>";
    }).join("") + "</ul>";
  }

  function auRenderWindowError(errState) {
    if (!errState) return "";
    if (errState.truncated) {
      return '<div class="au-state"><span>' + auEsc(wsT("js.audit.call.truncated")) + "</span></div>";
    }
    if (errState.incomplete) {
      return '<div class="au-state"><strong>' + auEsc(wsT("js.audit.err.incomplete.title")) + "</strong><span>" + auEsc(wsT("js.audit.err.incomplete.sub")) + '</span><button type="button" class="au-retry-btn" data-au-retry>' + auEsc(wsT("js.audit.err.retry")) + "</button></div>";
    }
    if (errState.status === 410) {
      return '<div class="au-state"><strong>' + auEsc(wsT("js.audit.err.stale.title")) + "</strong><span>" + auEsc(wsT("js.audit.err.stale.sub")) + '</span><button type="button" class="au-retry-btn" data-au-restart>' + auEsc(wsT("js.audit.err.stale.action")) + "</button></div>";
    }
    if (errState.status === 404) {
      return '<div class="au-state"><strong>' + auEsc(wsT("js.audit.err.gone.title")) + "</strong><span>" + auEsc(wsT("js.audit.err.gone.sub")) + "</span></div>";
    }
    if (errState.status === 503) {
      return '<div class="au-state"><strong>' + auEsc(wsT("js.audit.err.unavail.title")) + "</strong><span>" + auEsc(wsT("js.audit.err.unavail.sub")) + '</span><button type="button" class="au-retry-btn" data-au-retry>' + auEsc(wsT("js.audit.err.retry")) + "</button></div>";
    }
    return '<div class="au-state"><strong>' + auEsc(wsT("js.audit.err.generic.title")) + "</strong><span>" + auEsc(errState.message || wsT("js.audit.err.generic.sub")) + '</span><button type="button" class="au-retry-btn" data-au-retry>' + auEsc(wsT("js.audit.err.retry")) + "</button></div>";
  }

  function auBuildWindowDOM(win) {
    var el = doc.createElement("section");
    el.className = "au-win";
    el.setAttribute("role", "dialog");
    el.setAttribute("aria-modal", "false");
    el.tabIndex = -1;
    el.innerHTML =
      '<header class="au-whd">' +
        '<span class="au-hbadge"></span>' +
        '<div class="au-wtitle"><span class="au-wname"></span><span class="au-wstatus" hidden></span></div>' +
        '<div class="au-wacts">' +
          '<button type="button" class="au-wbtn au-prev" aria-label="' + auEsc(wsT("js.audit.nav.prev")) + '" title="' + auEsc(wsT("js.audit.nav.prev")) + '">\u2190</button>' +
          '<button type="button" class="au-wbtn au-next" aria-label="' + auEsc(wsT("js.audit.nav.next")) + '" title="' + auEsc(wsT("js.audit.nav.next")) + '">\u2192</button>' +
          '<button type="button" class="au-wbtn au-pin" aria-pressed="false" aria-label="' + auEsc(wsT("js.audit.pin")) + '" title="' + auEsc(wsT("js.audit.pin")) + '">\ud83d\udccc</button>' +
          '<button type="button" class="au-wbtn au-close" aria-label="' + auEsc(wsT("js.audit.close")) + '" title="' + auEsc(wsT("js.audit.close")) + '">\u2715</button>' +
        "</div>" +
      "</header>" +
      '<div class="au-crumb" hidden><button type="button" class="au-crumb-back">' + auEsc(wsT("js.audit.back")) + '</button><span class="au-crumb-label"></span></div>' +
      '<nav class="au-tabs" role="tablist">' +
        '<button type="button" class="au-tab" role="tab" data-au-tab="in" aria-selected="true">' + auEsc(wsT("js.audit.tab.in")) + "</button>" +
        '<button type="button" class="au-tab" role="tab" data-au-tab="out" aria-selected="false">' + auEsc(wsT("js.audit.tab.out")) + "</button>" +
        '<button type="button" class="au-tab" role="tab" data-au-tab="meta" aria-selected="false">' + auEsc(wsT("js.audit.tab.meta")) + "</button>" +
        '<button type="button" class="au-tab" role="tab" data-au-tab="raw" aria-selected="false">' + auEsc(wsT("js.audit.tab.raw")) + "</button>" +
        '<button type="button" class="au-tab" role="tab" data-au-tab="events" aria-selected="false">' + auEsc(wsT("js.audit.tab.events")) + '<span class="au-tab-cnt" hidden>0</span></button>' +
      "</nav>" +
      '<div class="au-wbody">' +
        '<div class="au-tbar">' +
          '<div class="au-sbox"><input type="search" class="au-sinp" placeholder="' + auEsc(wsT("js.audit.search.placeholder")) + '" aria-label="' + auEsc(wsT("js.audit.search.aria")) + '"><span class="au-scnt"></span></div>' +
          '<button type="button" class="au-wbtn au-sprev" title="' + auEsc(wsT("js.audit.search.prev")) + '">\u2191</button>' +
          '<button type="button" class="au-wbtn au-snext" title="' + auEsc(wsT("js.audit.search.next")) + '">\u2193</button>' +
          '<span class="au-tbar-sp"></span>' +
          '<button type="button" class="au-wbtn au-wrap-btn" aria-pressed="true">' + auEsc(wsT("js.audit.wrap")) + "</button>" +
          '<button type="button" class="au-wbtn au-copy-btn">' + auEsc(wsT("js.audit.copy")) + "</button>" +
        "</div>" +
        '<div class="au-partial" hidden><span>' + auEsc(wsT("js.audit.err.incomplete.sub")) + '</span><button type="button" class="au-retry-btn" data-au-retry-call>' + auEsc(wsT("js.audit.err.retry")) + "</button></div>" +
        '<div class="au-cut" hidden>' + auEsc(wsT("js.audit.call.truncated")) + "</div>" +
        '<div class="au-panel" role="tabpanel"></div>' +
      "</div>" +
      '<div class="au-resize" aria-hidden="true"></div>';
    win.el = el;
    return el;
  }

