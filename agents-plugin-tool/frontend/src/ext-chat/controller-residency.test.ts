import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { MailDraftStore } from './mail-draft-store.ts';
import type { ViewSnapshot } from './snapshot.ts';
import { cleanSnapshotCap, ViewResidency } from './controller-residency.ts';

const residency = (open: (workspace: string) => MailDraftStore = () => { throw Error('no store expected'); }, current = ''): ViewResidency => new ViewResidency(open, () => current);
const names = Array.from({ length: cleanSnapshotCap + 2 }, (_, i) => 'w' + i);

test('the oldest clean snapshots go first and dirty ones never do', () => {
  const kept = residency(), save = (workspace: string, dirty = false): void => kept.keepSnapshot(workspace, 'chat', { panes: [], dirty } as unknown as ViewSnapshot);
  save('draft', true); for (const name of names) save(name);
  assert(kept.snapshot('draft', 'chat')); assert.equal(kept.snapshot('w0', 'chat'), undefined); assert.equal(kept.snapshot('w1', 'chat'), undefined);
  // Saving again makes a snapshot the newest.
  save('w2'); save('next'); assert(kept.snapshot('w2', 'chat')); assert.equal(kept.snapshot('w3', 'chat'), undefined);
  assert.equal(kept.snapshots.size, cleanSnapshotCap + 1); assert(kept.hasUnsavedDrafts());
  kept.dropSnapshot('draft', 'chat'); assert(!kept.hasUnsavedDrafts());
});

test('trimming spares the draft stores with unsaved work and the one on screen', () => {
  const disposed: string[] = [];
  const kept = residency(workspace => ({ hasUnsavedDrafts: () => workspace === 'w0', dispose: () => { disposed.push(workspace); } }) as unknown as MailDraftStore, 'w1');
  const first = kept.drafts('w0'); for (const name of names.slice(1)) kept.drafts(name);
  assert.equal(disposed.length, 0); assert.equal(kept.drafts('w0'), first, 'the same store is handed out again');
  kept.drafts('next'); assert.deepEqual(disposed, ['w2']); assert(kept.draftStores.has('w0')); assert(kept.draftStores.has('w1'));
  kept.discard(); assert.equal(kept.draftStores.size, 0); assert(disposed.includes('w0'));
});

test('a send that finishes late no longer counts as a draft in its snapshot', () => {
  const attempt = (id: string) => ({ payload: { client_msg_id: id } }), part = (...ids: string[]) => ({ attempts: ids.map(attempt), composer: { dirty: false } });
  const pane = { ...part('c1'), threads: [part('c2')], openThread: null, dirty: true };
  const kept = residency(); kept.keepSnapshot('w', 'chat', { panes: [pane], dirty: true } as unknown as ViewSnapshot);
  kept.settle('c1', []); assert(kept.hasUnsavedDrafts(), 'the reply in a thread is still on its way');
  kept.settle('c2', []); assert(!kept.hasUnsavedDrafts()); assert.equal(pane.dirty, false);
});
