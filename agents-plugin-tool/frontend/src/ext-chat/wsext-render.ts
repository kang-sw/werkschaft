import { blobURL, button, el, tr } from './api.ts';
export interface RenderContext { plugin: string; mention(id: string): void; channel(id: string): void; quote(id: string): void; snippet?(id: string): string }
export interface ExtNode { kind: string; text?: string; ref?: string; alt?: string; width?: number; height?: number; user?: string; label?: string; id?: string; name?: string; size?: number; msg?: string; author?: string; title?: string; subtitle?: string; url?: string; body?: string }
export function safeURL(value: string): string | null {
  const clean = value.replace(/[\u0000-\u0020\u007f]/g,'');
  try { const url = new URL(clean); return ['http:','https:','mailto:'].includes(url.protocol) ? url.href : null; } catch { return null; }
}
export function unescapeText(value: string): string {
  return value.replace(/&(?:amp|lt|gt|quot|apos|#39|#\d+|#x[\da-f]+);/gi, token => {
    const named: Record<string,string> = {'&amp;':'&','&lt;':'<','&gt;':'>','&quot;':'"','&apos;':"'",'&#39;':"'"};
    if (named[token]) return named[token]!;
    const n = token.toLowerCase().startsWith('&#x') ? parseInt(token.slice(3,-1),16) : parseInt(token.slice(2,-1),10);
    return n > 0 && n <= 0x10ffff ? String.fromCodePoint(n) : token;
  });
}
function inline(host: HTMLElement, text: string): void {
  // Bounded, nonrecursive inline Markdown. Raw HTML is always display text.
  const pattern = /\[([^\]\n]{1,2048})\]\(([^\s)]{1,2048})\)|\*\*([^*\n]+)\*\*|\*([^*\n]+)\*|`([^`\n]+)`/g;
  let from = 0;
  for (const match of text.matchAll(pattern)) {
    host.append(document.createTextNode(text.slice(from,match.index)));
    if (match[1]) { const url = safeURL(match[2] || ''); if (url) { const a = el('a','',match[1]); a.href = url; a.target = '_blank'; a.rel = 'noopener noreferrer'; host.append(a); } else host.append(document.createTextNode(match[0])); }
    else host.append(el(match[3] ? 'strong' : match[4] ? 'em' : 'code','',match[3] || match[4] || match[5]));
    from = match.index + match[0].length;
  }
  host.append(document.createTextNode(text.slice(from)));
}
export function markdown(text: string): HTMLElement {
  const host = el('span','ec-markdown'); let code: HTMLPreElement | null = null;
  for (const line of text.split('\n')) {
    if (line.startsWith('```')) { if (code) code = null; else { code = el('pre'); host.append(code); } continue; }
    if (code) { code.append(document.createTextNode(line + '\n')); continue; }
    const heading = /^(#{1,6})\s+(.*)$/.exec(line), list = /^\s*(?:[-*]|\d+\.)\s+(.*)$/.exec(line);
    const block = el(heading ? 'strong' : line.startsWith('> ') ? 'blockquote' : 'span','ec-md-line');
    if (list) block.append(document.createTextNode('• '));
    inline(block,heading?.[2] ?? list?.[1] ?? (line.startsWith('> ') ? line.slice(2) : line)); host.append(block);
  }
  return host;
}
export function parseAST(raw: string): ExtNode[] | null {
  if (!raw || raw.length > 65536) return null;
  try { const ast: unknown = JSON.parse(raw); if (!ast || typeof ast !== 'object') return null;
    const a = ast as {version?: unknown; nodes?: unknown}; if (a.version !== 1 || !Array.isArray(a.nodes) || a.nodes.length > 129) return null;
    return a.nodes.filter((n): n is ExtNode => !!n && typeof n === 'object' && typeof n.kind === 'string');
  } catch { return null; }
}
export function renderNode(node: ExtNode, ctx: RenderContext): HTMLElement {
  const s = (value: unknown): string => typeof value === 'string' ? unescapeText(value) : '';
  const opaque=(value:unknown):string=>typeof value==='string'?value:'';
  switch (node.kind) {
    case 'text': return markdown(s(node.text));
    case 'image': {
      const img = el('img','ec-image'); img.loading = 'lazy'; img.alt = s(node.alt); img.referrerPolicy = 'no-referrer';
      img.src = blobURL(ctx.plugin,opaque(node.ref)); if (node.width) img.width = Math.min(4096,Math.max(1,node.width)); if (node.height) img.height = Math.min(4096,Math.max(1,node.height)); return img;
    }
    case 'mention': return button('@' + (node.label?s(node.label):opaque(node.user)),()=>ctx.mention(opaque(node.user)),'ec-mention');
    case 'channel': return button('#' + (node.label?s(node.label):opaque(node.id)),()=>ctx.channel(opaque(node.id)),'ec-mention');
    case 'file': { const a = el('a','ec-attachment',s(node.name) + (node.size ? ' · ' + Intl.NumberFormat().format(node.size) + ' B' : '')); a.href = blobURL(ctx.plugin,opaque(node.ref),'full',true); a.download = s(node.name); return a; }
    case 'quote': return button([s(node.author),ctx.snippet?.(opaque(node.msg)) || tr("js.extchat.quote")].filter(Boolean).join(' · '),()=>ctx.quote(opaque(node.msg)),'ec-quote');
    case 'card': {
      const card = el('span','ec-card'); card.append(el('strong','',s(node.title)),el('small','',s(node.subtitle)),el('span','',s(node.body)));
      const url = safeURL(opaque(node.url)); if (url) { const a = el('a','',s(node.title)); a.href = url; a.target = '_blank'; a.rel = 'noopener noreferrer'; card.append(a); } return card;
    }
    default: return el('span','',s(node.text));
  }
}
export function renderBody(text: string, ast: string, ctx: RenderContext): HTMLElement {
  const host = el('div','ec-message-body'), nodes = parseAST(ast);
  if (nodes) for (const node of nodes) host.append(renderNode(node,ctx)); else host.append(markdown(text));
  return host;
}
