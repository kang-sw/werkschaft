import type { RoomPane } from './chat-view.ts';

// Loads older pages until the message is there, then scrolls to it and focuses
// it. False only if a room that is still current does not have it: one that
// went away in between has nothing to report.
export async function revealMessage(pane: RoomPane, id: string, current: () => boolean): Promise<boolean> {
  for (let i = 0; i < 20 && current() && !pane.rows.some(m => m.ext_msg_id === id) && pane.hasOlder; i++) await pane.load(true);
  if (!current()) return true;
  const node = pane.host.querySelector<HTMLElement>('[data-message="' + CSS.escape(id) + '"]');
  if (!node) return false;
  node.scrollIntoView({ block: 'center' }); node.tabIndex = -1; node.focus({ preventScroll: true }); return true;
}
