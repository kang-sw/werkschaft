package wsdashboard

// modelPickerModule is the classic build of frontend/src/model-picker.ts
// (window.WsModelPicker): the shared fuzzy model selector with a content-aware
// right-expanding overlay. It rides the mention bundle for dashboard, home,
// frame, command, and lazy tier-routing hosts, and leads the standalone
// Settings bundle with wb/layout-phase.js ahead of its adapters. The lazy
// tier-routing bundle deliberately omits it because its hosts already carry
// the mention bundle or SettingsScript, avoiding a second singleton instance.
// A checkout without the frontend build serves it empty; adapters then treat
// the picker as absent.
const modelPickerModule = "model-picker-classic.mjs"
