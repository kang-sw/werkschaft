import { canRunCommand, commandStatus, commandStatusText } from "./user-alert-command.ts";
import type { NormalizedUserAlert, TranslateFn } from "../user-alert.ts";

export interface AlertAddress {
  workspace?: string;
  worktree?: string;
  branch?: string;
  session_label?: string;
  harness?: string;
}

export function normalizeAlertAddress(obj: Record<string, unknown>): AlertAddress {
  const address: AlertAddress = {};
  for (const key of ["workspace", "worktree", "branch", "session_label", "harness"] as const) {
    const value = obj[key];
    if (typeof value === "string" && value.trim()) address[key] = value.trim();
  }
  if (address.worktree === address.workspace) delete address.worktree;
  return address;
}

export function formatAlertAddress(a: AlertAddress): string {
  const root = [a.workspace, a.worktree ? "[" + a.worktree + "]" : ""].filter(Boolean).join(" ");
  const path = [root, a.branch].filter(Boolean).join(" / ");
  return [path, a.session_label].filter(Boolean).join(" · ");
}

export function alertNotificationBody(a: AlertAddress & { message: string }): string {
  return [formatAlertAddress(a), a.message].filter(Boolean).join("\n");
}

export function alertLocale(doc: Document): string {
  return doc.documentElement?.lang || doc.documentElement?.getAttribute("data-lang") ||
    doc.body?.getAttribute("data-lang") || "en";
}

export function relativeAlertTime(createdAt: string, locale: string, now = Date.now()): string {
  const elapsed = Math.min(0, Math.round((Date.parse(createdAt) - now) / 1000));
  if (!Number.isFinite(elapsed)) return "";
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: "auto" });
  if (elapsed > -60) return rtf.format(0, "second");
  if (elapsed > -3600) return rtf.format(Math.ceil(elapsed / 60), "minute");
  if (elapsed > -86400) return rtf.format(Math.ceil(elapsed / 3600), "hour");
  return rtf.format(Math.ceil(elapsed / 86400), "day");
}

export function buildAlertAddress(doc: Document, a: AlertAddress): HTMLElement {
  const address = doc.createElement("div");
  address.className = "d-ualert-address";
  address.title = formatAlertAddress(a);
  const add = (kind: string, text: string | undefined) => {
    if (!text) return;
    const span = doc.createElement("span");
    span.className = "d-ualert-address-" + kind;
    span.textContent = text;
    address.appendChild(span);
  };
  add("workspace", a.workspace);
  add("worktree", a.worktree);
  if ((a.workspace || a.worktree) && a.branch) add("sep", "/");
  add("branch", a.branch);
  if ((a.workspace || a.worktree || a.branch) && a.session_label) add("sep", "·");
  add("label", a.session_label);
  add("harness", a.harness);
  return address;
}

export function buildAlertItem(
  doc: Document,
  alert: NormalizedUserAlert,
  t: TranslateFn,
  onGo: (alert: NormalizedUserAlert) => void,
  onDismiss: (alertId: string) => void,
  localViewer = false,
): HTMLElement {
  const item = doc.createElement("section");
  item.className = alert.urgency === "alarm" ? "d-ualert d-ualert-alarm" : "d-ualert";
  item.setAttribute("data-alert-id", alert.alert_id);
  item.setAttribute("data-urgency", alert.urgency);
  item.setAttribute("role", "alert");
  item.setAttribute("aria-live", alert.urgency === "alarm" ? "assertive" : "polite");
  item.setAttribute("aria-atomic", "true");

  const copy = doc.createElement("div");
  copy.className = "d-ualert-copy";

  const head = doc.createElement("div");
  head.className = "d-ualert-head";

  const badge = doc.createElement("span");
  badge.className = "d-ualert-badge";
  badge.textContent = alert.urgency === "alarm" ? t("js.alert.alarm_label") : t("js.alert.normal_label");
  head.appendChild(badge);

  const title = doc.createElement("strong");
  title.className = "d-ualert-title";
  title.textContent = alert.title;
  head.appendChild(title);

  if (alert.topic) {
    const topic = doc.createElement("span");
    topic.className = "d-ualert-topic";
    topic.textContent = t("js.alert.topic", alert.topic);
    head.appendChild(topic);
  }
  const header = doc.createElement("div");
  header.className = "d-ualert-header";
  header.appendChild(head);
  const meta = doc.createElement("div");
  meta.className = "d-ualert-meta";
  if (alert.created_at) {
    const time = doc.createElement("time");
    time.className = "d-ualert-time";
    time.setAttribute("datetime", alert.created_at);
    time.title = new Date(alert.created_at).toLocaleString();
    time.textContent = relativeAlertTime(alert.created_at, alertLocale(doc));
    meta.appendChild(time);
  }
  header.appendChild(meta);
  copy.appendChild(header);

  if (alert.message) {
    const body = doc.createElement("p");
    body.className = "d-ualert-body";
    body.textContent = alert.message;
    copy.appendChild(body);
  }

  if (alert.command) {
    const c = alert.command;
    const box = doc.createElement("div");
    box.className = "d-ualert-command";
    const label = doc.createElement("strong");
    label.textContent = c.label;
    box.appendChild(label);
    const preview = doc.createElement("pre");
    const code = doc.createElement("code");
    code.textContent = c.line + "\n" + c.cwd;
    preview.appendChild(code);
    box.appendChild(preview);
    if (c.description) {
      const desc = doc.createElement("p");
      desc.textContent = c.description;
      box.appendChild(desc);
    }
    const state = doc.createElement("span");
    state.className = "d-ualert-command-status";
    state.setAttribute("data-status", commandStatus(c));
    state.textContent = commandStatusText(c, t);
    if (c.exec_id) state.textContent += " · " + c.exec_id;
    if (c.exit_code !== undefined) state.textContent += " · " + t("js.alert.command.exit", String(c.exit_code));
    box.appendChild(state);
    if (c.error) {
      const error = doc.createElement("p");
      error.className = "d-ualert-command-error";
      error.textContent = c.error;
      box.appendChild(error);
    }
    if (localViewer && canRunCommand(c)) {
      const play = doc.createElement("button");
      play.type = "button";
      play.className = "d-ualert-btn d-ualert-play";
      play.textContent = "▶ " + t("js.alert.command.play");
      play.title = t("js.alert.command.hold");
      box.appendChild(play);
    }
    copy.appendChild(box);
  }

  const actions = doc.createElement("div");
  actions.className = "d-ualert-actions";
  actions.appendChild(buildAlertAddress(doc, alert));

  if (alert.reply_id) {
    const goBtn = doc.createElement("button");
    goBtn.type = "button";
    goBtn.className = "d-ualert-btn d-ualert-go";
    goBtn.setAttribute("data-alert-action", "go");
    goBtn.textContent = t("js.alert.go");
    const arrow = doc.createElement("span");
    arrow.className = "d-ualert-arrow";
    arrow.textContent = "↗";
    arrow.setAttribute("aria-hidden", "true");
    goBtn.appendChild(arrow);
    goBtn.addEventListener("click", () => onGo(alert));
    actions.appendChild(goBtn);
  }

  const dismissBtn = doc.createElement("button");
  dismissBtn.type = "button";
  dismissBtn.className = "d-ualert-btn d-ualert-dismiss";
  dismissBtn.setAttribute("data-alert-action", "dismiss");
  const dismissLabel = t("js.alert.dismiss");
  dismissBtn.textContent = "✕";
  dismissBtn.title = dismissLabel;
  dismissBtn.setAttribute("aria-label", dismissLabel);
  dismissBtn.addEventListener("click", () => onDismiss(alert.alert_id));
  meta.appendChild(dismissBtn);

  item.appendChild(copy);
  item.appendChild(actions);
  return item;
}
