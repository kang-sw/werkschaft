package wsdashboard

// convDateSeparatorModule is the classic build of frontend/src/conv-date-separator.ts
// (window.WsConvDateSeparator): pure local-calendar date-boundary planning for
// row-owned chat timeline date headers. It loads ahead of dashboard-conversation.js,
// which owns the DOM lifecycle. A checkout without the frontend build serves it
// empty; rows then render without date separators.
const convDateSeparatorModule = "conv-date-separator-classic.mjs"
