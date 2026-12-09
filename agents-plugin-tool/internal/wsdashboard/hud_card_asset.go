package wsdashboard

// hudCardModule is the classic build of frontend/src/hud-card.ts. It rides the
// overview script bundle after the exec badge module and ahead of overview.js,
// so the Agent Tree HUD fragment in the later dashboard script finds
// window.WsHudCard in both the page and frame layouts. A checkout without the
// frontend build serves it empty, and agent rows then keep the classic tooltip.
const hudCardModule = "hud-card-classic.mjs"
