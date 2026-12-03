// Generated from TypeScript sources. DO NOT EDIT.

// agents-plugin-tool/frontend/src/ext-chat/api.ts
var eventNames = ["message.upsert", "message.reconciled", "message.deleted", "conversation.updated", "workspace.updated", "ephemeral", "plugin.status", "proposal.created", "proposal.updated", "drawer.changed"];
var ApiError = class extends Error {
  detail;
  constructor(detail) {
    super(String(detail.message || detail.error));
    this.detail = detail;
  }
};
var ChatAPI = class {
  request;
  constructor(request = fetch) {
    this.request = request;
  }
  async call(path, method = "GET", body) {
    const multipart = typeof FormData !== "undefined" && body instanceof FormData;
    const response = await this.request(path.startsWith("/api/") ? path : "/api/ext/chat" + path, { method, credentials: "same-origin", cache: "no-store", ...body === void 0 ? {} : { headers: multipart ? {} : { "Content-Type": "application/json" }, body: multipart ? body : JSON.stringify(body) } });
    if (response.status === 204) return void 0;
    const result = await response.json();
    if (!response.ok) throw new ApiError(result);
    return result;
  }
  plugin(id) {
    return "/plugins/" + encodeURIComponent(id);
  }
  room(id, conv) {
    return this.plugin(id) + "/conversations/" + encodeURIComponent(conv);
  }
  send(plugin, payload, files) {
    let body = payload;
    if (files.length) {
      body = new FormData();
      body.append("payload", JSON.stringify(payload));
      for (const file of files) body.append("files", file, file.name);
    }
    return this.call(this.room(plugin, payload.conversation_ext_id) + "/messages", "POST", body);
  }
};
function query(values) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(values)) if (v !== void 0 && v !== "") q.set(k, String(v));
  return "?" + q;
}
function blobURL(plugin, ref, purpose = "full", download = false) {
  return "/api/ext/chat/plugins/" + encodeURIComponent(plugin) + "/blobs/resolve" + query({ ext_ref: ref, purpose, download: download ? 1 : void 0 });
}
var tr = (key, ...args) => window.wsT(key, ...args);
function el(tag, className = "", text) {
  const n = document.createElement(tag);
  n.className = className;
  if (text !== void 0) n.textContent = text;
  return n;
}
function button(label, action, className = "ec-button") {
  const n = el("button", className, label);
  n.type = "button";
  n.onclick = action;
  return n;
}
var iconPaths = {
  "messages-square": "M3 3h14v11H8l-5 4z M8 18h9l4 3V8h-2",
  reply: "M9 10V5l-7 7 7 7v-5c6 0 9 1 13 5-1-7-5-9-13-9z",
  edit: "M15 4l5 5 M4 15L16 3l5 5L9 20l-6 1z",
  trash: "M3 6h18 M9 6V3h6v3 M5 6l1 15h12l1-15 M10 10v7 M14 10v7",
  mail: "M3 5h18v14H3z M3 5l9 7 9-7",
  users: "M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2 M16 3a4 4 0 0 1 0 8 M22 21v-2a4 4 0 0 0-3-4 M9 3a4 4 0 1 0 0 8 4 4 0 0 0 0-8",
  network: "M9 3h6v6H9z M2 16h6v6H2z M16 16h6v6h-6z M12 9v4 M5 16v-3h14v3",
  search: "M10 3a7 7 0 1 0 0 14 7 7 0 0 0 0-14 M15 15l6 6",
  plus: "M12 5v14 M5 12h14",
  "chevron-up": "M6 15l6-6 6 6",
  "chevron-down": "M6 9l6 6 6-6",
  paperclip: "M21 11l-9 9a6 6 0 0 1-8-8L14 2a4 4 0 0 1 6 6L10 18a2 2 0 0 1-3-3l9-9",
  "list-checks": "M9 6h12 M9 12h12 M9 18h12 M2 6l2 2 3-4 M2 12l2 2 3-4 M2 18l2 2 3-4",
  settings: "M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8 M12 2v3 M12 19v3 M2 12h3 M19 12h3 M5 5l2 2 M17 17l2 2 M5 19l2-2 M17 7l2-2"
};
function icon(name) {
  const n = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  n.setAttribute("class", "ec-icon");
  n.setAttribute("aria-hidden", "true");
  n.setAttribute("viewBox", "0 0 24 24");
  const path = document.createElementNS(n.namespaceURI, "path");
  path.setAttribute("d", iconPaths[name] || iconPaths["messages-square"]);
  n.append(path);
  return n;
}
function report(error, host) {
  host.textContent = error instanceof Error ? error.message : String(error);
}
function field(label, input) {
  const n = el("label", "ec-field");
  n.append(el("span", "", label), input);
  return n;
}
function holdButton(label, action) {
  const n = button(label, () => {
  }, "ec-button danger");
  n.title = tr("js.hold.hint");
  const hold = window.WsHoldConfirm;
  if (hold) hold.attach(n, { onConfirm: action });
  else n.disabled = true;
  return n;
}

// agents-plugin-tool/frontend/src/ext-chat/wsext-render.ts
function safeURL(value) {
  const clean = value.replace(/[\u0000-\u0020\u007f]/g, "");
  try {
    const url = new URL(clean);
    return ["http:", "https:", "mailto:"].includes(url.protocol) ? url.href : null;
  } catch {
    return null;
  }
}
function unescapeText(value) {
  return value.replace(/&(?:amp|lt|gt|quot|apos|#39|#\d+|#x[\da-f]+);/gi, (token) => {
    const named = { "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": '"', "&apos;": "'", "&#39;": "'" };
    if (named[token]) return named[token];
    const n = token.toLowerCase().startsWith("&#x") ? parseInt(token.slice(3, -1), 16) : parseInt(token.slice(2, -1), 10);
    return n > 0 && n <= 1114111 ? String.fromCodePoint(n) : token;
  });
}
function inline(host, text) {
  const pattern = /\[([^\]\n]{1,2048})\]\(([^\s)]{1,2048})\)|\*\*([^*\n]+)\*\*|\*([^*\n]+)\*|`([^`\n]+)`/g;
  let from = 0;
  for (const match of text.matchAll(pattern)) {
    host.append(document.createTextNode(text.slice(from, match.index)));
    if (match[1]) {
      const url = safeURL(match[2] || "");
      if (url) {
        const a = el("a", "", match[1]);
        a.href = url;
        a.target = "_blank";
        a.rel = "noopener noreferrer";
        host.append(a);
      } else host.append(document.createTextNode(match[0]));
    } else host.append(el(match[3] ? "strong" : match[4] ? "em" : "code", "", match[3] || match[4] || match[5]));
    from = match.index + match[0].length;
  }
  host.append(document.createTextNode(text.slice(from)));
}
function markdown(text) {
  const host = el("span", "ec-markdown");
  let code = null;
  for (const line of text.split("\n")) {
    if (line.startsWith("```")) {
      if (code) code = null;
      else {
        code = el("pre");
        host.append(code);
      }
      continue;
    }
    if (code) {
      code.append(document.createTextNode(line + "\n"));
      continue;
    }
    const heading = /^(#{1,6})\s+(.*)$/.exec(line), list = /^\s*(?:[-*]|\d+\.)\s+(.*)$/.exec(line);
    const block = el(heading ? "strong" : line.startsWith("> ") ? "blockquote" : "span", "ec-md-line");
    if (list) block.append(document.createTextNode("\u2022 "));
    inline(block, heading?.[2] ?? list?.[1] ?? (line.startsWith("> ") ? line.slice(2) : line));
    host.append(block);
  }
  return host;
}
function parseAST(raw) {
  if (!raw || raw.length > 65536) return null;
  try {
    const ast = JSON.parse(raw);
    if (!ast || typeof ast !== "object") return null;
    const a = ast;
    if (a.version !== 1 || !Array.isArray(a.nodes) || a.nodes.length > 129) return null;
    return a.nodes.filter((n) => !!n && typeof n === "object" && typeof n.kind === "string");
  } catch {
    return null;
  }
}
function renderNode(node, ctx) {
  const s = (value) => typeof value === "string" ? unescapeText(value) : "";
  const opaque = (value) => typeof value === "string" ? value : "";
  switch (node.kind) {
    case "text":
      return markdown(s(node.text));
    case "image": {
      const img = el("img", "ec-image");
      img.loading = "lazy";
      img.alt = s(node.alt);
      img.referrerPolicy = "no-referrer";
      img.src = blobURL(ctx.plugin, opaque(node.ref));
      if (node.width) img.width = Math.min(4096, Math.max(1, node.width));
      if (node.height) img.height = Math.min(4096, Math.max(1, node.height));
      return img;
    }
    case "mention":
      return button("@" + (node.label ? s(node.label) : opaque(node.user)), () => ctx.mention(opaque(node.user)), "ec-mention");
    case "channel":
      return button("#" + (node.label ? s(node.label) : opaque(node.id)), () => ctx.channel(opaque(node.id)), "ec-mention");
    case "file": {
      const a = el("a", "ec-attachment", s(node.name) + (node.size ? " \xB7 " + Intl.NumberFormat().format(node.size) + " B" : ""));
      a.href = blobURL(ctx.plugin, opaque(node.ref), "full", true);
      a.download = s(node.name);
      return a;
    }
    case "quote":
      return button([s(node.author), ctx.snippet?.(opaque(node.msg)) || tr("js.extchat.quote")].filter(Boolean).join(" \xB7 "), () => ctx.quote(opaque(node.msg)), "ec-quote");
    case "card": {
      const card = el("span", "ec-card");
      card.append(el("strong", "", s(node.title)), el("small", "", s(node.subtitle)), el("span", "", s(node.body)));
      const url = safeURL(opaque(node.url));
      if (url) {
        const a = el("a", "", s(node.title));
        a.href = url;
        a.target = "_blank";
        a.rel = "noopener noreferrer";
        card.append(a);
      }
      return card;
    }
    default:
      return el("span", "", s(node.text));
  }
}
function renderBody(text, ast, ctx) {
  const host = el("div", "ec-message-body"), nodes = parseAST(ast);
  if (nodes) for (const node of nodes) host.append(renderNode(node, ctx));
  else host.append(markdown(text));
  return host;
}

// agents-plugin-tool/frontend/src/ext-chat/capabilities.ts
function tabs(caps) {
  return [caps.has("chat") ? "chat" : null, caps.has("user_directory") ? "contacts" : null, caps.has("org_tree") || caps.has("user_directory") ? "org" : null, caps.has("mail") ? "mail" : null, "search"].filter((v) => v !== null);
}
function available(plugins, domain) {
  return { known: plugins.filter((p) => p.capabilities_known && p.domains.includes(domain)), unknown: plugins.filter((p) => !p.capabilities_known) };
}
function composeTarget(rooms, selected) {
  return rooms.filter((c) => c.kind === "mail_folder" && c.folder_role === "sent" && !c.is_archived && !c.tombstone).map((c) => c.conversation_ext_id).sort(byteCompare)[0] || selected;
}
function byteCompare(a, b) {
  const x = new TextEncoder().encode(a), y = new TextEncoder().encode(b);
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    const d = x[i] - y[i];
    if (d) return d;
  }
  return x.length - y.length;
}
function preflight(text, files, limits) {
  if (!text.trim() && !files.length) return "empty";
  if (limits.max_text_bytes && new TextEncoder().encode(text).length > limits.max_text_bytes) return "text_limit";
  if (files.length > Math.min(32, limits.max_attachments_per_msg || 32)) return "count_limit";
  if (files.some((f) => f.size > Math.min(25 * 1024 * 1024, limits.max_attachment_bytes || 25 * 1024 * 1024)) || files.reduce((n, f) => n + f.size, 0) > 128 * 1024 * 1024) return "file_limit";
  return null;
}
function roomVisible(room, caps, mail) {
  if (room.is_archived || room.tombstone) return false;
  if (mail) return room.kind === "mail_folder";
  return room.kind !== "mail_folder" && (room.kind.startsWith("channel_") ? caps.has("channels") : room.kind === "dm" ? caps.has("dm") : room.kind === "mpim" ? caps.has("mpim") : true);
}
var drawerAccents = { blue: "#7aa2ff", green: "#6cc39a", amber: "#e0a36c", purple: "#b89cff", teal: "#67d3dc" };
function drawerAccent(value) {
  return Object.hasOwn(drawerAccents, value) ? drawerAccents[value] : "var(--wb-primary)";
}

// agents-plugin-tool/frontend/src/ext-chat/state.ts
function messageKey(m) {
  return m.client_msg_id || m.ext_msg_id;
}
function mergeMessages(previous, incoming) {
  const rows = new Map(previous.map((m) => [messageKey(m), m]));
  for (const m of incoming) {
    const key = messageKey(m);
    const old = rows.get(key);
    if (old?.delivery_state === "committed" && m.delivery_state !== "committed") continue;
    if (m.tombstone) rows.delete(key);
    else rows.set(key, m);
  }
  return [...rows.values()].sort((a, b) => byteCompare(a.sort_key, b.sort_key) || byteCompare(a.ext_msg_id, b.ext_msg_id));
}
var ReadCursor = class {
  ts;
  id;
  constructor(ts = 0, id = "") {
    this.ts = ts;
    this.id = id;
  }
  advance(m) {
    if (m.delivery_state !== "committed" || m.ts_ms < this.ts || m.ts_ms === this.ts && byteCompare(m.ext_msg_id, this.id) <= 0) return false;
    this.ts = m.ts_ms;
    this.id = m.ext_msg_id;
    return true;
  }
};
var KeyedList = class {
  host;
  nodes = /* @__PURE__ */ new Map();
  constructor(host) {
    this.host = host;
  }
  update(rows, key, render, signature = JSON.stringify) {
    const keep = /* @__PURE__ */ new Set();
    let cursor = this.host.firstElementChild;
    for (const row of rows) {
      const id = key(row), sig = signature(row);
      keep.add(id);
      let item = this.nodes.get(id);
      if (!item || item.signature !== sig) {
        const node = render(row);
        if (item) {
          if (cursor === item.node) cursor = node;
          item.node.replaceWith(node);
        }
        item = { node, signature: sig };
        this.nodes.set(id, item);
      }
      if (item.node !== cursor) this.host.insertBefore(item.node, cursor);
      cursor = item.node.nextElementSibling;
    }
    for (const [id, item] of this.nodes) if (!keep.has(id)) {
      item.node.remove();
      this.nodes.delete(id);
    }
  }
};
var Generation = class {
  value = 0;
  next() {
    return ++this.value;
  }
  current(n) {
    return n === this.value;
  }
};
function eventWork(kind, event, active) {
  const work = { list: kind !== "ephemeral", runtime: false, rooms: false, messages: false, proposals: false };
  if (!active || event.plugin_id && event.plugin_id !== active.plugin) return work;
  const p = event.payload, ws = p.workspace_ext_id ?? p.workspace_id, room = p.conversation_ext_id ?? p.conv_id;
  if (p.refetch) {
    work.runtime = work.rooms = work.messages = work.proposals = true;
    return work;
  }
  work.runtime = ["drawer.changed", "plugin.status", "workspace.updated"].includes(kind);
  const workspaceMatches = !ws || ws === active.workspace, roomMatches = !room || room === active.room;
  work.rooms = workspaceMatches && (kind === "conversation.updated" || kind === "workspace.updated" || kind.startsWith("message."));
  work.messages = workspaceMatches && roomMatches && kind.startsWith("message.");
  work.proposals = workspaceMatches && roomMatches && kind.startsWith("proposal.");
  return work;
}

// agents-plugin-tool/frontend/src/ext-chat/rail.ts
var tabLabels = { chat: "js.extchat.chat", contacts: "js.extchat.contacts", org: "js.extchat.org", mail: "js.extchat.mail", search: "js.extchat.search" };
var icons = { chat: "messages-square", contacts: "users", org: "network", mail: "mail", search: "search" };
function rail(caps, current, pick) {
  const n = el("nav", "ec-rail");
  n.setAttribute("aria-label", tr("js.extchat.navigation"));
  for (const tab of tabs(caps)) {
    const b = button("", () => pick(tab), "ec-nav" + (current === tab ? " active" : ""));
    b.dataset.tab = tab;
    b.setAttribute("aria-pressed", String(current === tab));
    b.append(icon(icons[tab]), el("span", "", tr(tabLabels[tab])));
    n.append(b);
  }
  return n;
}

// agents-plugin-tool/frontend/src/ext-chat/proposal-tray.ts
var ProposalTray = class {
  host = el("section", "ec-proposals");
  list = new KeyedList(this.host);
  api;
  constructor(api) {
    this.api = api;
    this.host.setAttribute("aria-label", tr("js.extchat.proposals"));
  }
  update(rows) {
    const pending = rows.filter((p) => ["draft_saved", "awaiting_owner_approval", "failed"].includes(p.status));
    this.host.hidden = !pending.length;
    this.list.update(pending, (p) => p.proposal_id, (p) => this.render(p));
  }
  render(p) {
    const row = el("article", "ec-proposal");
    row.dataset.proposal = p.proposal_id;
    const header = el("header", "ec-proposal-header");
    header.append(el("strong", "", tr(p.mode === "approval" ? "js.extchat.approval" : "js.extchat.draft")), el("small", "", p.proposer_label));
    row.append(header);
    const error = el("div", "ec-error", p.error_text), payload = structuredClone(p.payload), editor = el("textarea");
    editor.value = String(payload[p.kind === "reaction" ? "emoji" : "text_md"] || "");
    editor.setAttribute("aria-label", tr("js.extchat.edit"));
    row.append(editor);
    if (p.kind === "message" && payload.mail_meta && typeof payload.mail_meta === "object") {
      const meta = payload.mail_meta;
      for (const [key, label] of [["subject", "js.extchat.subject"], ["to", "js.extchat.to"], ["cc", "js.extchat.cc"], ["bcc", "js.extchat.bcc"]]) {
        const input = el("input");
        input.value = Array.isArray(meta[key]) ? meta[key].join(", ") : String(meta[key] || "");
        input.oninput = () => {
          meta[key] = key === "subject" ? input.value : input.value.split(",").map((s) => s.trim()).filter(Boolean);
        };
        row.append(field(tr(label), input));
      }
    }
    let busy = false;
    const action = (kind) => {
      if (busy) return;
      busy = true;
      approve.disabled = dismiss.disabled = true;
      void (async () => {
        if (kind === "approve") {
          payload[p.kind === "reaction" ? "emoji" : "text_md"] = editor.value;
          await this.api.call("/proposals/" + encodeURIComponent(p.proposal_id), "PATCH", { payload });
        }
        await this.api.call("/proposals/" + encodeURIComponent(p.proposal_id) + "/" + kind, "POST", {});
        this.list.nodes.get(p.proposal_id)?.node.remove();
        this.list.nodes.delete(p.proposal_id);
      })().catch((e) => report(e, error)).finally(() => {
        busy = false;
        approve.disabled = dismiss.disabled = false;
      });
    };
    const approve = button(tr("js.extchat.approve"), () => action("approve"), "ec-primary"), dismiss = button(tr("js.extchat.dismiss"), () => action("dismiss"));
    const actions = el("div", "ec-proposal-actions");
    actions.append(approve, dismiss);
    row.append(actions, error);
    return row;
  }
};

// agents-plugin-tool/frontend/src/ext-chat/chat-view.ts
var validationKeys = { empty: "js.extchat.empty", text_limit: "js.extchat.text_limit", count_limit: "js.extchat.count_limit", file_limit: "js.extchat.file_limit" };
var Composer = class {
  host = el("form", "ec-composer");
  text = el("textarea", "ec-compose-text");
  error = el("div", "ec-error");
  context = el("div", "ec-compose-context");
  filesInput = el("input");
  filesRow = el("div", "ec-files");
  sendButton;
  files = [];
  reply = "";
  broadcast = false;
  metaInputs = /* @__PURE__ */ new Map();
  constructor(caps, limits, submit, mail = false) {
    this.text.placeholder = tr("js.extchat.compose");
    this.text.rows = 2;
    this.text.setAttribute("aria-label", tr("js.extchat.compose"));
    this.context.hidden = true;
    const counter = el("small", "ec-muted"), actions = el("div", "ec-compose-actions"), tools = el("div", "ec-tools");
    if (mail) {
      this.host.classList.add("ec-mail-composer");
      for (const [key, label] of [["to", "js.extchat.to"], ["cc", "js.extchat.cc"], ["subject", "js.extchat.subject"], ["bcc", "js.extchat.bcc"], ["in_reply_to", "js.extchat.in_reply_to"]]) {
        const input = el("input");
        input.name = key;
        this.metaInputs.set(key, input);
        if (key === "in_reply_to") {
          input.type = "hidden";
          this.host.append(input);
        } else this.host.append(field(tr(label), input));
      }
    }
    if (caps.has("attachments_out")) {
      this.filesInput.type = "file";
      this.filesInput.multiple = true;
      this.filesInput.hidden = true;
      this.filesInput.onchange = () => {
        this.files.push(...Array.from(this.filesInput.files || []));
        this.filesInput.value = "";
        this.updateFiles();
        count();
      };
      const attach = button("", () => this.filesInput.click());
      attach.title = tr("js.extchat.attach");
      attach.setAttribute("aria-label", attach.title);
      attach.append(icon("paperclip"));
      tools.append(attach, this.filesInput);
    }
    this.sendButton = button(tr("js.extchat.send"), () => {
      void send();
    }, "ec-primary");
    const count = () => {
      const bytes = new TextEncoder().encode(this.text.value).length;
      counter.textContent = tr("js.extchat.counter", this.text.value.length, bytes, limits.max_text_bytes || "\u221E");
      const invalid = preflight(this.text.value, this.files, limits);
      this.sendButton.disabled = !!invalid;
      this.error.textContent = invalid && invalid !== "empty" ? tr(validationKeys[invalid]) : "";
    };
    const send = async () => {
      const invalid = preflight(this.text.value, this.files, limits);
      if (invalid) {
        this.error.textContent = tr(validationKeys[invalid]);
        return;
      }
      const split = (key) => (this.metaInputs.get(key)?.value || "").split(",").map((s) => s.trim()).filter(Boolean);
      const meta = mail ? { subject: this.metaInputs.get("subject")?.value || "", to: split("to"), cc: split("cc"), bcc: split("bcc"), in_reply_to: this.metaInputs.get("in_reply_to")?.value } : void 0;
      this.sendButton.disabled = true;
      this.text.disabled = true;
      this.filesInput.disabled = true;
      for (const input of this.metaInputs.values()) input.disabled = true;
      const text = this.text.value, files = [...this.files];
      try {
        await submit(text, files, meta);
        this.text.value = "";
        this.files = [];
        this.updateFiles();
        this.reply = "";
        this.context.hidden = true;
      } catch (e) {
        report(e, this.error);
      } finally {
        this.text.disabled = false;
        this.filesInput.disabled = false;
        for (const input of this.metaInputs.values()) input.disabled = false;
        count();
      }
    };
    if (caps.has("thread_broadcast") && !mail) {
      const input = el("input");
      input.type = "checkbox";
      input.onchange = () => {
        this.broadcast = input.checked;
      };
      tools.append(field(tr("js.extchat.broadcast"), input));
    }
    this.text.oninput = count;
    this.text.onkeydown = (e) => {
      if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
        e.preventDefault();
        void send();
      }
    };
    this.host.onsubmit = (e) => {
      e.preventDefault();
      void send();
    };
    actions.append(tools, counter, this.sendButton);
    this.host.append(this.context, this.text, this.filesRow, actions, this.error);
    this.host.hidden = !caps.has("send");
    count();
  }
  updateFiles() {
    this.filesRow.replaceChildren(...this.files.map((file, i) => button(file.name + " \xD7", () => {
      this.files.splice(i, 1);
      this.updateFiles();
      this.text.dispatchEvent(new Event("input"));
    }, "ec-attachment")));
  }
  quote(m) {
    this.reply = m.ext_msg_id;
    this.context.replaceChildren(el("span", "", unescapeText(m.plain_fallback || m.text_md)), button(tr("js.extchat.close"), () => {
      this.reply = "";
      this.context.hidden = true;
    }));
    this.context.hidden = false;
    this.text.focus();
  }
  mailReply(m) {
    this.metaInputs.get("subject").value = m.mail_meta?.subject || "";
    this.metaInputs.get("to").value = m.sender_ext_id;
    this.metaInputs.get("in_reply_to").value = m.ext_msg_id;
    this.text.focus();
  }
};
var RoomPane = class _RoomPane {
  host = el("section", "ec-pane ec-room");
  timeline = el("div", "ec-timeline");
  rowsHost = el("div");
  list = new KeyedList(this.rowsHost);
  composer;
  tray;
  options;
  generation = new Generation();
  proposalGeneration = new Generation();
  error = el("div", "ec-error");
  ephemeral = el("div", "ec-ephemeral");
  older;
  cursor;
  initialCursor;
  initialCursorID;
  attempts = /* @__PURE__ */ new Map();
  rows = [];
  hasOlder = false;
  backfillCursor = "";
  backfillExhausted = false;
  loadingOlder = false;
  settleTimer = 0;
  disposed = false;
  threadPane = null;
  title = el("strong");
  topic = el("small", "ec-muted");
  threadHost = el("aside", "ec-thread");
  preferences = el("div", "ec-room-prefs");
  constructor(options) {
    this.options = options;
    const { room, caps, limits, api } = options;
    this.cursor = new ReadCursor(room.local_last_read_ts_ms, room.local_last_read_ext_msg_id);
    this.initialCursor = this.cursor.ts;
    this.initialCursorID = this.cursor.id;
    const header = el("header", "ec-room-header");
    this.title.textContent = options.thread ? tr("js.extchat.thread") : room.display_name;
    this.topic.textContent = room.topic;
    header.append(this.title, this.topic);
    if (!options.thread) {
      this.prefControls();
      if (caps.has("member_roster")) header.append(button(tr("js.extchat.members"), () => {
        void this.members();
      }));
      header.append(this.preferences);
    }
    this.older = button(tr("js.extchat.older"), () => {
      void this.load(true);
    });
    this.timeline.tabIndex = 0;
    this.timeline.setAttribute("aria-label", tr("js.extchat.messages"));
    this.timeline.append(this.older, this.rowsHost);
    this.timeline.onscroll = () => {
      if (this.timeline.scrollTop < 8 && this.hasOlder) void this.load(true);
      this.settle();
    };
    this.composer = new Composer(caps, limits, (text, files, meta) => options.submitTo ? options.submitTo(text, files, meta) : this.submit(text, files, meta), !!options.mail);
    if (!options.thread) {
      const broadcast = this.composer.host.querySelector("input[type=checkbox]")?.closest("label");
      if (broadcast) broadcast.remove();
    }
    this.tray = new ProposalTray(api);
    this.host.append(header, this.error, this.timeline, this.ephemeral, this.tray.host, this.composer.host);
    void this.load();
    void this.proposals();
  }
  updateRoom(room) {
    const old = this.options.room;
    this.options.room = room;
    if (!this.options.thread && this.title.textContent !== room.display_name) this.title.textContent = room.display_name;
    if (this.topic.textContent !== room.topic) this.topic.textContent = room.topic;
    if (old.agent_read_opt_in !== room.agent_read_opt_in || old.allow_approval_mode !== room.allow_approval_mode || old.pinned_local !== room.pinned_local) this.prefControls();
    this.threadPane?.updateRoom(room);
  }
  prefControls() {
    const { api, plugin, workspace, room, caps } = this.options;
    this.preferences.replaceChildren();
    for (const [key, label] of [["agent_read_opt_in", "js.extchat.agent_read"], ["allow_approval_mode", "js.extchat.allow_approval"], ...caps.has("pin") ? [["pinned_local", "js.extchat.pin"]] : []]) {
      const k = key;
      const b = button(tr(label), () => {
        b.disabled = true;
        void api.call(api.room(plugin, room.conversation_ext_id) + "/prefs", "PATCH", { workspace_id: workspace, [k]: !room[k] }).then(() => {
          room[k] = !room[k];
          this.prefControls();
        }).catch((e) => report(e, this.error)).finally(() => {
          b.disabled = false;
        });
      }, "ec-pill");
      b.setAttribute("aria-pressed", String(room[k]));
      this.preferences.append(b);
    }
  }
  async proposals() {
    if (this.options.thread) return;
    const { api, plugin, workspace, room } = this.options;
    const gen = this.proposalGeneration.next();
    try {
      const result = await api.call("/proposals" + query({ plugin_id: plugin, workspace_id: workspace, conv_id: room.conversation_ext_id }));
      if (!this.disposed && this.proposalGeneration.current(gen)) this.tray.update(result.proposals || []);
    } catch (e) {
      if (!this.disposed) report(e, this.error);
    }
  }
  async load(older = false) {
    if (this.disposed || older && this.loadingOlder) return;
    const { api, plugin, workspace, room, caps, thread } = this.options;
    const gen = older ? this.generation.value : this.generation.next();
    if (older) this.loadingOlder = true;
    const first = this.rows[0], anchor = this.rows.find((m) => m.delivery_state === "committed"), beforeHeight = older ? this.timeline.scrollHeight : 0;
    try {
      const page = await api.call(api.room(plugin, room.conversation_ext_id) + "/messages" + query({ workspace_id: workspace, thread_root_id: thread, limit: older ? 50 : Math.min(200, Math.max(50, this.rows.length)), before_sort_key: older ? first?.sort_key : void 0, before_ext_msg_id: older ? first?.ext_msg_id : void 0 }));
      if (this.disposed || !this.generation.current(gen)) return;
      let messages = page.messages || [];
      if (older && !messages.length && caps.has("sync_backfill") && !this.backfillExhausted) {
        const fetched = await api.call(api.room(plugin, room.conversation_ext_id) + "/backfill", "POST", { workspace_id: workspace, cursor: this.backfillCursor, limit: 50, direction: "older" });
        this.backfillCursor = fetched.next_cursor || "";
        this.backfillExhausted = !this.backfillCursor;
        if (this.disposed || !this.generation.current(gen)) return;
        const back = await api.call(api.room(plugin, room.conversation_ext_id) + "/messages" + query({ workspace_id: workspace, thread_root_id: thread, before_sort_key: first?.sort_key, before_ext_msg_id: first?.ext_msg_id }));
        messages = back.messages || [];
        page.has_more_older = back.has_more_older || !!this.backfillCursor;
      }
      if (!older && anchor) {
        const compare = (a, b) => byteCompare(a.sort_key, b.sort_key) || byteCompare(a.ext_msg_id, b.ext_msg_id);
        while (page.has_more_older && messages[0] && compare(messages[0], anchor) > 0) {
          const before = messages[0];
          const previous = await api.call(api.room(plugin, room.conversation_ext_id) + "/messages" + query({ workspace_id: workspace, thread_root_id: thread, limit: 200, before_sort_key: before.sort_key, before_ext_msg_id: before.ext_msg_id }));
          if (this.disposed || !this.generation.current(gen)) return;
          const rows = previous.messages || [];
          if (!rows.length || compare(rows[0], before) >= 0) break;
          messages = [...rows, ...messages];
          page.has_more_older = previous.has_more_older;
        }
        const within = messages.filter((m) => compare(m, anchor) >= 0);
        page.has_more_older ||= within.length < messages.length;
        messages = within;
      }
      const retained = older ? this.rows : this.rows.filter((m) => m.delivery_state !== "committed" && this.attempts.has(m.client_msg_id));
      this.rows = mergeMessages(retained, messages);
      this.hasOlder = page.has_more_older || caps.has("sync_backfill") && !this.backfillExhausted;
      this.older.hidden = !this.hasOlder;
      const firstLoad = !this.list.nodes.size;
      this.render();
      if (older) this.timeline.scrollTop += this.timeline.scrollHeight - beforeHeight;
      else if (firstLoad) this.timeline.scrollTop = this.timeline.scrollHeight;
      this.settle();
    } catch (e) {
      if (!this.disposed) report(e, this.error);
    } finally {
      if (older) this.loadingOlder = false;
    }
  }
  render() {
    let divided = false;
    const rows = [];
    for (const row of this.rows) {
      if (!divided && (row.ts_ms > this.initialCursor || row.ts_ms === this.initialCursor && byteCompare(row.ext_msg_id, this.initialCursorID) > 0) && row.delivery_state === "committed") {
        if (this.initialCursor > 0) rows.push({ divider: true });
        divided = true;
      }
      rows.push(row);
    }
    this.list.update(rows, (m) => "divider" in m ? "new" : messageKey(m), (m) => "divider" in m ? el("div", "ec-new", tr("js.extchat.new_messages")) : this.message(m));
  }
  message(m) {
    const { caps, ctx, limits } = this.options, row = el("article", "ec-message");
    row.dataset.message = m.ext_msg_id;
    const head = el("div", "ec-message-head"), sender = m.sender_ext_id ? button(m.sender_ext_id, () => ctx.mention(m.sender_ext_id), "ec-sender") : el("span", "ec-sender", tr("js.extchat.you"));
    head.append(sender, el("time", "ec-muted", new Date(m.ts_ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })));
    row.append(head);
    if (m.deleted_at_ms) {
      row.append(el("p", "ec-muted", tr("js.extchat.deleted")));
      return row;
    }
    if (m.reply_to_ext_msg_id) row.append(button([m.reply_preview?.sender_name, m.reply_preview?.snippet || tr("js.extchat.quote")].filter(Boolean).join(" \xB7 "), () => ctx.quote(m.reply_to_ext_msg_id), "ec-quote"));
    row.append(renderBody(m.text_md, m.ext_tags_json, ctx));
    for (const a of m.attachments || []) {
      const link = el("a", "ec-attachment", a.filename);
      link.href = blobURL(ctx.plugin, a.ext_ref || "blob:" + a.blob_id, "full", true);
      link.download = a.filename;
      row.append(link);
    }
    const acts = el("div", m.delivery_state === "committed" ? "ec-message-actions" : "ec-delivery-actions"), meta = el("div", "ec-message-meta");
    const action = (b, name) => {
      const label = b.textContent || "";
      b.title = label;
      b.setAttribute("aria-label", label);
      b.replaceChildren(icon(name));
      return b;
    };
    if (m.delivery_state === "committed") {
      if (caps.has("threads") && !this.options.thread) acts.append(action(button(tr("js.extchat.thread"), () => this.openThread(m.ext_msg_id)), "messages-square"));
      if (caps.has("quoted_replies")) acts.append(action(button(tr("js.extchat.quote"), () => this.composer.quote(m)), "reply"));
      if (caps.has("edit")) acts.append(action(button(tr("js.extchat.edit"), () => this.edit(m)), "edit"));
      if (caps.has("delete")) acts.append(action(holdButton(tr("js.extchat.delete"), () => {
        void this.mutate(m, "", "DELETE").catch((e) => report(e, this.error));
      }), "trash"));
      if (caps.has("reactions")) {
        for (const r of m.reactions || []) meta.append(button(r.emoji + " " + r.count, () => {
          void this.mutate(m, "/reactions", "POST", { emoji: r.emoji, action: "toggle" }).catch((e) => report(e, this.error));
        }, r.reacted_by_self ? "ec-pill active" : "ec-pill"));
        const react = el("select");
        react.setAttribute("aria-label", tr("js.extchat.react"));
        react.append(el("option", "", tr("js.extchat.react")));
        for (const emoji of limits.supported_reactions?.length ? limits.supported_reactions : ["\u{1F44D}", "\u2764\uFE0F", "\u2705"]) {
          const op = el("option", "", emoji);
          op.value = emoji;
          react.append(op);
        }
        react.onchange = () => {
          if (react.selectedIndex > 0) void this.mutate(m, "/reactions", "POST", { emoji: react.value, action: "toggle" }).catch((e) => report(e, this.error));
        };
        acts.append(react);
      }
      if (caps.has("read_receipts") && m.read_receipt) meta.append(el("small", "ec-muted", tr("js.extchat.read_count", m.read_receipt.read_count)));
    } else {
      acts.append(el("small", "ec-error", m.delivery_error || tr("js.extchat.sending")));
      const attempt = this.attempts.get(m.client_msg_id);
      if (m.delivery_state === "failed" && attempt) {
        const retry = button(tr("js.extchat.retry"), () => {
          void this.sendAttempt(attempt);
        }, "ec-retry");
        const wait = attempt.retryAt - Date.now();
        retry.disabled = wait > 0;
        if (wait > 0) window.setTimeout(() => {
          if (retry.isConnected) retry.disabled = false;
        }, wait);
        acts.append(retry);
      }
    }
    if (meta.childElementCount) row.append(meta);
    if (acts.childElementCount) row.append(acts);
    return row;
  }
  async mutate(m, suffix, method, body) {
    const { api, plugin, workspace, room } = this.options;
    try {
      await api.call(api.room(plugin, room.conversation_ext_id) + "/messages/" + encodeURIComponent(m.ext_msg_id) + suffix + (method === "DELETE" ? query({ workspace_id: workspace }) : ""), method, method === "DELETE" ? void 0 : { workspace_id: workspace, ...body });
      await this.load();
    } catch (e) {
      report(e, this.error);
      throw e;
    }
  }
  edit(m) {
    const dlg = el("dialog", "ec-dialog"), input = el("textarea");
    input.value = unescapeText(m.text_md);
    input.setAttribute("aria-label", tr("js.extchat.edit"));
    dlg.append(input, button(tr("js.extchat.save"), () => {
      void this.mutate(m, "", "PATCH", { text_md: input.value }).then(() => dlg.close()).catch((e) => report(e, this.error));
    }), button(tr("js.extchat.close"), () => dlg.close()));
    dlg.onclose = () => dlg.remove();
    document.body.append(dlg);
    dlg.showModal();
  }
  async members() {
    const { api, plugin, workspace, room, ctx } = this.options, dlg = el("dialog", "ec-dialog"), body = el("div"), error = el("div", "ec-error");
    let cursor = "";
    const more = button(tr("js.extchat.more"), () => {
      void load();
    });
    const load = async () => {
      try {
        const r = await api.call(api.room(plugin, room.conversation_ext_id) + "/members" + query({ workspace_id: workspace, cursor }));
        for (const m of r.members || []) body.append(button(m.ext_user_id, () => ctx.mention(m.ext_user_id)));
        cursor = r.next_cursor || "";
        more.hidden = !cursor;
      } catch (e) {
        report(e, error);
      }
    };
    dlg.append(body, error, more, button(tr("js.extchat.close"), () => dlg.close()));
    dlg.onclose = () => dlg.remove();
    document.body.append(dlg);
    dlg.showModal();
    await load();
  }
  openThread(id) {
    this.threadPane?.dispose();
    this.threadPane = new _RoomPane({ ...this.options, thread: id });
    const close = button(tr("js.extchat.close"), () => {
      this.threadPane?.dispose();
      this.threadPane = null;
      this.threadHost.remove();
    });
    this.threadHost.replaceChildren(close, this.threadPane.host);
    this.host.parentElement?.append(this.threadHost);
  }
  async submit(text, files, meta) {
    const { workspace, room, thread } = this.options;
    const payload = { workspace_id: workspace, conversation_ext_id: room.conversation_ext_id, client_msg_id: "cmsg_" + crypto.randomUUID(), text_md: text };
    if (thread) {
      payload.thread_root_id = thread;
      if (this.options.caps.has("thread_broadcast")) payload.thread_broadcast = this.composer.broadcast;
    }
    if (this.composer.reply) payload.reply_to_ext_msg_id = this.composer.reply;
    if (meta) payload.mail_meta = meta;
    const attempt = { payload, files: [...files], retryAt: 0, error: "" };
    this.attempts.set(payload.client_msg_id, attempt);
    await this.sendAttempt(attempt);
  }
  async sendAttempt(attempt) {
    if (attempt.retryAt > Date.now()) return;
    const { api, plugin, workspace } = this.options, p = attempt.payload;
    const now = Date.now(), pending = { plugin_id: plugin, workspace_ext_id: workspace, conversation_ext_id: p.conversation_ext_id, client_msg_id: p.client_msg_id, ext_msg_id: "pending:" + p.client_msg_id, delivery_state: "sending", delivery_error: "", ts_ms: now, sort_key: String(now).padStart(20, "0") + ":00000000000000000000", sender_ext_id: "", text_md: p.text_md, plain_fallback: p.text_md, ext_tags_json: "", thread_root_id: p.thread_root_id || "", thread_broadcast: !!p.thread_broadcast, reply_to_ext_msg_id: p.reply_to_ext_msg_id || "", mail_meta: p.mail_meta, deleted_at_ms: 0 };
    this.rows = mergeMessages(this.rows, [pending]);
    this.render();
    let delivered;
    try {
      const result = await api.send(plugin, p, attempt.files);
      delivered = result.message;
      this.rows = mergeMessages(this.rows, [delivered]);
      this.attempts.delete(p.client_msg_id);
    } catch (e) {
      if (e instanceof ApiError) {
        attempt.retryAt = Date.now() + Math.max(0, Number(e.detail.retry_after_ms) || 0);
        if (typeof e.detail.conversation_ext_id === "string") p.conversation_ext_id = e.detail.conversation_ext_id;
      }
      attempt.error = e instanceof Error ? e.message : String(e);
      pending.conversation_ext_id = p.conversation_ext_id;
      pending.delivery_state = "failed";
      pending.delivery_error = attempt.error;
      this.rows = mergeMessages(this.rows, [pending]);
    }
    this.render();
    try {
      await this.options.relocate?.(this, delivered || pending, delivered ? void 0 : attempt);
    } catch (e) {
      report(e, this.error);
    }
    if (delivered) this.options.sent?.(delivered);
    this.settle();
  }
  settle() {
    window.clearTimeout(this.settleTimer);
    this.settleTimer = window.setTimeout(() => {
      void this.markVisible();
    }, 120);
  }
  async markVisible() {
    if (this.disposed || this.options.thread || document.hidden || !this.host.isConnected || !this.host.closest("[open]")) return;
    const viewport = this.timeline.getBoundingClientRect();
    let latest;
    for (const m of this.rows) {
      const node = this.list.nodes.get(messageKey(m))?.node;
      if (!node) continue;
      const box = node.getBoundingClientRect();
      if (box.bottom > viewport.top && box.bottom <= viewport.bottom + 1 && m.delivery_state === "committed") latest = m;
    }
    if (!latest) return;
    const candidate = new ReadCursor(this.cursor.ts, this.cursor.id);
    if (!candidate.advance(latest)) return;
    const { api, plugin, workspace, room } = this.options;
    try {
      await api.call(api.room(plugin, room.conversation_ext_id) + "/mark-read", "POST", { workspace_id: workspace, up_to_ext_msg_id: latest.ext_msg_id, up_to_ts_ms: latest.ts_ms });
      this.cursor.advance(latest);
    } catch (e) {
      report(e, this.error);
    }
  }
  dispose() {
    this.disposed = true;
    this.generation.next();
    this.proposalGeneration.next();
    window.clearTimeout(this.settleTimer);
    this.threadPane?.dispose();
    this.threadHost.remove();
  }
};
var ChatView = class {
  host = el("div", "ec-content");
  sidebar = el("aside", "ec-pane ec-sidebar");
  content = el("div", "ec-room-slot");
  list = new KeyedList(this.sidebar);
  panes = /* @__PURE__ */ new Map();
  options;
  pane = null;
  selected = "";
  rooms = [];
  constructor(options) {
    this.options = options;
    this.host.append(this.sidebar, this.content);
  }
  update(rooms) {
    this.rooms = rooms.filter((c) => roomVisible(c, this.options.caps, false));
    for (const [id, pane] of this.panes) {
      const room = this.rooms.find((c) => c.conversation_ext_id === id);
      if (room) pane.updateRoom(room);
      else {
        pane.dispose();
        this.panes.delete(id);
      }
    }
    this.list.update(this.rooms, (c) => c.conversation_ext_id, (c) => {
      const b = button((c.kind.startsWith("channel_") ? "# " : "") + c.display_name + (c.unread_count ? " \xB7 " + c.unread_count : ""), () => this.pick(c.conversation_ext_id), "ec-room-link" + (this.selected === c.conversation_ext_id ? " active" : ""));
      return b;
    }, (c) => JSON.stringify([c, this.selected === c.conversation_ext_id]));
    if (!this.rooms.length) {
      this.selected = "";
      this.pane = null;
      this.content.replaceChildren(el("p", "ec-empty", tr("js.extchat.no_rooms")));
    } else if (!this.rooms.some((c) => c.conversation_ext_id === this.selected)) this.pick(this.rooms[0].conversation_ext_id);
  }
  pick(id) {
    if (id === this.selected && (this.pane || !id)) return;
    this.pane?.threadHost.remove();
    this.selected = id;
    const room = this.rooms.find((c) => c.conversation_ext_id === id);
    this.content.replaceChildren();
    if (room) {
      const cached = this.panes.get(id);
      this.pane = cached || new RoomPane({ ...this.options, room });
      this.panes.set(id, this.pane);
      this.content.append(this.pane.host);
      if (cached) {
        void cached.load();
        void cached.proposals();
      }
      if (this.pane.threadPane) this.content.append(this.pane.threadHost);
      void this.options.api.call(this.options.api.plugin(this.options.plugin) + "/sync-now", "POST", { workspace_id: this.options.workspace, conversation_ext_id: id }).catch((e) => report(e, this.pane.error));
    } else {
      this.pane = null;
      this.content.append(el("p", "ec-empty", tr("js.extchat.no_rooms")));
    }
    this.update(this.rooms);
    this.options.selected?.();
  }
  refresh() {
    void this.pane?.load();
    void this.pane?.proposals();
    void this.pane?.threadPane?.load();
  }
  dispose() {
    for (const pane of this.panes.values()) pane.dispose();
  }
};

// agents-plugin-tool/frontend/src/ext-chat/contacts-org-view.ts
function hierarchy(rows, id, parent) {
  const result = [], seen = /* @__PURE__ */ new Set(), ids = new Set(rows.map(id));
  const visit = (row, depth) => {
    if (seen.has(id(row))) return;
    seen.add(id(row));
    result.push({ row, depth });
    for (const child of rows) if (parent(child) === id(row)) visit(child, Math.min(12, depth + 1));
  };
  for (const row of rows) if (!parent(row) || !ids.has(parent(row))) visit(row, 0);
  for (const row of rows) visit(row, 0);
  return result;
}
function profile(api, plugin, workspace, id, caps, openDM) {
  if (!id) return;
  const dialog = el("dialog", "ec-dialog"), body = el("div"), error = el("div", "ec-error");
  dialog.append(body, error, button(tr("js.extchat.close"), () => dialog.close()));
  dialog.onclose = () => dialog.remove();
  document.body.append(dialog);
  dialog.showModal();
  void api.call(api.plugin(plugin) + "/users" + query({ workspace_id: workspace, ids: id })).then((result) => {
    if (!dialog.open) return;
    const user = result.users?.[0];
    if (!user) {
      body.textContent = tr("js.extchat.no_results");
      return;
    }
    if (user.avatar_ext_ref || user.avatar_blob_id) {
      const img = el("img", "ec-avatar");
      img.alt = "";
      img.src = blobURL(plugin, user.avatar_ext_ref || "blob:" + user.avatar_blob_id, "avatar");
      body.append(img);
    }
    body.append(el("h3", "", user.display_name), el("p", "", [user.title, user.department, user.email, user.handle].filter(Boolean).join(" \xB7 ")));
    if (caps.has("open_dm")) body.append(button(tr("js.extchat.open_dm"), () => {
      dialog.close();
      openDM([id]);
    }));
  }).catch((e) => report(e, error));
}
var ContactsOrgView = class {
  host = el("section", "ec-pane ec-directory");
  api;
  generation = 0;
  constructor(api, plugin, workspace, caps, org, openDM) {
    this.api = api;
    const form = el("form", "ec-search-form"), input = el("input"), remote = el("input"), list = el("div", "ec-scroll"), error = el("div", "ec-error"), more = button(tr("js.extchat.more"), () => {
      void load(true);
    });
    input.type = "search";
    input.placeholder = tr("js.extchat.contacts");
    remote.type = "checkbox";
    let cursor = "", users = [];
    const keyed = new KeyedList(list);
    const renderUser = (u) => {
      const row = el("div", "ec-person"), choose = button(u.display_name, () => profile(api, plugin, workspace, u.ext_user_id, caps, openDM));
      row.append(choose, el("span", "ec-muted", [u.department, u.title, u.email].filter(Boolean).join(" \xB7 ")));
      if (caps.has("open_dm")) row.append(button(tr("js.extchat.open_dm"), () => openDM([u.ext_user_id])));
      return row;
    };
    const load = async (append = false) => {
      const gen = ++this.generation;
      try {
        if (org) {
          const res = await api.call(api.plugin(plugin) + "/org-tree" + query({ workspace_id: workspace, refresh: remote.checked }));
          if (gen !== this.generation) return;
          list.replaceChildren();
          for (const { row, depth } of hierarchy(res.nodes || [], (n) => n.org_node_ext_id, (n) => n.parent_org_node_ext_id)) {
            const group = el("section", "ec-org-group");
            group.style.marginInlineStart = depth * 14 + "px";
            group.append(el("h4", "", row.display_name + " \xB7 " + row.member_count));
            for (const user of res.users || []) if (user.org_node_ext_id === row.org_node_ext_id || res.fallback_mode === "department_group" && user.department === row.display_name) group.append(renderUser(user));
            list.append(group);
          }
          if (!(res.nodes || []).length) list.append(el("p", "ec-empty", tr("js.extchat.no_results")));
        } else {
          const res = await api.call(api.plugin(plugin) + "/users" + query({ workspace_id: workspace, q: input.value, remote: remote.checked, cursor: append ? cursor : void 0 }));
          if (gen !== this.generation) return;
          users = append ? [...users, ...res.users || []] : res.users || [];
          cursor = res.next_cursor || "";
          keyed.update(users, (u) => u.ext_user_id, renderUser);
          more.hidden = !cursor;
          error.textContent = users.length ? "" : tr("js.extchat.no_results");
        }
      } catch (e) {
        if (gen === this.generation) report(e, error);
      }
    };
    form.append(field(tr(org ? "js.extchat.org" : "js.extchat.contacts"), input), field(tr("js.extchat.remote"), remote), button(tr("js.extchat.refresh"), () => {
      void load();
    }));
    if (org) input.hidden = true;
    form.onsubmit = (e) => {
      e.preventDefault();
      void load();
    };
    more.hidden = true;
    this.host.append(form, error, list, more);
    void load();
  }
};

// agents-plugin-tool/frontend/src/ext-chat/mail-view.ts
var MailRoom = class extends RoomPane {
  mailList = el("div", "ec-mail-list");
  reader = el("div", "ec-mail-reader");
  mailBody = el("div", "ec-mail-body");
  mailRows = new KeyedList(this.mailList);
  selectedMessage = "";
  render() {
    if (!this.timeline.contains(this.mailList)) {
      this.rowsHost.hidden = true;
      this.timeline.classList.add("ec-mail-split");
      this.mailList.append(this.older);
      this.reader.append(this.mailBody, this.composer.host);
      this.timeline.append(this.mailList, this.reader);
    }
    if (!this.rows.some((m) => m.ext_msg_id === this.selectedMessage)) this.selectedMessage = this.rows.at(-1)?.ext_msg_id || "";
    this.mailRows.update([...this.rows].reverse(), messageKey, (m) => {
      const b = button("", () => {
        this.selectedMessage = m.ext_msg_id;
        this.render();
        this.settle();
      }, "ec-mail-row" + (m.ext_msg_id === this.selectedMessage ? " active" : ""));
      b.append(el("strong", "", (m.mail_meta?.is_starred ? "\u2605 " : "") + (m.mail_meta?.subject || tr("js.extchat.no_subject"))), el("small", "", m.sender_ext_id + " \u2192 " + (m.mail_meta?.to || []).join(", ")), el("span", "ec-muted", unescapeText(m.plain_fallback || m.text_md)));
      return b;
    }, (m) => JSON.stringify([m, m.ext_msg_id === this.selectedMessage]));
    const message = this.rows.find((m) => m.ext_msg_id === this.selectedMessage);
    const signature = message ? JSON.stringify(message) : "";
    if (this.reader.dataset.signature !== signature) {
      this.reader.dataset.signature = signature;
      this.mailBody.replaceChildren();
      if (message) {
        const meta = message.mail_meta;
        const card = el("div", "ec-mail-meta");
        card.append(el("h3", "", meta?.subject || tr("js.extchat.no_subject")));
        for (const [label, value] of [[tr("js.extchat.from"), message.sender_ext_id], [tr("js.extchat.to"), meta?.to?.join(", ")], [tr("js.extchat.cc"), meta?.cc?.join(", ")], [tr("js.extchat.bcc"), meta?.bcc?.join(", ")]]) {
          if (value) card.append(el("p", "", label + ": " + value));
        }
        this.mailBody.append(card, this.message(message));
        if (this.options.caps.has("send")) this.mailBody.append(button(tr("js.extchat.reply"), () => this.composer.mailReply(message)));
      } else this.mailBody.append(el("p", "ec-empty", tr("js.extchat.no_results")));
    }
  }
  async markVisible() {
    if (this.disposed || document.hidden || !this.host.isConnected || !this.host.closest("[open]")) return;
    const message = this.rows.find((m) => m.ext_msg_id === this.selectedMessage);
    if (!message || !new ReadCursor(this.cursor.ts, this.cursor.id).advance(message)) return;
    const { api, plugin, workspace, room } = this.options;
    try {
      await api.call(api.room(plugin, room.conversation_ext_id) + "/mark-read", "POST", { workspace_id: workspace, up_to_ext_msg_id: message.ext_msg_id, up_to_ts_ms: message.ts_ms });
      this.cursor.advance(message);
    } catch (e) {
      this.error.textContent = e instanceof Error ? e.message : String(e);
    }
  }
};
var MailView = class {
  host = el("div", "ec-content");
  sidebar = el("aside", "ec-pane ec-sidebar ec-folders");
  slot = el("div", "ec-room-slot");
  list = new KeyedList(this.sidebar);
  options;
  panes = /* @__PURE__ */ new Map();
  rooms = [];
  selected = "";
  pane = null;
  constructor(options) {
    this.options = options;
    this.host.append(this.sidebar, this.slot);
  }
  update(rooms) {
    this.rooms = rooms.filter((c) => roomVisible(c, this.options.caps, true));
    for (const [id, pane] of this.panes) {
      const room = this.rooms.find((c) => c.conversation_ext_id === id);
      if (room) pane.updateRoom(room);
      else {
        pane.dispose();
        this.panes.delete(id);
      }
    }
    this.list.update(hierarchy(this.rooms, (c) => c.conversation_ext_id, (c) => c.parent_ext_id), (c) => c.row.conversation_ext_id, (c) => {
      const b = button(c.row.display_name + (c.row.unread_count ? " \xB7 " + c.row.unread_count : ""), () => this.pick(c.row.conversation_ext_id), "ec-room-link" + (c.row.conversation_ext_id === this.selected ? " active" : ""));
      b.style.paddingInlineStart = 12 + c.depth * 12 + "px";
      return b;
    }, (c) => JSON.stringify([c, c.row.conversation_ext_id === this.selected]));
    if (this.rooms.length && !this.rooms.some((c) => c.conversation_ext_id === this.selected)) this.pick(this.rooms[0].conversation_ext_id);
    else if (!this.rooms.length) {
      this.selected = "";
      this.pane = null;
      this.slot.replaceChildren(el("p", "ec-empty", tr("js.extchat.no_rooms")));
    }
  }
  getPane(id) {
    let pane = this.panes.get(id);
    const room = this.rooms.find((c) => c.conversation_ext_id === id);
    if (!room) return null;
    if (!pane) {
      pane = new MailRoom({ ...this.options, room, mail: true, submitTo: (text, files, meta) => this.send(text, files, meta), relocate: (source, m, attempt) => this.relocate(source, m, attempt), sent: (m) => {
        this.options.sent?.(m);
      } });
      this.panes.set(id, pane);
    }
    return pane;
  }
  async relocate(source, message, attempt) {
    const id = message.conversation_ext_id;
    if (id !== source.options.room.conversation_ext_id) {
      if (!this.rooms.some((c) => c.conversation_ext_id === id)) {
        const r = await this.options.api.call(this.options.api.plugin(this.options.plugin) + "/conversations?" + new URLSearchParams({ workspace_id: this.options.workspace }));
        this.update(r.conversations || []);
      }
      const target = this.getPane(id);
      if (!target) return;
      target.rows = mergeMessages(target.rows, [message]);
      if (attempt) target.attempts.set(message.client_msg_id, attempt);
      source.rows = source.rows.filter((m) => messageKey(m) !== messageKey(message));
      source.attempts.delete(message.client_msg_id);
      source.render();
      target.render();
    }
    this.pick(id);
  }
  pick(id) {
    const cached = this.panes.has(id), pane = this.getPane(id);
    if (!pane) return;
    this.selected = id;
    this.pane = pane;
    this.slot.replaceChildren(pane.host);
    this.update(this.rooms);
    if (cached) {
      void pane.load();
      void pane.proposals();
    }
    void this.options.api.call(this.options.api.plugin(this.options.plugin) + "/sync-now", "POST", { workspace_id: this.options.workspace, conversation_ext_id: id }).catch((e) => {
      pane.error.textContent = e instanceof Error ? e.message : String(e);
    });
    pane.settle();
    this.options.selected?.();
  }
  async send(text, files, meta) {
    const target = composeTarget(this.rooms, this.selected), pane = this.getPane(target);
    if (!pane) return;
    this.pick(target);
    await pane.submit(text, files, meta);
  }
  refresh() {
    void this.pane?.load();
    void this.pane?.proposals();
  }
  dispose() {
    for (const p of this.panes.values()) p.dispose();
  }
};

// agents-plugin-tool/frontend/src/ext-chat/search-view.ts
var SearchView = class {
  host = el("section", "ec-pane ec-search");
  api;
  constructor(api, plugin, workspace, caps, jump) {
    this.api = api;
    const form = el("form", "ec-search-form"), input = el("input"), remote = el("input"), results = el("div", "ec-scroll"), error = el("div", "ec-error"), more = button(tr("js.extchat.more"), () => {
      void search(true);
    });
    input.type = "search";
    input.required = true;
    input.placeholder = tr("js.extchat.search");
    remote.type = "checkbox";
    remote.disabled = !caps.has("search_remote");
    form.append(field(tr("js.extchat.search"), input), field(tr(caps.has("search_remote") ? "js.extchat.remote" : "js.extchat.local"), remote), button(tr("js.extchat.search"), () => {
      void search(false);
    }));
    let cursor = "", generation = 0, rows = [];
    const keyed = new KeyedList(results);
    const search = async (append) => {
      if (!input.value.trim()) return;
      const gen = ++generation;
      more.disabled = true;
      try {
        const page = await api.call("/search" + query({ q: input.value, plugin_id: plugin, workspace_id: workspace, remote: remote.checked, cursor: append ? cursor : void 0 }));
        if (gen !== generation || !this.host.isConnected) return;
        rows = append ? [...rows, ...page.hits || []] : page.hits || [];
        cursor = page.next_cursor || "";
        keyed.update(rows, (m) => [m.plugin_id, m.workspace_ext_id, m.conversation_ext_id, m.ext_msg_id].join("\0"), (m) => button((m.mail_meta?.subject || m.sender_ext_id) + " \xB7 " + unescapeText(m.snippet || m.plain_fallback), () => jump(m), "ec-search-hit"));
        error.textContent = rows.length ? "" : tr("js.extchat.no_results");
        more.hidden = !cursor;
      } catch (e) {
        if (gen === generation) report(e, error);
      } finally {
        more.disabled = false;
      }
    };
    form.onsubmit = (e) => {
      e.preventDefault();
      void search(false);
    };
    more.hidden = true;
    this.host.append(form, error, results, more);
  }
};

// agents-plugin-tool/frontend/src/ext-chat/popover-add.ts
var AddPopover = class {
  host = el("div", "ec-popover");
  api;
  plugins;
  created;
  bridge;
  constructor(api, plugins, created, bridge) {
    this.api = api;
    this.plugins = plugins;
    this.created = created;
    this.bridge = bridge;
    this.host.id = "ec-add-popover";
    this.host.hidden = true;
    this.host.setAttribute("role", "menu");
    this.host.append(el("div", "ec-menu-label", tr("js.extchat.add")));
    for (const [domain, label, name] of [["chat", "js.extchat.add_chat", "messages-square"], ["tracker", "js.extchat.add_tracker", "list-checks"], ["mail", "js.extchat.add_mail", "mail"], ["settings", "js.extchat.settings", "settings"]]) {
      const b = button("", () => {
        this.close();
        if (domain === "tracker") this.bridge()?.openRegister();
        else if (domain === "settings") {
          const href = "/settings?section=extensions", open = window.wsOpenSettings;
          if (open) open(href);
          else location.assign(href);
        } else this.dialog(domain);
      }, "ec-menu-item");
      b.setAttribute("role", "menuitem");
      const badge = el("span", "ec-menu-icon ec-menu-" + domain), text = el("span", "ec-menu-text");
      badge.append(icon(name));
      text.append(el("strong", "", tr(label)), el("small", "", tr(domain === "settings" ? "js.extchat.settings" : domain === "tracker" ? "js.extchat.workspace" : "js.extchat.available")));
      b.append(badge, text);
      this.host.append(b);
    }
    document.body.append(this.host);
  }
  toggle(anchor) {
    if (!this.host.hidden) {
      this.close();
      return;
    }
    const box = anchor.getBoundingClientRect();
    this.host.style.right = Math.max(8, window.innerWidth - box.right) + "px";
    this.host.style.top = box.bottom + 6 + "px";
    this.host.hidden = false;
    anchor.setAttribute("aria-expanded", "true");
    this.host.querySelector("button")?.focus();
  }
  close() {
    this.host.hidden = true;
    document.getElementById("tkadd")?.setAttribute("aria-expanded", "false");
  }
  dialog(domain) {
    const dlg = el("dialog", "ec-dialog"), form = el("form"), select = el("select"), label = el("input"), workspace = el("select"), accent = accentSelect(domain === "chat" ? "blue" : "amber"), error = el("div", "ec-error");
    dlg.append(el("h3", "", tr(domain === "chat" ? "js.extchat.add_chat" : "js.extchat.add_mail")), form);
    const groups = available(this.plugins(), domain);
    for (const [key, items] of [["js.extchat.available", groups.known], ["js.extchat.unknown_until_started", groups.unknown]]) {
      if (!items.length) continue;
      const group = el("optgroup");
      group.label = tr(key);
      for (const p of items) {
        const op = el("option", "", p.name || p.plugin_id);
        op.value = p.plugin_id;
        group.append(op);
      }
      select.append(group);
    }
    let generation = 0;
    const load = async () => {
      const gen = ++generation;
      workspace.replaceChildren();
      const all = el("option", "", tr("js.extchat.all_workspaces"));
      all.value = "";
      workspace.append(all);
      const plugin = this.plugins().find((p) => p.plugin_id === select.value);
      label.value = plugin?.name || "";
      if (!plugin?.capabilities_known) return;
      try {
        const r = await this.api.call(this.api.plugin(select.value) + "/workspaces");
        if (gen !== generation) return;
        for (const w of r.workspaces || []) {
          const op = el("option", "", w.display_name);
          op.value = w.workspace_ext_id;
          workspace.append(op);
        }
      } catch (e) {
        report(e, error);
      }
    };
    select.onchange = () => {
      void load();
    };
    const save = button(tr("js.extchat.add"), () => {
      void create();
    }, "ec-primary");
    save.disabled = !select.options.length;
    const create = async () => {
      save.disabled = true;
      try {
        const r = await this.api.call("/drawers", "POST", { plugin_id: select.value, domain, workspace_ext_id: workspace.value, label: label.value, accent: accent.value });
        this.created(r.drawer);
        dlg.close();
      } catch (e) {
        report(e, error);
        save.disabled = false;
      }
    };
    if (!select.options.length) form.append(el("p", "ec-empty", tr("js.extchat.no_plugins")));
    form.append(field(tr("js.extchat.plugin"), select), field(tr("js.extchat.label"), label), field(tr("js.extchat.workspace"), workspace), field(tr("js.extchat.accent"), accent), error, save, button(tr("js.extchat.close"), () => dlg.close()));
    form.onsubmit = (e) => {
      e.preventDefault();
      void create();
    };
    dlg.onclose = () => dlg.remove();
    document.body.append(dlg);
    dlg.showModal();
    void load();
  }
};
function accentSelect(value) {
  const select = el("select");
  for (const [name, color] of Object.entries(drawerAccents)) {
    const option = el("option", "", color);
    option.value = name;
    select.append(option);
  }
  select.value = Object.hasOwn(drawerAccents, value) ? value : "blue";
  return select;
}

// agents-plugin-tool/frontend/src/ext-chat-drawer.ts
var win = window;
var statusKeys = { connected: "js.extchat.online", syncing: "js.extchat.connecting", rate_limited: "js.extchat.offline", reauth_required: "js.extchat.reauth", running: "js.extchat.online", ready: "js.extchat.online", authenticated: "js.extchat.online", stopped: "js.extchat.stopped", error: "js.extchat.offline", failed: "js.extchat.offline", starting: "js.extchat.connecting", needs_auth: "js.extchat.reauth", pending: "js.extchat.reauth", unauthenticated: "js.extchat.reauth" };
var DrawerClient = class {
  api;
  sheet = el("section", "tk tk-drawer ec-drawer");
  handles;
  keyed;
  header = el("header", "ec-header");
  main = el("div", "ec-main");
  viewSlot = el("div", "ec-view-slot");
  error = el("div", "ec-error");
  add;
  views = /* @__PURE__ */ new Map();
  drawers = [];
  plugins = [];
  active = null;
  runtime = null;
  workspace = "";
  tab = "chat";
  caps = /* @__PURE__ */ new Set();
  rooms = [];
  generation = 0;
  signature = "";
  queued = false;
  flushing = false;
  needsList = false;
  needsRuntime = false;
  needsRooms = false;
  needsMessages = false;
  needsProposals = false;
  source = null;
  ephemeral = /* @__PURE__ */ new Map();
  ephemeralTimer = 0;
  constructor(handles, api = new ChatAPI()) {
    this.api = api;
    this.handles = handles;
    this.keyed = new KeyedList(el("span", "ec-handles"));
    this.handles.insertBefore(this.keyed.host, document.getElementById("tkadd"));
    this.sheet.id = "ecdrawer";
    this.sheet.setAttribute("aria-label", tr("js.extchat.client"));
    const inner = el("div", "tk-dr-in"), clip = el("div", "tk-dr-clip"), body = el("div", "tk-dr-sheet ec-sheet");
    body.append(this.header, this.error, this.main);
    clip.append(body);
    inner.append(clip);
    this.sheet.append(inner);
    document.body.append(this.sheet);
    this.add = new AddPopover(api, () => this.plugins, (d) => {
      void this.reload().then(() => this.open(d.drawer_id));
    }, () => win.WsExtChatHost);
    this.ensureAdd();
    document.addEventListener("click", (e) => {
      const target = e.target instanceof Element ? e.target : null;
      const add = target?.closest("#tkadd");
      if (add) {
        e.preventDefault();
        e.stopImmediatePropagation();
        this.add.toggle(add);
        return;
      }
      if (!target?.closest("#ec-add-popover")) this.add.close();
      if (this.active && !target?.closest("#ecdrawer,#tkhandles,.ec-dialog") && !document.querySelector("dialog.ec-dialog[open]")) this.close();
    }, true);
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && !document.querySelector("dialog[open]")) {
        this.add.close();
        this.close();
      }
    });
    document.addEventListener("tk:drawer-open", (e) => {
      if (e.detail?.extChat !== true) this.close();
    });
    document.addEventListener("ws:drawer-open", (e) => {
      if (e.detail?.extChat !== true) this.close();
    });
    const fit = new ResizeObserver(() => {
      if (this.active) this.geometry();
    });
    const top = document.querySelector(".dwrap > .top"), boundary = document.getElementById("composer");
    if (top) fit.observe(top);
    if (boundary) fit.observe(boundary);
    window.addEventListener("pagehide", () => fit.disconnect(), { once: true });
    window.addEventListener("resize", () => this.geometry());
    document.addEventListener("visibilitychange", () => {
      if (!document.hidden && this.active) {
        this.currentRoom()?.settle();
      }
    });
    win.WsExtChat = { close: () => {
      this.add.close();
      this.close();
    } };
    void this.reload();
    this.connect();
  }
  ensureAdd() {
    let add = document.getElementById("tkadd");
    if (!add) {
      add = button("", () => {
      }, "tk-handle tk-add");
      add.id = "tkadd";
      add.append(icon("plus"));
      this.handles.append(add);
    }
    add.title = tr("js.extchat.add");
    add.setAttribute("aria-label", tr("js.extchat.add"));
    add.setAttribute("aria-haspopup", "menu");
  }
  geometry() {
    const header = document.querySelector(".dwrap > .top"), height = win.WsExtChatHost?.height() ?? window.innerHeight - (header?.getBoundingClientRect().bottom || 0);
    this.sheet.style.setProperty("--tkh", Math.max(0, height) + "px");
    this.sheet.style.setProperty("--tktop", Math.max(0, header?.getBoundingClientRect().bottom || 0) + "px");
  }
  async reload() {
    try {
      const r = await this.api.call("/drawers");
      this.drawers = r.drawers || [];
      this.plugins = r.available_plugins || [];
      this.renderHandles();
      this.ensureAdd();
      if (this.active) {
        const drawer = this.drawers.find((d) => d.drawer_id === this.active.drawer_id);
        if (!drawer) {
          this.close();
          return;
        }
        this.active = drawer;
      }
    } catch (e) {
      report(e, this.error);
    }
  }
  renderHandles() {
    this.keyed.update(this.drawers.filter((d) => !d.hidden), (d) => d.drawer_id, (d) => {
      const b = button("", () => {
        if (this.active?.drawer_id === d.drawer_id) this.close();
        else void this.open(d.drawer_id);
      }, "tk-handle ec-handle" + (this.active?.drawer_id === d.drawer_id ? " open" : ""));
      b.dataset.extChatDrawer = d.drawer_id;
      b.setAttribute("aria-expanded", String(this.active?.drawer_id === d.drawer_id));
      b.setAttribute("aria-controls", "ecdrawer");
      b.style.setProperty("--ec-accent", drawerAccent(d.accent));
      b.append(icon(d.domain === "mail" ? "mail" : "messages-square"), el("span", "hl", d.label || this.plugins.find((p) => p.plugin_id === d.plugin_id)?.name || d.plugin_id));
      const dot = el("span", "ec-dot" + (["stopped", "error", "rate_limited"].includes(d.plugin_status) || d.auth_state === "reauth_required" ? " off" : ""));
      dot.title = tr(statusKeys[["stopped", "error", "rate_limited", "starting"].includes(d.plugin_status) ? d.plugin_status : d.auth_state] || statusKeys[d.plugin_status] || "js.extchat.online");
      b.append(dot);
      if (d.unread_count || d.unread_mention_count) b.append(el("span", "tk-badge", d.unread_mention_count ? "@" + d.unread_mention_count : String(d.unread_count)));
      b.append(icon(this.active?.drawer_id === d.drawer_id ? "chevron-up" : "chevron-down"));
      return b;
    }, (d) => JSON.stringify([d, this.active?.drawer_id === d.drawer_id, this.plugins.find((p) => p.plugin_id === d.plugin_id)?.name]));
  }
  async open(id) {
    const drawer = this.drawers.find((d) => d.drawer_id === id);
    if (!drawer) return;
    if (this.active?.drawer_id !== id) {
      this.clearViews();
      this.workspace = drawer.workspace_ext_id || "";
      this.signature = "";
      this.tab = drawer.domain;
    }
    this.active = drawer;
    this.sheet.setAttribute("open", "");
    this.sheet.classList.add("open");
    this.geometry();
    this.add.close();
    document.dispatchEvent(new CustomEvent("ws:drawer-open", { detail: { extChat: true } }));
    document.dispatchEvent(new CustomEvent("tk:drawer-open", { detail: { extChat: true } }));
    this.renderHandles();
    await this.loadRuntime();
    if (this.active?.drawer_id !== id) return;
    void this.sync();
  }
  close() {
    this.generation++;
    this.active = null;
    this.sheet.removeAttribute("open");
    this.sheet.classList.remove("open");
    this.renderHandles();
    window.clearTimeout(this.ephemeralTimer);
  }
  clearViews() {
    for (const v of this.views.values()) if (v instanceof ChatView || v instanceof MailView) v.dispose();
    this.views.clear();
    this.viewSlot.replaceChildren();
    this.ephemeral.clear();
    window.clearTimeout(this.ephemeralTimer);
  }
  async loadRuntime() {
    const drawer = this.active;
    if (!drawer) return;
    const gen = ++this.generation;
    try {
      const r = await this.api.call(this.api.plugin(drawer.plugin_id) + "/workspaces");
      if (gen !== this.generation) return;
      this.runtime = r;
      this.caps = new Set(r.capabilities || []);
      if (!drawer.workspace_ext_id && !r.workspaces.some((w) => w.workspace_ext_id === this.workspace)) this.workspace = r.workspaces[0]?.workspace_ext_id || "";
      const plugin = this.plugins.find((p) => p.plugin_id === drawer.plugin_id);
      const reason = drawer.workspace_removed || drawer.workspace_ext_id && !r.workspaces.some((w) => w.workspace_ext_id === drawer.workspace_ext_id) ? "js.extchat.workspace_removed" : !plugin?.capabilities_known ? "js.extchat.unknown_until_started" : !this.caps.has(drawer.domain) ? "js.extchat.unsupported" : !r.workspaces.length ? "js.extchat.no_workspaces" : "";
      this.renderHeader();
      if (reason) {
        this.clearViews();
        this.signature = "";
        this.main.replaceChildren(this.empty(reason));
        return;
      }
      const sig = JSON.stringify([drawer.drawer_id, this.workspace, [...this.caps].sort(), r.limits]);
      if (sig !== this.signature) {
        this.clearViews();
        this.signature = sig;
      }
      if (!tabs(this.caps).includes(this.tab)) this.tab = tabs(this.caps)[0];
      await this.loadRooms();
      if (gen !== this.generation) return;
      this.showTab(this.tab);
    } catch (e) {
      if (gen === this.generation) {
        report(e, this.error);
        this.main.replaceChildren(this.empty("js.extchat.unavailable"));
      }
    }
  }
  empty(key) {
    const n = el("div", "ec-empty");
    n.append(el("p", "", tr(key)), holdButton(tr("js.extchat.remove_drawer"), () => {
      void this.remove();
    }));
    return n;
  }
  renderHeader() {
    const d = this.active, r = this.runtime;
    if (!d || !r) return;
    const title = el("strong", "ec-title", d.label || d.plugin_id);
    this.header.replaceChildren(icon(d.domain === "mail" ? "mail" : "messages-square"), title);
    if (!d.workspace_ext_id && r.workspaces.length > 1) {
      const select = el("select");
      select.setAttribute("aria-label", tr("js.extchat.workspace"));
      for (const w of r.workspaces || []) {
        const op = el("option", "", w.display_name);
        op.value = w.workspace_ext_id;
        select.append(op);
      }
      select.value = this.workspace;
      select.onchange = () => {
        this.workspace = select.value;
        this.signature = "";
        void this.loadRuntime().then(() => this.sync());
      };
      this.header.append(select);
    }
    const status = button(tr(statusKeys[["stopped", "error", "rate_limited", "starting"].includes(r.status) ? r.status : r.auth_state] || statusKeys[r.status] || "js.extchat.online"), () => this.authenticate(r.active_challenge), "ec-status");
    status.disabled = !r.active_challenge;
    status.title = tr("js.extchat.reauth");
    this.header.append(status);
    const more = el("details", "ec-overflow"), summary = el("summary", "", "\u22EF"), menu = el("div", "ec-menu");
    summary.setAttribute("aria-label", tr("js.extchat.more"));
    menu.append(button(tr("js.extchat.rename"), () => {
      more.open = false;
      this.rename();
    }), button(tr("js.extchat.refresh"), () => {
      more.open = false;
      void this.sync();
    }), button(tr("js.extchat.capabilities"), () => {
      more.open = false;
      this.inspect();
    }), holdButton(tr("js.extchat.remove_drawer"), () => {
      more.open = false;
      void this.remove();
    }));
    more.append(summary, menu);
    this.header.append(more, button(tr("js.extchat.close"), () => this.close(), "ec-close"));
  }
  async loadRooms() {
    const d = this.active;
    if (!d) return;
    const ws = this.workspace;
    const r = await this.api.call(this.api.plugin(d.plugin_id) + "/conversations" + query({ workspace_id: ws }));
    if (this.active?.drawer_id !== d.drawer_id || ws !== this.workspace) return;
    this.rooms = r.conversations || [];
    for (const v of this.views.values()) if (v instanceof ChatView || v instanceof MailView) v.update(this.rooms);
  }
  showTab(tab) {
    const d = this.active, r = this.runtime;
    if (!d || !r || !tabs(this.caps).includes(tab)) return;
    this.tab = tab;
    let view = this.views.get(tab);
    if (!view) {
      const ctx = { plugin: d.plugin_id, mention: (id) => profile(this.api, d.plugin_id, this.workspace, id, this.caps, (ids) => {
        void this.openDM(ids);
      }), channel: (id) => {
        this.showTab("chat");
        const v = this.views.get("chat");
        if (v instanceof ChatView) v.pick(id);
      }, quote: (id) => {
        void this.jump(id);
      }, snippet: (id) => unescapeText(this.currentRoom()?.rows.find((m) => m.ext_msg_id === id)?.plain_fallback || "") };
      const opts = { api: this.api, plugin: d.plugin_id, workspace: this.workspace, caps: this.caps, limits: r.limits || {}, ctx, selected: () => this.renderEphemeral(), sent: () => {
        void this.reload();
        void this.loadRooms();
      } };
      if (tab === "chat") {
        view = new ChatView(opts);
        view.update(this.rooms);
      } else if (tab === "mail") {
        view = new MailView(opts);
        view.update(this.rooms);
      } else if (tab === "search") view = new SearchView(this.api, d.plugin_id, this.workspace, this.caps, (m) => {
        this.showTab(m.mail_meta ? "mail" : "chat");
        const v = this.views.get(this.tab);
        if (v instanceof ChatView || v instanceof MailView) v.pick(m.conversation_ext_id);
        void this.jump(m.ext_msg_id);
      });
      else view = new ContactsOrgView(this.api, d.plugin_id, this.workspace, this.caps, tab === "org", (ids) => {
        void this.openDM(ids);
      });
      this.views.set(tab, view);
    }
    const nav = rail(this.caps, tab, (t) => this.showTab(t));
    this.main.replaceChildren(nav, this.viewSlot);
    this.viewSlot.replaceChildren(view.host);
    this.currentRoom()?.settle();
    this.renderEphemeral();
  }
  currentRoom() {
    const v = this.views.get(this.tab);
    return v instanceof ChatView || v instanceof MailView ? v.pane : null;
  }
  async jump(id) {
    const pane = this.currentRoom();
    if (!pane) return;
    for (let i = 0; i < 20 && !pane.rows.some((m) => m.ext_msg_id === id) && pane.hasOlder; i++) await pane.load(true);
    const node = pane.host.querySelector('[data-message="' + CSS.escape(id) + '"]');
    if (node) {
      node.scrollIntoView({ block: "center" });
      node.tabIndex = -1;
      node.focus({ preventScroll: true });
    } else this.error.textContent = tr("js.extchat.message_not_loaded");
  }
  async openDM(ids) {
    const d = this.active;
    if (!d || !this.caps.has("open_dm")) return;
    try {
      const r = await this.api.call(this.api.plugin(d.plugin_id) + "/conversations/open-dm", "POST", { workspace_id: this.workspace, ext_user_ids: ids });
      await this.loadRooms();
      this.showTab("chat");
      const v = this.views.get("chat");
      if (v instanceof ChatView) v.pick(r.conversation.conv_id);
    } catch (e) {
      report(e, this.error);
    }
  }
  async sync() {
    const d = this.active;
    if (!d) return;
    try {
      await this.api.call(this.api.plugin(d.plugin_id) + "/sync-now", "POST", { workspace_id: this.workspace });
      if (this.active?.drawer_id !== d.drawer_id) return;
      await this.reload();
      await this.loadRuntime();
      const v = this.views.get(this.tab);
      if (v instanceof ChatView || v instanceof MailView) v.refresh();
    } catch (e) {
      report(e, this.error);
    }
  }
  rename() {
    const d = this.active;
    if (!d) return;
    const dlg = el("dialog", "ec-dialog"), input = el("input"), accent = accentSelect(d.accent), error = el("div", "ec-error");
    input.value = d.label;
    dlg.append(field(tr("js.extchat.label"), input), field(tr("js.extchat.accent"), accent), error, button(tr("js.extchat.save"), () => {
      void this.api.call("/drawers/" + encodeURIComponent(d.drawer_id), "PATCH", { label: input.value, accent: accent.value }).then(async () => {
        await this.reload();
        this.renderHeader();
        dlg.close();
      }).catch((e) => report(e, error));
    }), button(tr("js.extchat.close"), () => dlg.close()));
    dlg.onclose = () => dlg.remove();
    document.body.append(dlg);
    dlg.showModal();
  }
  async remove() {
    const d = this.active;
    if (!d) return;
    try {
      await this.api.call("/drawers/" + encodeURIComponent(d.drawer_id), "DELETE");
      this.close();
      this.clearViews();
      await this.reload();
    } catch (e) {
      report(e, this.error);
    }
  }
  inspect() {
    const dlg = el("dialog", "ec-dialog"), list = el("ul");
    for (const cap of [...this.caps].sort()) list.append(el("li", "", cap));
    dlg.append(el("h3", "", tr("js.extchat.capabilities")), list, button(tr("js.extchat.close"), () => dlg.close()));
    dlg.onclose = () => dlg.remove();
    document.body.append(dlg);
    dlg.showModal();
  }
  authenticate(challenge) {
    const d = this.active;
    if (!d || !challenge) return;
    const dlg = el("dialog", "ec-dialog"), form = el("form"), error = el("div", "ec-error"), inputs = /* @__PURE__ */ new Map();
    form.append(el("h3", "", tr("js.extchat.reauth")), el("p", "", challenge.message || ""));
    if (challenge.qr_text) form.append(el("pre", "", challenge.qr_text));
    if (challenge.challenge_asset_blob_id) {
      const img = el("img", "ec-image");
      img.alt = tr("js.extchat.reauth");
      img.src = "/api/extensions/" + encodeURIComponent(d.plugin_id) + "/blobs/" + encodeURIComponent(challenge.challenge_asset_blob_id);
      form.append(img);
    }
    for (const schema of challenge.fields_schema || []) {
      const input = el("input");
      input.type = schema.type === "password" ? "password" : "text";
      input.name = schema.key;
      input.required = !!schema.required;
      input.autocomplete = "off";
      input.placeholder = schema.placeholder || "";
      inputs.set(schema.key, input);
      form.append(field(schema.label || schema.key, input));
    }
    const submit = async (action) => {
      try {
        await this.api.call("/api/extensions/" + encodeURIComponent(d.plugin_id) + "/auth/submit", "POST", { challenge_id: challenge.challenge_id, action, values: Object.fromEntries([...inputs].map(([k, v]) => [k, v.value])) });
        dlg.close();
        await this.reload();
        await this.loadRuntime();
      } catch (e) {
        report(e, error);
      }
    };
    form.append(error, button(tr("js.extchat.submit"), () => {
      if (form.reportValidity()) void submit("submit");
    }, "ec-primary"), button(tr("js.extchat.cancel"), () => {
      void submit("cancel");
    }), button(tr("js.extchat.close"), () => dlg.close()));
    form.onsubmit = (e) => {
      e.preventDefault();
      void submit("submit");
    };
    dlg.append(form);
    dlg.onclose = () => dlg.remove();
    document.body.append(dlg);
    dlg.showModal();
  }
  connect() {
    this.source = new EventSource("/api/ext/chat/events");
    this.source.onopen = () => {
      this.needsList = this.needsRuntime = this.needsRooms = this.needsMessages = this.needsProposals = true;
      this.schedule();
    };
    for (const kind of eventNames) this.source.addEventListener(kind, (e) => {
      let event;
      try {
        event = JSON.parse(e.data);
      } catch {
        return;
      }
      if (!event || typeof event.plugin_id !== "string" || !event.payload || typeof event.payload !== "object") return;
      if (kind === "ephemeral") {
        this.onEphemeral(event);
        return;
      }
      const work = eventWork(kind, event, this.active ? { plugin: this.active.plugin_id, workspace: this.workspace, room: this.currentRoom()?.options.room.conversation_ext_id || "" } : null);
      this.needsList ||= work.list;
      this.needsRuntime ||= work.runtime;
      this.needsRooms ||= work.rooms;
      this.needsMessages ||= work.messages;
      this.needsProposals ||= work.proposals;
      this.schedule();
    });
    window.addEventListener("pagehide", () => {
      this.source?.close();
      window.clearTimeout(this.ephemeralTimer);
    }, { once: true });
  }
  schedule() {
    if (this.queued || this.flushing) return;
    this.queued = true;
    queueMicrotask(() => {
      void this.flush();
    });
  }
  async flush() {
    this.queued = false;
    this.flushing = true;
    const list = this.needsList, runtime = this.needsRuntime, rooms = this.needsRooms, messages = this.needsMessages, proposals = this.needsProposals;
    this.needsList = this.needsRuntime = this.needsRooms = this.needsMessages = this.needsProposals = false;
    try {
      if (list) await this.reload();
      if (runtime) await this.loadRuntime();
      else if (rooms) await this.loadRooms();
      if (messages) {
        const v = this.views.get(this.tab);
        if (v instanceof ChatView || v instanceof MailView) v.refresh();
      } else if (proposals) void this.currentRoom()?.proposals();
    } catch (e) {
      report(e, this.error);
    } finally {
      this.flushing = false;
      if (this.needsList || this.needsRuntime || this.needsRooms || this.needsMessages || this.needsProposals) this.schedule();
    }
  }
  onEphemeral(event) {
    const p = event.payload, kind = String(p.kind || ""), pane = this.currentRoom();
    const keys = { typing: "js.extchat.typing", presence: "js.extchat.presence", read_cursor_live: "js.extchat.read_live" };
    const cap = kind === "typing" ? "typing" : kind === "presence" ? "presence" : "read_receipts";
    if (!pane || this.active?.plugin_id !== event.plugin_id || p.workspace_id !== this.workspace || p.conv_id !== pane.options.room.conversation_ext_id && !(kind === "presence" && !p.conv_id) || !this.caps.has(cap) || !keys[kind]) return;
    const expires = Date.parse(String(p.expires_at));
    if (!Number.isFinite(expires) || expires <= Date.now()) return;
    const room = String(p.conv_id || ""), key = [room, kind, p.ext_user_id].join(":");
    this.ephemeral.set(key, { text: tr(keys[kind], String(p.ext_user_id || "")), expires, room });
    this.renderEphemeral();
  }
  renderEphemeral() {
    window.clearTimeout(this.ephemeralTimer);
    const now = Date.now();
    for (const [key, value] of this.ephemeral) if (value.expires <= now) this.ephemeral.delete(key);
    const pane = this.currentRoom();
    if (pane) pane.ephemeral.textContent = [...this.ephemeral.values()].filter((v) => !v.room || v.room === pane.options.room.conversation_ext_id).map((v) => v.text).join(" \xB7 ");
    if (this.ephemeral.size) this.ephemeralTimer = window.setTimeout(() => this.renderEphemeral(), Math.max(1, Math.min(...[...this.ephemeral.values()].map((v) => v.expires)) - now));
  }
};
function mount() {
  const handles = document.getElementById("tkhandles");
  if (!handles || !document.documentElement.hasAttribute("data-sysopen")) return false;
  new DrawerClient(handles);
  return true;
}
if (!mount()) {
  const observer = new MutationObserver(() => {
    if (mount()) observer.disconnect();
  });
  observer.observe(document.body, { childList: true, subtree: true });
  window.addEventListener("pagehide", () => observer.disconnect(), { once: true });
}
export {
  DrawerClient
};
