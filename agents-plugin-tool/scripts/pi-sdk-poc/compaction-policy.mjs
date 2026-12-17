// Each SDK session has its own SettingsManager. In Pi 1.5.2 the aggregate
// getCompactionSettings(model) calls this.getCompactionEnabled(), so the same
// override covers the RPC getter and the threshold/overflow checks. All
// unrelated settings keep their normal disk-backed behavior.
export class CompactionPolicy {
  constructor(managed = false) {
    if (typeof managed !== "boolean") throw Error("Invalid compaction policy");
    this.managed = managed;
  }

  install(settings) {
    const enabled = settings.getCompactionEnabled.bind(settings);
    const setEnabled = settings.setCompactionEnabled.bind(settings);
    settings.getCompactionEnabled = () => !this.managed && enabled();
    settings.setCompactionEnabled = value => {
      if (!this.managed) return setEnabled(value);
      if (value !== false) throw Error("Auto-compaction is managed");
    };
  }

  apply(session) {
    if (this.managed) {
      session.setAutoCompactionEnabled(false);
      if (session.autoCompactionEnabled !== false) throw Error("Cannot disable auto-compaction");
    }
  }

  async change(session, managed, busy) {
    if (typeof managed !== "boolean") throw Error("Invalid compaction policy");
    if (busy() || !session.isIdle) throw Error("Pi session is busy");
    const previous = this.managed;
    if (previous && !managed) {
      // reload waits for pending preference writes. On read errors Pi retains
      // stale values, which cannot establish the current native policy.
      const settings = session.settingsManager;
      await settings.reload();
      if (settings.globalSettingsLoadError || settings.projectSettingsLoadError) throw Error("Cannot reload Pi settings");
      if (busy() || !session.isIdle) throw Error("Pi session is busy");
    }
    try {
      this.managed = managed;
      this.apply(session);
      const autoCompactionEnabled = session.autoCompactionEnabled;
      if (typeof autoCompactionEnabled !== "boolean" ||
          session.settingsManager.getCompactionSettings(session.model).enabled !== autoCompactionEnabled) {
        throw Error("Invalid native compaction policy");
      }
      return { wsManagedCompaction: managed, autoCompactionEnabled };
    } catch (error) {
      this.managed = previous;
      throw error;
    }
  }
}
