/** Page event answered by dashboard-stream.js. preventDefault() means the prompt was prefilled. */
export const handoffEvent = 'ws:mail-draft-handoff';

export interface DraftScope { plugin_id: string; workspace_id: string; draft_id: string; source_conversation_ext_id?: string; reply_thread_id?: string; in_reply_to?: string }

/** Hosted session this page shows, or '' on pages without one. */
export function hostedSession(): string { return document.documentElement.dataset.rid || ''; }

/**
 * Prompt naming a draft by ID. The session reads the content through its
 * linked access, so no mail text is copied here. IDs come from the mail
 * provider: JSON keeps one from adding prompt lines of its own.
 */
export function draftPrompt(instruction: string, scope: DraftScope): string {
  return instruction + '\n' + JSON.stringify(Object.fromEntries(Object.entries(scope).filter(([, value]) => !!value)));
}

/** Puts text in the composer of session rid without sending it. False when no composer took it. */
export function prefillSession(rid: string, text: string): boolean {
  return !!rid && !document.dispatchEvent(new CustomEvent(handoffEvent, { cancelable: true, detail: { rid, text } }));
}
