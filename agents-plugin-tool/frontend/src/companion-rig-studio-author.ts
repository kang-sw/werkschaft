// Studio-only authoring contracts; the shared playback entry stays independent.
export { extractNumericLiterals, patchNumericLiteral, formatASTPath } from "./lib/companion-rig-studio-author/numbers.ts";
export type { NumericLiteral, NumericUnit } from "./lib/companion-rig-studio-author/numbers.ts";
export type { ASTPath } from "./lib/companion-rig-studio-author/ast.ts";
export { groupTimeline, selectTimelineGroup } from "./lib/companion-rig-studio-author/timeline.ts";
export type { TimelineCue, TimelineGroup } from "./lib/companion-rig-studio-author/timeline.ts";
export { bindGizmo, createGizmoDrag } from "./lib/companion-rig-studio-author/gizmo.ts";
export type { GizmoSlot, GizmoBasis, GizmoBinding, GizmoTransform, GizmoEdit, GizmoResult, GizmoDrag } from "./lib/companion-rig-studio-author/gizmo.ts";
export { createStudioContext, serializeStudioContext } from "./lib/companion-rig-studio-author/context.ts";
export type { StudioTweak, StudioContextInput, StudioContextPayload } from "./lib/companion-rig-studio-author/context.ts";
export { requestStudioBeforeSend } from "./lib/companion-rig-studio-author/before-send.ts";
export type { BeforeSendWindow, BeforeSendScheduler, BeforeSendOptions } from "./lib/companion-rig-studio-author/before-send.ts";

export { mountStudioWorkspace } from "./lib/companion-rig-studio-author/workspace.ts";
export { createStudioStageAuthoring } from "./lib/companion-rig-studio-author/stage.ts";
