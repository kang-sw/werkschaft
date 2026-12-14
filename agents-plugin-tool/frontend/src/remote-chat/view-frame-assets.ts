/**
 * Build-time seam for the sandboxed <ws:view> frame document.
 *
 * In source (and under `node --test`) both strings are empty. `build.mjs`
 * replaces this module, for both the dashboard and `--target=site` bundles,
 * with the minified classic-script IIFE built from `view-frame-runtime.ts`
 * and the minified ws-view stylesheet (internal/wswhiteboard/assets/ws-view.css
 * plus the code-block styles views rely on). The build fails when either text
 * contains `<!--`, `</script` or `</style`, because buildViewSrcdoc inlines
 * them into an HTML document.
 *
 * Keep this module free of imports and other exports: the build plugin
 * replaces its whole contents.
 */
export const VIEW_FRAME_RUNTIME: string = "";
export const VIEW_FRAME_CSS: string = "";
