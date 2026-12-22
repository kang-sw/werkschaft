// Companion state-machine host module (served content-hashed under /s/):
// the sandbox host plus the pure core it validates with, so the stage and
// Rig Studio load one module.

export * from "./lib/companion-state-machine/index.ts";
export {
  browserEnv, CALL_QUEUE_MAX, createSandboxHost, SANDBOX_ROUTE,
} from "./lib/companion-state-machine/host.ts";
// Page-scoped live memory (host RAM + daemon RAM mirror) for the dashboard
// primary conductor; Studio and fallback hosts never inject it.
export { createLiveMemory } from "./lib/companion-state-machine/live-memory.ts";
export type { LiveMemory, LiveMemoryOptions } from "./lib/companion-state-machine/live-memory.ts";
export type {
  ConductorSnapshot, FrameHandle, SandboxBridgeSlot, SandboxDiagnostic, SandboxEnv, SandboxHost, SandboxHostOptions, SandboxLoad, SandboxResult, SandboxState,
  SandboxUpdateStep, TimerHandle, UpdateControllerSnapshot,
} from "./lib/companion-state-machine/host.ts";
