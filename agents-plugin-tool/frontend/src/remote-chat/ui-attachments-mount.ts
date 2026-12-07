import { AttachmentViewer } from "./attachments-viewer.ts";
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

/** One viewer per mount: cards and the lightbox share its URL cache; destroy revokes every object URL. */
export function createAttachmentUI(doc: Document, t: Translate, broker: RemoteChatBroker, modals: LightboxHost, fetch?: typeof globalThis.fetch) {
  const viewer = new AttachmentViewer({ host: (id) => broker.store.getHost(id), fetch });
  const lightbox = createLightbox(doc, t, viewer, modals);
  const cards = createAttachmentCards(doc, t, viewer, (descriptor, source) => lightbox.open(descriptor, source));
  const composer = createComposerAttachments(doc, t, { uploads: broker.attachments, hosts: () => broker.listHosts() });
  const approvals = createApprovals(doc, t, { approvals: broker.approvals, hosts: () => broker.listHosts(),
    colors: () => broker.getHostColors(), panel: modals.panel });
  const chat: ChatAttachmentHooks = { cards, composer, banner: approvals.banner() };
  return { chat, listBanner: approvals.banner(), approvals, lightbox, viewer,
    destroy() { lightbox.close(); cards.destroy(); composer.destroy(); approvals.destroy(); viewer.destroy(); } };
}
