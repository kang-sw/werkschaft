import { blobURL, button, el, icon } from './api.ts';
import type { Attachment } from './api.ts';
import { say } from './local-text.ts';
import { byteText } from './mail-archive-trim.ts';
import { safeURL } from './wsext-render.ts';

// Only raster types get a preview. An SVG is a document, so it stays a file.
const raster = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/avif', 'image/bmp']);

const sizeText = (bytes: number): string => bytes > 0 ? byteText(bytes) : '';

// Pending files of one composer, with object URLs that live as long as a chip.
export class PendingFiles {
  readonly host: HTMLElement; readonly remove: (index: number) => void; readonly urls = new Map<File, string>();
  constructor(host: HTMLElement, remove: (index: number) => void) { this.host = host; this.remove = remove; }
  update(files: readonly File[]): void {
    for (const [file, url] of this.urls) if (!files.includes(file)) { URL.revokeObjectURL(url); this.urls.delete(file); }
    this.host.hidden = !files.length; this.host.replaceChildren(...files.map((file, index) => this.chip(file, index)));
  }
  chip(file: File, index: number): HTMLElement {
    const chip = el('span', 'ec-file-chip'); chip.title = file.name;
    if (raster.has(file.type)) {
      let url = this.urls.get(file); if (!url) { url = URL.createObjectURL(file); this.urls.set(file, url); }
      const img = el('img', 'ec-file-thumb'); img.alt = ''; img.src = url; chip.append(img);
    } else { const glyph = el('span', 'ec-file-glyph'); glyph.append(icon('file')); chip.append(glyph); }
    const text = el('span', 'ec-file-text'); text.append(el('span', 'ec-file-name', file.name), el('small', 'ec-muted', byteText(file.size)));
    const drop = button('×', () => this.remove(index), 'ec-file-remove'); drop.title = say('첨부 제거', 'Remove attachment'); drop.setAttribute('aria-label', drop.title + ': ' + file.name);
    chip.append(text, drop); return chip;
  }
  release(): void { for (const url of this.urls.values()) URL.revokeObjectURL(url); this.urls.clear(); }
}

// Files on a clipboard. A copied table or document carries a picture of itself
// next to its text, and there the text is what was meant.
export function clipboardFiles(data: DataTransfer | null): File[] {
  if (!data || data.getData('text/plain')) return [];
  return Array.from(data.files || []);
}
export function dragsFiles(data: DataTransfer | null): boolean { return !!data && Array.from(data.types || []).includes('Files'); }

function fileChip(plugin: string, a: Attachment): HTMLElement {
  const link = a.external_link ? safeURL(a.url || a.ext_ref) : blobURL(plugin, a.ext_ref || 'blob:' + a.blob_id, 'full', true);
  const chip = link === null ? el('span', 'ec-attachment ec-file-card') : el('a', 'ec-attachment ec-file-card');
  const glyph = el('span', 'ec-file-glyph'), text = el('span', 'ec-file-text'); glyph.append(icon('file'));
  text.append(el('span', 'ec-file-name', a.filename)); const size = sizeText(a.size_bytes); if (size) text.append(el('small', 'ec-muted', size));
  chip.append(glyph, text); chip.title = a.filename;
  if (link !== null) {
    const anchor = chip as HTMLAnchorElement; anchor.href = link;
    if (a.external_link) { anchor.target = '_blank'; anchor.rel = 'noopener noreferrer'; } else anchor.download = a.filename;
    chip.append(icon(a.external_link ? 'float' : 'download'));
  }
  return chip;
}
// What an adapter without attachments_in tells about a file it cannot hand over.
function closedChip(a: Attachment): HTMLElement {
  const chip = el('span', 'ec-attachment ec-file-card is-unavailable'), glyph = el('span', 'ec-file-glyph'), text = el('span', 'ec-file-text'); glyph.append(icon('file'));
  text.append(el('span', 'ec-file-name', a.filename), el('small', 'ec-muted', [sizeText(a.size_bytes), say('다운로드 미지원', 'Download unavailable')].filter(Boolean).join(' · ')));
  chip.title = a.filename + '\n' + say('현재 메신저 어댑터가 첨부파일 다운로드를 지원하지 않습니다', 'This adapter does not support attachment downloads yet');
  chip.append(glyph, text); return chip;
}
export function attachmentNode(plugin: string, a: Attachment, canFetch = true): HTMLElement {
  if (!canFetch && !a.external_link) return closedChip(a);
  const image = !a.external_link && (raster.has(a.mime) || (!!a.thumb_ext_ref && a.mime !== 'image/svg+xml'));
  if (!image) return fileChip(plugin, a);
  const ref = a.ext_ref || 'blob:' + a.blob_id, card = el('figure', 'ec-image-card'), open = el('a', 'ec-image-open'), img = el('img', 'ec-image-thumb');
  open.href = blobURL(plugin, ref); open.target = '_blank'; open.rel = 'noopener noreferrer'; open.title = a.filename;
  img.loading = 'lazy'; img.alt = a.filename; img.src = a.thumb_ext_ref ? blobURL(plugin, a.thumb_ext_ref, 'thumbnail') : blobURL(plugin, ref);
  // A thumbnail can be gone while the picture is not. Without either, a file.
  img.onerror = () => { if (a.thumb_ext_ref && a.thumb_ext_ref !== ref && raster.has(a.mime) && !img.dataset.full) { img.dataset.full = '1'; img.src = blobURL(plugin, ref); } else card.replaceWith(fileChip(plugin, a)); };
  open.append(img);
  const caption = el('figcaption', 'ec-image-caption'), save = el('a', 'ec-image-save'); save.href = blobURL(plugin, ref, 'full', true); save.download = a.filename;
  save.title = say('다운로드', 'Download'); save.setAttribute('aria-label', save.title + ': ' + a.filename); save.append(icon('download'));
  caption.append(el('span', 'ec-file-name', a.filename)); const size = sizeText(a.size_bytes); if (size) caption.append(el('small', 'ec-muted', size));
  caption.append(save); card.append(open, caption); return card;
}
