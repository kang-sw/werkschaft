import type { ContactSession, MemberRef } from "./types.ts";
import { el, setText } from "./ui-dom.ts";
import { icon } from "./ui-icons.ts";
import type { Translate } from "./ui-strings.ts";
import { stopped } from "./ui-strings.ts";
import { formatActivityLabel } from "./ui-strings-activity.ts";
import type { ActivityKind } from "./ui-strings-activity.ts";

export interface ActivityCounts {
  subagents: number;
  bgTasks: number;
}

function nonNegativeCount(value: number | undefined): number {
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0 ? value : 0;
}

/** Returns live activity counts for one contact, zeroing stopped contacts. */
export function contactActivityCounts(contact?: ContactSession): ActivityCounts {
  if (!contact || stopped(contact)) return { subagents: 0, bgTasks: 0 };
  return {
    subagents: nonNegativeCount(contact.subagent_count),
    bgTasks: nonNegativeCount(contact.background_task_count),
  };
}

/** Sums live activity counts across unique room members using current directory contacts. */
export function sumActivityCounts(members: readonly MemberRef[], contacts: readonly ContactSession[]): ActivityCounts {
  const byKey = new Map(contacts.map((c) => [`${c.host_id}\0${c.session_reply_id}`, c]));
  const seen = new Set<string>();
  let subagents = 0;
  let bgTasks = 0;
  for (const member of members) {
    const key = `${member.host_id}\0${member.session_reply_id}`;
    if (seen.has(key)) continue;
    seen.add(key);
    const counts = contactActivityCounts(byKey.get(key));
    subagents += counts.subagents;
    bgTasks += counts.bgTasks;
  }
  return { subagents, bgTasks };
}

/** Builds compact borderless subagent and background-task count pills that hide when zero. */
export function createActivityBadges(doc: Document, t: Translate, compact = false): { element: HTMLElement; update(counts: ActivityCounts): void } {
  const element = el(doc, "span", compact ? "rc-activity-badges is-compact" : "rc-activity-badges");
  element.hidden = true;

  function makePill(kind: ActivityKind) {
    const pill = el(doc, "span", `rc-activity-badge ${kind === "subagents" ? "is-subagents" : "is-bgtasks"}`);
    pill.dataset.kind = kind;
    pill.hidden = true;
    const count = el(doc, "span", "rc-activity-count");
    pill.append(icon(doc, kind), count);
    return {
      pill,
      set(n: number) {
        if (n <= 0) {
          pill.hidden = true;
          pill.title = "";
          pill.removeAttribute?.("aria-label");
          delete pill.dataset.count;
          setText(count, "");
          return;
        }
        const label = formatActivityLabel(t, kind, n);
        pill.hidden = false;
        pill.title = label;
        pill.setAttribute("aria-label", label);
        pill.dataset.count = String(n);
        setText(count, String(n));
      },
    };
  }

  const subagents = makePill("subagents");
  const bgtasks = makePill("bgtasks");
  element.append(subagents.pill, bgtasks.pill);

  return {
    element,
    update(counts: ActivityCounts) {
      subagents.set(nonNegativeCount(counts.subagents));
      bgtasks.set(nonNegativeCount(counts.bgTasks));
      element.hidden = subagents.pill.hidden && bgtasks.pill.hidden;
    },
  };
}
