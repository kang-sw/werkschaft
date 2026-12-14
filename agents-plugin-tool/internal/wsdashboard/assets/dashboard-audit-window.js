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

  function auEstContextTitle(inBytes, outBytes, summary) {
    var inB = typeof inBytes === "number" && isFinite(inBytes) && inBytes > 0 ? inBytes : 0;
    var outB = typeof outBytes === "number" && isFinite(outBytes) && outBytes > 0 ? outBytes : 0;
    var est = auEstContextTokens(inB, outB);
    var parts = [];
    if (est > 0) {
      var tok = auFmtCompactTok(est).replace(/^\+/, "");
      parts.push("~" + tok + " tok (in " + auFmtBytes(inB) + " + out " + auFmtBytes(outB) + ")");
    }
    if (summary && typeof summary.ctx_before === "number" && typeof summary.ctx_after === "number" &&
        isFinite(summary.ctx_before) && isFinite(summary.ctx_after)) {
      parts.push(summary.ctx_before + " \u2192 " + summary.ctx_after);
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
    var html = "", hitIdx = [], first = 0;
    for (var e = 0; e < expanded.length; e++) {
      var part = expanded[e];
      if (part.type === "red") {
        html += auRedChipHtml(part.rule, part.length, part.count);
        continue;
      }
      var val = part.value, from = part.off, to = part.off + val.length, cursor = 0;
      if (lineSpans && matchState) {
        while (first < lineSpans.length && lineSpans[first].end <= from) first++;
        for (var k = first; k < lineSpans.length && lineSpans[k].start < to; k++) {
          var a = Math.max(lineSpans[k].start, from, from + cursor), b = Math.min(lineSpans[k].end, to);
          if (b <= a) continue;
          if (hitIdx[k] == null) hitIdx[k] = matchState.total++;
          var isCur = hitIdx[k] === matchState.activeIndex;
          html += auEsc(val.slice(cursor, a - from)) +
            '<mark class="au-hit' + (isCur ? " au-hit-cur" : "") + '" data-au-hit="' + hitIdx[k] + '">' + auEsc(val.slice(a - from, b - from)) + "</mark>";
          cursor = b - from;
        }
      }
      html += auEsc(val.slice(cursor));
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
        if (highlight) html.push(kind ? '<span class="au-json-' + kind + '">' + auEsc(value) + "</span>" : auEsc(value));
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
        push(wsT("js.audit.meta.ctx"), (summary.ctx_before != null ? summary.ctx_before : "\u2014") + " \u2192 " + (summary.ctx_after != null ? summary.ctx_after : "\u2014"));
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
      if (k === "signature_only" || k === "estimated") continue;
      var val = mergedMeta[k];
      push("meta." + k, typeof val === "object" ? JSON.stringify(val) : String(val));
    }
    if (ev || resEv) {
      var inBytes = ev ? (ev.in_bytes || 0) : 0;
      var outBytes = resEv ? (resEv.out_bytes || 0) : (ev ? (ev.out_bytes || 0) : 0);
      var rawBytes = ev ? (ev.raw_bytes || 0) : 0;
      push(wsT("js.audit.meta.bytes"), "in " + inBytes + " \u00b7 out " + outBytes + " \u00b7 raw " + rawBytes);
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
        (meta ? '<span class="au-evmeta">' + auEsc(meta) + "</span>" : "") +
        "</button></li>";
    }).join("") + "</ul>";
  }

  function auRenderWindowError(errState) {
    if (!errState) return "";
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
        '<div class="au-panel" role="tabpanel"></div>' +
      "</div>" +
      '<div class="au-resize" aria-hidden="true"></div>';
    win.el = el;
    return el;
  }

  // --- ws/do audit inspector: highlighted code, ws.blob() refs, blobs, trace ---
  // A rich In/Out view for ws/do calls. render() returns null whenever the
  // standard body view must stay authoritative: stored or ranged truncation,
  // redactions, an active search, oversize bodies, or unparsable input.
  var WsDoInspect = (function () {
    var MAX_BODY = 1048576, MAX_HIGHLIGHT = 393216, BLOB_LINES = 400, BLOB_BYTES = 65536, POP_LINES = 14;
    function words(s) { var o = Object.create(null); s.split(" ").forEach(function (w) { o[w] = 1; }); return o; }
    var KW = words("break case catch class const continue debugger default delete do else export extends finally for function if import in instanceof let new of return static super switch throw try typeof var void while with yield async await");
    var KT = words("true false null undefined NaN Infinity this");
    var NB = words("ws console Math JSON Object Array String Number Boolean Promise Date RegExp Map Set Error Symbol parseInt parseFloat isFinite isNaN");
    var REGEX_PREV = words("( , = : [ ! & | ? { } ; + - * % < > ~ ^ return typeof case do else in of new delete void throw");

    // do, ws/do, ws.do, ws_do, Claude's mcp__<srv>__do, and Gemini's
    // single-underscore mcp_<srv>_do (e.g. mcp_ws_do).
    function isDoName(name) {
      return /^(?:mcp__[a-z0-9_-]+__|mcp_[a-z0-9_-]+_|ws[/._]|wsflow[/._])?do$/.test(String(name || "").trim().toLowerCase());
    }
    function ownNames(ev) {
      if (!ev) return [];
      var m = ev.meta || {};
      return [ev.subkind, m.tool, m.tool_name].filter(function (s) { return typeof s === "string" && s; });
    }
    // A call is ws/do by its own tool name; a result envelope inherits the
    // primary call's name, and only unnamed envelopes fall back to the label.
    function isDoEvent(ev, win) {
      if (!ev) return false;
      var own = ownNames(ev);
      if (own.some(isDoName)) return true;
      if (own.length) return false;
      var prim = win && win.activeEnvelope && win.activeEnvelope !== ev ? ownNames(win.activeEnvelope) : [];
      if (prim.length) return prim.some(isDoName);
      return !!(win && isDoName(win.toolLabel));
    }
    function utf8Len(s) {
      var n = 0;
      for (var i = 0; i < s.length; i++) {
        var c = s.charCodeAt(i);
        if (c < 0x80) n += 1;
        else if (c < 0x800) n += 2;
        else if (c >= 0xd800 && c <= 0xdbff) { n += 4; i++; }
        else n += 3;
      }
      return n;
    }
    function lineCount(s) { return s ? s.split("\n").length : 0; }
    function plural(n, word) { return n + " " + word + (n === 1 ? "" : "s"); }
    function fmtBytes(n) { return typeof auFmtBytes === "function" ? auFmtBytes(n) : n + " B"; }
    function unescapeJS(s) {
      return s.replace(/\\(u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|[\s\S])/g, function (_, e) {
        if (e.charAt(0) === "u" && e.length === 5) return String.fromCharCode(parseInt(e.slice(1), 16));
        if (e.charAt(0) === "x" && e.length === 3) return String.fromCharCode(parseInt(e.slice(1), 16));
        return e === "n" ? "\n" : e === "t" ? "\t" : e === "r" ? "\r" : e;
      });
    }

    // Single-pass JS tokenizer. Returns highlighted HTML per source line plus
    // every ws.blob("KEY") reference; spans never cross a line break.
    function highlight(code) {
      var lines = [[]], refs = [], i = 0, n = code.length, prev = "";
      function emit(text, cls, attrs) {
        var parts = text.split("\n");
        for (var p = 0; p < parts.length; p++) {
          if (p > 0) lines.push([]);
          if (!parts[p]) continue;
          var esc = auEsc(parts[p]);
          lines[lines.length - 1].push(cls ? '<span class="au-wd-' + cls + '"' + (attrs || "") + ">" + esc + "</span>" : esc);
        }
      }
      function raw(html) { lines[lines.length - 1].push(html); }
      var blobRe = /ws\s*\.\s*blob\s*\(\s*("|')((?:\\[^\n]|(?!\1)[^\\\n])*)\1\s*\)/y;
      while (i < n) {
        var ch = code.charAt(i), nx = code.charAt(i + 1), j;
        if (ch === "/" && nx === "/") {
          j = code.indexOf("\n", i); if (j < 0) j = n;
          emit(code.slice(i, j), "c"); i = j; continue;
        }
        if (ch === "/" && nx === "*") {
          j = code.indexOf("*/", i + 2); j = j < 0 ? n : j + 2;
          emit(code.slice(i, j), "c"); i = j; continue;
        }
        if (ch === '"' || ch === "'" || ch === "`") {
          j = i + 1;
          while (j < n) {
            var cj = code.charAt(j);
            if (cj === "\\") { j += 2; continue; }
            if (cj === ch) { j++; break; }
            if (cj === "\n" && ch !== "`") break;
            j++;
          }
          emit(code.slice(i, Math.min(j, n)), "s"); i = Math.min(j, n); prev = "str"; continue;
        }
        if (ch === "/" && (!prev || REGEX_PREV[prev])) {
          j = i + 1; var cls = false;
          while (j < n) {
            var cr = code.charAt(j);
            if (cr === "\n") break;
            if (cr === "\\") { j += 2; continue; }
            if (cr === "[") cls = true;
            else if (cr === "]") cls = false;
            else if (cr === "/" && !cls) { j++; break; }
            j++;
          }
          if (code.charAt(j - 1) === "/" && j - 1 > i) {
            while (j < n && /[a-z]/.test(code.charAt(j))) j++;
            emit(code.slice(i, j), "s"); i = j; prev = "re"; continue;
          }
        }
        if (/[0-9]/.test(ch) || (ch === "." && /[0-9]/.test(nx))) {
          var num = /0[xXbBoO][0-9a-fA-F_]+n?|(?:[0-9][0-9_]*)?\.?[0-9_]*(?:[eE][+-]?[0-9]+)?n?/y;
          num.lastIndex = i; var nm = num.exec(code);
          j = nm && nm[0] ? i + nm[0].length : i + 1;
          emit(code.slice(i, j), "mi"); i = j; prev = "num"; continue;
        }
        if (/[A-Za-z_$]/.test(ch)) {
          if (ch === "w" && code.charAt(i + 1) === "s" && prev !== ".") {
            blobRe.lastIndex = i;
            var bm = blobRe.exec(code);
            if (bm) {
              var key = unescapeJS(bm[2]), whole = bm[0];
              var q = whole.indexOf(bm[1]);
              refs.push(key);
              raw('<span class="au-wd-ref" role="button" tabindex="0" data-au-wd-blob="' + auEsc(key) + '" aria-label="' + auEsc("blob " + key) + '">' +
                '<span class="au-wd-nb">ws</span>' + auEsc(whole.slice(2, whole.indexOf("blob"))) + '<span class="au-wd-nf">blob</span>' +
                auEsc(whole.slice(whole.indexOf("blob") + 4, q)) + '<span class="au-wd-s">' + auEsc(whole.slice(q, whole.lastIndexOf(bm[1]) + 1)) + "</span>" +
                auEsc(whole.slice(whole.lastIndexOf(bm[1]) + 1)) + "</span>");
              i += whole.length; prev = ")"; continue;
            }
          }
          j = i + 1;
          while (j < n && /[A-Za-z0-9_$]/.test(code.charAt(j))) j++;
          var word = code.slice(i, j), k = j;
          while (k < n && (code.charAt(k) === " " || code.charAt(k) === "\t")) k++;
          var call = code.charAt(k) === "(";
          var kind = prev === "." ? (call ? "nf" : "nt") : KW[word] ? "k" : KT[word] ? "kt" : NB[word] ? "nb" : call ? "nf" : "";
          emit(word, kind); i = j; prev = KW[word] ? word : "id"; continue;
        }
        if (ch === " " || ch === "\t" || ch === "\n" || ch === "\r") {
          j = i + 1;
          while (j < n && /[ \t\r\n]/.test(code.charAt(j))) j++;
          emit(code.slice(i, j), ""); i = j; continue;
        }
        emit(ch, ""); i++; prev = ch;
      }
      return { lines: lines.map(function (l) { return l.join(""); }), refs: refs };
    }
    function plainLines(text) {
      return text.split("\n").map(function (l) { return auEsc(l); });
    }
    function headLines(text, max) {
      var at = -1;
      for (var c = 0; c < max; c++) { at = text.indexOf("\n", at + 1); if (at < 0) return text; }
      return text.slice(0, at);
    }

    // --- BLOB classification (display only; first match wins) ---
    //   plain  : > BLOB_BYTES or > BLOB_MAX_LINES lines (escaped numbered lines)
    //   json   : trimmed text starts with { or [ and JSON.parse succeeds
    //   markup : trimmed text starts with a tag (<a, </a, <?xml, <!DOCTYPE, <!--)
    //   code   : unified diff header, or over the first 200 non-blank lines
    //            code lines (ending in ; { } , starting with ) ] }, a code
    //            keyword, or containing =>) outnumber Markdown-signal lines
    //            (heading, list, fence, quote, table row, [link](url),
    //            **strong**, `code`) and are >= 40% of lines, or code
    //            punctuation ({}();=<>[]) exceeds 8% of characters
    //   prose  : everything else, rendered as optimistic safe Markdown
    var BLOB_MAX_LINES = 4000;
    var CODE_LINE = /^(?:function\b|const\s|let\s|var\s|import\s|export\s|class\s|def\s|elif\s|except\b|from\s\S+\s+import\s|return\b|if\s*\(|for\s*\(|while\s*\(|switch\s*\(|#include\b|#!\/|package\s|func\s|fn\s|pub\s|use\s|async\s|await\s|try\s*\{|[)\]}])|[;{},]$|=>/;
    var MD_LINE = /^(?:#{1,6}\s|\s*(?:[-*+]|\d{1,3}[.)])\s|\s*(?:```|~~~)|>|\|.*\|\s*$)|\[[^\]\n]+\]\([^)\s]+\)|\*\*[^*\n]+\*\*|`[^`\n]+`/;
    function classifyBlob(text) {
      if (text.length > BLOB_BYTES || lineCount(text) > BLOB_MAX_LINES) return "plain";
      var t = text.trim();
      if (!t) return "plain";
      if (/^[\[{]/.test(t)) { try { JSON.parse(t); return "json"; } catch (e) {} }
      if (/^<(?:[A-Za-z][\w:.-]*[\s>\/]|[A-Za-z][\w:.-]*$|\/[A-Za-z]|\?xml|!doctype|!--)/i.test(t)) return "markup";
      if (/^(?:diff --git |--- \S[^\n]*\n\+\+\+ |@@ -\d)/.test(t)) return "code";
      var lines = t.split("\n"), code = 0, md = 0, seen = 0, chars = 0, punct = 0;
      for (var i = 0; i < lines.length && seen < 200; i++) {
        var l = lines[i].trim();
        if (!l) continue;
        seen++;
        chars += l.length;
        punct += (l.match(/[{}();=<>[\]]/g) || []).length;
        if (CODE_LINE.test(l)) code++;
        else if (MD_LINE.test(lines[i])) md++;
      }
      if (md > code) return "prose";
      if (code / seen >= 0.4 || punct / chars > 0.08) return "code";
      return "prose";
    }
    function mdParser() {
      var w = typeof window !== "undefined" ? window : null;
      return w && w.WsMdParser && typeof w.WsMdParser.parse === "function" ? w.WsMdParser : null;
    }
    // Pretty JSON lines (au-json-* spans) or escaped text, capped. kind is the
    // classifyBlob() result; md marks prose that mounts as Markdown in bind().
    function formatBlob(text, maxLines) {
      var kind = classifyBlob(text);
      var src = text.length > BLOB_BYTES ? text.slice(0, BLOB_BYTES) : text, lines, json = false;
      if (kind === "json") {
        var hl = {};
        var pretty = auPrettyJSON(src, hl);
        if (pretty !== src || hl.lines) { lines = hl.lines || plainLines(pretty); json = true; }
      }
      if (!lines) lines = plainLines(src);
      var more = Math.max(0, lineCount(text) - Math.min(lines.length, maxLines));
      return { lines: lines.slice(0, maxLines), more: more, json: json, cut: src !== text, kind: kind, md: kind === "prose" && !!mdParser() };
    }

    // --- safe Markdown DOM (prose BLOBs) ---
    // Built only with createElement/createTextNode/textContent from
    // WsMdParser tokens: BLOB text never reaches innerHTML, raw HTML stays
    // text, and only http(s)/mailto links become anchors.
    function hasCls(cls, word) { return (" " + (cls || "") + " ").indexOf(" " + word + " ") >= 0; }
    function mdHref(raw) {
      var s = String(raw || "").trim();
      if (!s || /[\x00-\x20\x7f]/.test(s)) return null;
      if (/^https?:\/\/[^\/?#]+/i.test(s) || /^mailto:[^@\/]+@[^@\/]+$/i.test(s)) return s;
      return null;
    }
    function mdEl(d, tag, cls) { var e = d.createElement(tag); if (cls) e.className = cls; return e; }
    function mdText(d, parent, str) {
      if (!str) return;
      if (typeof d.createTextNode === "function") { parent.appendChild(d.createTextNode(str)); return; }
      var s = d.createElement("span"); s.textContent = str; parent.appendChild(s);
    }
    function mdLink(d, href) {
      var a = mdEl(d, "a", "au-wd-md-link");
      a.setAttribute("href", href); a.setAttribute("target", "_blank"); a.setAttribute("rel", "noopener noreferrer");
      return a;
    }
    function mdVar(el, name, n) {
      el.setAttribute("data-" + name, String(n));
      if (el.style && typeof el.style.setProperty === "function") el.style.setProperty("--au-wd-md-" + name, String(n));
    }
    function mdAppend(d, parent, str, cls) {
      if (!str) return;
      var host = parent;
      [["wsmd-strong", "strong"], ["wsmd-em", "em"], ["wsmd-strike", "s"], ["wsmd-code", "code"]].forEach(function (p) {
        if (!hasCls(cls, p[0])) return;
        var e = mdEl(d, p[1], p[1] === "code" ? "au-wd-md-code" : "");
        host.appendChild(e); host = e;
      });
      mdText(d, host, str);
    }
    function mdInline(d, parent, text, toks, from, to, inLink, trimLead) {
      var lead = !!trimLead, i = from;
      while (i < to) {
        var tok = toks[i], cls = tok.cls || "";
        if (hasCls(cls, "wsmd-marker")) {
          if (hasCls(cls, "wsmd-table-pipe")) { mdText(d, parent, text.slice(tok.start, tok.end)); lead = false; }
          i++; continue;
        }
        if (hasCls(cls, "wsmd-link-url")) { i++; continue; }
        if (!inLink && hasCls(cls, "wsmd-link")) {
          var end = i + 1;
          while (end < to && hasCls(toks[end].cls, "wsmd-link")) end++;
          var after = end < to && hasCls(toks[end].cls, "wsmd-marker") ? text.slice(toks[end].start, toks[end].end) : "";
          if (after.charAt(0) === "]") {
            var href = null, u = toks[end + 1];
            if (after.slice(0, 2) === "](" && end + 1 < to && hasCls(u.cls, "wsmd-link-url") && !hasCls(u.cls, "wsmd-link")) href = mdHref(text.slice(u.start, u.end));
            var host = parent;
            if (href) { host = mdLink(d, href); parent.appendChild(host); }
            mdInline(d, host, text, toks, i, end, true, false);
          } else {
            for (var k = i; k < end; k++) {
              var at = toks[k], acls = at.cls || "";
              if (hasCls(acls, "wsmd-marker") || hasCls(acls, "wsmd-link-url")) continue;
              var astr = text.slice(at.start, at.end), ah = hasCls(acls, "wsmd-autolink") ? mdHref(astr) : null;
              if (ah) { var aa = mdLink(d, ah); mdAppend(d, aa, astr, acls); parent.appendChild(aa); }
              else mdAppend(d, parent, astr, acls);
            }
          }
          lead = false; i = end; continue;
        }
        var str = text.slice(tok.start, tok.end);
        if (lead) { str = str.replace(/^[ \t]+/, ""); if (!str) { i++; continue; } lead = false; }
        mdAppend(d, parent, str, cls);
        i++;
      }
    }
    function mdCells(d, tr, text, toks, tag) {
      var segs = [], from = 0;
      for (var i = 0; i <= toks.length; i++) {
        if (i === toks.length || hasCls(toks[i].cls, "wsmd-table-pipe")) { segs.push([from, i]); from = i + 1; }
      }
      var blank = function (s) { return s[0] >= s[1] || !text.slice(toks[s[0]].start, toks[s[1] - 1].end).trim(); };
      if (segs.length > 1 && blank(segs[0])) segs.shift();
      if (segs.length > 1 && blank(segs[segs.length - 1])) segs.pop();
      segs.forEach(function (s) {
        var cell = mdEl(d, tag);
        mdInline(d, cell, text, toks, s[0], s[1], false, true);
        tr.appendChild(cell);
      });
    }
    function mdLine(d, cls, line) {
      var el = mdEl(d, "div", "au-wd-md-line" + (cls ? " " + cls : ""));
      if (line && line.qDepth > 0) { el.className += " au-wd-md-quote"; mdVar(el, "q", Math.min(line.qDepth, 6)); }
      return el;
    }
    // Mounts Markdown for text into box; false (box untouched) without a parser.
    function mountMarkdown(box, text) {
      var P = mdParser();
      if (!box || !P) return false;
      var d = typeof document !== "undefined" && document && typeof document.createElement === "function" ? document : box.ownerDocument;
      var lines;
      try { var parsed = P.parse(text); lines = parsed && parsed.lines ? parsed.lines : []; } catch (e) { return false; }
      box.textContent = "";
      var li = 0;
      while (li < lines.length) {
        var line = lines[li], kind = line.kind, toks = line.tokens || [], el;
        if (kind === "setext-marker" || kind === "fence-open" || kind === "fence-close") { li++; continue; }
        if (kind === "fence-body" || kind === "indented-code") {
          var buf = [];
          while (li < lines.length && lines[li].kind === kind) {
            var rl = text.slice(lines[li].start, lines[li].end).replace(/\r$/, "");
            buf.push(kind === "indented-code" ? rl.replace(/^(?: {1,4}|\t)/, "") : rl);
            li++;
          }
          el = mdEl(d, "pre", "au-wd-md-pre");
          var code = mdEl(d, "code");
          mdText(d, code, buf.join("\n"));
          el.appendChild(code); box.appendChild(el);
          continue;
        }
        if (/^table-/.test(kind)) {
          var wrap = mdEl(d, "div", "au-wd-md-tablewrap"), tbl = mdEl(d, "table", "au-wd-md-table"), tbody = null;
          while (li < lines.length && /^table-/.test(lines[li].kind)) {
            var tl = lines[li++];
            if (tl.kind === "table-delim") continue;
            var head = tl.kind === "table-head", tr = mdEl(d, "tr");
            mdCells(d, tr, text, tl.tokens || [], head ? "th" : "td");
            if (head) { var thead = mdEl(d, "thead"); thead.appendChild(tr); tbl.appendChild(thead); }
            else { if (!tbody) { tbody = mdEl(d, "tbody"); tbl.appendChild(tbody); } tbody.appendChild(tr); }
          }
          wrap.appendChild(tbl); box.appendChild(wrap);
          continue;
        }
        li++;
        if (kind === "hr") { el = mdLine(d, "au-wd-md-hr", line); el.setAttribute("role", "separator"); }
        else if (kind === "blank") el = mdLine(d, "au-wd-md-blank", null);
        else if (kind === "refdef") { el = mdLine(d, "", line); mdText(d, el, text.slice(line.start, line.end)); }
        else if (kind === "atx-head" || kind === "setext-head") {
          var hm = /(?:^| )wsmd-h([1-6])(?:$| )/.exec(line.blockClass || ""), level = hm ? hm[1] : "1", hs = 0;
          el = mdLine(d, "au-wd-md-h au-wd-md-h" + level, line);
          el.setAttribute("role", "heading"); el.setAttribute("aria-level", level);
          if (kind === "atx-head") {
            for (var h = 0; h < toks.length; h++) if (hasCls(toks[h].cls, "wsmd-marker") && !hasCls(toks[h].cls, "wsmd-qbar")) { hs = h + 1; break; }
          }
          mdInline(d, el, text, toks, hs, toks.length, false, true);
        } else if (kind === "list") {
          var mi = -1, ti = -1;
          for (var m = 0; m < toks.length; m++) {
            if (mi < 0 && hasCls(toks[m].cls, "wsmd-list-marker")) mi = m;
            if (ti < 0 && hasCls(toks[m].cls, "wsmd-task")) ti = m;
          }
          el = mdLine(d, "au-wd-md-li", line);
          if (line.indent > 0) mdVar(el, "indent", Math.min(line.indent, 24));
          var bullet = mdEl(d, "span", "au-wd-md-bullet"), mk = mi >= 0 ? text.slice(toks[mi].start, toks[mi].end) : "-";
          if (ti >= 0) bullet.textContent = hasCls(toks[ti].cls, "wsmd-task-done") ? "☑" : "☐";
          else if (/^[-*+]$/.test(mk)) { bullet.textContent = "•"; bullet.setAttribute("aria-hidden", "true"); }
          else bullet.textContent = mk;
          el.appendChild(bullet);
          var lb = mdEl(d, "span", "au-wd-md-li-body");
          mdInline(d, lb, text, toks, Math.max(mi, ti) + 1, toks.length, false, true);
          el.appendChild(lb);
        } else {
          el = mdLine(d, "", line);
          mdInline(d, el, text, toks, 0, toks.length, false, false);
        }
        box.appendChild(el);
      }
      return true;
    }

    // --- display-only JS formatter for ws/do code ---
    // Gate: only single-line/minified scripts (<= FMT_MAX chars, some line
    // longer than FMT_LONG, and <= 2 lines or an average line above FMT_AVG).
    // Multi-line scripts pass through 1:1 so Out trace L<n> rows keep
    // matching raw obj.code lines. Only whitespace between tokens changes;
    // strings, templates (incl. nested ${...}), comments and regex literals
    // stay verbatim. Lexing or bracket-balance failure returns null.
    var FMT_MAX = 65536, FMT_LONG = 160, FMT_AVG = 400, FMT_INLINE = 72, FMT_MAX_INDENT = 16, FMT_MAX_OUT = 262144;
    var RE_AFTER_WORD = words("return typeof case do else in of new delete void throw instanceof yield await");
    var KEEP_AFTER_BRACE = words("else catch finally while");
    function shouldFormat(code) {
      if (!code || code.length > FMT_MAX) return false;
      var ls = code.split("\n"), max = 0;
      for (var i = 0; i < ls.length; i++) if (ls[i].length > max) max = ls[i].length;
      return max > FMT_LONG && (ls.length <= 2 || code.length / ls.length > FMT_AVG);
    }
    function jsLex(code) {
      var n = code.length;
      function regexOk(out) {
        for (var k = out.length - 1; k >= 0; k--) {
          var p = out[k];
          if (p.t === "ws" || p.t === "lc" || p.t === "bc") continue;
          if (p.t === "word") return !!RE_AFTER_WORD[p.v];
          return p.t === "p" && p.v !== ")" && p.v !== "]";
        }
        return true;
      }
      function skipStr(j, q) {
        for (j++; j < n; j++) {
          var c = code.charAt(j);
          if (c === "\\") { j++; continue; }
          if (c === q) return j + 1;
          if (c === "\n") return -1;
        }
        return -1;
      }
      function skipTpl(j) {
        for (j++; j < n;) {
          var c = code.charAt(j);
          if (c === "\\") { j += 2; continue; }
          if (c === "`") return j + 1;
          if (c === "$" && code.charAt(j + 1) === "{") { j = scan(j + 2, [], true); if (j < 0) return -1; continue; }
          j++;
        }
        return -1;
      }
      function skipRe(j) {
        var cls = false;
        for (j++; j < n; j++) {
          var c = code.charAt(j);
          if (c === "\n") return -1;
          if (c === "\\") { j++; continue; }
          if (c === "[") cls = true;
          else if (c === "]") cls = false;
          else if (c === "/" && !cls) { j++; while (j < n && /[a-z]/i.test(code.charAt(j))) j++; return j; }
        }
        return -1;
      }
      // Lexes from i into out; nested mode stops after the } closing ${.
      function scan(i, out, nested) {
        var depth = 0, j;
        while (i < n) {
          var ch = code.charAt(i), nx = code.charAt(i + 1), t = "p";
          if (/[ \t\r\n]/.test(ch)) { j = i + 1; while (j < n && /[ \t\r\n]/.test(code.charAt(j))) j++; t = "ws"; }
          else if (ch === "/" && nx === "/") { j = code.indexOf("\n", i); if (j < 0) j = n; t = "lc"; }
          else if (ch === "/" && nx === "*") { j = code.indexOf("*/", i + 2); if (j < 0) return -1; j += 2; t = "bc"; }
          else if (ch === '"' || ch === "'") { j = skipStr(i, ch); if (j < 0) return -1; t = "str"; }
          else if (ch === "`") { j = skipTpl(i); if (j < 0) return -1; t = "tpl"; }
          else if (ch === "/" && regexOk(out) && (j = skipRe(i)) > 0) t = "re";
          else if (/[0-9]/.test(ch) || (ch === "." && /[0-9]/.test(nx))) {
            var num = /0[xXbBoO][0-9a-fA-F_]+n?|(?:[0-9][0-9_]*)?\.?[0-9_]*(?:[eE][+-]?[0-9]+)?n?/y;
            num.lastIndex = i; var nm = num.exec(code);
            j = nm && nm[0] ? i + nm[0].length : i + 1; t = "num";
          } else if (/[A-Za-z_$#@]/.test(ch) || ch.charCodeAt(0) > 127) {
            j = i + 1; while (j < n && (/[A-Za-z0-9_$]/.test(code.charAt(j)) || code.charCodeAt(j) > 127)) j++; t = "word";
          } else if ("{}()[];,".indexOf(ch) >= 0) {
            j = i + 1;
            if (ch === "{") depth++;
            else if (ch === "}") { if (nested && depth === 0) return j; depth--; }
          } else {
            j = i + 1;
            if (ch !== "/") while (j < n && "=<>!&|?:+-*%^~.".indexOf(code.charAt(j)) >= 0) j++;
          }
          out.push({ t: t, v: code.slice(i, j) });
          i = j;
        }
        return nested ? -1 : i;
      }
      var toks = [];
      return scan(0, toks, false) < 0 ? null : toks;
    }
    function formatJs(code) {
      var toks = jsLex(code);
      if (!toks) return null;
      var match = Object.create(null), open = [], i, k;
      for (i = 0; i < toks.length; i++) {
        var tk = toks[i];
        if (tk.t === "ws") continue;
        if (tk.t !== "p") continue;
        if (tk.v === "{" || tk.v === "(" || tk.v === "[") open.push(i);
        else if (tk.v === "}" || tk.v === ")" || tk.v === "]") {
          var o = open.pop();
          if (o == null || "{([".indexOf(toks[o].v) !== "})]".indexOf(tk.v)) return null;
          match[o] = i;
        }
      }
      if (open.length) return null;
      function prevSig(idx) { for (var q = idx - 1; q >= 0; q--) if (toks[q].t !== "ws" && toks[q].t !== "lc" && toks[q].t !== "bc") return toks[q]; return null; }
      function nextSig(idx) { for (var q = idx + 1; q < toks.length; q++) if (toks[q].t !== "ws" && toks[q].t !== "lc" && toks[q].t !== "bc") return toks[q]; return null; }
      function braceMode(idx) {
        var end = match[idx], len = 0;
        if (end === idx + 1 || (end === idx + 2 && toks[idx + 1].t === "ws")) return "inline";
        var p = prevSig(idx);
        var obj = !p || (p.t === "word" ? p.v === "return" || p.v === "yield" : p.t === "p" && p.v !== ")" && p.v !== "]" && p.v !== "}" && p.v !== "=>" && p.v !== ";");
        if (!obj) return "block";
        for (var q = idx + 1; q < end; q++) {
          if (toks[q].t === "lc" || toks[q].v === ";") return "objb";
          len += toks[q].v.length;
          if (len > FMT_INLINE) return "objb";
        }
        return "inline";
      }
      var lines = [], cur = "", depth = 0, frames = [], sp = false, outLen = 0;
      var maxOut = Math.min(FMT_MAX_OUT, Math.max(4096, code.length * 4));
      function nl() {
        var s = cur.replace(/[ \t]+$/, "");
        if (s.trim()) {
          outLen += s.length + (lines.length ? 1 : 0);
          if (outLen > maxOut) return false;
          lines.push(s);
        }
        cur = "";
        return true;
      }
      function put(s, space) {
        if (!cur) cur = new Array(Math.min(depth, FMT_MAX_INDENT) + 1).join("  ");
        else if (space && !/[ \t(\[]$/.test(cur)) cur += " ";
        cur += s;
        sp = false;
        return outLen + (lines.length ? 1 : 0) + cur.length <= maxOut;
      }
      for (i = 0; i < toks.length; i++) {
        var t = toks[i], v = t.v, top = frames[frames.length - 1];
        if (t.t === "ws") { if (v.indexOf("\n") >= 0) { if (!nl()) return null; } else sp = true; continue; }
        if (t.t === "lc") { if (!put(v, true) || !nl()) return null; continue; }
        if (t.t !== "p") { if (!put(v, sp)) return null; continue; }
        if (v === "{") {
          var mode = braceMode(i);
          frames.push(mode);
          if (mode === "inline") { if (!put(v, sp)) return null; continue; }
          if (!put(v, mode === "block" || sp)) return null;
          depth++;
          if (!nl()) return null;
          continue;
        }
        if (v === "}") {
          var fm = frames.pop();
          if (fm === "inline") { if (!put(v, sp)) return null; continue; }
          if (!nl()) return null;
          depth = Math.max(0, depth - 1);
          if (!put(v, false)) return null;
          var nx = nextSig(i);
          if (!nx) continue;
          if (nx.t === "word" && KEEP_AFTER_BRACE[nx.v]) sp = true;
          else if (!(nx.t === "p" && /^(?:[)\],;.]|\?\.)/.test(nx.v))) { if (!nl()) return null; }
          continue;
        }
        if (v === "(" || v === "[") { frames.push("paren"); if (!put(v, sp)) return null; continue; }
        if (v === ")" || v === "]") { frames.pop(); if (!put(v, false)) return null; continue; }
        if (v === ";") {
          if (!put(v, false)) return null;
          if (top === "paren" || top === "inline") sp = true; else if (!nl()) return null;
          continue;
        }
        if (v === ",") {
          if (!put(v, false)) return null;
          if (top === "objb") { if (!nl()) return null; } else sp = true;
          continue;
        }
        if (!put(v, sp)) return null;
      }
      if (!nl()) return null;
      k = lines.join("\n");
      return lines.length > lineCount(code) ? k : null;
    }
    function codeBlock(lines, cls, wrap) {
      return '<div class="au-code ' + cls + (wrap !== false ? " au-wrap" : "") + '">' + lines.map(function (l, idx) {
        return '<div class="au-line"><span class="au-lnum">' + (idx + 1) + '</span><span class="au-ltxt">' + (l || " ") + "</span></div>";
      }).join("") + "</div>";
    }
    function chip(text, kind, title) {
      return '<span class="au-wd-chip"' + (kind ? ' data-au-wd-kind="' + kind + '"' : "") + (title ? ' title="' + auEsc(title) + '"' : "") + ">" + auEsc(text) + "</span>";
    }
    function btn(label, attrs) {
      return '<button type="button" class="au-wd-btn" ' + attrs + ">" + auEsc(label) + "</button>";
    }
    function blobString(v) {
      if (typeof v === "string") return v;
      try { return JSON.stringify(v, null, 2); } catch (e) { return String(v); }
    }
    // Kind label shown in blob meta; prose without a Markdown parser has none.
    function kindLabel(f) {
      return f.json ? " · json" : f.kind === "markup" || f.kind === "code" ? " · " + f.kind : f.md ? " · markdown" : "";
    }
    // Prose blobs carry an empty .au-wd-md placeholder that bind() fills via
    // mountMarkdown(); data-au-wd-mode picks the Rendered or Raw view.
    function blobCard(key, text, used) {
      var f = formatBlob(text, BLOB_LINES);
      return '<div class="au-wd-blob" data-au-wd-card="' + auEsc(key) + '"' + (used ? "" : ' data-au-wd-unused="1"') + (f.md ? ' data-au-wd-mode="md"' : "") + ">" +
        '<div class="au-wd-blobhd">' +
          '<button type="button" class="au-wd-blobkey" data-au-wd-toggle="' + auEsc(key) + '" aria-expanded="true">' + auEsc(key) + "</button>" +
          '<span class="au-wd-blobmeta">' + auEsc(fmtBytes(utf8Len(text)) + " · " + plural(lineCount(text), "line") + kindLabel(f) + (used ? "" : " · unused")) + "</span>" +
          (f.md ? btn("Raw", 'data-au-wd-view="' + auEsc(key) + '" aria-pressed="false" title="show raw source"') : "") +
          btn("Copy", 'data-au-wd-copy="blob" data-au-wd-key="' + auEsc(key) + '"') +
        "</div>" +
        '<div class="au-wd-blobbody">' +
          (f.md ? '<div class="au-wd-md" data-au-wd-md="' + auEsc(key) + '"></div>' : "") +
          codeBlock(f.lines, "au-wd-blobsrc" + (f.md ? " au-wd-rawsrc" : ""), true) +
          (f.more || f.cut ? '<div class="au-wd-more">… ' + auEsc(f.more ? plural(f.more, "more line") : "truncated preview") + "</div>" : "") +
        "</div></div>";
    }

    function parseInput(ev) {
      var body = typeof ev.in === "string" ? ev.in : "";
      if (!body || body.length > MAX_BODY) return null;
      if ((ev.stored_trunc && ev.stored_trunc.in) || (ev.truncated && ev.range && ev.range.in)) return null;
      if (typeof auBuildRedactionsIndex === "function") {
        var reds = auBuildRedactionsIndex(ev, "in", null);
        if (reds.head.length || reds.omitted.length) return null;
      }
      var obj;
      try { obj = JSON.parse(body); if (typeof obj === "string") obj = JSON.parse(obj); } catch (e) { return null; }
      if (!obj || typeof obj !== "object" || typeof obj.code !== "string") return null;
      return obj;
    }
    function renderIn(ev, win) {
      var obj = parseInput(ev);
      if (!obj) return null;
      var code = obj.code;
      var blobs = obj.blobs && typeof obj.blobs === "object" && !Array.isArray(obj.blobs) ? obj.blobs : {};
      var keys = Object.keys(blobs), texts = Object.create(null), total = 0;
      keys.forEach(function (k) { texts[k] = blobString(blobs[k]); total += utf8Len(texts[k]); });
      // Display-only formatting for minified one-liners; Copy and the trace
      // keep using the raw obj.code.
      var shown = code, formatted = false;
      if (shouldFormat(code)) {
        var fc = null;
        try { fc = formatJs(code); } catch (e) { fc = null; }
        if (typeof fc === "string" && fc !== code) { shown = fc; formatted = true; }
      }
      var hl = shown.length <= MAX_HIGHLIGHT ? highlight(shown) : { lines: plainLines(shown), refs: [] };
      var refSet = Object.create(null);
      hl.refs.forEach(function (k) { refSet[k] = 1; });
      var missing = Object.keys(refSet).filter(function (k) { return !(k in texts); });
      var summary = ["summary", "toolSummary", "tool_summary"].map(function (k) { return typeof obj[k] === "string" ? obj[k] : ""; }).filter(Boolean)[0] || "";
      var chips = chip("ws/do", "tool") +
        (summary ? chip(summary, "summary", "toolSummary") : "") +
        chip(plural(lineCount(code), "line"), "", "code lines") +
        chip(fmtBytes(utf8Len(code)) + " code", "", "code bytes") +
        (formatted ? chip("formatted", "fmt", "display-only formatting of a minified script; Copy and trace L<n> use the raw code") : "") +
        chip(plural(keys.length, "blob") + (keys.length ? " · " + fmtBytes(total) : ""), "blobs") +
        (hl.refs.length ? chip(hl.refs.length + " ws.blob() ref" + (hl.refs.length === 1 ? "" : "s"), "refs") : "") +
        (missing.length ? chip("missing: " + missing.join(", "), "warn", "ws.blob() keys absent from blobs") : "") +
        (obj.trace === true ? chip("trace: on", "trace") : "");
      Object.keys(obj).forEach(function (k) {
        if (k === "code" || k === "blobs" || k === "session_key" || k === "trace" || /^(summary|toolSummary|tool_summary)$/.test(k)) return;
        var v = obj[k];
        if (v == null || typeof v === "object") return;
        chips += chip(k + "=" + String(v).slice(0, 40), "", k);
      });
      var html = '<div class="au-wd" data-au-wd-tab="in">' +
        '<div class="au-wd-meta">' + chips + "</div>" +
        '<div class="au-wd-main">' +
          '<section class="au-wd-codepane">' +
            '<div class="au-wd-hd"><span class="au-wd-title">code</span><span class="au-wd-sp"></span>' + btn("Copy code", 'data-au-wd-copy="code"') + "</div>" +
            codeBlock(hl.lines, "au-wd-src" + (formatted ? " au-wd-fmt" : ""), win ? win.wrap : true) +
          "</section>" +
          (keys.length ? '<aside class="au-wd-blobs" aria-label="blobs">' +
            '<div class="au-wd-hd"><span class="au-wd-title">blobs</span><span class="au-wd-count">' + keys.length + '</span><span class="au-wd-sp"></span>' +
              btn("Expand all", 'data-au-wd-all="1"') + "</div>" +
            '<div class="au-wd-bloblist">' + keys.map(function (k) { return blobCard(k, texts[k], !!refSet[k]); }).join("") + "</div>" +
          "</aside>" : "") +
        "</div>" +
        '<div class="au-wd-pop" role="dialog" aria-label="blob preview" hidden></div>' +
      "</div>";
      return { html: html, matchCount: 0, plainText: code, wsdo: { tab: "in", code: code, blobs: texts } };
    }

    // "--- trace (N calls, Xms) ---" follows the return value (wsdo.formatResponse).
    function splitTrace(text) {
      var at = text.lastIndexOf("--- trace (");
      if (at < 0 || (at > 0 && text.charAt(at - 1) !== "\n")) return null;
      var rest = text.slice(at), nl = rest.indexOf("\n");
      var header = nl < 0 ? rest : rest.slice(0, nl);
      var hm = /^--- trace \((\d+) calls?, (\d+)ms\) ---$/.exec(header);
      if (!hm) return null;
      var rows = [];
      (nl < 0 ? "" : rest.slice(nl + 1)).split("\n").forEach(function (line) {
        if (!line) return;
        var m = /^L(\d+) (\S+)( \[cleanup\])? (ok|error) \((\d+)ms\)(?: ([\s\S]*))?$/.exec(line);
        if (m) rows.push({ line: +m[1], tool: m[2], cleanup: !!m[3], ok: m[4] === "ok", ms: +m[5], summary: m[6] || "" });
        else rows.push({ note: line });
      });
      return { value: text.slice(0, at).replace(/\s+$/, ""), calls: +hm[1], ms: +hm[2], rows: rows };
    }
    function outText(ev) {
      var body = typeof ev.out === "string" ? ev.out : "";
      if (!body || body.length > MAX_BODY) return "";
      if ((ev.stored_trunc && ev.stored_trunc.out) || (ev.truncated && ev.range && ev.range.out)) return "";
      if (typeof auBuildRedactionsIndex === "function") {
        var reds = auBuildRedactionsIndex(ev, "out", null);
        if (reds.head.length || reds.omitted.length) return "";
      }
      // Some harnesses store the MCP result envelope rather than its text.
      if (body.trim().charAt(0) === "{" && body.indexOf('"content"') >= 0) {
        try {
          var env = JSON.parse(body);
          if (env && Array.isArray(env.content)) {
            var joined = env.content.map(function (c) { return c && c.type === "text" ? c.text : ""; }).join("");
            if (joined.indexOf("--- trace (") >= 0) return joined;
          }
        } catch (e) { return body; }
      }
      return body;
    }
    function renderOut(ev) {
      var text = outText(ev);
      var parts = text ? splitTrace(text) : null;
      // trace:false calls still get the formatted return value; the trace
      // section then says it was not recorded.
      if (!parts && text && text.trim()) parts = { value: text.replace(/\s+$/, ""), calls: 0, ms: 0, rows: [], off: true };
      if (!parts) return null;
      var value = parts.value, isErr = /^error(?::|$)/.test(value), hl = {}, lines;
      var pretty = !isErr && value ? auPrettyJSON(value, hl) : value;
      lines = hl.lines || plainLines(pretty);
      var max = parts.rows.reduce(function (m, r) { return r.ms > m ? r.ms : m; }, 0) || 1;
      var failed = parts.rows.filter(function (r) { return r.tool && !r.ok; }).length;
      var table = parts.rows.map(function (r) {
        if (!r.tool) return '<tr class="au-wd-tnote"><td colspan="5">' + auEsc(r.note) + "</td></tr>";
        return '<tr data-au-wd-ok="' + (r.ok ? "1" : "0") + '"><td class="au-wd-tl">L' + r.line + '</td><td class="au-wd-tt">' + auEsc(r.tool) + (r.cleanup ? ' <span class="au-wd-chip" data-au-wd-kind="cleanup">cleanup</span>' : "") + "</td>" +
          '<td class="au-wd-ts">' + (r.ok ? "ok" : "error") + "</td>" +
          '<td class="au-wd-tm"><span class="au-wd-bar" style="--au-wd-w:' + Math.max(2, Math.round(r.ms / max * 100)) + '%"></span><span>' + r.ms + "ms</span></td>" +
          '<td class="au-wd-tsum" title="' + auEsc(r.summary) + '">' + auEsc(r.summary) + "</td></tr>";
      }).join("");
      var html = '<div class="au-wd" data-au-wd-tab="out">' +
        '<div class="au-wd-meta">' + chip("ws/do", "tool") + (parts.off ? chip("trace: off", "", "pass trace: true to record the call trace") : chip(plural(parts.calls, "call"), "trace") + chip(parts.ms + "ms", "", "total")) +
          (failed ? chip(failed + " failed", "warn") : "") + (isErr ? chip("error", "warn") : "") + "</div>" +
        '<section class="au-wd-ret"><div class="au-wd-hd"><span class="au-wd-title">' + (isErr ? "error" : "return value") + '</span><span class="au-wd-sp"></span>' + btn("Copy", 'data-au-wd-copy="ret"') + "</div>" +
          (value ? codeBlock(lines, "au-wd-retsrc" + (isErr ? " au-wd-err" : ""), true) : '<div class="au-wd-more">(no return value)</div>') + "</section>" +
        '<section class="au-wd-trace"><div class="au-wd-hd"><span class="au-wd-title">call trace</span>' + (parts.off ? "" : '<span class="au-wd-count">' + parts.calls + "</span>") + "</div>" +
          (parts.off ? '<div class="au-wd-more">(not recorded: call ran without trace: true)</div>' : parts.rows.length ? '<table class="au-wd-ttab"><thead><tr><th>line</th><th>tool</th><th>status</th><th>time</th><th>summary</th></tr></thead><tbody>' + table + "</tbody></table>" : '<div class="au-wd-more">(no calls)</div>') +
        "</section></div>";
      return { html: html, matchCount: 0, plainText: text, wsdo: { tab: "out", ret: value } };
    }
    function render(ev, tab, win) {
      if (!ev || (win && win.search) || (tab !== "in" && tab !== "out") || !isDoEvent(ev, win)) return null;
      try { return tab === "in" ? renderIn(ev, win) : renderOut(ev); } catch (e) { return null; }
    }

    // --- interactions: blob popover, copy, card toggles, rail sync, lifecycle ---
    var winStates = typeof WeakMap === "function" ? new WeakMap() : null;

    function createWinState(win) {
      return {
        win: win || null,
        winId: win && win.id != null ? String(win.id) : "0",
        copyTimers: new Map(),
        copyGen: 0,
        focusAnims: new Set(),
        clearBindTimers: null,
        hidePop: null,
        extraCleanups: [],
        disposed: false
      };
    }

    function ensureWinState(win) {
      if (!win || typeof win !== "object") return createWinState(null);
      var st = winStates ? winStates.get(win) : win._auWdState;
      if (!st) {
        st = createWinState(win);
        if (winStates) winStates.set(win, st);
        else win._auWdState = st;
      } else if (win.id != null) {
        st.winId = String(win.id);
      }
      return st;
    }

    function getWinState(win) {
      if (!win || typeof win !== "object") return null;
      return winStates ? winStates.get(win) : (win._auWdState || null);
    }

    function popOwnerFor(winId) {
      return "au-wd-pop-" + (winId != null ? String(winId) : "0");
    }

    function cancelPopScheduler(winId) {
      var w = typeof window !== "undefined" ? window : null;
      if (w && w.wsLayoutScheduler && typeof w.wsLayoutScheduler.cancelOwner === "function") {
        w.wsLayoutScheduler.cancelOwner(popOwnerFor(winId));
      }
    }

    function isMotionReduced() {
      var d = typeof doc !== "undefined" ? doc : (typeof document !== "undefined" ? document : null);
      var rt = d && d.documentElement;
      if (rt && rt.hasAttribute && rt.hasAttribute("data-animation-paused")) return true;
      var w = typeof window !== "undefined" ? window : null;
      var mm = w && typeof w.matchMedia === "function"
        ? function (q) { return w.matchMedia(q); }
        : (typeof matchMedia === "function" ? matchMedia : null);
      if (mm) {
        try {
          var mql = mm("(prefers-reduced-motion: reduce)");
          if (mql && mql.matches) return true;
        } catch (e) {}
      }
      return false;
    }

    function trackFocusAnim(state, anim) {
      if (!anim || !state || !state.focusAnims) return;
      state.focusAnims.add(anim);
      var drop = function () { state.focusAnims.delete(anim); };
      anim.onfinish = drop;
      anim.oncancel = drop;
    }

    function disposeState(state) {
      if (!state || state.disposed) return;
      state.disposed = true;
      state.copyGen++;
      if (state.copyTimers && state.copyTimers.size) {
        state.copyTimers.forEach(function (tid, btnEl) {
          clearTimeout(tid);
          if (btnEl && typeof btnEl.getAttribute === "function") {
            var lbl = btnEl.getAttribute("data-au-wd-label");
            if (lbl) btnEl.textContent = lbl;
          }
        });
        state.copyTimers.clear();
      }
      if (typeof state.clearBindTimers === "function") state.clearBindTimers();
      if (typeof state.hidePop === "function") state.hidePop();
      if (state.focusAnims && state.focusAnims.size) {
        var anims = Array.from(state.focusAnims);
        state.focusAnims.clear();
        anims.forEach(function (anim) {
          try { if (anim && typeof anim.cancel === "function") anim.cancel(); } catch (e) {}
        });
      }
      cancelPopScheduler(state.winId);
      if (state.extraCleanups && state.extraCleanups.length) {
        var fns = state.extraCleanups.slice();
        state.extraCleanups.length = 0;
        for (var i = 0; i < fns.length; i++) {
          try { fns[i](); } catch (e) {}
        }
      }
    }

    // Idempotent per-window cleanup: clears copy/hover timers, cancels
    // focusCard animations, cancels per-window layout scheduler jobs, and runs
    // any extra cleanups registered via onDispose(win, fn).
    function dispose(win) {
      var st = getWinState(win);
      if (st) {
        disposeState(st);
        return;
      }
      if (win && typeof win === "object" && win.id != null) {
        cancelPopScheduler(win.id);
      }
    }

    function onDispose(win, fn) {
      if (typeof fn !== "function") return;
      var st = ensureWinState(win);
      st.disposed = false;
      st.extraCleanups.push(fn);
    }

    function copy(text, btnEl, state) {
      var gen = state ? state.copyGen : 0;
      var done = function (ok) {
        if (!btnEl) return;
        if (state && gen !== state.copyGen) return;
        if (state) state.disposed = false;
        var was = btnEl.getAttribute("data-au-wd-label") || btnEl.textContent;
        btnEl.setAttribute("data-au-wd-label", was);
        btnEl.textContent = ok ? "Copied" : "Copy failed";
        if (state && state.copyTimers) {
          var prev = state.copyTimers.get(btnEl);
          if (prev) clearTimeout(prev);
        }
        var timer = setTimeout(function () {
          if (state && state.copyTimers && state.copyTimers.get(btnEl) === timer) {
            state.copyTimers.delete(btnEl);
          }
          if (!state || gen === state.copyGen) btnEl.textContent = was;
        }, 1200);
        if (state && state.copyTimers) state.copyTimers.set(btnEl, timer);
      };
      var w = typeof window !== "undefined" ? window : null;
      if (typeof navigator !== "undefined" && navigator.clipboard && w && w.isSecureContext) {
        navigator.clipboard.writeText(text).then(function () { done(true); }, function () { done(false); });
      } else if (typeof copyText === "function") {
        copyText(text, true); done(true);
      } else done(false);
    }
    function cardFor(root, key) {
      var cards = root.querySelectorAll(".au-wd-blob[data-au-wd-card]");
      for (var i = 0; i < cards.length; i++) if (cards[i].getAttribute("data-au-wd-card") === key) return cards[i];
      return null;
    }
    function markRefs(root, key, on) {
      root.querySelectorAll(".au-wd-ref").forEach(function (r) {
        r.classList.toggle("au-wd-hot", !!on && r.getAttribute("data-au-wd-blob") === key);
      });
      root.querySelectorAll(".au-wd-blob").forEach(function (c) {
        c.classList.toggle("au-wd-hot", !!on && c.getAttribute("data-au-wd-card") === key);
      });
    }
    function focusCard(root, key, state) {
      var card = cardFor(root, key);
      if (!card) return false;
      card.setAttribute("data-au-wd-open", "1");
      var t = card.querySelector("[data-au-wd-toggle]");
      if (t) t.setAttribute("aria-expanded", "true");
      var reduced = isMotionReduced();
      if (typeof card.scrollIntoView === "function") {
        try { card.scrollIntoView({ block: "nearest", behavior: reduced ? "auto" : "smooth" }); } catch (e) {}
      }
      if (!reduced && typeof card.animate === "function") {
        if (state) state.disposed = false;
        var anim = null;
        try {
          anim = card.animate(
            [
              { transform: "scale(1)", opacity: 1 },
              { transform: "scale(1.015)", opacity: 0.72, offset: 0.28 },
              { transform: "scale(1)", opacity: 1 }
            ],
            { duration: 900, easing: "ease-out" }
          );
        } catch (e) { anim = null; }
        trackFocusAnim(state, anim);
      }
      if (t && t.focus) t.focus({ preventScroll: true });
      return true;
    }
    function popHtml(key, text) {
      var has = text != null, f = has ? formatBlob(text, POP_LINES) : null;
      return '<div class="au-wd-pophd"><code class="au-wd-popkey">' + auEsc(key) + "</code>" +
        (has ? '<span class="au-wd-blobmeta">' + auEsc(fmtBytes(utf8Len(text)) + " · " + plural(lineCount(text), "line") + kindLabel(f)) + "</span>" : chip("missing from blobs", "warn")) + "</div>" +
        (has ? (f.md ? '<div class="au-wd-popbody" data-au-wd-mode="md"><div class="au-wd-md au-wd-popmd" data-au-wd-md-pop="' + auEsc(key) + '"></div>' : "") +
          codeBlock(f.lines, "au-wd-popsrc" + (f.md ? " au-wd-rawsrc" : ""), true) + (f.md ? "</div>" : "") +
          (f.more ? '<div class="au-wd-more">… ' + auEsc(plural(f.more, "more line")) + "</div>" : "") : "") +
        '<div class="au-wd-popacts">' + (has ? btn("Copy", 'data-au-wd-copy="blob" data-au-wd-key="' + auEsc(key) + '"') + btn("Focus blob", 'data-au-wd-focus="' + auEsc(key) + '"') : "") + "</div>";
    }
    function bind(panel, win, res) {
      var data = res && res.wsdo;
      if (!panel || !data) return function () {};
      var root = panel.querySelector(".au-wd");
      if (!root) return function () {};
      var prevState = getWinState(win);
      if (prevState && !prevState.disposed) disposeState(prevState);
      var state = win && typeof win === "object" ? ensureWinState(win) : createWinState(null);
      state.disposed = false;
      var popOwner = popOwnerFor(state.winId);
      var pop = root.querySelector(".au-wd-pop");
      var st = { ref: null, pinned: false, showTimer: 0, hideTimer: 0, placeTimer: 0, gen: 0 };
      function clearTimers() {
        if (st.showTimer) { clearTimeout(st.showTimer); st.showTimer = 0; }
        if (st.hideTimer) { clearTimeout(st.hideTimer); st.hideTimer = 0; }
        if (st.placeTimer) { clearTimeout(st.placeTimer); st.placeTimer = 0; }
      }
      function hide() {
        clearTimers();
        st.gen++;
        if (st.ref) { st.ref.removeAttribute("aria-expanded"); markRefs(root, st.ref.getAttribute("data-au-wd-blob"), false); }
        st.ref = null; st.pinned = false;
        if (!pop || pop.hidden) return;
        pop.hidden = true;
      }
      state.clearBindTimers = clearTimers;
      state.hidePop = hide;
      function place(ref) {
        var gen = ++st.gen;
        var apply = function (left, top) {
          if (gen !== st.gen || !pop) return;
          pop.style.left = left + "px";
          pop.style.top = top + "px";
          pop.hidden = false;
        };
        var w = typeof window !== "undefined" ? window : null;
        // Measure in the shared read phase; position in the write phase.
        // The timer fallback stays outside the read callback so the
        // frontendcontract read-phase analysis sees only geometry reads.
        var compute = function () {
          if (gen !== st.gen || !pop) return null;
          var rr = ref.getBoundingClientRect(), br = root.getBoundingClientRect();
          var wPx = Math.min(440, Math.max(220, br.width * .92));
          return {
            left: Math.max(4, Math.min(rr.left - br.left, br.width - wPx - 4)),
            top: rr.bottom - br.top + 6
          };
        };
        if (w && typeof w.wsReadPhase === "function" && typeof w.wsWritePhase === "function") {
          w.wsReadPhase(function () {
            var p = compute();
            if (p) w.wsWritePhase(function () { apply(p.left, p.top); }, { owner: popOwner, key: "place" });
          }, { owner: popOwner, key: "measure" });
        } else {
          if (st.placeTimer) clearTimeout(st.placeTimer);
          st.placeTimer = setTimeout(function () {
            st.placeTimer = 0;
            var p = compute();
            if (p) apply(p.left, p.top);
          }, 0);
        }
      }
      function show(ref, pinned) {
        if (!pop || !ref) return;
        state.disposed = false;
        clearTimers();
        var key = ref.getAttribute("data-au-wd-blob");
        if (st.ref && st.ref !== ref) { st.ref.removeAttribute("aria-expanded"); markRefs(root, st.ref.getAttribute("data-au-wd-blob"), false); }
        st.ref = ref; st.pinned = !!pinned;
        ref.setAttribute("aria-expanded", "true");
        var ptext = Object.prototype.hasOwnProperty.call(data.blobs || {}, key) ? data.blobs[key] : null;
        pop.innerHTML = popHtml(key, ptext);
        var pmd = ptext != null && pop.querySelector ? pop.querySelector("[data-au-wd-md-pop]") : null;
        if (pmd) mountInto(pmd, headLines(String(ptext), POP_LINES));
        markRefs(root, key, true);
        place(ref);
      }
      function softHide() {
        if (st.pinned) return;
        state.disposed = false;
        if (st.hideTimer) clearTimeout(st.hideTimer);
        st.hideTimer = setTimeout(function () { st.hideTimer = 0; hide(); }, 180);
      }
      root.addEventListener("pointerover", function (e) {
        var ref = e.target.closest && e.target.closest(".au-wd-ref");
        if (ref && ref !== st.ref) {
          if (st.pinned) return;
          state.disposed = false;
          if (st.showTimer) clearTimeout(st.showTimer);
          st.showTimer = setTimeout(function () { st.showTimer = 0; show(ref, false); }, 90);
        } else if (ref || (e.target.closest && e.target.closest(".au-wd-pop"))) {
          if (st.hideTimer) { clearTimeout(st.hideTimer); st.hideTimer = 0; }
        }
        var card = e.target.closest && e.target.closest(".au-wd-blob");
        if (card && !st.ref) markRefs(root, card.getAttribute("data-au-wd-card"), true);
      });
      root.addEventListener("pointerout", function (e) {
        var to = e.relatedTarget;
        var from = e.target.closest && (e.target.closest(".au-wd-ref") || e.target.closest(".au-wd-pop"));
        if (from && !(to && to.closest && (to.closest(".au-wd-ref") === st.ref || to.closest(".au-wd-pop")))) {
          if (st.showTimer) { clearTimeout(st.showTimer); st.showTimer = 0; }
          softHide();
        }
        var card = e.target.closest && e.target.closest(".au-wd-blob");
        if (card && !st.ref && !(to && to.closest && to.closest(".au-wd-blob") === card)) markRefs(root, card.getAttribute("data-au-wd-card"), false);
      });
      root.addEventListener("focusin", function (e) {
        var ref = e.target.closest && e.target.closest(".au-wd-ref");
        if (ref && ref !== st.ref) show(ref, false);
      });
      root.addEventListener("focusout", function (e) {
        var to = e.relatedTarget;
        if (st.ref && !st.pinned && !(to && to.closest && (to.closest(".au-wd-pop") || to.closest(".au-wd-ref")))) softHide();
      });
      root.addEventListener("keydown", function (e) {
        var ref = e.target.closest && e.target.closest(".au-wd-ref");
        if (e.key === "Escape" && pop && !pop.hidden) {
          var back = st.ref;
          hide();
          if (back && back.focus) back.focus();
          e.stopPropagation(); e.preventDefault();
        } else if (ref && (e.key === "Enter" || e.key === " ")) {
          e.preventDefault();
          activate(ref);
        }
      });
      function activate(ref) {
        var key = ref.getAttribute("data-au-wd-blob");
        if (st.ref === ref && st.pinned) { hide(); return; }
        show(ref, true);
        // The split rail keeps its card in view alongside the code.
        if (spawnPreset() === "c") focusCardQuiet(key);
      }
      function focusCardQuiet(key) {
        var card = cardFor(root, key);
        if (card && typeof card.scrollIntoView === "function") { try { card.scrollIntoView({ block: "nearest" }); } catch (e) {} }
      }
      root.addEventListener("click", function (e) {
        var t = e.target;
        var ref = t.closest && t.closest(".au-wd-ref");
        if (ref) { e.stopPropagation(); activate(ref); return; }
        var vw = t.closest && t.closest("[data-au-wd-view]");
        if (vw) {
          e.stopPropagation();
          var host = vw.closest("[data-au-wd-mode]");
          if (host) {
            var toRaw = host.getAttribute("data-au-wd-mode") !== "raw";
            host.setAttribute("data-au-wd-mode", toRaw ? "raw" : "md");
            vw.setAttribute("aria-pressed", toRaw ? "true" : "false");
            vw.textContent = toRaw ? "Rendered" : "Raw";
          }
          return;
        }
        var cp = t.closest && t.closest("[data-au-wd-copy]");
        if (cp) {
          e.stopPropagation();
          var what = cp.getAttribute("data-au-wd-copy");
          var text = what === "code" ? data.code : what === "ret" ? data.ret : (data.blobs || {})[cp.getAttribute("data-au-wd-key")];
          copy(String(text == null ? "" : text), cp, state);
          return;
        }
        var fo = t.closest && t.closest("[data-au-wd-focus]");
        if (fo) { e.stopPropagation(); var k = fo.getAttribute("data-au-wd-focus"); hide(); focusCard(root, k, state); return; }
        var tg = t.closest && t.closest("[data-au-wd-toggle]");
        if (tg) {
          e.stopPropagation();
          var card = tg.closest(".au-wd-blob");
          var cur = card.getAttribute("data-au-wd-open");
          var open = cur ? cur !== "1" : !cardDefaultOpen();
          card.setAttribute("data-au-wd-open", open ? "1" : "0");
          tg.setAttribute("aria-expanded", open ? "true" : "false");
          return;
        }
        var all = t.closest && t.closest("[data-au-wd-all]");
        if (all) {
          e.stopPropagation();
          var openAll = all.getAttribute("data-au-wd-all") === "1";
          root.querySelectorAll(".au-wd-blob").forEach(function (c) {
            c.setAttribute("data-au-wd-open", openAll ? "1" : "0");
            var b = c.querySelector("[data-au-wd-toggle]");
            if (b) b.setAttribute("aria-expanded", openAll ? "true" : "false");
          });
          all.setAttribute("data-au-wd-all", openAll ? "0" : "1");
          all.textContent = openAll ? "Collapse all" : "Expand all";
          return;
        }
        if (st.pinned && !(t.closest && t.closest(".au-wd-pop"))) hide();
      });
      // Mount prose blobs as Markdown. Without a parser the placeholder's
      // host falls back to the raw numbered lines and drops the toggle.
      function mountInto(box, text) {
        if (box.getAttribute("data-au-wd-mounted")) return;
        if (mountMarkdown(box, text)) { box.setAttribute("data-au-wd-mounted", "1"); return; }
        var host = box.closest && box.closest("[data-au-wd-mode]");
        if (!host) return;
        host.setAttribute("data-au-wd-mode", "raw");
        var vb = host.querySelector("[data-au-wd-view]");
        if (vb) vb.hidden = true;
      }
      root.querySelectorAll("[data-au-wd-md]").forEach(function (box) {
        var key = box.getAttribute("data-au-wd-md"), blobs = data.blobs || {};
        if (Object.prototype.hasOwnProperty.call(blobs, key)) mountInto(box, headLines(String(blobs[key]), BLOB_LINES));
      });
      // Preset A collapses blob bodies by default; B and C show them.
      root.querySelectorAll("[data-au-wd-toggle]").forEach(function (b) { b.setAttribute("aria-expanded", cardDefaultOpen() ? "true" : "false"); });
      var disposeWin = function () { disposeState(state); };
      if (win && typeof win === "object") win.wsDoDispose = disposeWin;
      return disposeWin;
    }
    function spawnPreset() {
      return typeof WsConvMotion !== "undefined" && WsConvMotion.spawnPresetOf ? WsConvMotion.spawnPresetOf() : "b";
    }
    function cardDefaultOpen() { return spawnPreset() !== "a"; }

    return { isDoName: isDoName, isDoEvent: isDoEvent, highlight: highlight, splitTrace: splitTrace, parseInput: parseInput, render: render, bind: bind, dispose: dispose, onDispose: onDispose,
      classifyBlob: classifyBlob, mountMarkdown: mountMarkdown, formatCode: formatJs, shouldFormat: shouldFormat, lexCode: jsLex };
  })();
