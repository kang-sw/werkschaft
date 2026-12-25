declare namespace ws {
  /**
   * Run gotto-hando on the local desktop or on the remote desktop of the SSH profile bound to this opted-in hosted top-level lead. Call with ["--help"] on first use and batch GUI actions in one call. Local and remote access are separate session toggles checked live; turning one OFF cancels its queued and running calls. Omit target when only one is ON; when both are ON, pass target explicitly. A refused target never falls back to the other desktop. Read-only leads and child sessions are refused. Arguments are passed without a shell; args[0] is always "local" for either target. A remote call runs gotto-hando on the remote host through its user-started GUI-session gotto-hando --bridge; -f file contents are uploaded, while file references inside sequence lines resolve on the remote host. After a remote disconnect or timeout, nothing is replayed: inspect read-only (qinfo or a capture) before retrying, because keys may still be held. If a server rejects target as an unknown argument, it predates remote control: do not retry without target to reach a remote desktop, because that call runs on the local desktop. Plain output and capture paths are retained, with up to four PNG attachments. The default deadline is 300s (maximum 540s); ws/do uses its shorter remaining budget.
   * @tier 2
   * @brief Run gotto-hando actions on the local or remote desktop. Start with ["--help"].
   */
  function computer_use(args: {
    /** gotto-hando argv: standalone help/version, or local plus one-line actions (also "local" for target remote). */
    args: string[];
    /** Desktop to control: "local" or "remote" (the session's bound SSH profile). Omit when only one is ON; required when both are ON. */
    target?: "local" | "remote";
  }): string;
}
