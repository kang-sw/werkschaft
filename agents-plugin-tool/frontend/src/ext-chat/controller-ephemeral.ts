import { tr } from './api.ts';
import type { LiveEvent } from './api.ts';

// The room on screen, as far as these lines need it.
export interface EphemeralPane {
  readonly ephemeral: HTMLElement;
  readonly options: { readonly room: { readonly conversation_ext_id: string } };
}
// What the controller shows. Events for anything else are not its own.
export interface EphemeralScope { plugin: string; workspace: string; caps: ReadonlySet<string> }

// Typing, presence and live read cursors. Each line expires by itself, and
// the timer for that runs only while the controller is active.
export class EphemeralLines {
  readonly lines = new Map<string, { text: string; expires: number; room: string }>(); timer = 0;
  readonly active: () => boolean; readonly pane: () => EphemeralPane | null;
  constructor(active: () => boolean, pane: () => EphemeralPane | null) { this.active = active; this.pane = pane; }

  receive(event: LiveEvent, { plugin, workspace, caps }: EphemeralScope): void {
    const p = event.payload, kind = String(p.kind || ''), pane = this.active() ? this.pane() : null;
    const keys: Record<string, string> = { typing: "js.extchat.typing", presence: "js.extchat.presence", read_cursor_live: "js.extchat.read_live" };
    const cap = kind === 'typing' ? 'typing' : kind === 'presence' ? 'presence' : 'read_receipts';
    if (!pane || !keys[kind] || !caps.has(cap) || plugin !== event.plugin_id || p.workspace_id !== workspace) return;
    if (p.conv_id !== pane.options.room.conversation_ext_id && !(kind === 'presence' && !p.conv_id)) return;
    const expires = Date.parse(String(p.expires_at)); if (!Number.isFinite(expires) || expires <= Date.now()) return;
    const room = String(p.conv_id || '');
    this.lines.set([room, kind, p.ext_user_id].join(':'), { text: tr(keys[kind]!, String(p.ext_user_id || '')), expires, room }); this.render();
  }
  render(): void {
    this.stop(); if (!this.active()) return;
    const now = Date.now(); for (const [key, value] of this.lines) if (value.expires <= now) this.lines.delete(key);
    const pane = this.pane(), rows = [...this.lines.values()];
    if (pane) pane.ephemeral.textContent = rows.filter(v => !v.room || v.room === pane.options.room.conversation_ext_id).map(v => v.text).join(' · ');
    if (rows.length) this.timer = window.setTimeout(() => this.render(), Math.max(1, Math.min(...rows.map(v => v.expires)) - now));
  }
  stop(): void { window.clearTimeout(this.timer); }
  clear(): void { this.lines.clear(); this.stop(); }
}
