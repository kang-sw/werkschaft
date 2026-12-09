package wsdashboard

// bundleBadgeModule is the classic build of frontend/src/bundle-badge.ts
// (window.WsBundleBadge): custom Global tier bundle badge validation, contrast,
// and span.hb painting. It rides the mention bundle, which loads ahead of the
// dashboard script in every layout, for the new-session tier picker, and leads
// the tier-routing scripts for Settings and the onboarding tier router, ahead
// of dashboard-settings-tiers-badges.js (window.WsTierBadges). A checkout
// without the frontend build serves it empty; the editor then hides and every
// bundle keeps its default harness badge.
const bundleBadgeModule = "bundle-badge-classic.mjs"
