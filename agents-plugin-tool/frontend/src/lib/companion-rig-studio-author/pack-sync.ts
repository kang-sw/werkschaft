import { studioText } from "./inspector.ts";
import type { DrawerMode, StudioBridge, StudioClipAPI } from "./bridge.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { StudioSaveScope } from "./save.ts";

export async function jsonRequest(url: string, body?: unknown, headers?: Record<string, string>): Promise<Record<string, unknown>> {
  const response = await fetch(url, {
    credentials: "same-origin",
    cache: "no-store",
    ...(body === undefined ? (headers ? { headers } : {}) : {
      method: "POST",
      headers: { "Content-Type": "application/json", ...headers },
      body: JSON.stringify(body),
    }),
  });
  const data = await response.json().catch(() => ({})) as Record<string, unknown>;
  if (!response.ok) {
    const err = Object.assign(new Error(String(data.error || "Request failed (" + response.status + ")")),
      response.status === 409 || response.status === 412 ? { reload: true } : {});
    throw err;
  }
  return data;
}

export function resolveInitialTab(bootTab?: string): string {
  const hash = typeof location !== "undefined" && typeof location.hash === "string" ? location.hash : "";
  const match = /(?:#|&)tab=([a-z]+)/i.exec(hash);
  return String(match?.[1] || bootTab || "").toLowerCase();
}

export interface NormalizedV2Entry {
  key: string;
  entry: Record<string, unknown>;
  isSentinel: boolean;
}

export function normalizeV2Entries(manifest: Record<string, unknown>): NormalizedV2Entry[] {
  const v2 = manifest.clips_v2 as {
    actions?: Array<Record<string, unknown>>;
    sentinels?: Record<string, unknown>;
  } | undefined;
  const out: NormalizedV2Entry[] = [];
  const seen = new Set<string>();
  for (const raw of v2?.actions ?? []) {
    const key = String(raw?.key || "");
    if (!key || seen.has(key)) continue;
    seen.add(key);
    out.push({ key, entry: raw, isSentinel: false });
  }
  if (v2?.sentinels && typeof v2.sentinels === "object") {
    for (const [key, raw] of Object.entries(v2.sentinels)) {
      if (!key || seen.has(key)) continue;
      seen.add(key);
      const entry: Record<string, unknown> = typeof raw === "string"
        ? { key, file: raw }
        : (raw && typeof raw === "object" ? { key, ...(raw as Record<string, unknown>) } : { key });
      out.push({ key, entry, isSentinel: true });
    }
  }
  return out;
}

export interface ReconcileContext {
  S: StudioBridge;
  api: StudioClipAPI;
  packURL: () => string;
  getGeneration: () => number;
  applyEvent: (data: Record<string, unknown>, invalid?: boolean) => Promise<void>;
  refresh: () => void;
}

// (1994) Reconcile inspects BOTH clips_v2.actions AND clips_v2.sentinels,
// upgrades migrated legacy entries, and adopts updated catalog metadata.
export async function reconcilePackManifest(ctx: ReconcileContext): Promise<void> {
  const { S, api } = ctx;
  const { state, history } = S;
  const gen = ctx.getGeneration();
  const id = state.packInfo!.id;
  let epoch = state.revEpoch ?? 0;
  let revision = state.rev;
  const valid = () => gen === ctx.getGeneration() && state.packInfo?.id === id && state.rev === revision && (state.revEpoch ?? 0) === epoch;
  const catalog = await jsonRequest("/api/companion/packs");
  if (!valid()) return;
  const packs = catalog.packs as { id: string; rev: string }[];
  const foundPack = packs.find(p => p.id === state.packInfo?.id);
  if (foundPack?.rev) { state.rev = revision = foundPack.rev; state.revEpoch = ++epoch; }
  const manifest = await jsonRequest(ctx.packURL() + "/pack.json?rev=" + encodeURIComponent(state.rev));
  if (!valid()) return;
  state.manifest = manifest;
  const entries = normalizeV2Entries(manifest);
  const v2Keys = new Set(entries.map(e => e.key));
  let changedAny = false;
  for (const { key, entry, isSentinel } of entries) {
    if (!valid()) return;
    const existing = state.items.get(key);
    if (existing?.dirty) continue;
    const asset = await api.open({ id, rev: state.rev, manifest }, key);
    if (!valid()) return;
    const cur = state.items.get(key);
    if (cur?.dirty) continue;
    const migratedLegacy = !!cur && cur.kind !== "clip-v2";
    if (cur && cur.kind === "clip-v2" && !cur.clip) {
      cur.clip = asset.document; cur.v2Asset = asset;
      cur.rawEntry = entry;
      cur.description = String(entry.description || "");
      cur.expose_to_agent = !!entry.expose;
      if (isSentinel) cur.isSentinel = true;
      history.recordSavedItem(cur);
      changedAny = true;
      continue;
    }
    const bytesChanged = migratedLegacy || JSON.stringify(cur?.clip) !== JSON.stringify(asset.document);
    if (bytesChanged) {
      await ctx.applyEvent({ key, clip: asset.document, source: "reconnect", isSentinel });
      if (!valid()) return;
      changedAny = true;
    }
    const item = state.items.get(key);
    if (item && !item.dirty && (bytesChanged || JSON.stringify(item.rawEntry) !== JSON.stringify(entry) || (isSentinel && !item.isSentinel))) {
      item.rawEntry = entry;
      item.description = String(entry.description || "");
      item.expose_to_agent = !!entry.expose;
      if (isSentinel) item.isSentinel = true;
      history.recordSavedItem(item);
      changedAny = true;
    }
  }
  const legacyDeclared = new Set<string>();
  const rawClips = manifest.clips as Record<string, unknown> | undefined;
  if (rawClips && typeof rawClips === "object" && !Array.isArray(rawClips)) {
    for (const k of Object.keys(rawClips)) legacyDeclared.add(k);
  }
  const rawSentinels = manifest.sentinels as Record<string, unknown> | undefined;
  if (rawSentinels && typeof rawSentinels === "object" && !Array.isArray(rawSentinels)) {
    for (const [k, raw] of Object.entries(rawSentinels)) {
      if (raw && (typeof raw === "object" || typeof raw === "string")) legacyDeclared.add(k);
    }
  }
  const rawActions = manifest.actions as Array<{ key?: string }> | undefined;
  if (Array.isArray(rawActions)) {
    for (const a of rawActions) if (a?.key) legacyDeclared.add(String(a.key));
  }
  for (const [k, it] of state.items) {
    if ((it.kind === "clip" || it.kind === "vrma") && !it.dirty && !legacyDeclared.has(k) && !v2Keys.has(k)) {
      state.items.delete(k);
      changedAny = true;
    }
  }
  if (changedAny) ctx.refresh();
}

export interface ClipMutationContext {
  S: StudioBridge;
  editable: () => boolean;
  packURL: () => string;
  getGeneration: () => number;
  flush: (scope?: StudioSaveScope) => Promise<void>;
  reconcile: () => Promise<void>;
  setDrawerMode: (mode: DrawerMode) => void;
  setConvertWarnings: (warnings: string[], key?: string) => void;
  flashItem: (key: string) => void;
}

export async function convertV1Clip(ctx: ClipMutationContext, key: string): Promise<void> {
  const { S } = ctx;
  const { state } = S;
  if (!state.packInfo || !ctx.editable()) return;
  const packId = state.packInfo.id;
  const url = ctx.packURL();
  const gen = ctx.getGeneration();
  const initialRev = state.rev || "";
  const stale = () => gen !== ctx.getGeneration() || state.packInfo?.id !== packId;

  await ctx.flush("v2");
  if (stale() || !ctx.editable()) return;

  const rev = state.rev || initialRev;
  const epoch = state.revEpoch ?? 0;
  let data: Record<string, unknown>;
  try {
    data = await jsonRequest(
      url + "/clips-v2/" + encodeURIComponent(key) + "/convert-v1",
      {},
      { "If-Match": '"' + rev + '"' },
    );
  } catch (err) {
    if (stale()) return;
    throw err;
  }
  if (stale()) return;

  const nextRev = (data.pack as { rev?: string } | undefined)?.rev;
  if (nextRev && (state.revEpoch ?? 0) === epoch) {
    state.rev = nextRev;
    state.revEpoch = epoch + 1;
  }
  const warnings = Array.isArray(data.warnings) ? data.warnings.map(String) : [];
  await ctx.reconcile();
  if (stale()) return;
  await S.selectClip(key, { focusTimeline: true });
  if (stale()) return;
  ctx.setDrawerMode("timeline-v2");
  ctx.setConvertWarnings(warnings, key);
  ctx.flashItem(key);
  S.notifyBroadcast?.();
  S.showToast(warnings.length
    ? studioText("js.companion.rig_studio.toast.converted_warn", key, warnings.length)
    : studioText("js.companion.rig_studio.toast.converted", key));
}

export async function createNewV2Clip(ctx: ClipMutationContext, key: string): Promise<void> {
  const { S } = ctx;
  const { state } = S;
  if (!state.packInfo || !ctx.editable()) return;
  const packId = state.packInfo.id;
  const url = ctx.packURL();
  const gen = ctx.getGeneration();
  const initialRev = state.rev || "";
  const stale = () => gen !== ctx.getGeneration() || state.packInfo?.id !== packId;

  await ctx.flush("v2");
  if (stale() || !ctx.editable()) return;

  const rev = state.rev || initialRev;
  const epoch = state.revEpoch ?? 0;
  const starter: ClipV2Document = {
    schema: "ws-companion-clip/v2",
    key,
    dur: 2,
    loop: [0, 2],
    steps: [["at", 0], ["mark", "start"], ["expr", "neutral", 0]],
  };
  let resp: Response;
  try {
    resp = await fetch(url + "/clips-v2/" + encodeURIComponent(key), {
      method: "PUT",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", "If-Match": '"' + rev + '"' },
      body: JSON.stringify({ clip: starter, entry: { key, description: "", expose: false, loop: true, duration_s: 2 } }),
    });
  } catch (err) {
    if (stale()) return;
    throw err;
  }
  const data = await resp.json().catch(() => ({})) as Record<string, unknown>;
  if (stale()) return;
  if (!resp.ok) throw new Error(String(data.error || "Create failed (" + resp.status + ")"));
  const nextRev = (data.pack as { rev?: string } | undefined)?.rev;
  if (nextRev && (state.revEpoch ?? 0) === epoch) {
    state.rev = nextRev;
    state.revEpoch = epoch + 1;
  }
  await ctx.reconcile();
  if (stale()) return;
  await S.selectClip(key, { focusTimeline: true });
  if (stale()) return;
  ctx.setDrawerMode("timeline-v2");
  ctx.flashItem(key);
  S.notifyBroadcast?.();
  S.showToast(studioText("js.companion.rig_studio.toast.created", key));
}
