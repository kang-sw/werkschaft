export type SceneViewMeta = { readonly id: string; readonly labelKey: string };
export type ColosseumViewId = "grand-rim" | "sunbeam" | "arch-portal" | "facade" | "sky-crown";
export type MoraineViewId = "outlook";
export const SCENE_VIEWS = {
  "colosseum": [
    {
      "id": "grand-rim",
      "labelKey": "js.settings.key.dashboard.companion_stage_scene_view.grand-rim"
    },
    {
      "id": "sunbeam",
      "labelKey": "js.settings.key.dashboard.companion_stage_scene_view.sunbeam"
    },
    {
      "id": "arch-portal",
      "labelKey": "js.settings.key.dashboard.companion_stage_scene_view.arch-portal"
    },
    {
      "id": "facade",
      "labelKey": "js.settings.key.dashboard.companion_stage_scene_view.facade"
    },
    {
      "id": "sky-crown",
      "labelKey": "js.settings.key.dashboard.companion_stage_scene_view.sky-crown"
    }
  ],
  "moraine": [
    {
      "id": "outlook",
      "labelKey": "js.settings.key.dashboard.companion_stage_scene_view.outlook"
    }
  ]
} as const satisfies Record<string, readonly SceneViewMeta[]>;
export function resolveSceneView<T extends { readonly id: string }>(views: readonly T[], requested?: string): T {
  const view = views.find(v => v.id === requested) || views[0];
  if (!view) throw new Error("Scene requires a view");
  return view;
}
