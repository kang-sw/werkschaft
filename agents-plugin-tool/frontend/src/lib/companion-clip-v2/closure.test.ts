import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { loadClipClosure } from "./closure.ts";
import type { ClipSource } from "./closure.ts";

interface ClosureCase {
  name: string;
  root: string;
  v2: Record<string, string>;
  v1?: Record<string, string>;
  std?: Record<string, string>;
  wantSources?: Record<string, ClipSource>;
  error?: string;
}

const corpus = JSON.parse(readFileSync(new URL(
  "../../../../internal/wsdashboard/testdata/companion-clip-v2-conformance.json",
  import.meta.url,
), "utf8")) as { closure: ClosureCase[] };

for (const fixture of corpus.closure) {
  test(`clip closure: ${fixture.name}`, async () => {
    const reads = new Map<string, number>();
    const loading = loadClipClosure(fixture.root, async (source, ref) => {
      const request = `${source}:${ref}`;
      reads.set(request, (reads.get(request) ?? 0) + 1);
      const clips = fixture[source];
      return clips && Object.hasOwn(clips, ref) ? clips[ref] : undefined;
    });
    if (fixture.error) {
      await assert.rejects(loading, error => error instanceof Error && error.message.includes(fixture.error!));
      return;
    }
    const closure = await loading;
    const sources = Object.fromEntries([...closure.clips].filter(([ref]) => ref !== fixture.root)
      .map(([ref, clip]) => [ref, clip.source]));
    assert.deepEqual(sources, fixture.wantSources ?? {});
    assert.ok([...reads.values()].every(count => count === 1));
  });
}
