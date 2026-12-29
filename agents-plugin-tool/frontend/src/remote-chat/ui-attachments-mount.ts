import { AttachmentViewer } from "./attachments-viewer.ts";
import type { AttachmentDiskCache } from "./attachments-disk.ts";
import type { RemoteChatBroker } from "./broker.ts";
import { createApprovals } from "./ui-approvals.ts";
import { createAttachmentCards } from "./ui-attachments.ts";
import type { AttachmentCards } from "./ui-attachments.ts";
import { createComposerAttachments } from "./ui-composer-attachments.ts";
import type { ComposerAttachments } from "./ui-composer-attachments.ts";
import { createLightbox } from "./ui-lightbox.ts";
import type { LightboxHost } from "./ui-lightbox.ts";
import type { Translate } from "./ui-strings.ts";

/** Hooks the chat column consumes; every piece is optional so standalone chat fixtures stay unchanged. */
export interface ChatAttachmentHooks { cards: AttachmentCards; composer: ComposerAttachments; banner?: HTMLElement; }

/** Created before bootstrap awaits, so invalidation does not depend on the first render. */
export function createAttachmentMount(broker: RemoteChatBroker, diskCache?: AttachmentDiskCache, fetch?: typeof globalThis.fetch) {
  const viewer = new AttachmentViewer({ host: (id) => broker.store.getHost(id), diskCache, fetch });
  const pending = new Set<Promise<void>>();
  const stop = broker.subscribeHostInvalidation?.(id => {
    const purge = viewer.purgeHost(id);
    pending.add(purge);
    void purge.then(() => pending.delete(purge), () => pending.delete(purge));
  });
  let destroyed = false;
  return { viewer,
    /** The chat store must remain available to cache opening until these purges settle. */
    settled: async () => { await Promise.allSettled([...pending]); },
    destroy() { if (destroyed) return; destroyed = true; stop?.(); viewer.destroy(); },
  };
}
export type AttachmentMount = ReturnType<typeof createAttachmentMount>;

/** One viewer per mount: cards and the lightbox share its URL cache; destroy revokes every object URL. */
export function createAttachmentUI(doc: Document, t: Translate, broker: RemoteChatBroker, modals: LightboxHost,
  fetch?: typeof globalThis.fetch, mount = createAttachmentMount(broker, undefined, fetch)) {
  const viewer = mount.viewer;
  const lightbox = createLightbox(doc, t, viewer, modals);
  const cards = createAttachmentCards(doc, t, viewer, (descriptor, source) => lightbox.open(descriptor, source));
  const composer = createComposerAttachments(doc, t, { uploads: broker.attachments, hosts: () => broker.listHosts() });
  const approvals = createApprovals(doc, t, { approvals: broker.approvals, hosts: () => broker.listHosts(),
    colors: () => broker.getHostColors(), panel: modals.panel });
  const chat: ChatAttachmentHooks = { cards, composer, banner: approvals.banner() };
  return { chat, listBanner: approvals.banner(), approvals, lightbox, viewer,
    destroy() { lightbox.close(); cards.destroy(); composer.destroy(); approvals.destroy(); mount.destroy(); } };
}
