  // --- multi-tab daemon DOM snapshot & allowlisted UI bridge -----------------
  // Handles daemon-bridge-request WS push events in the local top-level shell
  // and relays framed session / settings operations over WsShell origin-checked
  // postMessage (KINDS: daemon-bridge-req / daemon-bridge-res). Zero arbitrary
  // JS eval and zero new SSE/WS connections.
  var DC_SENSITIVE_RE = /(?:password|passwd|secret|token|api[-_\s]?key|credential|cookie|bearer|private[-_\s]?key|auth[-_\s]?key)/i;
  // Mirrors wsredact.Credentials rule for rule, in order (pinned by the shared
  // wsredact/testdata/http_redaction.json parity fixture): a grouped rule masks only its
  // trailing capture group, an ungrouped rule its whole match.
  var DC_REDACT_RULES = [
    /\bgh[pousr]_[A-Za-z0-9]{8,}/g,
    /\bgithub_pat_[A-Za-z0-9_]{8,}/g,
    /\bglpat-[A-Za-z0-9_-]{8,}/g,
    /\bsk-ant-[A-Za-z0-9_-]{8,}/g,
    /\bsk-(?:proj-)?[A-Za-z0-9_-]{20,}/g,
    /\bAIza[0-9A-Za-z_-]{16,}/g,
    /\bauthorization["']?\s*[:=]\s*["']?(?:bearer|basic|token)\s+([^\s"',;]+)/gi,
    /\bprivate[-_]token["']?\s*[:=]\s*(?:"((?:[^"\\]|\\.)+)|'([^']+)|([^\s"',;&]+))/gi,
    /[?&](?:token|login)=([^&#\s"'<>]+)/g,
    /\bBearer\s+([A-Za-z0-9._~+/=-]{8,})/gi,
    /ws_dashboard_(?:localhost|token|screenshot_render)=([^;\s"'<>]+)/g,
    /\bsk-[A-Za-z0-9_-]{16,}/g
  ];
  var DC_SKIP_TAGS = { SCRIPT: 1, STYLE: 1, NOSCRIPT: 1, TEMPLATE: 1, SVG: 1, IFRAME: 1, LINK: 1, META: 1 };
  var DC_INTERACTIVE_ROLES = {
    button: 1, link: 1, tab: 1, "switch": 1, checkbox: 1, radio: 1,
    menuitem: 1, option: 1, textbox: 1, combobox: 1, searchbox: 1, slider: 1, spinbutton: 1
  };
  var DC_LANDMARK_TAGS = { NAV: 1, MAIN: 1, HEADER: 1, ASIDE: 1, DIALOG: 1, FORM: 1, H1: 1, H2: 1, H3: 1, H4: 1, H5: 1, H6: 1 };

  function dcRedactText(s) {
    var out = String(s || "");
    for (var i = 0; i < DC_REDACT_RULES.length; i++) {
      out = out.replace(DC_REDACT_RULES[i], function (m) {
        var groups = Array.prototype.slice.call(arguments, 1, -2);
        for (var j = 0; j < groups.length; j++) {
          if (groups[j]) return m.slice(0, m.length - groups[j].length) + "[REDACTED]";
        }
        return groups.length ? m : "[REDACTED]";
      });
    }
    return out;
  }

  function dcCompactText(s, maxLen) {
    var clean = String(s || "").replace(/\s+/g, " ").trim();
    if (maxLen && clean.length > maxLen) clean = clean.slice(0, maxLen);
    return dcRedactText(clean);
  }

  function dcIsExcluded(el) {
    if (!el || el.nodeType !== 1) return false;
    if (el.closest && el.closest('[data-ws-dom-exclude="1"], [data-daemon-confirm]')) return true;
    return false;
  }

  function dcIsVisible(el) {
    if (!el || el.nodeType !== 1) return false;
    if (el.hidden) return false;
    var tag = el.tagName;
    if (tag === "DIALOG" && !el.open) return false;
    var win = el.ownerDocument && el.ownerDocument.defaultView;
    if (win && typeof win.getComputedStyle === "function") {
      var cs = win.getComputedStyle(el);
      if (cs && (cs.display === "none" || cs.visibility === "hidden")) return false;
    }
    if (tag !== "OPTION" && typeof el.getClientRects === "function" && el.getClientRects().length === 0) {
      return false;
    }
    return true;
  }

  function dcIsSensitiveInput(el) {
    if (!el || el.nodeType !== 1) return false;
    var tag = el.tagName;
    if (tag !== "INPUT" && tag !== "TEXTAREA") return false;
    var inputType = tag === "INPUT" ? String(el.getAttribute("type") || el.type || "text").toLowerCase() : "textarea";
    if (inputType === "password") return true;
    var attrs = [
      el.getAttribute("name"),
      el.getAttribute("id"),
      el.getAttribute("autocomplete"),
      el.getAttribute("placeholder"),
      el.getAttribute("aria-label"),
      el.getAttribute("title")
    ];
    for (var i = 0; i < attrs.length; i++) {
      if (attrs[i] && DC_SENSITIVE_RE.test(attrs[i])) return true;
    }
    if (el.attributes) {
      for (var j = 0; j < el.attributes.length; j++) {
        var attr = el.attributes[j];
        if (attr && attr.name && attr.name.indexOf("data-ws-") === 0) {
          if (DC_SENSITIVE_RE.test(attr.name) || DC_SENSITIVE_RE.test(attr.value || "")) return true;
        }
      }
    }
    return false;
  }

  // Share the dashboard's redaction rules without exposing bridge operations.
  function dcCollectCamera(mod, target, guards) {
    var active = shOn && shOn.el;
    return mod.collectFrozenDOM(target, Object.assign({}, guards, {
      activeFrame: active,
      exclude: function (el) {
        return dcIsExcluded(el) || (guards.exclude && guards.exclude(el)) ||
          (el.matches("iframe.sframe") && el !== active);
      },
      visible: dcIsVisible, sensitiveInput: dcIsSensitiveInput, redact: dcRedactText
    }));
  }

  function dcSemanticRole(el) {
    var explicit = (el.getAttribute("role") || "").trim().toLowerCase();
    if (explicit) return explicit;
    var tag = el.tagName;
    if (tag === "A" && el.hasAttribute("href")) return "link";
    if (tag === "BUTTON") return "button";
    if (tag === "SUMMARY") return "button";
    if (tag === "TEXTAREA") return "textbox";
    if (tag === "SELECT") return "combobox";
    if (tag === "NAV") return "navigation";
    if (tag === "MAIN") return "main";
    if (tag === "HEADER") return "banner";
    if (tag === "ASIDE") return "complementary";
    if (tag === "DIALOG") return "dialog";
    if (tag === "FORM") return "form";
    if (/^H[1-6]$/.test(tag)) return "heading";
    if (tag === "INPUT") {
      var t = String(el.getAttribute("type") || el.type || "text").toLowerCase();
      if (t === "checkbox") return "checkbox";
      if (t === "radio") return "radio";
      if (t === "button" || t === "submit" || t === "reset") return "button";
      if (t === "search") return "searchbox";
      if (t === "range") return "slider";
      return "textbox";
    }
    if (el.isContentEditable) return "textbox";
    return "";
  }

  function dcIsInteractive(el, role) {
    var tag = el.tagName;
    if (tag === "BUTTON" || tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || tag === "SUMMARY") return true;
    if (tag === "A" && el.hasAttribute("href")) return true;
    if (el.isContentEditable) return true;
    if (role && DC_INTERACTIVE_ROLES[role]) return true;
    var ti = el.getAttribute("tabindex");
    if (ti !== null && ti !== "" && Number(ti) >= 0) return true;
    return false;
  }

  function dcAccessibleName(el, targetDoc) {
    var aria = el.getAttribute("aria-label");
    if (aria && aria.trim()) return dcCompactText(aria, 160);
    var lb = el.getAttribute("aria-labelledby");
    if (lb && targetDoc) {
      var parts = lb.trim().split(/\s+/).map(function (id) {
        var n = targetDoc.getElementById(id);
        return n ? n.textContent : "";
      }).filter(Boolean);
      if (parts.length) return dcCompactText(parts.join(" "), 160);
    }
    var tag = el.tagName;
    if ((tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") && targetDoc) {
      var id = el.getAttribute("id");
      if (id) {
        var labels = targetDoc.querySelectorAll("label[for]");
        for (var i = 0; i < labels.length; i++) {
          if (labels[i].getAttribute("for") === id) {
            var lt = dcCompactText(labels[i].textContent, 160);
            if (lt) return lt;
          }
        }
      }
      var wrap = el.closest && el.closest("label");
      if (wrap) {
        var wt = dcCompactText(wrap.textContent, 160);
        if (wt) return wt;
      }
      var ph = el.getAttribute("placeholder");
      if (ph && ph.trim()) return dcCompactText(ph, 160);
    }
    var title = el.getAttribute("title");
    if (title && title.trim()) return dcCompactText(title, 160);
    if (tag === "IMG") {
      var alt = el.getAttribute("alt");
      if (alt && alt.trim()) return dcCompactText(alt, 160);
    }
    if (tag === "INPUT") {
      var t = String(el.getAttribute("type") || el.type || "").toLowerCase();
      if ((t === "button" || t === "submit" || t === "reset") && el.value) {
        return dcCompactText(el.value, 160);
      }
      var nm = el.getAttribute("name");
      if (nm && nm.trim()) return dcCompactText(nm, 160);
    }
    return dcCompactText(el.textContent, 160);
  }

  function dcDirectText(el) {
    var buf = "";
    for (var child = el.firstChild; child; child = child.nextSibling) {
      if (child.nodeType === 3 && child.nodeValue) buf += child.nodeValue;
    }
    return dcCompactText(buf, 200);
  }

  function dcCollectDataWS(el) {
    if (!el.attributes) return null;
    var out = null;
    for (var i = 0; i < el.attributes.length; i++) {
      var a = el.attributes[i];
      if (!a || !a.name) continue;
      if (a.name.indexOf("data-ws-") === 0 || a.name === "data-tab" || a.name === "data-panel" || a.name === "data-entry" || a.name === "data-rid" || a.name === "data-scope-entry" || a.name === "data-dashboard-control-toggle" || a.name === "data-dashboard-control-switch") {
        if (!out) out = {};
        out[a.name] = dcRedactText(String(a.value || "").slice(0, 200));
      }
    }
    return out;
  }

  function dcSnapshotDocument(targetDoc, scopeName, opts, refStore) {
    var nodes = [];
    var truncated = false;
    var generation = Number(opts && opts.generation) || 1;
    var interactiveOnly = !!(opts && opts.interactive_only);
    var maxNodes = Math.min(1500, Math.max(1, Number(opts && opts.max_nodes) || 1500));
    var maxBytes = Math.min(65536, Math.max(1024, Number(opts && opts.max_bytes) || 65536));
    var refSeq = Number(opts && opts.ref_start) || 0;
    var approxBytes = 0;
    var skipIds = opts && opts.skip_ids ? opts.skip_ids : null;

    function walk(el, depth) {
      if (!el || el.nodeType !== 1) return;
      if (nodes.length >= maxNodes || approxBytes >= maxBytes) {
        truncated = true;
        return;
      }
      var tag = el.tagName;
      if (DC_SKIP_TAGS[tag]) return;
      if (skipIds && el.id && skipIds[el.id]) return;
      if (el.getAttribute("data-ws-dom-exclude") === "1" || el.hasAttribute("data-daemon-confirm")) return;
      if (!dcIsVisible(el)) return;

      var role = dcSemanticRole(el);
      var interactive = dcIsInteractive(el, role);
      var dataWS = dcCollectDataWS(el);
      var isLandmark = !!(DC_LANDMARK_TAGS[tag] || role === "alert" || role === "status" || role === "dialog" || role === "tablist" || role === "region");
      var directText = (!interactive && !isLandmark) ? dcDirectText(el) : "";

      var include = interactive || isLandmark || !!dataWS || (!interactiveOnly && directText.length > 0);
      if (interactiveOnly && !interactive && !isLandmark) include = false;

      if (include) {
        var entry = {
          scope: scopeName,
          tag: tag.toLowerCase(),
          depth: depth
        };
        if (role) entry.role = role;
        if (interactive) {
          refSeq += 1;
          var ref = "g" + generation + "-r" + refSeq;
          entry.ref = ref;
          if (refStore) refStore.set(ref, el);
        }
        var name = interactive || isLandmark ? dcAccessibleName(el, targetDoc) : "";
        if (name) entry.name = name;
        if (directText && directText !== name) entry.text = directText;
        if (dataWS) entry.data_ws = dataWS;

        if (tag === "A" && el.hasAttribute("href")) {
          entry.href = dcRedactText(el.getAttribute("href") || "");
        }
        if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") {
          if (tag === "INPUT") {
            entry.input_type = String(el.getAttribute("type") || el.type || "text").toLowerCase();
          }
          if (dcIsSensitiveInput(el)) {
            entry.masked = true;
            if (el.value) entry.value = "[REDACTED]";
          } else if (tag === "INPUT" && (entry.input_type === "checkbox" || entry.input_type === "radio")) {
            entry.checked = !!el.checked;
          } else if (el.value !== undefined && el.value !== "") {
            entry.value = dcCompactText(el.value, 240);
          }
        } else if (el.isContentEditable) {
          var ceVal = dcCompactText(el.textContent, 240);
          if (ceVal) entry.value = ceVal;
        }
        if (el.disabled || el.getAttribute("aria-disabled") === "true") entry.disabled = true;
        var ariaChecked = el.getAttribute("aria-checked");
        if (ariaChecked === "true" || ariaChecked === "false") entry.checked = ariaChecked === "true";
        var ariaPressed = el.getAttribute("aria-pressed");
        if (ariaPressed === "true" || ariaPressed === "false" || ariaPressed === "mixed") entry.pressed = ariaPressed;
        var ariaExpanded = el.getAttribute("aria-expanded");
        if (ariaExpanded === "true" || ariaExpanded === "false") entry.expanded = ariaExpanded === "true";
        var ariaSelected = el.getAttribute("aria-selected");
        if (ariaSelected === "true" || ariaSelected === "false") entry.selected = ariaSelected === "true";

        var est = JSON.stringify(entry).length + 2;
        if (approxBytes + est > maxBytes) {
          truncated = true;
          return;
        }
        approxBytes += est;
        nodes.push(entry);
      }

      if (nodes.length >= maxNodes || approxBytes >= maxBytes) {
        truncated = true;
        return;
      }
      var nextDepth = include ? depth + 1 : depth;
      for (var child = el.firstElementChild; child; child = child.nextElementSibling) {
        walk(child, nextDepth);
        if (truncated) return;
      }
    }

    if (targetDoc && targetDoc.body) walk(targetDoc.body, 0);
    return { nodes: nodes, truncated: truncated, ref_end: refSeq };
  }

  function dcClickElement(el) {
    if (!el || !el.isConnected) return { ok: false, error: "stale_ref" };
    if (dcIsExcluded(el)) return { ok: false, error: "denied" };
    if (el.disabled || el.getAttribute("aria-disabled") === "true") return { ok: false, error: "denied" };
    try {
      if (typeof el.scrollIntoView === "function") el.scrollIntoView({ block: "nearest", inline: "nearest" });
      if (typeof el.focus === "function") el.focus({ preventScroll: true });
      el.click();
      return { ok: true };
    } catch (_) {
      return { ok: false, error: "denied" };
    }
  }

  function dcFillElement(el, value) {
    if (!el || !el.isConnected) return { ok: false, error: "stale_ref" };
    if (dcIsExcluded(el)) return { ok: false, error: "denied" };
    if (el.disabled || el.readOnly || el.getAttribute("aria-disabled") === "true") return { ok: false, error: "denied" };
    var tag = el.tagName;
    var val = String(value === undefined || value === null ? "" : value);
    var masked = dcIsSensitiveInput(el);
    try {
      if (typeof el.scrollIntoView === "function") el.scrollIntoView({ block: "nearest", inline: "nearest" });
      if (typeof el.focus === "function") el.focus({ preventScroll: true });
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") {
        var win = el.ownerDocument && el.ownerDocument.defaultView;
        var proto = tag === "INPUT" ? win.HTMLInputElement && win.HTMLInputElement.prototype
          : tag === "TEXTAREA" ? win.HTMLTextAreaElement && win.HTMLTextAreaElement.prototype
          : win.HTMLSelectElement && win.HTMLSelectElement.prototype;
        var desc = proto && Object.getOwnPropertyDescriptor(proto, "value");
        if (desc && typeof desc.set === "function") desc.set.call(el, val);
        else el.value = val;
        el.dispatchEvent(new Event("input", { bubbles: true }));
        el.dispatchEvent(new Event("change", { bubbles: true }));
        return { ok: true, masked: masked };
      }
      if (el.isContentEditable) {
        el.textContent = val;
        el.dispatchEvent(new Event("input", { bubbles: true }));
        return { ok: true, masked: masked };
      }
      return { ok: false, error: "invalid_request" };
    } catch (_) {
      return { ok: false, error: "denied" };
    }
  }

  // Frame-side state (used when this script executes inside a framed session page).
  var dcFrameGen = 0;
  var dcFrameRefs = new Map();

  function dcClearFrameRefs() {
    dcFrameGen = 0;
    dcFrameRefs.clear();
  }
  if (framed) {
    window.addEventListener("hashchange", dcClearFrameRefs);
    window.addEventListener("popstate", dcClearFrameRefs);
    window.addEventListener("beforeunload", dcClearFrameRefs);
  }

  function dcSelectPanelInFrame(panel) {
    if (panel === "convo") {
      if (typeof setTab === "function" && grid) setTab("convo");
      if (typeof setCtab === "function" && grid) setCtab("convo");
      return true;
    }
    if (panel === "board") {
      if (typeof setTab === "function" && grid) { setTab("board"); return true; }
      return false;
    }
    // Files and terminals are conversation-gallery cards on a live page: show
    // the column, then the first tab holding that kind (opened when none).
    if (panel === "files" || panel === "term") {
      var cv = typeof cvApi === "function" && grid ? cvApi() : null;
      if (cv) {
        if (typeof setTab === "function") setTab("convo");
        cv.focusKind(panel === "files" ? "explorer" : "terminal", true);
        return true;
      }
      return panel === "files" && typeof runGlobalShortcut === "function" ? runGlobalShortcut("files") : false;
    }
    if (panel === "git") return typeof runGlobalShortcut === "function" ? runGlobalShortcut("git") : false;
    if (panel === "overview") {
      if (window.WsOverview && typeof window.WsOverview.active === "function" && window.WsOverview.active()) return true;
      return typeof runGlobalShortcut === "function" ? runGlobalShortcut("overview") : false;
    }
    if (panel === "ticketmap") {
      if (typeof ticketMap !== "undefined" && ticketMap && typeof ticketMap.isOpen === "function" && ticketMap.isOpen()) return true;
      return typeof runGlobalShortcut === "function" ? runGlobalShortcut("ticketmap") : false;
    }
    if (panel === "search") {
      if (typeof tkSearch === "function") { tkSearch(); return true; }
      return false;
    }
    return false;
  }

