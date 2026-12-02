// Companion state-machine host module (served content-hashed under /s/):
// the sandbox host plus the pure core it validates with, so the stage and
// Rig Studio load one module.

export * from "./lib/companion-state-machine/index.ts";
export {
  BRIDGE_LOAD_TIMEOUT_MS, browserEnv, CALL_QUEUE_MAX, createSandboxHost, SANDBOX_ROUTE,
} from "./lib/companion-state-machine/host.ts";
export type {
  FrameHandle, SandboxDiagnostic, SandboxEnv, SandboxHost, SandboxHostOptions, SandboxLoad, SandboxResult, SandboxState,
  TimerHandle,
} from "./lib/companion-state-machine/host.ts";
