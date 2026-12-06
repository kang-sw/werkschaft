import type { StudioBridge } from "./bridge.ts";
import type { createStudioAuthoringController } from "./authoring-controller.ts";
import { createLimbTransactionController } from "./limb-transaction.ts";
import type { CueIdentity } from "./gizmo.ts";
import { formatLimbOwnerLabel } from "./limb-panel.ts";

/** Keep workspace wiring small; Draft owns preview compilation, locks, and history. */
export function createWorkspaceLimbs(S: StudioBridge, authoring: ReturnType<typeof createStudioAuthoringController>,
  lifecycle: { begin(): void; end(commit?: boolean): void; activeCue(): CueIdentity | null }) {
  return createLimbTransactionController({
    context: () => S.stage?.getAuthorLimbContext?.(),
    document: authoring.getDocument, snapshot: authoring.getDraftDocument,
    activeCue: lifecycle.activeCue,
    time: () => Math.max(0, Math.min(600, Math.floor(S.state.playTime * 1000) / 1000)),
    scope: () => JSON.stringify([S.state.packInfo?.id, S.getSelectedItem()?.key]),
    writable: () => !authoring.actions.state().readOnly && !S.state.playing,
    beginEdit: lifecycle.begin, endEdit: lifecycle.end,
    preview: authoring.previewDocument, restore: authoring.restoreDraftDocument,
    ownerLabel: formatLimbOwnerLabel,
  });
}
