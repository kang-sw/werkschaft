declare namespace ws {
  /**
   * Run gotto-hando on this opted-in top-level lead's local or bound-SSH remote desktop; start with ["--help"] and batch GUI actions. Separate live local/remote toggles cancel calls on OFF; read-only leads and children are refused. Omit target when only one is ON, require it when both are ON; refused targets never fall back, and if a server rejects target as unknown do not retry without it (that hits local). No shell; args[0] is always "local". Remote runs via the remote user's GUI gotto-hando --bridge (-f files upload; in-sequence file refs resolve remotely). Never auto-replayed on disconnect/timeout: inspect read-only (qinfo/capture) first in case keys remain held. Keeps output and up to 4 PNGs; 300s default (540s max; shorter in ws/do).
   * @tier 2
   * @brief Run gotto-hando on the local or remote desktop. Start with ["--help"].
   */
  function computer_use(args: {
    /** gotto-hando argv: --help/--version, or "local" + one-line actions (always "local" for remote too). */
    args: string[];
    /** "local" or "remote" (bound SSH profile). Omit if one is ON; required if both are ON. */
    target?: "local" | "remote";
  }): string;
}
