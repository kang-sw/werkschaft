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
          var esc = cls === "s" ? collapse(parts[p]) : auEsc(parts[p]);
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
    function collapse(s) { return typeof auCollapseHtml === "function" ? auCollapseHtml(s) : auEsc(s); }
    function plainLines(text) {
      return text.split("\n").map(collapse);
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
      return { lines: lines.slice(0, maxLines), more: more, json: json, cut: src !== text, kind: kind, md: kind === "prose" && !!mdParser() && !(typeof auEncodedRanges === "function" && auEncodedRanges(src).length) };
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

