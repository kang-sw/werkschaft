// --- Shared VRoid discovery links -----------------------------------------------
// The VRoid Hub and VRoid Studio links that sit beside the translated VRM
// discovery sentence. The Home onboarding VRM step and the Settings companion
// VRM dropzone both render it through window.WsVrmDiscovery, so the two link
// sets cannot drift. Each caller supplies its own text and link makers, which
// keeps its DOM classes; this file only fixes the link targets and the
// target/rel attributes.
(function () {
  "use strict";
  var VROID_LINKS = Object.freeze([
    Object.freeze(["VRoid Hub ↗", "https://hub.vroid.com/"]),
    Object.freeze(["VRoid Studio ↗", "https://vroid.com/studio"])
  ]);
  // renderDiscovery fills `into` with the translated discovery sentence,
  // turning {0}/{1} into the safe VRoid links. makeText(part) answers a text
  // node for a plain part; makeLink(label) answers a bare anchor to decorate.
  function renderDiscovery(into, template, makeText, makeLink) {
    template.split(/(\{[01]\})/).forEach(function (part) {
      var index = part === "{0}" ? 0 : part === "{1}" ? 1 : -1;
      if (index < 0) { into.appendChild(makeText(part)); return; }
      var link = makeLink(VROID_LINKS[index][0]);
      link.href = VROID_LINKS[index][1];
      link.target = "_blank";
      link.rel = "noopener noreferrer";
      into.appendChild(link);
    });
  }
  window.WsVrmDiscovery = { VROID_LINKS: VROID_LINKS, renderDiscovery: renderDiscovery };
})();
