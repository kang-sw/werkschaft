import type { Attachment } from './api.ts';
import { senderName } from './mail-list-model.ts';
import type { MailMessage } from './mail-list-model.ts';

/** Decoded payload ceiling for retaining inline data:image/*;base64 images. */
export const inlineImageLimitBytes = 2048;

/** How long copy confirmation or failure feedback stays visible before reverting. */
export const copyFeedbackDurationMs = 2000;

interface OmittedImage {
  readonly mime: string;
  readonly bytes: number;
}

const escapeMap: Record<string, string> = {
  '&': '&amp;',
  '<': '&lt;',
  '>': '&gt;',
  '"': '&quot;',
  "'": '&#39;',
};

export function escapeHTML(value: string): string {
  return value.replace(/[&<>"']/g, ch => escapeMap[ch]!);
}

/** ISO-8601 UTC timestamp for parseable dates, otherwise the original text. */
export function formatExportDate(sentAt: string): string {
  if (!sentAt) return '';
  const ms = Date.parse(sentAt);
  return Number.isFinite(ms) ? new Date(ms).toISOString() : sentAt;
}

function formatBytes(bytes: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let n = bytes, unit = 0;
  while (n >= 1024 && unit < units.length - 1) { n /= 1024; unit++; }
  const rounded = unit === 0 ? String(Math.round(n)) : (Math.round(n * 10) / 10).toString();
  return rounded + ' ' + units[unit];
}

function formatOmitted(item: OmittedImage): string {
  return item.mime + '; ' + item.bytes + ' B';
}

function isSpace(code: number): boolean {
  return code === 32 || code === 9 || code === 10 || code === 13 || code === 12;
}

function isTagNameChar(code: number): boolean {
  return (code >= 97 && code <= 122) || (code >= 65 && code <= 90)
    || (code >= 48 && code <= 57) || code === 45;
}

function isIdentChar(code: number): boolean {
  return isTagNameChar(code) || code === 95;
}

function isMimeChar(code: number): boolean {
  return (code >= 97 && code <= 122) || (code >= 48 && code <= 57)
    || code === 46 || code === 43 || code === 45 || code === 47;
}

function isMimeToken(mime: string): boolean {
  const slash = mime.indexOf('/');
  if (slash <= 0 || slash === mime.length - 1 || mime.indexOf('/', slash + 1) >= 0) return false;
  for (let i = 0; i < mime.length; i++) if (!isMimeChar(mime.charCodeAt(i))) return false;
  return true;
}

function base64DecodedBytes(text: string, start: number): number {
  let chars = 0;
  for (let i = start; i < text.length; i++) {
    const code = text.charCodeAt(i);
    if (code === 61 || isSpace(code)) continue;
    chars++;
  }
  return Math.floor((chars * 3) / 4);
}

/** Parses a data:image/*;base64 URI when its decoded payload exceeds 2 KiB. */
function parseLargeDataImage(rawURL: string): OmittedImage | null {
  const url = rawURL.trim();
  if (url.length < 19 || url.slice(0, 11).toLowerCase() !== 'data:image/') return null;
  const comma = url.indexOf(',');
  if (comma < 0) return null;
  const parts = url.slice(5, comma).split(';');
  const mime = parts[0]!.trim().toLowerCase();
  if (!mime.startsWith('image/') || !isMimeToken(mime)) return null;
  if (parts.length < 2 || parts[parts.length - 1]!.trim().toLowerCase() !== 'base64') return null;
  const bytes = base64DecodedBytes(url, comma + 1);
  if (bytes <= inlineImageLimitBytes) return null;
  return { mime, bytes };
}

function decodeBasicEntities(value: string): string {
  if (!value.includes('&')) return value;
  return value.replace(/&(?:quot|apos|amp|lt|gt|#39|#x27|#34|#x22);/gi, entity => {
    switch (entity.toLowerCase()) {
      case '&quot;': case '&#34;': case '&#x22;': return '"';
      case '&apos;': case '&#39;': case '&#x27;': return "'";
      case '&lt;': return '<';
      case '&gt;': return '>';
      case '&amp;': return '&';
      default: return entity;
    }
  });
}

function skipCSSString(css: string, start: number, quote: number): number {
  let i = start + 1;
  while (i < css.length) {
    const code = css.charCodeAt(i);
    if (code === 92) { i += 2; continue; }
    if (code === quote) return i + 1;
    i++;
  }
  return css.length;
}

/**
 * Linear-time scanner over CSS text that replaces url(...) values carrying
 * oversized inline data:image/*;base64 payloads with `none` (optionally
 * annotated with a CSS comment inside <style> elements).
 */
function replaceCSSDataURLs(css: string, omitted: OmittedImage[], annotate: boolean): { value: string; changed: boolean } {
  let out = '', last = 0, i = 0, changed = false;
  while (i < css.length) {
    const ch = css.charCodeAt(i);
    if (ch === 47 && i + 1 < css.length && css.charCodeAt(i + 1) === 42) {
      const end = css.indexOf('*/', i + 2);
      i = end < 0 ? css.length : end + 2;
      continue;
    }
    if ((ch === 117 || ch === 85)
      && i + 4 <= css.length
      && (i === 0 || !isIdentChar(css.charCodeAt(i - 1)))
      && css.slice(i, i + 4).toLowerCase() === 'url(') {
      let j = i + 4;
      while (j < css.length && isSpace(css.charCodeAt(j))) j++;
      if (j >= css.length) break;
      const first = css.charCodeAt(j);
      let url = '', end = -1;
      if (first === 34 || first === 39) {
        const afterQuote = skipCSSString(css, j, first);
        if (afterQuote <= css.length && css.charCodeAt(afterQuote - 1) === first) {
          url = css.slice(j + 1, afterQuote - 1);
          let k = afterQuote;
          while (k < css.length && isSpace(css.charCodeAt(k))) k++;
          if (k < css.length && css.charCodeAt(k) === 41) end = k + 1;
        }
      } else {
        let k = j;
        while (k < css.length) {
          const code = css.charCodeAt(k);
          if (code === 92) { k += 2; continue; }
          if (code === 41) { end = k + 1; url = css.slice(j, k); break; }
          k++;
        }
      }
      if (end > 0) {
        const large = parseLargeDataImage(url);
        if (large) {
          omitted.push(large);
          const replacement = annotate ? 'none /* data-omitted-inline-image: ' + formatOmitted(large) + ' */' : 'none';
          out += css.slice(last, i) + replacement;
          last = end;
          changed = true;
        }
        i = end;
        continue;
      }
      i += 4;
      continue;
    }
    if (ch === 34 || ch === 39) {
      i = skipCSSString(css, i, ch);
      continue;
    }
    i++;
  }
  if (!changed) return { value: css, changed: false };
  return { value: out + css.slice(last), changed: true };
}

/**
 * Splits srcset according to the HTML candidate rules so the comma inside a
 * data: URI header does not split the candidate in half.
 */
function rewriteSrcset(rawValue: string, omitted: OmittedImage[]): { value: string; changed: boolean } {
  const value = decodeBasicEntities(rawValue);
  const kept: string[] = [];
  let i = 0, changed = false;
  while (i < value.length) {
    while (i < value.length && (isSpace(value.charCodeAt(i)) || value.charCodeAt(i) === 44)) i++;
    if (i >= value.length) break;
    const urlStart = i;
    const isData = value.slice(i, i + 5).toLowerCase() === 'data:';
    let sawDataComma = false;
    while (i < value.length && !isSpace(value.charCodeAt(i))) {
      if (value.charCodeAt(i) === 44) {
        if (isData && !sawDataComma) { sawDataComma = true; i++; continue; }
        break;
      }
      i++;
    }
    const url = value.slice(urlStart, i);
    let descStart = i;
    while (i < value.length && value.charCodeAt(i) !== 44) i++;
    const descriptor = value.slice(descStart, i).trim();
    if (i < value.length && value.charCodeAt(i) === 44) i++;
    const large = parseLargeDataImage(url);
    if (large) {
      omitted.push(large);
      changed = true;
    } else {
      kept.push(descriptor ? url + ' ' + descriptor : url);
    }
  }
  return changed ? { value: kept.join(', '), changed: true } : { value: rawValue, changed: false };
}

interface ParsedAttr {
  readonly raw: string;
  readonly lead: string;
  readonly name: string;
  readonly nameLower: string;
  readonly hasValue: boolean;
  readonly quote: string;
  readonly value: string;
}

interface ParsedTag {
  readonly tagLower: string;
  readonly rawTag: string;
  readonly end: number;
  readonly selfClosing: boolean;
  readonly nameEnd: number;
  readonly attrs: readonly ParsedAttr[];
}

function parseOpenTag(html: string, start: number): ParsedTag | null {
  let pos = start + 1;
  while (pos < html.length && isTagNameChar(html.charCodeAt(pos))) pos++;
  if (pos === start + 1) return null;
  const tagLower = html.slice(start + 1, pos).toLowerCase();
  const nameEnd = pos;
  const attrs: ParsedAttr[] = [];
  let selfClosing = false;
  while (pos < html.length) {
    const leadStart = pos;
    while (pos < html.length && isSpace(html.charCodeAt(pos))) pos++;
    const lead = html.slice(leadStart, pos);
    if (pos >= html.length) return null;
    const ch = html.charCodeAt(pos);
    if (ch === 62) {
      return { tagLower, rawTag: html.slice(start, pos + 1), end: pos + 1, selfClosing: false, nameEnd, attrs };
    }
    if (ch === 47 && pos + 1 < html.length && html.charCodeAt(pos + 1) === 62) {
      selfClosing = true;
      return { tagLower, rawTag: html.slice(start, pos + 2), end: pos + 2, selfClosing, nameEnd, attrs };
    }
    const attrStart = pos;
    while (pos < html.length) {
      const c = html.charCodeAt(pos);
      if (isSpace(c) || c === 61 || c === 62 || c === 47) break;
      pos++;
    }
    if (pos === attrStart) { pos++; continue; }
    const name = html.slice(attrStart, pos);
    const nameLower = name.toLowerCase();
    let eqPos = pos;
    while (eqPos < html.length && isSpace(html.charCodeAt(eqPos))) eqPos++;
    if (eqPos < html.length && html.charCodeAt(eqPos) === 61) {
      let valPos = eqPos + 1;
      while (valPos < html.length && isSpace(html.charCodeAt(valPos))) valPos++;
      if (valPos >= html.length) return null;
      const q = html.charCodeAt(valPos);
      let quote = '', value = '', valEnd = valPos;
      if (q === 34 || q === 39) {
        quote = html[valPos]!;
        const closeQuote = html.indexOf(quote, valPos + 1);
        if (closeQuote < 0) return null;
        value = html.slice(valPos + 1, closeQuote);
        valEnd = closeQuote + 1;
      } else {
        while (valEnd < html.length && !isSpace(html.charCodeAt(valEnd)) && html.charCodeAt(valEnd) !== 62) valEnd++;
        value = html.slice(valPos, valEnd);
      }
      attrs.push({ raw: html.slice(attrStart, valEnd), lead, name, nameLower, hasValue: true, quote, value });
      pos = valEnd;
    } else {
      attrs.push({ raw: html.slice(attrStart, pos), lead, name, nameLower, hasValue: false, quote: '', value: '' });
    }
  }
  return null;
}

function rewriteOpenTag(tag: ParsedTag, html: string, start: number): { markup: string; changed: boolean } {
  const omitted: OmittedImage[] = [];
  const emitted: string[] = [];
  let changed = false;
  let existingOmitted = '';
  for (const attr of tag.attrs) {
    if (tag.tagLower === 'img' && attr.hasValue && attr.nameLower === 'src') {
      const large = parseLargeDataImage(decodeBasicEntities(attr.value));
      if (large) { omitted.push(large); changed = true; continue; }
    }
    if (tag.tagLower === 'img' && attr.hasValue && attr.nameLower === 'srcset') {
      const next = rewriteSrcset(attr.value, omitted);
      if (next.changed) {
        changed = true;
        if (next.value) {
          const q = attr.quote || '"';
          emitted.push((attr.lead || ' ') + attr.name + '=' + q + escapeHTML(next.value) + q);
        }
        continue;
      }
    }
    if (attr.hasValue && attr.nameLower === 'style' && attr.value.toLowerCase().includes('url(')) {
      const decoded = decodeBasicEntities(attr.value);
      const next = replaceCSSDataURLs(decoded, omitted, false);
      if (next.changed) {
        changed = true;
        const q = attr.quote || '"';
        emitted.push((attr.lead || ' ') + attr.name + '=' + q + escapeHTML(next.value) + q);
        continue;
      }
    }
    if (attr.nameLower === 'data-omitted-inline-image') {
      existingOmitted = attr.hasValue ? decodeBasicEntities(attr.value) : '';
      continue;
    }
    emitted.push(attr.lead + attr.raw);
  }
  if (!changed) return { markup: tag.rawTag, changed: false };
  const added = omitted.map(formatOmitted).join(', ');
  const combined = existingOmitted && added ? existingOmitted + ', ' + added : (existingOmitted || added);
  if (combined) emitted.push(' data-omitted-inline-image="' + escapeHTML(combined) + '"');
  return { markup: html.slice(start, tag.nameEnd) + emitted.join('') + (tag.selfClosing ? ' />' : '>'), changed: true };
}

function findCloseTag(html: string, from: number, nameLower: string): { start: number; end: number } | null {
  const needle = '</' + nameLower;
  let pos = from;
  while (pos < html.length) {
    const lt = html.indexOf('<', pos);
    if (lt < 0) return null;
    if (lt + needle.length < html.length && html.slice(lt, lt + needle.length).toLowerCase() === needle) {
      let j = lt + needle.length;
      while (j < html.length && isSpace(html.charCodeAt(j))) j++;
      if (j < html.length && html.charCodeAt(j) === 62) return { start: lt, end: j + 1 };
    }
    pos = lt + 1;
  }
  return null;
}

/**
 * Strips inline data:image/*;base64 payloads exceeding 2 KiB from img src,
 * img srcset, style attributes, and style elements in a single linear pass.
 */
export function trimInlineImages(html: string): string {
  if (!html) return '';
  let out = '', last = 0, pos = 0, changed = false;
  while (pos < html.length) {
    const lt = html.indexOf('<', pos);
    if (lt < 0) break;
    if (html.startsWith('<!--', lt)) {
      const end = html.indexOf('-->', lt + 4);
      pos = end < 0 ? html.length : end + 3;
      continue;
    }
    const next = lt + 1 < html.length ? html.charCodeAt(lt + 1) : 0;
    if (next === 47 || next === 33 || next === 63) {
      const gt = html.indexOf('>', lt + 2);
      pos = gt < 0 ? html.length : gt + 1;
      continue;
    }
    const tag = parseOpenTag(html, lt);
    if (!tag) { pos = lt + 1; continue; }
    if (tag.tagLower === 'script' && !tag.selfClosing) {
      const close = findCloseTag(html, tag.end, 'script');
      pos = close ? close.end : html.length;
      continue;
    }
    const rewritten = rewriteOpenTag(tag, html, lt);
    if (tag.tagLower === 'style' && !tag.selfClosing) {
      const close = findCloseTag(html, tag.end, 'style');
      const cssEnd = close ? close.start : html.length;
      const css = replaceCSSDataURLs(html.slice(tag.end, cssEnd), [], true);
      if (rewritten.changed || css.changed) {
        out += html.slice(last, lt) + rewritten.markup + css.value;
        last = cssEnd;
        changed = true;
      }
      pos = close ? close.end : html.length;
      continue;
    }
    if (rewritten.changed) {
      out += html.slice(last, lt) + rewritten.markup;
      last = tag.end;
      changed = true;
    }
    pos = tag.end;
  }
  return changed ? out + html.slice(last) : html;
}

function formatFrom(message: MailMessage): string {
  const name = senderName(message);
  return message.sender_email && message.sender_email !== name
    ? name + ' <' + message.sender_email + '>'
    : name;
}

function formatAttachments(rows: readonly Attachment[] | undefined): string {
  if (!rows?.length) return '';
  return rows.map(a => {
    const label = a.filename || a.url || 'attachment';
    return a.size_bytes ? label + ' (' + formatBytes(a.size_bytes) + ')' : label;
  }).join(', ');
}

/** Builds the sanitized HTML clipboard dump for one message. Never reads Bcc or raw HTML. */
export function exportMessageHTML(message: MailMessage): string {
  const from = formatFrom(message);
  const to = (message.mail_meta?.to || message.recipients || []).join(', ');
  const cc = (message.mail_meta?.cc || []).join(', ');
  const date = formatExportDate(message.sent_at);
  const attachments = formatAttachments(message.attachments);
  const rows: string[] = [
    '      <dt>From</dt><dd>' + escapeHTML(from) + '</dd>',
    '      <dt>To</dt><dd>' + escapeHTML(to) + '</dd>',
  ];
  if (cc) rows.push('      <dt>Cc</dt><dd>' + escapeHTML(cc) + '</dd>');
  rows.push('      <dt>Date</dt><dd>' + escapeHTML(date) + '</dd>');
  if (attachments) rows.push('      <dt>Attachments</dt><dd>' + escapeHTML(attachments) + '</dd>');
  const body = message.body_html_sanitized
    ? trimInlineImages(message.body_html_sanitized)
    : '<pre>' + escapeHTML(message.plain_fallback || message.text_md || '') + '</pre>';
  return [
    '<article data-mail-export="werkschaft">',
    '  <header>',
    '    <h1>' + escapeHTML(message.subject || '') + '</h1>',
    '    <dl>',
    ...rows,
    '    </dl>',
    '  </header>',
    '  <section class="mail-body">',
    '    ' + body,
    '  </section>',
    '</article>',
  ].join('\n');
}

/**
 * Builds the sanitized HTML clipboard dump for a thread, ordered
 * chronologically by sent_at with unparsable dates placed last in their
 * original order.
 */
export function exportThreadHTML(messages: readonly MailMessage[]): string {
  const ordered = messages
    .map((message, index) => {
      const parsed = Date.parse(message.sent_at);
      return { message, index, time: Number.isFinite(parsed) ? parsed : Number.POSITIVE_INFINITY };
    })
    .sort((a, b) => (a.time - b.time) || (a.index - b.index));
  const articles = ordered.map(entry => exportMessageHTML(entry.message));
  return ['<section data-mail-thread-export="werkschaft">', ...articles, '</section>'].join('\n');
}

export interface CopyFeedbackOptions {
  readonly status?: HTMLElement;
  readonly button?: HTMLButtonElement;
  readonly copiedLabel: string;
  readonly failedLabel: string;
  readonly idleLabel?: string;
  /** Skips updating or arming timers once the owning host is detached or inactive. */
  readonly active?: () => boolean;
}

/**
 * Announces copy success or failure only after copyText settles and reverts
 * through a single bounded timer cleared on hide, replacement, or dispose.
 */
export class CopyFeedback {
  private timer = 0;
  private run = 0;
  private disposed = false;
  private readonly opts: CopyFeedbackOptions;

  constructor(opts: CopyFeedbackOptions) {
    this.opts = opts;
    if (opts.status) opts.status.setAttribute('role', 'status');
  }

  trigger(build: () => string, copy: (text: string) => Promise<boolean>): Promise<boolean> {
    if (this.disposed) return Promise.resolve(false);
    // An older result's timer must not cancel this copy while it is pending.
    this.clear();
    const id = ++this.run;
    let payload: string;
    try { payload = build(); } catch { this.show(false, id); return Promise.resolve(false); }
    return copy(payload).then(
      ok => { this.show(ok === true, id); return ok === true; },
      () => { this.show(false, id); return false; },
    );
  }

  clear(): void {
    this.run++;
    if (this.timer) { clearTimeout(this.timer); this.timer = 0; }
    const { status, button, idleLabel } = this.opts;
    if (status) {
      if (status.textContent) status.textContent = '';
      if (status.dataset.copyState) delete status.dataset.copyState;
    }
    if (button) {
      if (button.dataset.copyState) delete button.dataset.copyState;
      if (idleLabel !== undefined) {
        if (button.title !== idleLabel) button.title = idleLabel;
        if (button.getAttribute('aria-label') !== idleLabel) button.setAttribute('aria-label', idleLabel);
      }
    }
  }

  dispose(): void {
    this.disposed = true;
    this.clear();
  }

  private show(ok: boolean, id: number): void {
    if (this.disposed || id !== this.run) return;
    if (this.opts.active && !this.opts.active()) return;
    if (this.timer) { clearTimeout(this.timer); this.timer = 0; }
    const text = ok ? this.opts.copiedLabel : this.opts.failedLabel;
    const state = ok ? 'ok' : 'error';
    const { status, button } = this.opts;
    if (status) {
      status.textContent = text;
      status.dataset.copyState = state;
    }
    if (button) {
      button.dataset.copyState = state;
      button.title = text;
      button.setAttribute('aria-label', text);
    }
    this.timer = window.setTimeout(() => {
      this.timer = 0;
      this.clear();
    }, copyFeedbackDurationMs);
  }
}
