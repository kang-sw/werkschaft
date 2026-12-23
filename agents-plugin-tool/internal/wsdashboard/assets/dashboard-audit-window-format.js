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
          '<button type="button" class="au-wd-blobkey" data-au-wd-toggle="' + auEsc(key) + '" aria-expanded="false">' + auEsc(key) + "</button>" +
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

