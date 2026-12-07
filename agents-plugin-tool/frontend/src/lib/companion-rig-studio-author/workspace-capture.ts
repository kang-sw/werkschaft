import { beginCaptureBusy } from "./capture-busy.ts";
import type { StudioBridge } from "./bridge.ts";
import { createCaptureEvaluator } from "./capture-evaluator.ts";
import type { SequenceEvaluator } from "./sequence-capture.ts";

export interface WorkspaceCaptureHooks {
  refresh(): void;
  pose(): void;
}

/**
 * Binds the capture evaluator to workspace refresh/pose hooks while keeping
 * cue gizmo attachment intact when no author bone was selected.
 */
export function createWorkspaceCaptureEvaluator(
  S: StudioBridge,
  hooks: WorkspaceCaptureHooks,
): SequenceEvaluator | undefined {
  const evaluator = createCaptureEvaluator(S, () => {
    hooks.refresh();
    hooks.pose();
  });
  if (!evaluator) return undefined;
  return {
    ...evaluator,
    begin() {
      const selectedBone = S.stage?.getSelectedAuthorBone?.();
      const idle = beginCaptureBusy();
      let finish: () => void;
      try { finish = evaluator.begin(); } catch (error) { idle(); throw error; }
      return () => {
        try {
          finish();
          // Real stage-gizmos selectAuthorBone(null) clears authorStage after restore();
          // re-run pose() so cue gizmo attachment survives when no bone was selected.
          if (selectedBone === null) hooks.pose();
        } finally { idle(); }
      };
    },
  };
}
