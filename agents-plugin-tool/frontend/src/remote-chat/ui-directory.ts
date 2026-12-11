import { applyHostColor, createHostColorPicker, hostColor } from "./host-colors.ts";
import type { HostColors } from "./host-colors.ts";
import { button, el, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { contactActivityCounts, createActivityBadges } from "./ui-activity.ts";
import { renderSessionAvatar } from "./session-avatar.ts";
import { harnessShort, memberKey, stopped } from "./ui-strings.ts";
import type { Translate } from "./ui-strings.ts";
import type { ContactSession, HostRecord, RemoteLayoutMode } from "./types.ts";

export function repoBranch(doc: Document): { element: HTMLElement; update(entry: ContactSession): void } {
  const element = el(doc, "span", "rc-ab-line2");
  function icon(path: string): SVGSVGElement | HTMLSpanElement {
    if (typeof doc.createElementNS !== "function") return el(doc, "span", "rc-icon-fallback");
    const svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", "rc-meta-icon"); svg.setAttribute("viewBox", "0 0 16 16"); svg.setAttribute("aria-hidden", "true");
    const shape = doc.createElementNS(svg.namespaceURI, "path"); shape.setAttribute("d", path); svg.append(shape); return svg;
  }
  const dir = el(doc, "span", "rc-meta-text");
  const branch = el(doc, "span", "rc-meta-text");
  element.append(icon("M3 2h9v10H5a2 2 0 0 0-2 2V2Zm0 12h9M6 5h3"), dir, el(doc, "span", "rc-meta-sep", "·"),
    icon("M4 2v10m0-9h1m-1 9h1m6-9v4c0 3-7 1-7 4"), branch);
  return { element, update(entry) { setText(dir, entry.dir_name); setText(branch, entry.branch_name); element.title = `${entry.dir_name} · ${entry.branch_name}`; } };
}

export function createDirectory(doc: Document, layout: RemoteLayoutMode, t: Translate, open: (contact: ContactSession) => void, colors: { get(): HostColors; save(id: string, color?: string): void }) {
  const element = el(doc, "div", "rc-stack");
  const hosts = new WeakMap<HTMLElement, { header: HTMLButtonElement; list: HTMLElement; update: (host: HostRecord, entries: ContactSession[]) => void; setExpanded(value: boolean): void }>();
  const rows = new WeakMap<HTMLElement, (contact: ContactSession, local: boolean) => void>();
  function createRow(): HTMLButtonElement {
    const row = button(doc, "", () => { const contact = current; if (contact) open(contact); }, "rc-ab-session-row");
    let current: ContactSession | undefined;
    const line = el(doc, "span", "rc-ab-line1");
    const badge = el(doc, "span", "rc-hb"); const dot = el(doc, "span", "rc-ab-remote-dot");
    const name = el(doc, "span", "rc-ab-label"); const activity = createActivityBadges(doc, t, true); const tags = el(doc, "span", "rc-badge");
    const meta = repoBranch(doc);
    const avatar = el(doc, "span", "rc-avatar rc-ab-avatar is-svg");
    line.append(avatar, badge, name, activity.element, tags); row.append(line, meta.element);
    rows.set(row, (contact, local) => {
      current = contact;
      renderSessionAvatar(doc, avatar, { hostId: contact.host_id, sessionReplyId: contact.session_reply_id, colors: colors.get() }, 24);
      setText(badge, harnessShort(contact.harness)); badge.title = contact.harness;
      if (local && contact.binding_mode === "remote_bound") badge.append(dot);
      else dot.remove();
      setText(name, contact.session_label);
      activity.update(contactActivityCounts(contact));
      const labels = [contact.delivery_mode === "manual-poll" ? "CLI" : "", local && contact.binding_mode === "local_only" ? t("로컬전용") : "", stopped(contact) ? t("종료됨") : ""].filter(Boolean);
      setText(tags, labels.join(" · ")); tags.hidden = !labels.length;
      meta.update(contact); row.classList?.toggle("rc-stopped", stopped(contact));
    });
    return row;
  }
  return {
    element,
    setLayout(next: RemoteLayoutMode) {
      if (layout === next) return;
      layout = next;
      for (const section of Array.from(element.children)) {
        const view = hosts.get(section as HTMLElement);
        view?.setExpanded(next === "tablet");
      }
    },
    update(records: HostRecord[], contacts: ContactSession[]) {
      const items = records.map((host) => ({ host, colors: colors.get(), entries: contacts.filter((c) => c.host_id === host.host_id) }));
      reconcileKeyedChildren(element, items, ({ host }) => host.host_id, ({ host }) => {
        const section = el(doc, "section", "rc-ab-host");
        const list = el(doc, "div", "rc-ab-list");
        let expanded = layout === "tablet";
        let label = "", warning = "";
        const renderHeader = () => setText(header, `${label} ${expanded ? "▾" : "▸"}${warning}`);
        const header = button(doc, "", () => { expanded = !expanded; list.hidden = !expanded; header.setAttribute("aria-expanded", String(expanded)); renderHeader(); }, "rc-ab-toggle");
        header.setAttribute("aria-expanded", String(expanded)); list.hidden = !expanded;
        const picker = createHostColorPicker(doc, host.host_id, t, color => colors.save(host.host_id, color));
        section.append(header, picker.element, list);
        hosts.set(section, { header, list, setExpanded(value) { expanded = value; list.hidden = !value; header.setAttribute("aria-expanded", String(value)); renderHeader(); }, update(h, entries) {
          applyHostColor(section, h.host_id, colors.get()); picker.update(colors.get());
          label = `${h.is_local ? t("이 PC") : h.host_name} · ${entries.length}`;
          warning = h.status === "unpaired" || h.status === "revoked" ? ` · ${t("재페어링 필요")}` : "";
          renderHeader();
          // The color rides in the item so the keyed version changes when the host color does.
          const color = hostColor(h.host_id, colors.get());
          reconcileKeyedChildren(list, entries.map((entry) => ({ entry, color })), ({ entry }) => memberKey(entry), createRow, (row, { entry }) => rows.get(row)?.(entry, h.is_local));
        } });
        return section;
      }, (section, { host, entries }) => hosts.get(section)?.update(host, entries));
    },
  };
}
