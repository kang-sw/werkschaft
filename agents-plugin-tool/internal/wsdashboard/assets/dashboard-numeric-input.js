(function () {
  "use strict";

  var INT_RE = /^-?\d+$/;
  var FLOAT_RE = /^-?(?:\d+(?:\.\d+)?|\.\d+)$/;

  function parseIntStrict(raw) {
    if (typeof raw === "number") {
      return Number.isSafeInteger(raw) ? raw : null;
    }
    if (raw == null) return null;
    var s = String(raw).trim();
    if (!INT_RE.test(s)) return null;
    var n = Number(s);
    return Number.isSafeInteger(n) ? n : null;
  }

  function parseFloatStrict(raw) {
    if (typeof raw === "number") {
      return Number.isFinite(raw) ? raw : null;
    }
    if (raw == null) return null;
    var s = String(raw).trim();
    if (!FLOAT_RE.test(s)) return null;
    var n = Number(s);
    return Number.isFinite(n) ? n : null;
  }

  function clampNumber(n, min, max) {
    var out = n;
    var hasMin = typeof min === "number" && Number.isFinite(min);
    var hasMax = typeof max === "number" && Number.isFinite(max);
    if (hasMin && out < min) out = min;
    if (hasMax && out > max) out = max;
    return out;
  }

  function clampInt(raw, min, max, fallback) {
    var n = typeof raw === "number" && Number.isFinite(raw) ? Math.round(raw) : parseIntStrict(raw);
    if (n === null) return fallback !== undefined ? fallback : null;
    var lo = typeof min === "number" && Number.isFinite(min) ? Math.ceil(min) : undefined;
    var hi = typeof max === "number" && Number.isFinite(max) ? Math.floor(max) : undefined;
    return Math.round(clampNumber(n, lo, hi));
  }

  function resolveBounds(opts) {
    var min = opts.min;
    var max = opts.max;
    if (typeof opts.getBounds === "function") {
      var b = opts.getBounds();
      if (Array.isArray(b)) {
        min = b[0];
        max = b[1];
      } else if (b && typeof b === "object") {
        min = b.min;
        max = b.max;
      }
    }
    return {
      min: typeof min === "number" && Number.isFinite(min) ? min : undefined,
      max: typeof max === "number" && Number.isFinite(max) ? max : undefined
    };
  }

  function addClasses(input, className) {
    if (!input || !input.classList) return;
    input.classList.add("ws-num-input");
    if (!className) return;
    String(className).trim().split(/\s+/).forEach(function (cls) {
      if (cls) input.classList.add(cls);
    });
  }

  function attach(input, options) {
    var opts = options || {};
    var allowFloat = !!opts.allowFloat;
    var allowEmpty = !!opts.allowEmpty;
    var submitFormOnEnter = !!opts.submitFormOnEnter;
    var parseValue = allowFloat ? parseFloatStrict : parseIntStrict;
    var format = typeof opts.format === "function" ? opts.format : function (v) {
      return v == null ? "" : String(v);
    };

    input.type = "text";
    input.inputMode = allowFloat ? "decimal" : "numeric";
    input.autocomplete = "off";
    input.spellcheck = false;
    if (typeof input.setAttribute === "function") {
      input.setAttribute("type", "text");
      input.setAttribute("inputmode", allowFloat ? "decimal" : "numeric");
      input.setAttribute("autocomplete", "off");
      input.setAttribute("spellcheck", "false");
    }
    addClasses(input, opts.className);

    var initialSource = opts.value !== undefined ? opts.value
      : (opts.initial !== undefined ? opts.initial : input.value);
    var lastCommitted = initialSource == null || initialSource === "" ? null : parseValue(initialSource);
    if (opts.value !== undefined || opts.initial !== undefined) {
      input.value = format(lastCommitted);
    }

    var suppressMouseUp = false;

    function selectAll() {
      if (typeof input.select === "function") input.select();
    }

    input.addEventListener("focus", function () {
      suppressMouseUp = true;
      selectAll();
    });

    input.addEventListener("mouseup", function (e) {
      if (!suppressMouseUp) return;
      suppressMouseUp = false;
      if (e && typeof e.preventDefault === "function") e.preventDefault();
    });

    input.addEventListener("input", function () {
      if (typeof opts.onPreview !== "function") return;
      var parsed = parseValue(input.value);
      if (parsed !== null) opts.onPreview(parsed, input);
    });

    function revert() {
      input.value = format(lastCommitted);
      if (typeof opts.onRevert === "function") opts.onRevert(lastCommitted, input);
      return lastCommitted;
    }

    function commit() {
      var raw = String(input.value == null ? "" : input.value).trim();
      if (raw === "") {
        if (allowEmpty) {
          var prevEmpty = lastCommitted;
          lastCommitted = null;
          input.value = "";
          if ((prevEmpty !== null || opts.commitUnchanged) && typeof opts.onCommit === "function") {
            opts.onCommit(null, input);
          }
          return null;
        }
        return revert();
      }
      var parsed = parseValue(raw);
      if (parsed === null) {
        return revert();
      }
      var bounds = resolveBounds(opts);
      var clamped = allowFloat
        ? clampNumber(parsed, bounds.min, bounds.max)
        : clampInt(parsed, bounds.min, bounds.max, lastCommitted);
      if (clamped === null) {
        return revert();
      }
      var changed = clamped !== lastCommitted;
      lastCommitted = clamped;
      var formatted = format(clamped);
      var adjusted = input.value !== formatted;
      input.value = formatted;
      if ((changed || opts.commitUnchanged) && typeof opts.onCommit === "function") {
        opts.onCommit(clamped, input);
      } else if (!changed && adjusted && typeof opts.onPreview === "function") {
        opts.onPreview(clamped, input);
      }
      return clamped;
    }

    input.addEventListener("blur", function () {
      suppressMouseUp = false;
      commit();
    });

    input.addEventListener("keydown", function (e) {
      suppressMouseUp = false;
      if (!e) return;
      if (e.key === "Enter") {
        if (!submitFormOnEnter && typeof e.preventDefault === "function") {
          e.preventDefault();
        }
        commit();
        if (!submitFormOnEnter) selectAll();
      } else if (e.key === "Escape") {
        if (typeof e.preventDefault === "function") e.preventDefault();
        revert();
        if (typeof input.blur === "function") input.blur();
      }
    });

    return {
      input: input,
      setValue: function (v) {
        lastCommitted = v == null || v === "" ? null : parseValue(v);
        input.value = format(lastCommitted);
        return lastCommitted;
      },
      getCommitted: function () {
        return lastCommitted;
      },
      commit: commit,
      revert: revert
    };
  }

  function create(options) {
    var opts = options || {};
    var input = document.createElement("input");
    if (opts.id) input.id = opts.id;
    if (opts.name) input.name = opts.name;
    if (opts.ariaLabel && typeof input.setAttribute === "function") {
      input.setAttribute("aria-label", opts.ariaLabel);
    }
    if (opts.placeholder !== undefined) input.placeholder = String(opts.placeholder);
    if (opts.disabled) input.disabled = true;
    return attach(input, opts);
  }

  window.WsNumericInput = {
    create: create,
    attach: attach,
    parseIntStrict: parseIntStrict,
    clampInt: clampInt
  };
})();
