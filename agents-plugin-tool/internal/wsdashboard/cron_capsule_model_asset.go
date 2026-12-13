package wsdashboard

// cronCapsuleModelModule is the classic build of
// frontend/src/cron-capsule-model.ts (window.WsCronCapsuleModel): the
// composer cron capsule's job text, list order and fetch/delete state. It
// rides the mention bundle, which loads ahead of the dashboard script in every
// layout, for dashboard-cron.js. A checkout without the frontend build serves
// it empty; the cron capsule then stays hidden.
const cronCapsuleModelModule = "cron-capsule-model-classic.mjs"
