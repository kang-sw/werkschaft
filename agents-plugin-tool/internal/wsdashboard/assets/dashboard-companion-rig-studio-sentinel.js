(function (C) {
  "use strict";

  // Seeds a sentinel override from its built-in std clip: the daemon copies
  // the std clip into clips-v2/<sentinel>.clip2.json and binds
  // clips_v2.sentinels[<sentinel>]; Studio then reloads the catalog and opens it.
  if (typeof document === "undefined" || !document.getElementById("studioApp")) return;

  const S = C._rigStudio;
  const { SENTINEL_STD_SEED, isReadOnlyClip } = C.rigStudio;
  const { state, history } = S;
  let inFlight = false;

  async function seedSentinelFromStd(item) {
    const key = item?.key;
    const ref = SENTINEL_STD_SEED[key];
    const packId = state.packInfo?.id;
    if (!ref || !packId || inFlight || !item.isSentinel || item.kind !== "builtin") return false;
    inFlight = true;
    const stale = () => state.packInfo?.id !== packId;
    const base = "/api/companion/packs/" + encodeURIComponent(packId);
    history.flushPendingTx();
    try {
      const resp = await fetch(base + "/clips-v2/unpack", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ refs: [ref], sentinel: key, overwrite: false })
      });
      const data = await resp.json().catch(() => null);
      if (!resp.ok || !data || typeof data !== "object") {
        throw new Error(typeof data?.error === "string" ? data.error : "Seed failed (" + resp.status + ")");
      }
      if (data.skipped?.length) throw new Error(String(data.skipped[0].reason || "Seed skipped"));
      const pack = data.pack && typeof data.pack === "object" ? data.pack : null;
      const rev = pack?.rev || state.rev;
      const mresp = await fetch(base + "/pack.json?rev=" + encodeURIComponent(rev), { credentials: "same-origin" });
      if (!mresp.ok) throw new Error("Failed to load pack.json");
      const manifest = await mresp.json();
      if (stale()) return false;
      state.rev = rev;
      if (pack) state.packInfo = pack;
      state.manifest = manifest;
      C.rigStudio.mergeManifestIntoItems(state.items, manifest, { preserveDirty: true, replaceKey: key });
      history.pruneKey(key);
      for (const it of state.items.values()) {
        if (isReadOnlyClip(it)) history.pruneKey(it.key);
        if (!it.dirty) history.recordSavedItem(it);
      }
      await S.selectClip(key);
      return true;
    } catch (err) {
      if (!stale()) S.showBanner(typeof err?.message === "string" && !(err instanceof TypeError) ? err.message : "Seed failed", { error: true });
      return false;
    } finally {
      inFlight = false;
    }
  }

  Object.assign(S, { seedSentinelFromStd });
})(window.WsCompanion);
