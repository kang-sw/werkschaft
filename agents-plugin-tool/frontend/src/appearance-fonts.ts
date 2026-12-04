export const FONT_AREAS = ['ui', 'chat', 'code', 'term', 'messenger'] as const;
export type FontArea = typeof FONT_AREAS[number];
type Fonts = Partial<Record<FontArea, string>>;
export const FONTS_STORAGE_KEY = 'ws_dashboard_fonts';
export const FONT_VALUE_MAX = 256;

export function sanitizeFontFamily(value: unknown): string {
  if (typeof value !== 'string') return '';
  const trimmed = value.trim();
  return trimmed.length > FONT_VALUE_MAX || /[;{}<]|url\(/i.test(trimmed) ? '' : trimmed;
}
function validFonts(value: unknown): Fonts {
  const result: Fonts = {};
  if (!value || typeof value !== 'object' || Array.isArray(value)) return result;
  for (const area of FONT_AREAS) {
    const family = sanitizeFontFamily((value as Record<string, unknown>)[area]);
    if (family) result[area] = family;
  }
  return result;
}
export function parseFonts(raw: string | null | undefined): Fonts {
  try { return validFonts(JSON.parse(raw ?? 'null')); } catch { return {}; }
}
export function serializeFonts(prefs: Fonts): string { return JSON.stringify(validFonts(prefs)); }
export function readFonts(storage?: Pick<Storage, 'getItem'>): Fonts {
  try { return parseFonts((storage ?? window.localStorage).getItem(FONTS_STORAGE_KEY)); } catch { return {}; }
}
export function writeFonts(prefs: Fonts, storage?: Pick<Storage, 'setItem'>): boolean {
  try { (storage ?? window.localStorage).setItem(FONTS_STORAGE_KEY, serializeFonts(prefs)); return true; } catch { return false; }
}
export function applyFonts(prefs: Fonts, root: { style: { setProperty(name: string, value: string): void; removeProperty(name: string): unknown } }): void {
  for (const area of FONT_AREAS) {
    const value = sanitizeFontFamily(prefs[area]);
    if (value) root.style.setProperty('--ws-font-' + area, value);
    else root.style.removeProperty('--ws-font-' + area);
  }
}
export function uniqueFamilies(fonts: Iterable<{ family: string }>): string[] {
  return [...new Set(Array.from(fonts, font => font.family))].sort((a, b) => a.localeCompare(b));
}
export function fuzzyFilter(query: string, candidates: readonly string[], limit = Infinity): string[] {
  const q = query.toLowerCase();
  if (!q) return candidates.slice(0, Math.max(0, limit));
  const matches: { value: string; rank: number; span: number; start: number; order: number }[] = [];
  candidates.forEach((value, order) => {
    const text = value.toLowerCase();
    const contiguous = text.indexOf(q);
    let span = Infinity, start = Infinity;
    // Examine every possible start so repeated letters cannot hide a tighter match.
    for (let first = 0; first < text.length; first++) {
      if (text[first] !== q[0]) continue;
      let end = first, i = 1;
      for (; i < q.length; i++) {
        end = text.indexOf(q[i]!, end + 1);
        if (end < 0) break;
      }
      if (i === q.length && end - first < span) { span = end - first; start = first; }
    }
    if (span !== Infinity) matches.push({ value, rank: contiguous === 0 ? 0 : contiguous > 0 ? 1 : 2, span, start, order });
  });
  matches.sort((a, b) => a.rank - b.rank || a.span - b.span || a.start - b.start || a.order - b.order);
  return matches.slice(0, Math.max(0, limit)).map(match => match.value);
}
export const MESSENGER_PRESETS = ['default', 'butter', 'skyline', 'channel', 'mint', 'forest'] as const;
export type MessengerPreset = typeof MESSENGER_PRESETS[number];
export function normalizeMessengerPreset(id: unknown): MessengerPreset {
  return MESSENGER_PRESETS.find(preset => preset === id) ?? 'default';
}
type FontWindow = { queryLocalFonts?: () => Promise<Iterable<{ family: string }>> };
let localFamilies: Promise<string[] | null> | undefined;
export function loadLocalFamilies(win?: FontWindow): Promise<string[] | null> {
  localFamilies ??= Promise.resolve().then(async () => {
    try {
      const target = win ?? window as FontWindow;
      return typeof target.queryLocalFonts === 'function' ? uniqueFamilies(await target.queryLocalFonts()) : null;
    } catch { return null; }
  });
  return localFamilies;
}
export function resetLocalFamiliesCacheForTest(): void { localFamilies = undefined; }
