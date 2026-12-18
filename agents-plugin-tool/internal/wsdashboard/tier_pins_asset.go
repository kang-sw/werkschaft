package wsdashboard

// tierPinsModule is the classic build of frontend/src/tier-pins.ts
// (window.WsTierPins): recognition, filtering, naming, and draft writes for
// concrete tier pins. It rides the mention bundle for the new-session tier
// picker and leads the tier-routing scripts in Settings and the onboarding
// tier router, ahead of dashboard-settings-tiers-model.js. A checkout without
// the frontend build serves it empty; pins then show as ordinary bundles and
// concrete mode is not offered.
const tierPinsModule = "tier-pins-classic.mjs"
