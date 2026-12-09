export type SortCol = 'name' | 'mtime' | 'type' | 'size';
export type SortDir = 'asc' | 'desc';
export interface SortSpec { col: SortCol; dir: SortDir }
export interface SortableEntry { name: string; dir?: boolean; link?: boolean; gone?: boolean; size?: number | null; mtime?: number | null }
export interface TypeLabels { folder: string; file: string }
export type BucketKey = 'today' | 'yesterday' | 'earlier_this_week' | 'last_week' | 'earlier_this_month' | 'last_month' | 'earlier_this_year' | 'long_ago' | 'unknown';
export const DEFAULT_SORT_DIR: Readonly<Record<SortCol, SortDir>> = Object.freeze({name:'asc',mtime:'desc',type:'asc',size:'desc'});
export const BUCKETS: readonly BucketKey[] = Object.freeze(['today','yesterday','earlier_this_week','last_week','earlier_this_month','last_month','earlier_this_year','long_ago','unknown']);
export function normalizeSortSpec(col: unknown, dir: unknown): SortSpec | null {
  return (col === 'name' || col === 'mtime' || col === 'type' || col === 'size') && (dir === 'asc' || dir === 'desc') ? {col,dir} : null;
}
export function nextDetailsSort(current: SortSpec | null, col: SortCol): SortSpec | null {
  const dir = DEFAULT_SORT_DIR[col];
  if (current?.col !== col) return {col,dir};
  return current.dir === dir ? {col,dir:dir === 'asc' ? 'desc' : 'asc'} : null;
}
export function typeLabel(e: SortableEntry, labels: TypeLabels = {folder:'Folder',file:'File'}): string {
  return e.dir ? labels.folder : e.name.includes('.') ? e.name.slice(e.name.lastIndexOf('.')+1).toUpperCase() : labels.file;
}
const collators = new Map<string, Intl.Collator>();
const formatters = new Map<string, Intl.DateTimeFormat>();
function localeKey(locale?: string | readonly string[]): string { return JSON.stringify(locale) ?? ''; }
function collator(locale?: string | readonly string[]): Intl.Collator {
  const key = localeKey(locale);
  let value = collators.get(key);
  if (!value) { value = new Intl.Collator(locale, {sensitivity:'base',numeric:true}); collators.set(key,value); }
  return value;
}
function finite(n: unknown): n is number { return typeof n === 'number' && Number.isFinite(n); }
function dated(n: unknown): n is number { return finite(n) && n > 0; }
export function sortEntries<T extends SortableEntry>(entries: readonly T[], spec: SortSpec | null, locale?: string | readonly string[], labels?: TypeLabels): T[] {
  const out = [...entries];
  if (!spec) return out;
  const coll = collator(locale);
  const name = (a: T,b: T) => coll.compare(a.name,b.name) || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
  const sign = spec.dir === 'asc' ? 1 : -1;
  return out.sort((a,b) => {
    if (!!a.dir !== !!b.dir) return a.dir ? -1 : 1;
    if (spec.col === 'name') return sign * name(a,b);
    if (spec.col === 'type') return sign * coll.compare(typeLabel(a,labels),typeLabel(b,labels)) || name(a,b);
    const av = a[spec.col], bv = b[spec.col];
    const valid = spec.col === 'mtime' ? dated : finite;
    if (!valid(av)) return valid(bv) ? 1 : name(a,b);
    if (!valid(bv)) return -1;
    return sign * (av-bv) || name(a,b);
  });
}
export function dateBucketKey(mtimeMs: number | null | undefined, nowMs = Date.now()): BucketKey {
  if (!dated(mtimeMs)) return 'unknown';
  const now = new Date(nowMs), y = now.getFullYear(), m = now.getMonth(), d = now.getDate();
  // Calendar constructors preserve local midnight across DST changes.
  const boundaries = [new Date(y,m,d),new Date(y,m,d-1),new Date(y,m,d-now.getDay()),new Date(y,m,d-now.getDay()-7),new Date(y,m,1),new Date(y,m-1,1),new Date(y,0,1)];
  for (let i=0;i<boundaries.length;i++) if (mtimeMs >= boundaries[i]!.getTime()) return BUCKETS[i]!;
  return 'long_ago';
}
export interface DateGroup<T> { key: BucketKey; items: T[] }
export function groupByDate<T extends SortableEntry>(entries: readonly T[], spec: SortSpec | null, nowMs = Date.now(), locale?: string | readonly string[], labels?: TypeLabels): DateGroup<T>[] {
  const groups = new Map<BucketKey,T[]>();
  for (const entry of sortEntries(entries,spec,locale,labels)) {
    const key = dateBucketKey(entry.mtime,nowMs);
    const items = groups.get(key) ?? []; items.push(entry); groups.set(key,items);
  }
  const keys = BUCKETS.slice(0,-1);
  if (spec?.col === 'mtime' && spec.dir === 'asc') keys.reverse();
  keys.push('unknown');
  return keys.filter(key=>groups.has(key)).map(key=>({key,items:groups.get(key)!}));
}
export function formatSize(size: number | null | undefined): string {
  if (!finite(size)) return '—';
  if (size < 1024) return `${size} B`;
  const units = ['KB','MB','GB','TB']; let value = size/1024, i = 0;
  while (value >= 1024 && i < units.length-1) { value /= 1024; i++; }
  return `${value.toFixed(1)} ${units[i]}`;
}
export function formatDate(mtimeMs: number | null | undefined, locale?: string | readonly string[]): string {
  if (!dated(mtimeMs)) return '—';
  const d = new Date(mtimeMs);
  const key = localeKey(locale);
  let formatter = formatters.get(key);
  if (!formatter) { formatter = new Intl.DateTimeFormat(locale,{hour:'numeric',minute:'2-digit'}); formatters.set(key,formatter); }
  const pad = (n: number) => String(n).padStart(2,'0');
  return `${d.getFullYear()}-${pad(d.getMonth()+1)}-${pad(d.getDate())} ${formatter.format(d)}`;
}
