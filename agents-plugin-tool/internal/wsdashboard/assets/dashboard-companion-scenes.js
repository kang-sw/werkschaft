(function () {
  "use strict";
  const SCENES = ["off", "ocean", "midwater", "meadow", "city", "cloud", "forest", "earth", "colosseum", "moraine"];
  const SCENE_LABELS = {
    off: "js.settings.key.dashboard.companion_stage_scene.off",
    ocean: "js.settings.key.dashboard.companion_stage_scene.ocean",
    midwater: "js.settings.key.dashboard.companion_stage_scene.midwater",
    meadow: "js.settings.key.dashboard.companion_stage_scene.meadow",
    city: "js.settings.key.dashboard.companion_stage_scene.city",
    cloud: "js.settings.key.dashboard.companion_stage_scene.cloud",
    forest: "js.settings.key.dashboard.companion_stage_scene.forest",
    earth: "js.settings.key.dashboard.companion_stage_scene.earth",
    colosseum: "js.settings.key.dashboard.companion_stage_scene.colosseum",
    moraine: "js.settings.key.dashboard.companion_stage_scene.moraine"
  };
  const VIEWS = {
    colosseum: [
      { id: "grand-rim", labelKey: "js.settings.key.dashboard.companion_stage_scene_view.grand-rim" },
      { id: "sunbeam", labelKey: "js.settings.key.dashboard.companion_stage_scene_view.sunbeam" },
      { id: "arch-portal", labelKey: "js.settings.key.dashboard.companion_stage_scene_view.arch-portal" },
      { id: "facade", labelKey: "js.settings.key.dashboard.companion_stage_scene_view.facade" },
      { id: "sky-crown", labelKey: "js.settings.key.dashboard.companion_stage_scene_view.sky-crown" }
    ],
    moraine: [
      { id: "outlook", labelKey: "js.settings.key.dashboard.companion_stage_scene_view.outlook" }
    ]
  };
  function viewsFor(scene) { return VIEWS[scene] || []; }
  function resolveView(scene, requested) {
    const list = viewsFor(scene);
    return list.find(v => v.id === requested) || list[0] || null;
  }
  function viewLabelKey(viewId) { return Object.values(VIEWS).flat().find(v => v.id === viewId)?.labelKey || ""; }
  window.WsCompanionScenes = { SCENES, SCENE_LABELS, VIEWS, viewsFor, resolveView, viewLabelKey };
})();
