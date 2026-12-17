declare namespace ws {
  /**
   * Run gotto-hando on the local desktop for an opted-in hosted top-level lead. Call with ["--help"] on first use and batch GUI actions in one call. Access is checked live; turning it OFF cancels queued and running calls. Read-only leads and child sessions are refused. Arguments are passed without a shell; only local destinations are allowed. Plain output and capture paths are retained, with up to four PNG attachments. The default deadline is 300s (maximum 540s); ws/do uses its shorter remaining budget.
   * @tier 2
   * @brief Run local gotto-hando actions with live lead permission. Start with ["--help"].
   */
  function computer_use(args: {
    /** gotto-hando argv: standalone help/version, or local plus one-line actions. */
    args: string[];
  }): string;
}
