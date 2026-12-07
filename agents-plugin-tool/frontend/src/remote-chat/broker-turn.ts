import type { ContactSession, TurnStatusEnvelope } from "./types.ts";

/**
 * Merges a `turn_status` frame into a contact session, preserving prior
 * activity counts when omitted and applying updated counts when present.
 */
export function mergeTurnStatusContact(contact: ContactSession, event: TurnStatusEnvelope): ContactSession | undefined {
  const hasCounts = event.subagent_count !== undefined || event.background_task_count !== undefined;
  if (event.status === "turn_ended_no_reply" && !hasCounts) return undefined;
  return {
    ...contact,
    ...(event.status !== "turn_ended_no_reply" ? { turn_state: event.status === "turn_idle" ? "idle" : "busy" } : {}),
    ...(event.subagent_count !== undefined ? { subagent_count: event.subagent_count } : {}),
    ...(event.background_task_count !== undefined ? { background_task_count: event.background_task_count } : {}),
    updated_at: event.ts,
  };
}
