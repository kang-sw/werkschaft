package wsdashboard

// workflowModeBannerModule is the classic build of
// frontend/src/workflow-mode-banner.ts (window.WsWorkflowModeBanner): the
// inline workflow-mode mismatch banner a hosted lead session shows before
// #qcbox when workflow.mode changed after launch. It loads in the dashboard
// script ahead of dashboard-leads.js, which feeds it event-driven head and
// agent-state updates. A checkout without the frontend build serves it empty,
// leaving the banner hidden without breaking the page.
const workflowModeBannerModule = "workflow-mode-banner-classic.mjs"
