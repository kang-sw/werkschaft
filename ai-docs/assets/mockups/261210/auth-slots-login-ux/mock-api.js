/* Standalone mock API adapter mirroring /api/account/* contracts for interactive Settings -> Account verification. */
(function () {
  "use strict";

  const clone = value => JSON.parse(JSON.stringify(value));

  function createInitialState() {
    return {
      loopback_peer: true,
      slot_login_modes: {
        claude: ["browser"],
        codex: ["browser", "device_auth"],
        agy: ["browser"]
      },
      slots: {
        claude: [
          {id: "default", label: "기본", managed: false, active: false, config_dir: "~/.claude"},
          {id: "work", label: "회사계정", managed: true, active: true, config_dir: "~/.ws/slots/claude/work"},
          {id: "personal", label: "개인계정", managed: true, active: false, config_dir: "~/.ws/slots/claude/personal"},
          {id: "enterprise", label: "사내프록시", managed: false, active: false, config_dir: "/Users/dev/.claude-enterprise"}
        ],
        codex: [
          {id: "default", label: "기본", managed: false, active: true, config_dir: "~/.codex"},
          {id: "work", label: "업무용", managed: true, active: false, config_dir: "~/.ws/slots/codex/work"}
        ],
        agy: [
          {id: "default", label: "기본", managed: false, active: true, config_dir: "~/.gemini/antigravity"},
          {id: "secondary", label: "보조계정", managed: true, active: false, config_dir: "~/.ws/slots/agy/secondary"}
        ]
      },
      harness_auth: [
        {
          harness: "claude",
          available: true,
          configured_override: "",
          binary_path: "/usr/local/bin/claude",
          binary_source: "path",
          version: "v2.1.34",
          discovered_binaries: [
            {path: "/usr/local/bin/claude", source: "path", version: "v2.1.34", recommended: true},
            {path: "/Users/dev/.local/bin/claude", source: "heuristic", version: "v2.1.30", recommended: false}
          ]
        },
        {
          harness: "codex",
          available: true,
          configured_override: "",
          binary_path: "/opt/homebrew/bin/codex",
          binary_source: "path",
          version: "v0.19.0",
          discovered_binaries: [
            {path: "/opt/homebrew/bin/codex", source: "path", version: "v0.19.0", recommended: true},
            {path: "/usr/local/bin/codex", source: "heuristic", version: "v0.18.2", recommended: false}
          ]
        },
        {
          harness: "agy",
          label: "Antigravity",
          available: true,
          probed: true,
          probing: false,
          auth_required: false,
          status: "",
          slot_id: "default",
          configured_override: "",
          binary_path: "/Applications/Antigravity.app/Contents/MacOS/agy",
          binary_source: "heuristic",
          version: "v1.4.2",
          discovered_binaries: [
            {path: "/Applications/Antigravity.app/Contents/MacOS/agy", source: "heuristic", version: "v1.4.2", recommended: true}
          ],
          sign_in: {state: "idle"}
        }
      ],
      slot_sign_in: {state: "idle"}
    };
  }

  let state = createInitialState();
  let attemptSeq = 100;
  let slotSeq = 1;

  function makeErr(code, message) {
    return Object.assign(new Error(message || code), {code, detail: message || ""});
  }

  function delay(ms) {
    return new Promise(resolve => window.setTimeout(resolve, ms));
  }

  function nextAttemptId(prefix) {
    attemptSeq += 1;
    return prefix + "-" + attemptSeq;
  }

  function slugify(text) {
    const cleaned = String(text || "")
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9가-힣_-]+/g, "-")
      .replace(/^-+|-+$/g, "");
    return cleaned || ("slot-" + (++slotSeq));
  }

  function uniqueSlotId(harness, preferred) {
    const list = state.slots[harness] || [];
    let base = slugify(preferred);
    if (base === "default") base = "slot-" + (++slotSeq);
    let candidate = base;
    let n = 2;
    while (list.some(s => s.id === candidate)) {
      candidate = base + "-" + n++;
    }
    return candidate;
  }

  function defaultDirFor(harness, id) {
    return "~/.ws/slots/" + harness + "/" + id;
  }

  function authorizeUrlFor(harness, mode, attempt) {
    if (harness === "claude") {
      return "https://claude.ai/oauth/authorize?response_type=code&client_id=claude-cli&state=" + attempt;
    }
    if (harness === "codex") {
      return mode === "device_auth"
        ? "https://auth.openai.com/codex/device"
        : "https://auth.openai.com/oauth/authorize?client_id=app_EMoamEEZ73f0CkXaXp7hrann&state=" + attempt;
    }
    return "https://accounts.google.com/o/oauth2/v2/auth?client_id=antigravity-cli&state=" + attempt;
  }

  function applyCompletedSignIn(signIn) {
    const {harness, reauth, slot_id, label} = signIn;
    const list = state.slots[harness] || [];
    if (reauth) {
      if (harness === "agy" && slot_id === "default") {
        const agyAuth = state.harness_auth.find(h => h.harness === "agy");
        if (agyAuth) {
          agyAuth.probed = true;
          agyAuth.auth_required = false;
          agyAuth.status = "";
        }
      }
      return;
    }
    const existingCount = list.filter(s => s.id !== "default").length;
    const finalLabel = (label && label.trim()) || ("새 계정 " + (existingCount + 1));
    const newId = uniqueSlotId(harness, finalLabel);
    list.push({
      id: newId,
      label: finalLabel,
      managed: true,
      active: false,
      config_dir: defaultDirFor(harness, newId)
    });
    signIn.slot_id = newId;
    signIn.label = finalLabel;
  }

  async function request(path, body) {
    await delay(140);
    const payload = body || {};

    if (path === "status") {
      return clone(state);
    }

    if (path === "slots/switch") {
      const list = state.slots[payload.harness];
      if (!list) throw makeErr("account_slot_not_found");
      let found = false;
      for (const s of list) {
        s.active = s.id === payload.slot_id;
        if (s.active) found = true;
      }
      if (!found) throw makeErr("account_slot_not_found");
      return clone(state);
    }

    if (path === "slots/add") {
      const list = state.slots[payload.harness];
      if (!list) throw makeErr("invalid_slot");
      const dir = String(payload.config_dir || "").trim();
      if (!dir) throw makeErr("invalid_config_dir");
      const defaultDir = list.find(s => s.id === "default")?.config_dir;
      if (dir === defaultDir || dir === "~/.claude" || dir === "~/.codex") {
        throw makeErr("config_dir_is_default");
      }
      const rawLabel = String(payload.label || "").trim();
      const baseName = dir.split(/[\\/]/).filter(Boolean).pop() || "custom";
      const label = rawLabel || baseName;
      const id = uniqueSlotId(payload.harness, label);
      list.push({
        id,
        label,
        managed: false,
        active: false,
        config_dir: dir
      });
      return clone(state);
    }

    if (path === "slots/rename") {
      const list = state.slots[payload.harness];
      const slot = list && list.find(s => s.id === payload.slot_id);
      if (!slot) throw makeErr("account_slot_not_found");
      if (slot.id === "default") throw makeErr("default_slot_immutable");
      const label = String(payload.label || "").trim();
      if (!label || Array.from(label).length > 80) throw makeErr("invalid_slot");
      slot.label = label;
      return {id: slot.id, label: slot.label};
    }

    if (path === "slots/remove") {
      const list = state.slots[payload.harness];
      if (!list) throw makeErr("account_slot_not_found");
      if (payload.slot_id === "default") throw makeErr("default_slot_immutable");
      const idx = list.findIndex(s => s.id === payload.slot_id);
      if (idx === -1) throw makeErr("account_slot_not_found");
      const [removed] = list.splice(idx, 1);
      if (removed.active && list.length > 0) {
        list[0].active = true;
      }
      return clone(state);
    }

    if (path === "slots/sign-in/start") {
      const harness = payload.harness;
      const mode = payload.mode || "browser";
      const reauth = !!payload.reauth;
      const slotId = payload.slot_id || "";
      const list = state.slots[harness] || [];
      const targetSlot = reauth ? list.find(s => s.id === slotId) : null;
      const attempt = nextAttemptId("slot");
      const next = {
        state: "waiting",
        attempt,
        harness,
        mode,
        reauth,
        slot_id: reauth ? slotId : "",
        label: reauth ? (targetSlot ? targetSlot.label : slotId) : String(payload.label || "").trim(),
        callback_ready: mode !== "device_auth",
        stdin_ready: mode !== "device_auth"
      };
      if (mode === "device_auth") {
        next.verify_url = authorizeUrlFor(harness, mode, attempt);
        next.user_code = "WD7K-9M2P";
      } else {
        next.authorize_url = authorizeUrlFor(harness, mode, attempt);
      }
      state.slot_sign_in = next;
      return clone(next);
    }

    if (path === "slots/sign-in/complete") {
      const cur = state.slot_sign_in;
      if (!cur || cur.attempt !== payload.attempt) throw makeErr("sign_in_changed");
      const input = String(payload.input || "").trim();
      if (!input) throw makeErr("invalid_auth_code");
      cur.state = "succeeded";
      applyCompletedSignIn(cur);
      return clone(cur);
    }

    if (path === "slots/sign-in/cancel") {
      const cur = state.slot_sign_in;
      if (cur && (!payload.attempt || cur.attempt === payload.attempt)) {
        cur.state = "cancelled";
      }
      return clone(state.slot_sign_in);
    }

    if (path === "slots/sign-in/status") {
      return clone(state.slot_sign_in);
    }

    if (path === "harness-auth/start") {
      const item = state.harness_auth.find(h => h.harness === payload.harness);
      if (!item) throw makeErr("invalid_provider");
      const attempt = nextAttemptId("auth");
      item.sign_in = {
        state: "waiting",
        harness: payload.harness,
        attempt,
        authorize_url: authorizeUrlFor(payload.harness, "browser", attempt),
        callback_ready: true,
        stdin_ready: true
      };
      return clone(item.sign_in);
    }

    if (path === "harness-auth/complete") {
      const item = state.harness_auth.find(h => h.harness === payload.harness);
      if (!item || !item.sign_in || item.sign_in.attempt !== payload.attempt) {
        throw makeErr("sign_in_changed");
      }
      if (!String(payload.input || "").trim()) throw makeErr("invalid_auth_code");
      item.sign_in.state = "succeeded";
      item.probed = true;
      item.auth_required = false;
      item.status = "";
      return clone(item.sign_in);
    }

    if (path === "harness-auth/cancel") {
      const item = state.harness_auth.find(h => h.harness === payload.harness);
      if (item && item.sign_in) item.sign_in.state = "cancelled";
      return clone(item ? item.sign_in : {state: "cancelled"});
    }

    if (path === "harness-auth/reverify") {
      const item = state.harness_auth.find(h => h.harness === payload.harness);
      if (!item) throw makeErr("invalid_provider");
      await delay(320);
      item.probed = true;
      item.probing = false;
      item.status = "";
      return clone(state);
    }

    if (path === "harness-binary/select") {
      const item = state.harness_auth.find(h => h.harness === payload.harness);
      if (!item) throw makeErr("harness_binary_unsupported");
      const chosen = String(payload.path || "").trim();
      item.configured_override = chosen;
      if (!chosen) {
        const best = (item.discovered_binaries || [])[0];
        if (best) {
          item.binary_path = best.path;
          item.binary_source = best.source;
          item.version = best.version;
          item.available = true;
        }
      } else {
        const known = (item.discovered_binaries || []).find(b => b.path === chosen);
        item.binary_path = chosen;
        item.binary_source = known ? known.source : "explicit";
        item.version = known ? known.version : "custom";
        item.available = true;
      }
      return clone(state);
    }

    if (path === "harness-binary/rescan") {
      await delay(280);
      return clone(state);
    }

    throw makeErr("request_failed");
  }

  function toggleAgyAuthState() {
    const agy = state.harness_auth.find(h => h.harness === "agy");
    if (!agy) return;
    agy.probed = true;
    agy.auth_required = !agy.auth_required;
    agy.status = agy.auth_required ? "auth_required" : "";
    return clone(state);
  }

  function reset() {
    state = createInitialState();
    attemptSeq = 100;
    slotSeq = 1;
    return clone(state);
  }

  window.MockAccountApi = {
    request,
    toggleAgyAuthState,
    reset
  };
}());
