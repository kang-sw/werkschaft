(function (C) {
  "use strict";

  // Host seam shared with Studio. deps: getThree(), getScene(), getCamera(),
  // anchorInto(name, outPos, outQuat) -> bool, getPack(), wake?(), getOwner?().
  // Owner is null (TTL-owned) or a token function. Capture its token on the first
  // frame after arrival; a later unequal token despawns with a fade <= 150 ms.
  // A captured null is TTL-owned. getOwner supplies the script's declared mixer
  // base identity, independent of a directed overlay; omitted means TTL-owned.
  // This diagnostic stub never renders; the renderer implements those lifetimes.
  function create(deps) {
    const ring = new Array(16);
    let cursor = 0, size = 0, entries = 0, mixer = 0, pops = 0, clears = 0;
    let disposed = false;
    function record(path, entry, owner) {
      if (disposed || !entry || typeof entry !== "object") return;
      ring[cursor] = { path, entry, owner: typeof owner === "function" ? owner : null };
      cursor = (cursor + 1) % ring.length;
      size = Math.min(size + 1, ring.length);
    }
    function spawn(list, owner) {
      if (disposed) return;
      if (!Array.isArray(list)) list = [list];
      for (let i = 0; i < Math.min(4, list.length); i++) {
        if (!list[i] || typeof list[i] !== "object") continue;
        entries++;
        record("intent", list[i], owner);
      }
    }
    function fromMixer(entry) {
      if (disposed) return;
      mixer++;
      record("mixer", entry, deps.getOwner);
    }
    function clear(reason) {
      if (disposed) return;
      ring.fill(undefined); cursor = size = 0; clears++;
    }
    function reset() {
      clear("reset");
    }
    return {
      spawn, fromMixer,
      pop(spec) { if (!disposed) { pops++; record("pop", spec, null); } return null; },
      frame(dtSec) {},
      clear, reset,
      animating() { return false; },
      dispose() { reset(); disposed = true; },
      debugState() {
        const recent = [];
        for (let i = 0; i < size; i++) recent.push(ring[(cursor - size + i + ring.length) % ring.length]);
        return { entries, mixer, pops, clears, disposed, recent };
      }
    };
  }
  C.vrmSpawn = { create };
})(window.WsCompanion);
