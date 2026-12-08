package wsdashboard

// hudExecBadgesModule is the classic build of frontend/src/hud-exec-badges.ts.
// It rides the overview script bundle ahead of overview.js, so the Agent Tree
// HUD fragment in the later dashboard script finds window.WsHudExecBadges in
// both the page and frame layouts. A checkout without the frontend build serves
// it empty, and the HUD then shows agents without exec badges.
const hudExecBadgesModule = "hud-exec-badges-classic.mjs"
