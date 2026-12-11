// The session-usage click spine: the context bar (context-bar-morph.ts)
// announces that the user asked for this session's usage telemetry; the
// session telemetry modal listens on document for the same event. The event
// name and its detail shape are the whole contract between the two.

/** SESSION_USAGE_OPEN_EVENT is dispatched on document with SessionUsageOpenDetail. */
export const SESSION_USAGE_OPEN_EVENT = "ws:session-usage-open";

export interface SessionUsageOpenDetail {
  /** The session whose usage to open (the r-ctx row's data-reply-id). */
  replyId: string;
}

/** dispatchSessionUsageOpen fires the open event on target (normally document). */
export function dispatchSessionUsageOpen(target: EventTarget, replyId: string): boolean {
  const detail: SessionUsageOpenDetail = { replyId };
  return target.dispatchEvent(new CustomEvent<SessionUsageOpenDetail>(SESSION_USAGE_OPEN_EVENT, { detail }));
}
