package wsdashboard

// Board-only fixtures have no conversation or router frame hosts. Keep their
// adapters explicit while the real board mount and message paths execute.
const boardFrameClientDependencies = `
// Navigation landing is outside these frame mount/measurement contracts.
var frameMeasureClock = 0;
function boardLandingMounted() {}
function boardLandingMeasured() {}
function boardLandingRetire() {}

var boardSwapGen = 0;
function convoFrame() { return false; }
function convoFrameAllowed() { return false; }
function convoFrameSwap() {}
function convoFramesSync() {}
function convoFrameHeights() {}
function routerFrame() { return false; }
function routerFrameHeights() {}
function frameCapCanMount() { return true; }
function frameCapMount() {}
function frameCapUnmount() {}
function frameCapBand() {}
function frameCapVisible() {}
`
