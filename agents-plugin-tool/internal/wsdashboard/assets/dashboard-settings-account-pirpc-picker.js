/* Group 3 of Settings -> Account: searchable Pi provider picker (native sign-in entry point). */
(function () {
  "use strict";

  const LABEL_MAX = 80;

  function create(ctx) {
    const {el, append, t, h, accountRequest} = ctx;
    let open = null; // active picker controller

    function authMap(slots, slotId) {
      const map = new Map();
      const list = slotId && slots && Array.isArray(slots[slotId]) ? slots[slotId] : [];
      for (const p of list) if (p && p.id) map.set(p.id, p.type);
      return map;
    }

    function matches(p, query) {
      if (!query) return true;
      return (String(p.name || "") + " " + String(p.id || "")).toLowerCase().includes(query);
    }

    function methodButton(cur, p, method) {
      const isOAuth = method === "oauth";
      const label = isOAuth
        ? (p.oauth && p.oauth.login_label) || t("js.settings.account.pi_native_method_oauth")
        : t("js.settings.account.pi_native_method_api_key");
      const btn = h.ab(label, () => pick(cur, p, method), {
        cls: isOAuth ? "pri" : "",
        ariaLabel: label + " · " + (p.name || p.id)
      });
      btn.dataset.piMethod = method;
      return btn;
    }

    function renderRow(cur, p) {
      const authed = cur.auth.get(p.id);
      const row = el("div", "acc-pk-row" + (authed ? " is-authed" : ""));
      row.setAttribute("role", "listitem");
      row.dataset.piProvider = p.id;

      const main = el("div", "acc-pk-main");
      const name = el("span", "acc-pk-name", p.name || p.id);
      main.append(name, el("span", "acc-pk-id", p.id));
      const pills = el("div", "acc-pk-pills");
      if (p.oauth) pills.append(el("span", "acc-pk-pill oauth", t("js.settings.account.pi_native_pill_oauth")));
      if (p.api_key) pills.append(el("span", "acc-pk-pill key", t("js.settings.account.pi_native_pill_api_key")));
      if (authed) {
        const badge = h.pill(t("js.settings.account.pi_native_authenticated"), "ok", "", true);
        badge.dataset.piAuthenticated = authed;
        pills.append(badge);
      }
      main.append(pills);

      const acts = el("div", "acc-pk-acts");
      if (p.oauth) acts.append(methodButton(cur, p, "oauth"));
      if (p.api_key) acts.append(methodButton(cur, p, "api_key"));
      row.append(main, acts);
      return row;
    }

    function renderList(cur) {
      const query = cur.search.value.trim().toLowerCase();
      const rows = cur.providers.filter(p => matches(p, query)).map(p => renderRow(cur, p));
      cur.list.replaceChildren(...rows);
      cur.empty.hidden = rows.length > 0 || !cur.loaded;
      cur.count.textContent = String(rows.length) + " / " + String(cur.providers.length);
    }

    function close(restoreFocus) {
      if (!open) return;
      const cur = open;
      open = null;
      cur.closed = true;
      document.removeEventListener("keydown", cur.onKeyDown, true);
      if (cur.backdrop && cur.backdrop.parentNode) cur.backdrop.remove();
      if (restoreFocus && cur.opener && cur.opener.isConnected && typeof cur.opener.focus === "function") {
        cur.opener.focus({preventScroll: true});
      }
    }

    function pick(cur, p, method) {
      if (cur.closed) return;
      const label = cur.labelInput ? cur.labelInput.value.trim() : "";
      if (Array.from(label).length > LABEL_MAX) {
        cur.errEl.textContent = t("js.settings.account.slot_label_too_long");
        cur.errEl.hidden = false;
        cur.labelInput.setAttribute("aria-invalid", "true");
        cur.labelInput.focus();
        return;
      }
      const sel = {
        provider: p.id,
        providerName: p.name || p.id,
        method,
        label,
        slotId: cur.slotId,
        slotLabel: cur.slotLabel
      };
      const opener = cur.opener;
      close(false);
      cur.onPick(sel, opener);
    }

    async function load(cur) {
      try {
        const res = await accountRequest("pi/providers");
        if (cur.closed) return;
        cur.providers = Array.isArray(res?.providers) ? res.providers : [];
        cur.auth = authMap(res?.slots, cur.slotId);
        cur.loaded = true;
        cur.loadingEl.hidden = true;
        renderList(cur);
      } catch (error) {
        if (cur.closed) return;
        cur.loadingEl.hidden = true;
        cur.errEl.textContent = h.errorText(error?.code, "js.settings.account.pi_native_picker_failed");
        cur.errEl.hidden = false;
      }
    }

    // opts: {slotId?, slotLabel?, askLabel?, label?, opener, onPick(sel, opener)}
    function openPicker(opts) {
      close(false);
      const backdrop = el("div", "acc-nat-backdrop");
      backdrop.dataset.piPicker = "1";
      const dialog = el("div", "acc-nat-modal acc-pk-modal");
      dialog.setAttribute("role", "dialog");
      dialog.setAttribute("aria-modal", "true");
      dialog.setAttribute("aria-labelledby", "acc-pk-title");

      const head = el("div", "acc-nat-head");
      const title = el("h3", "acc-nat-title", t("js.settings.account.pi_native_picker_title"));
      title.id = "acc-pk-title";
      const closeBtn = el("button", "acc-nat-close", "×");
      closeBtn.type = "button";
      closeBtn.setAttribute("aria-label", t("js.settings.account.cancel"));
      const slotName = opts.slotLabel || "";
      head.append(title);
      if (slotName) head.append(el("span", "acc-nat-slot", slotName));
      head.append(el("span", "acc-nat-sp"), closeBtn);

      const body = el("div", "acc-pk-body");
      let labelInput = null;
      if (opts.askLabel) {
        labelInput = el("input", "inp acc-inp");
        labelInput.type = "text";
        labelInput.id = "account-pi-picker-label";
        labelInput.maxLength = LABEL_MAX;
        labelInput.autocomplete = "off";
        labelInput.placeholder = t("js.settings.account.pi_login_label_placeholder");
        labelInput.value = opts.label || "";
        labelInput.dataset.piPickerLabel = "1";
        body.append(h.field(t("js.settings.account.pi_login_label"), labelInput));
      }
      const search = el("input", "inp acc-inp acc-pk-search");
      search.type = "search";
      search.id = "account-pi-picker-search";
      search.autocomplete = "off";
      search.spellcheck = false;
      search.placeholder = t("js.settings.account.pi_native_picker_search");
      search.setAttribute("aria-label", t("js.settings.account.pi_native_picker_search"));
      search.dataset.piPickerSearch = "1";
      const count = el("span", "acc-pk-count", "");
      body.append(append(el("div", "acc-pk-searchbar"), search, count));

      const loadingEl = el("p", "acc-nat-note", t("js.settings.account.pi_native_picker_loading"));
      const errEl = el("p", "acc-nat-err");
      errEl.setAttribute("role", "alert");
      errEl.hidden = true;
      const list = el("div", "acc-pk-list");
      list.setAttribute("role", "list");
      const empty = el("p", "acc-nat-note", t("js.settings.account.pi_native_picker_empty"));
      empty.hidden = true;
      body.append(loadingEl, errEl, list, empty);

      dialog.append(head, body);
      backdrop.append(dialog);
      document.body.append(backdrop);

      const cur = {
        backdrop, search, list, empty, count, loadingEl, errEl, labelInput,
        opener: opts.opener || null,
        slotId: opts.slotId || "",
        slotLabel: slotName,
        onPick: opts.onPick,
        providers: [],
        auth: new Map(),
        loaded: false,
        closed: false,
        onKeyDown: null
      };
      cur.onKeyDown = ev => {
        if (ev.key !== "Escape") return;
        ev.preventDefault();
        ev.stopPropagation();
        close(true);
      };
      document.addEventListener("keydown", cur.onKeyDown, true);
      closeBtn.addEventListener("click", () => close(true));
      backdrop.addEventListener("click", ev => { if (ev.target === backdrop) close(true); });
      search.addEventListener("input", () => renderList(cur));
      if (labelInput) {
        labelInput.addEventListener("input", () => {
          if (!errEl.hidden) { errEl.hidden = true; labelInput.removeAttribute("aria-invalid"); }
        });
      }
      open = cur;
      load(cur);
      search.focus();
      return cur;
    }

    return {
      open: openPicker,
      close,
      isOpen() { return !!open; }
    };
  }

  window.WsSettingsAccountPiPicker = {create};
}());
