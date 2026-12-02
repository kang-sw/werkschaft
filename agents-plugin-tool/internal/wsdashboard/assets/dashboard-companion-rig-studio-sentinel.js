(function (C) {
  "use strict";

  // Seeds a sentinel override from its built-in std clip: the daemon copies
  // the std clip into clips-v2/<sentinel>.clip2.json and binds
  // clips_v2.sentinels[<sentinel>]; Studio then reloads the catalog and opens it.
  if (typeof document === "undefined" || !document.getElementById("studioApp")) return;

  const S = C._rigStudio;
  const { SENTINEL_STD_SEED, isReadOnlyClip } = C.rigStudio;
  const { state, history } = S;
  const base = () => "/api/companion/packs/" + encodeURIComponent(state.packInfo.id);

  async function seedSentinelFromStd(item) {
    const key = item?.key;
    const ref = SENTINEL_STD_SEED[key];
    if (!ref || !item.isSentinel || item.kind !== "builtin") return false;
    history.flushPendingTx();
    try {
      const resp = await fetch(base() + "/clips-v2/unpack", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ refs: [ref], sentinel: key, overwrite: false })
      });
      const data = await resp.json().catch(() => null);
      if (!resp.ok) throw new Error(data?.error || "Seed failed (" + resp.status + ")");
      if (data.skipped?.length) throw new Error(data.skipped[0].reason || "Seed skipped");
      if (data.pack?.rev) state.rev = data.pack.rev;
      if (data.pack) state.packInfo = data.pack;
      const mresp = await fetch(base() + "/pack.json?rev=" + encodeURIComponent(state.rev), { credentials: "same-origin" });
      if (!mresp.ok) throw new Error("Failed to load pack.json");
      state.manifest = await mresp.json();
      C.rigStudio.mergeManifestIntoItems(state.items, state.manifest, { preserveDirty: true, replaceKey: key });
      history.pruneKey(key);
      for (const it of state.items.values()) {
        if (isReadOnlyClip(it)) history.pruneKey(it.key);
        if (!it.dirty) history.recordSavedItem(it);
      }
      await S.selectClip(key);
      return true;
    } catch (err) {
      S.showBanner(err?.message || String(err), { error: true });
      return false;
    }
  }

  Object.assign(S, { seedSentinelFromStd });
})(window.WsCompanion);
