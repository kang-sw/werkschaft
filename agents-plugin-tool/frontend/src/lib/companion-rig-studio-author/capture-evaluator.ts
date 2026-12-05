import type { StudioBridge } from "./bridge.ts";
import type { SequenceEvaluator } from "./sequence-capture.ts";
type LegacyClip = { duration_s?: number; loop?: boolean; keyframes?: unknown[] };
type LegacySampler = (clip: unknown, time: number, opts?: { loop: boolean; duration_s: number }) => unknown;
/** The committed asset remains independent of the authoring draft overlay. */
export function createCaptureEvaluator(S: StudioBridge, restore: () => void,
  sample: LegacySampler | undefined = (globalThis as { window?: { WsCompanion?: { vrmClip?: { sampleClip?: LegacySampler } } } }).window?.WsCompanion?.vrmClip?.sampleClip): SequenceEvaluator | undefined {
  const item = S.getSelectedItem(), stage = S.stage;
  if (!item || !stage) return;
  const asset = item.v2Asset, clip = item.clip as unknown as LegacyClip | null;
  let evaluate: (t: number) => void, durationSec: number, loop = false, loopEndSec: number | undefined;
  if (item.kind === "clip-v2" && asset && stage.applyClipV2) {
    durationSec = Math.max(.1, asset.duration || 2); loop = asset.loop !== null && asset.loop !== false;
    if (Array.isArray(asset.loop)) loopEndSec = asset.loop[1] / 1000;
    evaluate = t => stage.applyClipV2!(asset, t, 0);
  } else if (item.kind === "vrma" && item.vrmaLoaded && stage.seekVrma && stage.getVrmaDuration) {
    durationSec = stage.getVrmaDuration(); loop = !!S.state.vrmaPreviewLoop;
    evaluate = t => stage.seekVrma!(t);
  } else if (item.kind === "clip" && clip && sample && stage.applyClipSample) {
    durationSec = Math.max(.1, Number(clip.duration_s) || 2); loop = !!clip.loop;
    evaluate = t => stage.applyClipSample!(sample(clip, t, { loop, duration_s: durationSec }), clip.keyframes?.[S.state.selectedKfIdx] ?? clip.keyframes?.[0] ?? null, false);
  } else return;
  return { durationSec, loop, loopEndSec, evaluate,
    begin() {
      const { playing, playTime, v2Total } = S.state;
      const selectedBone = stage.getSelectedAuthorBone?.();
      S.setPlaying(false);
      return () => {
        S.state.playTime = playTime; S.state.v2Total = v2Total;
        try { restore(); if (selectedBone !== undefined) stage.selectAuthorBone?.(selectedBone); }
        finally { S.setPlaying(playing); }
      };
    },
  };
}
