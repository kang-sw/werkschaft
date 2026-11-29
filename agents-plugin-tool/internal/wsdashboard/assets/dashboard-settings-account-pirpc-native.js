/* Group 3 of Settings -> Account: native Pi sign-in modal driven by the daemon's bridge SSE stream. */
(function () {
  "use strict";

  const SSE_EVENTS = ["hello", "auth_url", "device_code", "info", "progress", "prompt", "prompt_cancel", "done", "error", "cancelled"];
  const SAFE_URL = /^https?:\/\/[^\s]+$/i;

  function errorKey(code) {
    switch (code) {
      case "unsafe_url": return "js.settings.account.pi_native_err_unsafe_url";
      case "login_exited": return "js.settings.account.pi_native_err_exited";
      case "idle_timeout": return "js.settings.account.pi_native_err_idle";
      case "timed_out": return "js.settings.account.timed_out";
      default: return "";
    }
  }

  const SVG_NS = "http://www.w3.org/2000/svg";
  const EYE_SHAPES = {
    eye: [["path", {d: "M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7Z"}], ["circle", {cx: "12", cy: "12", r: "3"}]],
    off: [
      ["path", {d: "M9.88 9.88a3 3 0 1 0 4.24 4.24"}],
      ["path", {d: "M10.73 5.08A10.43 10.43 0 0 1 12 5c6.5 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68"}],
      ["path", {d: "M6.61 6.61A13.526 13.526 0 0 0 2 12s3.5 7 10 7a9.74 9.74 0 0 0 5.39-1.61"}],
      ["line", {x1: "2", y1: "2", x2: "22", y2: "22"}]
    ]
  };

  function eyeIcon(visible) {
    const svg = document.createElementNS(SVG_NS, "svg");
    const attrs = {viewBox: "0 0 24 24", width: "16", height: "16", fill: "none", stroke: "currentColor",
      "stroke-width": "2", "stroke-linecap": "round", "stroke-linejoin": "round", "aria-hidden": "true"};
    for (const k of Object.keys(attrs)) svg.setAttribute(k, attrs[k]);
    for (const [tag, a] of EYE_SHAPES[visible ? "off" : "eye"]) {
      const node = document.createElementNS(SVG_NS, tag);
      for (const k of Object.keys(a)) node.setAttribute(k, a[k]);
      svg.append(node);
    }
    return svg;
  }

  // Best-effort cancel that survives page unload (sendBeacon, else keepalive fetch).
  function sendCancel(attempt) {
    if (!attempt) return;
    const url = "/api/account/pi/native-login/cancel";
    const payload = JSON.stringify({attempt});
    try {
      if (typeof navigator !== "undefined" && typeof navigator.sendBeacon === "function" &&
          navigator.sendBeacon(url, new Blob([payload], {type: "application/json"}))) return;
    } catch (_) {}
    try {
      fetch(url, {method: "POST", keepalive: true, credentials: "same-origin",
        headers: {"Content-Type": "application/json"}, body: payload}).catch(() => {});
    } catch (_) {}
  }

  function create(ctx) {
    const {el, append, t, h, accountRequest, refreshStatus, invalidateChoices, render} = ctx;
    let modal = null; // active native login controller; holds no secret values

    function parse(ev) {
      try { return JSON.parse(ev.data); } catch (_) { return null; }
    }

    function setPill(cur, state) {
      cur.pillSlot.replaceChildren();
      if (state === "succeeded") cur.pillSlot.append(h.pill(t("js.settings.account.pi_native_succeeded"), "ok", "", true));
      else if (state === "failed") cur.pillSlot.append(h.pill(t("js.settings.account.pi_modal_failed"), "fail"));
      else if (state === "cancelled") cur.pillSlot.append(h.pill(t("js.settings.account.pi_modal_cancelled"), ""));
      else cur.pillSlot.append(h.pill(t("js.settings.account.pi_modal_running"), "busy"));
    }

    function showError(cur, text) {
      cur.errEl.textContent = text;
      cur.errEl.hidden = !text;
    }

    function linkRow(url, labelText) {
      const wrap = el("div", "account-field acc-nat-link");
      wrap.append(el("label", "", labelText));
      const row = el("div", "account-copy-row");
      const inp = el("input", "inp mono acc-inp");
      inp.readOnly = true;
      inp.value = url;
      inp.setAttribute("aria-label", labelText);
      inp.addEventListener("focus", () => { if (typeof inp.select === "function") inp.select(); });
      const copyBtn = h.ab(t("js.settings.account.copy_link"), () => h.copyText(url, copyBtn), {cls: "pri"});
      row.append(inp, copyBtn);
      if (SAFE_URL.test(url)) {
        const open = el("a", "acc-ab", t("js.settings.account.pi_native_open_page"));
        open.href = url;
        open.target = "_blank";
        open.rel = "noopener noreferrer";
        open.dataset.piNativeOpen = "1";
        row.append(open);
      }
      wrap.append(row);
      return wrap;
    }

    function closeSource(cur) {
      if (!cur.source) return;
      const src = cur.source;
      cur.source = null;
      try { src.close(); } catch (_) {}
    }

    function teardown(restoreFocus) {
      if (!modal) return;
      const cur = modal;
      modal = null;
      cur.closed = true;
      cur.running = false;
      closeSource(cur);
      if (cur.onKeyDown) document.removeEventListener("keydown", cur.onKeyDown, true);
      if (cur.onPageHide) window.removeEventListener("pagehide", cur.onPageHide);
      if (cur.backdrop && cur.backdrop.parentNode) cur.backdrop.remove();
      if (restoreFocus && cur.opener && cur.opener.isConnected && typeof cur.opener.focus === "function") {
        cur.opener.focus({preventScroll: true});
      }
      render();
    }

    function finish(cur, state) {
      cur.running = false;
      closeSource(cur);
      setPill(cur, state);
      cur.promptBox.replaceChildren();
      cur.progressEl.replaceChildren();
      cur.cancelBtn.hidden = true;
      cur.closeBtn2.hidden = false;
      if (state === "failed") {
        cur.retryBtn.hidden = false;
        cur.ptyBtn.hidden = !(typeof ctx.canFallback === "function" && ctx.canFallback());
      }
      render();
    }

    async function cancel(cur) {
      if (!cur || cur.closed) return;
      if (!cur.running) { teardown(true); return; }
      const attempt = cur.attempt;
      teardown(true);
      if (attempt) {
        try { await accountRequest("pi/native-login/cancel", {attempt}); } catch (_) {}
        try { await refreshStatus(); } catch (_) {}
      }
    }

    function clearPrompt(cur, promptId) {
      if (promptId && cur.promptId !== promptId) return;
      cur.promptId = "";
      cur.promptBox.replaceChildren();
    }

    async function submit(cur, promptId, value, controls) {
      if (cur.closed || cur.promptId !== promptId || cur.submitting) return false;
      cur.submitting = true;
      controls.forEach(c => { c.disabled = true; });
      showError(cur, "");
      try {
        await accountRequest("pi/native-login/respond", {attempt: cur.attempt, prompt_id: promptId, value});
        if (!cur.closed) clearPrompt(cur, promptId);
        return true;
      } catch (error) {
        if (cur.closed) return false;
        if (error?.code === "prompt_not_active") {
          clearPrompt(cur, promptId);
        } else {
          controls.forEach(c => { c.disabled = false; });
          showError(cur, h.errorText(error?.code, "js.settings.account.pi_native_respond_failed"));
        }
        return false;
      } finally {
        cur.submitting = false;
      }
    }

    function renderPrompt(cur, p) {
      if (cur.closed || !p || !p.prompt_id) return;
      const promptId = String(p.prompt_id);
      cur.promptId = promptId;
      const box = el("form", "acc-nat-prompt");
      box.dataset.piNativePrompt = p.kind || "";
      box.autocomplete = "off";
      box.addEventListener("submit", ev => ev.preventDefault());
      const text = String(p.message || "");
      if (p.kind === "select") {
        if (text) box.append(el("p", "acc-nat-msg", text));
        const group = el("div", "acc-nat-options");
        group.setAttribute("role", "group");
        const controls = [];
        for (const opt of Array.isArray(p.options) ? p.options : []) {
          const b = el("button", "acc-nat-opt");
          b.type = "button";
          b.dataset.piOption = String(opt.id);
          b.append(el("span", "acc-nat-opt-label", String(opt.label || opt.id)));
          if (opt.description) b.append(el("span", "acc-nat-opt-desc", String(opt.description)));
          b.addEventListener("click", () => submit(cur, promptId, String(opt.id), controls));
          controls.push(b);
          group.append(b);
        }
        box.append(group);
        cur.promptBox.replaceChildren(box);
        if (controls[0] && typeof controls[0].focus === "function") controls[0].focus();
        return;
      }
      const secret = p.kind === "secret";
      const manual = p.kind === "manual_code";
      const input = el("input", "inp acc-inp" + (secret || manual ? " mono" : ""));
      input.id = "account-pi-native-input";
      input.type = secret ? "password" : "text";
      input.autocomplete = "off";
      input.spellcheck = false;
      input.maxLength = 8192;
      if (p.placeholder) input.placeholder = String(p.placeholder);
      input.dataset.piNativeInput = p.kind || "text";
      const submitBtn = h.ab(t("js.settings.account.pi_native_submit"), null, {cls: "solid", submit: true});
      submitBtn.dataset.piNativeSubmit = "1";
      const controls = [input, submitBtn];
      let field = input;
      let resetReveal = () => {};
      if (secret) {
        // Show/hide toggle; the input is password-masked by default and again after every clear.
        field = el("div", "acc-nat-inwrap");
        const eye = el("button", "acc-nat-eye");
        eye.type = "button";
        eye.dataset.piNativeReveal = "1";
        const sync = () => {
          const shown = input.type === "text";
          const label = t(shown ? "js.settings.account.pi_native_secret_hide" : "js.settings.account.pi_native_secret_show");
          eye.replaceChildren(eyeIcon(shown));
          eye.setAttribute("aria-label", label);
          eye.setAttribute("aria-pressed", shown ? "true" : "false");
          eye.title = label;
        };
        eye.addEventListener("click", () => {
          input.type = input.type === "password" ? "text" : "password";
          sync();
          input.focus();
        });
        resetReveal = () => { input.type = "password"; sync(); };
        sync();
        field.append(input, eye);
        controls.push(eye);
      }
      const label = text || (manual ? t("js.settings.account.pi_native_manual_label") : "");
      if (label) {
        const labelEl = el("label", "acc-nat-msg", label);
        labelEl.htmlFor = input.id;
        box.append(labelEl);
      }
      if (manual) box.append(el("p", "acc-nat-note", t("js.settings.account.pi_native_manual_hint")));
      box.append(append(el("div", "acc-nat-inrow"), field, submitBtn));
      box.addEventListener("submit", () => {
        const value = input.value;
        if ((secret || manual) && !value.trim()) {
          showError(cur, t("js.settings.account.pi_native_value_required"));
          input.focus();
          return;
        }
        // Leave no copy of a typed secret in the DOM once it is on its way.
        submit(cur, promptId, secret || manual ? value.trim() : value, controls).then(sent => {
          if (sent && secret) { input.value = ""; resetReveal(); }
        });
      });
      cur.promptBox.replaceChildren(box);
      input.focus();
    }

    function onEvent(cur, name, ev) {
      if (cur.closed) return;
      const d = parse(ev);
      if (!d) return;
      switch (name) {
        case "hello":
          break;
        case "auth_url": {
          const box = el("div", "acc-nat-step");
          box.dataset.piNativeAuth = "1";
          box.append(el("p", "acc-nat-msg", t("js.settings.account.pi_native_auth_hint")));
          if (d.instructions) box.append(el("p", "acc-nat-note", String(d.instructions)));
          box.append(linkRow(String(d.url || ""), t("js.settings.account.signin_url_label")));
          cur.stage.replaceChildren(box);
          break;
        }
        case "device_code": {
          const box = el("div", "acc-nat-step");
          box.dataset.piNativeDevice = "1";
          box.append(el("p", "acc-nat-msg", t("js.settings.account.pi_native_device_hint")));
          const code = el("span", "account-device-code", String(d.userCode || ""));
          code.dataset.piNativeCode = "1";
          const copyBtn = h.ab(t("js.settings.account.copy_link"), () => h.copyText(String(d.userCode || ""), copyBtn));
          box.append(append(el("div", "acc-nat-code"), code, copyBtn));
          const url = d.verificationUriComplete || d.verificationUri;
          if (url) box.append(linkRow(String(url), t("js.settings.account.slot_device_url_label")));
          cur.stage.replaceChildren(box);
          break;
        }
        case "info": {
          const box = el("div", "acc-nat-step");
          if (d.message) box.append(el("p", "acc-nat-msg", String(d.message)));
          for (const l of Array.isArray(d.links) ? d.links : []) {
            if (l && l.url) box.append(linkRow(String(l.url), String(l.label || t("js.settings.account.pi_native_open_page"))));
          }
          cur.infoBox.replaceChildren(box);
          break;
        }
        case "progress": {
          cur.progressEl.replaceChildren();
          if (d.message) cur.progressEl.append(h.pill(t("js.settings.account.pi_modal_running"), "busy"), el("span", "acc-nat-note", String(d.message)));
          break;
        }
        case "prompt":
          renderPrompt(cur, d);
          break;
        case "prompt_cancel":
          clearPrompt(cur, String(d.prompt_id || ""));
          break;
        case "done":
          cur.running = false;
          finish(cur, "succeeded");
          invalidateChoices();
          refreshStatus().catch(() => {}).then(() => { if (!cur.closed) teardown(true); });
          break;
        case "error": {
          const key = errorKey(d.code);
          showError(cur, key ? t(key) : h.errorText(d.code, "js.settings.account.pi_native_failed_generic"));
          finish(cur, "failed");
          refreshStatus().catch(() => {});
          break;
        }
        case "cancelled":
          finish(cur, "cancelled");
          refreshStatus().catch(() => {});
          break;
        default:
          break;
      }
    }

    function connect(cur, path) {
      const ES = window.EventSource;
      if (typeof ES !== "function") {
        showError(cur, t("js.settings.account.pi_native_failed_generic"));
        finish(cur, "failed");
        return;
      }
      const source = new ES(path);
      cur.source = source;
      for (const name of SSE_EVENTS) {
        source.addEventListener(name, ev => {
          // The browser's own connection-error event carries no data.
          if (name === "error" && (!ev || typeof ev.data !== "string")) return;
          onEvent(cur, name, ev);
        });
      }
      source.onerror = () => {
        if (cur.closed || !cur.running) return;
        if (source.readyState === 2) {
          // The stream is gone for good: free the daemon's Pi child instead of waiting for its grace timer.
          if (cur.attempt) accountRequest("pi/native-login/cancel", {attempt: cur.attempt}).catch(() => {});
          showError(cur, t("js.settings.account.pi_native_stream_lost"));
          finish(cur, "failed");
        }
      };
    }

    // sel: {provider, providerName, method, label, slotId, slotLabel}
    async function start(sel, opener) {
      if (modal) teardown(false);
      const backdrop = el("div", "acc-nat-backdrop");
      backdrop.dataset.piNativeModal = "1";
      const dialog = el("div", "acc-nat-modal");
      dialog.setAttribute("role", "dialog");
      dialog.setAttribute("aria-modal", "true");
      dialog.setAttribute("aria-labelledby", "acc-nat-title");

      const head = el("div", "acc-nat-head");
      const title = el("h3", "acc-nat-title", t("js.settings.account.pi_native_title", sel.providerName || sel.provider));
      title.id = "acc-nat-title";
      const pillSlot = el("span", "");
      const closeBtn = el("button", "acc-nat-close", "×");
      closeBtn.type = "button";
      closeBtn.setAttribute("aria-label", t("js.settings.account.cancel"));
      head.append(title, pillSlot, el("span", "acc-nat-sp"), closeBtn);

      const body = el("div", "acc-nat-body");
      const stage = el("div", "acc-nat-stage");
      const infoBox = el("div", "acc-nat-stage");
      const progressEl = el("div", "acc-nat-progress");
      const promptBox = el("div", "acc-nat-promptbox");
      promptBox.setAttribute("aria-live", "polite");
      body.append(el("p", "acc-nat-note", sel.slotLabel
        ? t("js.settings.account.pi_native_to_slot", sel.slotLabel)
        : t("js.settings.account.pi_native_to_new")), stage, infoBox, progressEl, promptBox);

      const foot = el("div", "acc-nat-foot");
      const errEl = el("p", "acc-nat-err");
      errEl.setAttribute("role", "alert");
      errEl.hidden = true;
      const cancelBtn = h.ab(t("js.settings.account.cancel"), null);
      cancelBtn.dataset.piNativeCancel = "1";
      const closeBtn2 = h.ab(t("js.settings.account.pi_native_close"), null, {cls: "solid"});
      closeBtn2.dataset.piNativeClose = "1";
      closeBtn2.hidden = true;
      const retryBtn = h.ab(t("js.settings.account.pi_native_retry"), null, {cls: "pri"});
      retryBtn.dataset.piNativeRetry = "1";
      retryBtn.hidden = true;
      const ptyBtn = h.ab(t("js.settings.account.pi_slot_manage_auth"), null, {});
      ptyBtn.dataset.piNativeFallback = "1";
      ptyBtn.hidden = true;
      foot.append(errEl, append(el("div", "acc-nat-acts"), ptyBtn, retryBtn, cancelBtn, closeBtn2));

      dialog.append(head, body, foot);
      backdrop.append(dialog);
      document.body.append(backdrop);

      const cur = {
        attempt: "", slotId: sel.slotId || "", running: true, closed: false,
        submitting: false, promptId: "", opener, backdrop, pillSlot, stage, infoBox, progressEl, promptBox,
        errEl, cancelBtn, closeBtn2, retryBtn, ptyBtn, source: null, onKeyDown: null
      };
      modal = cur;
      retryBtn.addEventListener("click", () => { teardown(false); start(sel, opener); });
      ptyBtn.addEventListener("click", () => { teardown(false); ctx.fallback(sel, opener); });
      setPill(cur, "running");
      progressEl.append(h.pill(t("js.settings.account.pi_native_starting"), "busy"));
      cancelBtn.addEventListener("click", () => cancel(cur));
      closeBtn.addEventListener("click", () => cancel(cur));
      closeBtn2.addEventListener("click", () => teardown(true));
      cur.onKeyDown = ev => {
        if (ev.key !== "Escape") return;
        ev.preventDefault();
        ev.stopPropagation();
        cancel(cur);
      };
      document.addEventListener("keydown", cur.onKeyDown, true);
      // Closing the tab or navigating away must not leave the Pi child and its callback port running.
      cur.onPageHide = () => { if (cur.running && cur.attempt) sendCancel(cur.attempt); };
      window.addEventListener("pagehide", cur.onPageHide);
      render();

      try {
        const body = {provider: sel.provider, method: sel.method};
        if (sel.slotId) body.slot_id = sel.slotId;
        else if (sel.label) body.label = sel.label;
        const started = await accountRequest("pi/native-login/start", body);
        if (cur.closed) {
          if (started?.attempt) { try { await accountRequest("pi/native-login/cancel", {attempt: started.attempt}); } catch (_) {} }
          return;
        }
        cur.attempt = started.attempt;
        cur.slotId = started.slot_id || cur.slotId;
        progressEl.replaceChildren();
        connect(cur, started.events_path);
      } catch (error) {
        if (cur.closed) return;
        showError(cur, h.errorText(error?.code, "js.settings.account.pi_native_failed_generic"));
        finish(cur, "failed");
      }
    }

    return {
      start,
      cancel() { if (modal) cancel(modal); },
      // Section/page teardown: drop the modal and cancel a running attempt without waiting for a reply.
      abandon() {
        if (!modal) return;
        const cur = modal;
        if (cur.running && cur.attempt) sendCancel(cur.attempt);
        teardown(false);
      },
      teardown,
      isRunning() { return !!(modal && modal.running); },
      slotId() { return modal ? modal.slotId : ""; }
    };
  }

  window.WsSettingsAccountPiNative = {create};
}());
