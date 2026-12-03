// Drives Rig Studio's own clip selection and transport for the simulator's
// intent player, and hands the Studio back as the owner left it.
//
// All stage work runs on one chain, so a late clip load can never land after
// the restore that cancelled it. The owner's selection, playhead, and play
// state are captured before the first simulator clip and restored when the
// playback ends or is stopped, unless the owner picked a clip themselves in
// the meantime (manual()), in which case their choice stands.

import type { PlayerDeps } from "./sm-stage-player.ts";

export type StageSnapshot = { key: string; playTime: number; v2Total: number; playing: boolean };

/** The slice of the Studio the driver touches. */
export type StageSurface = {
  /** Whether name is a pack clip or a std library ref the Studio can open. */
  has(name: string): boolean;
  /** Selects key (opening a std ref as a read-only preview). */
  open(key: string): Promise<void>;
  snapshot(): StageSnapshot;
  selectedKey(): string;
  /** Sets the playhead and re-evaluates the pose. */
  seek(playTime: number, v2Total: number): void;
  play(on: boolean): void;
  /** True while the owner is mid-edit (a gizmo drag); the stage is not ours then. */
  busy(): boolean;
};

export type StageDriver = {
  deps: PlayerDeps;
  /**
   * A selection event from the Studio, with the key now selected. True when the
   * owner caused it, so playback must stop; false for the driver's own open.
   */
  manual(selectedKey?: string): boolean;
};

/**
 * Opens key for the stage. Any item already in the pack (v2, legacy v1, a
 * file-less builtin sentinel) is selected in place so unsaved edits survive;
 * only a std library ref, which has no item yet, opens as a read-only preview.
 */
export function openForStage(
  inPack: (key: string) => boolean, selectClip: (key: string) => Promise<void>, previewStd: (ref: string) => Promise<void>,
): (key: string) => Promise<void> {
  return key => inPack(key) ? selectClip(key) : previewStd(key);
}

export function createStageDriver(surface: StageSurface, after: PlayerDeps["after"]): StageDriver {
  let epoch = 0;
  /** Advances only on an owner pick, so a queued restore can tell it was superseded. */
  let manualEpoch = 0;
  let saved: StageSnapshot | null = null;
  let chain: Promise<unknown> = Promise.resolve();
  /** The clip the driver is opening right now; the Studio reports that selection as an event too. */
  let ownKey: string | null = null;

  const queue = <T>(fn: () => Promise<T>): Promise<T> => {
    const run = chain.then(fn);
    chain = run.catch(() => undefined);
    return run;
  };
  async function select(key: string): Promise<void> {
    ownKey = key;
    try {
      await surface.open(key);
    } finally {
      ownKey = null;
    }
  }

  return {
    deps: {
      resolve: names => surface.busy() ? null : names.find(name => surface.has(name)) ?? null,
      start(key) {
        const mine = epoch;
        return queue(async () => {
          if (mine !== epoch || surface.busy()) return;
          saved ??= surface.snapshot();
          await select(key);
          // Cancelled while the clip loaded: the restore queued behind us takes over.
          if (mine !== epoch || surface.busy()) return;
          surface.seek(0, 0);
          surface.play(true);
        });
      },
      halt() {
        epoch++;
        const owner = saved;
        saved = null;
        const picked = manualEpoch;
        void queue(async () => {
          // Mid-drag the stage is the owner's: nothing is switched back under their pointer.
          if (!owner || surface.busy() || picked !== manualEpoch) return;
          if (owner.key && surface.selectedKey() !== owner.key) {
            await select(owner.key);
            // The owner picked a clip while the restore loaded: their choice stands.
            if (picked !== manualEpoch || surface.busy()) return;
          }
          surface.seek(owner.playTime, owner.v2Total);
          surface.play(owner.playing);
        }).catch(() => undefined);
      },
      after,
    },
    manual(selectedKey) {
      if (ownKey !== null && selectedKey === ownKey) return false;
      // The owner's pick stands: nothing to restore, and queued starts die.
      saved = null;
      epoch++;
      manualEpoch++;
      return true;
    },
  };
}
