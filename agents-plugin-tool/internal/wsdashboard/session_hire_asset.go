package wsdashboard

// sessionHireModelModule is the classic build of
// frontend/src/session-hire-model.ts (window.WsSessionHireModel): hire
// approval queue ordering, expiry countdowns, approval-form prefill, request
// bodies, the root toggle view, and arrival detection. It rides the mention
// bundle, which loads ahead of the dashboard script in every layout, for
// dashboard-session-hire.js. A checkout without the frontend build serves it
// empty; the hire approval UI then stays hidden.
const sessionHireModelModule = "session-hire-model-classic.mjs"
