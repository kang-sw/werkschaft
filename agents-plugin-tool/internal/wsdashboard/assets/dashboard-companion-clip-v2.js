(function () {
  "use strict";

  const C = window.WsCompanion || (window.WsCompanion = {});
  let modulePromise;

  function loadClipEngine() {
    if (!modulePromise) {
      modulePromise = import("/s/companion-clip-v2.mjs").catch(error => {
        modulePromise = undefined;
        throw error;
      });
    }
    return modulePromise;
  }

  C.loadClipEngine = loadClipEngine;
})();
