import type { DrawerMode, StudioBridge, StudioItem } from "./bridge.ts";
import { jsonRequest } from "./pack-sync.ts";

export interface SentinelSeederOptions {
  readonly S: StudioBridge;
  readonly editable: () => boolean;
  readonly packURL: () => string;
  readonly getGeneration: () => number;
  readonly flush: () => Promise<void>;
  readonly reconcile: () => Promise<void>;
  readonly setDrawerMode: (mode: DrawerMode) => void;
  readonly createNewV2: (key: string) => Promise<unknown>;
  readonly flashItem: (key: string) => void;
  readonly onError: (error: unknown) => void;
}

export function createSentinelSeeder(options: SentinelSeederOptions): (item: StudioItem) => Promise<boolean> {
  let seeding = false;
  return async item => {
    if (!item || !options.S.state.packInfo || !options.editable() || seeding) return false;
    const packId = options.S.state.packInfo.id;
    const url = options.packURL();
    const generation = options.getGeneration();
    const stale = () => generation !== options.getGeneration() || options.S.state.packInfo?.id !== packId;
    const seeds = (globalThis as { window?: { WsCompanion?: { rigStudio?: { SENTINEL_STD_SEED?: Record<string, string> } } } })
      .window?.WsCompanion?.rigStudio?.SENTINEL_STD_SEED;
    const stdRef = seeds?.[item.key];
    seeding = true;
    try {
      if (stdRef) {
        await options.flush();
        if (stale() || !options.editable()) return false;
        const epoch = options.S.state.revEpoch ?? 0;
        const result = await jsonRequest(url + "/clips-v2/unpack", { refs: [stdRef], sentinel: item.key, overwrite: false });
        if (stale()) return false;
        const skipped = Array.isArray(result.skipped)
          ? result.skipped as Array<{ ref?: string; key?: string; reason?: string }>
          : [];
        const unpacked = Array.isArray(result.unpacked) ? result.unpacked.map(String) : [];
        if (skipped.length > 0) throw new Error(String(skipped[0]?.reason || "Sentinel seed skipped"));
        if (!unpacked.includes(item.key)) throw new Error("Sentinel override was not unpacked: " + item.key);
        const nextRev = (result.pack as { rev?: string } | undefined)?.rev;
        if (nextRev && (options.S.state.revEpoch ?? 0) === epoch) {
          options.S.state.rev = nextRev;
          options.S.state.revEpoch = epoch + 1;
        }
        await options.reconcile();
        if (stale()) return false;
        await options.S.selectClip(item.key, { focusTimeline: true });
        if (stale()) return false;
        options.setDrawerMode("timeline-v2");
        options.flashItem(item.key);
        options.S.notifyBroadcast?.();
        return true;
      }
      await options.createNewV2(item.key);
      return !stale();
    } catch (error) {
      if (!stale()) options.onError(error);
      return false;
    } finally {
      seeding = false;
    }
  };
}
