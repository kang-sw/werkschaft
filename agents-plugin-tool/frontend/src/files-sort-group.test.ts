import { test } from 'node:test';
import assert from 'node:assert/strict';
import { BUCKETS, DEFAULT_SORT_DIR, nextDetailsSort, normalizeSortSpec, sortEntries, groupByDate, dateBucketKey, formatSize, formatDate, typeLabel } from './files-sort-group.ts';
import type { SortCol, SortDir, SortableEntry } from './files-sort-group.ts';
const stamp = (y: number, m: number, d: number, h = 12) => new Date(y, m - 1, d, h).getTime();
const names = (es: SortableEntry[]) => es.map(e => e.name);
test('all columns cycle and switch; persisted garbage is rejected', () => {
  for (const col of Object.keys(DEFAULT_SORT_DIR) as SortCol[]) {
    const first = nextDetailsSort(null, col);
    assert.deepEqual(first, { col, dir: DEFAULT_SORT_DIR[col] });
    const second = nextDetailsSort(first, col);
    assert.notEqual(second?.dir, first?.dir);
    assert.equal(nextDetailsSort(second, col), null);
    assert.deepEqual(nextDetailsSort(nextDetailsSort(second, col), col), first);
    assert.deepEqual(nextDetailsSort({col: col === 'name' ? 'size' : 'name', dir: 'asc'}, col), first);
    assert.deepEqual(normalizeSortSpec(col, 'asc'), {col, dir:'asc'});
  }
  for (const [col, dir] of [[null,null], ['bogus','asc'], ['name','up'], [{},'desc'], ['__proto__','asc']]) assert.equal(normalizeSortSpec(col,dir), null);
});
test('sort is immutable, natural, folders-first, and missing metadata is last in both directions', () => {
  const es: readonly SortableEntry[] = Object.freeze([{name:'file10',size:10,mtime:10},{name:'file2',size:0,mtime:20},{name:'z',gone:true},{name:'a',size:NaN,mtime:0},{name:'Dir2',dir:true},{name:'Dir1',dir:true}]);
  assert.deepEqual(names(sortEntries(es,null)), names([...es]));
  assert.notEqual(sortEntries(es,null), es);
  assert.deepEqual(names(sortEntries(es,{col:'name',dir:'asc'})), ['Dir1','Dir2','a','file2','file10','z']);
  assert.deepEqual(names(sortEntries([{name:'b'},{name:'A'}],{col:'name',dir:'asc'})), ['A','b']);
  for (const col of Object.keys(DEFAULT_SORT_DIR) as SortCol[]) for (const dir of ['asc','desc'] as SortDir[]) {
    const sorted = sortEntries(es,{col,dir});
    assert.ok(sorted.slice(0,2).every(e=>e.dir));
    if (col === 'size' || col === 'mtime') assert.deepEqual(names(sorted.slice(-2)), ['a','z']);
  }
  assert.equal(es[0]?.name,'file10');
  assert.deepEqual(names(sortEntries([{name:'b',size:1},{name:'a',size:1}],{col:'size',dir:'desc'})), ['a','b']);
  assert.equal(typeLabel({name:'a.tar.gz'}),'GZ');
  assert.equal(typeLabel({name:'x',dir:true},{folder:'D',file:'F'}),'D');
});
test('local calendar ladder prioritizes last week in early month', () => {
  const now = stamp(2026,12,9);
  for (let d=1;d<=5;d++) assert.equal(dateBucketKey(stamp(2026,12,d),now),'last_week');
  for (const d of [6,7]) assert.equal(dateBucketKey(stamp(2026,12,d),now),'earlier_this_week');
  assert.equal(dateBucketKey(stamp(2026,12,8),now),'yesterday');
  const groups = groupByDate([1,5,6,7,8,9].map(d=>({name:String(d),mtime:stamp(2026,12,d)})),null,now);
  assert.ok(!groups.some(g=>g.key==='earlier_this_month'));
  assert.deepEqual(groups.find(g=>g.key==='earlier_this_week')?.items.map(e=>e.name),['6','7']);
});
test('all eight buckets, ascending reversal and unknown last', () => {
  const now = stamp(2026,12,18);
  const dates = [stamp(2026,12,18),stamp(2026,12,17),stamp(2026,12,15),stamp(2026,12,8),stamp(2026,12,1),stamp(2026,11,3),stamp(2026,3,1),stamp(2025,1,1),undefined];
  const es = dates.map((mtime,i)=>({name:String(i),mtime}));
  assert.deepEqual(groupByDate(es,null,now).map(g=>g.key),BUCKETS);
  assert.deepEqual(groupByDate(es,{col:'mtime',dir:'asc'},now).map(g=>g.key),[...BUCKETS.slice(0,-1)].reverse().concat('unknown'));
  for (const mtime of [undefined,null,0,-1,NaN,Infinity]) assert.equal(dateBucketKey(mtime,now),'unknown');
  assert.equal(dateBucketKey(stamp(2027,1,1),now),'today');
});
test('year rollover, Sunday and Monday boundaries', () => {
  assert.equal(dateBucketKey(stamp(2025,12,15),stamp(2026,1,4)),'last_month');
  assert.equal(dateBucketKey(stamp(2025,10,15),stamp(2026,1,4)),'long_ago');
  assert.equal(dateBucketKey(stamp(2026,2,1),stamp(2026,7,18)),'earlier_this_year');
  assert.equal(dateBucketKey(stamp(2026,12,5),stamp(2026,12,6)),'yesterday');
  assert.equal(dateBucketKey(stamp(2026,12,4),stamp(2026,12,6)),'last_week');
  assert.equal(dateBucketKey(stamp(2026,12,6),stamp(2026,12,7)),'yesterday');
  assert.equal(dateBucketKey(stamp(2026,12,5),stamp(2026,12,7)),'last_week');
});
test('formatters preserve zero and local date shape', () => {
  assert.equal(formatSize(0),'0 B'); assert.equal(formatSize(512),'512 B');
  assert.equal(formatSize(1536),'1.5 KB'); assert.equal(formatSize(1048576),'1.0 MB');
  for (const v of [null,undefined,NaN,Infinity]) assert.equal(formatSize(v),'—');
  assert.equal(formatDate(0),'—'); assert.equal(formatDate(null),'—');
  assert.match(formatDate(stamp(2026,12,9,14),'en-US'),/^2026-12-09 2:00 PM$/);
});
