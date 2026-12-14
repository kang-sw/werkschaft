package wsdashboard

// authRefreshModule is the classic build of frontend/src/auth-refresh.ts
// (window.WsAuthRefresh): the inline account re-authentication card a hosted
// lead session shows when its process still runs on credentials a slot
// sign-in renewed, or when the harness reports a login failure. It loads in
// the dashboard script ahead of dashboard-leads.js, which drives it from each
// lead state. A checkout without the frontend build serves it empty; the card
// then stays hidden and the session menu's restart remains the way back.
const authRefreshModule = "auth-refresh-classic.mjs"
