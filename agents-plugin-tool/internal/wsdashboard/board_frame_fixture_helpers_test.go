package wsdashboard

// Board-only extracted-source fixtures have no conversation frame host. Keep
// that adapter explicit while their real board mount/message paths execute.
const boardFrameClientDependencies = `
function convoFrame() { return false; }
function convoFrameAllowed() { return false; }
function convoFrameSwap() {}
function convoFramesSync() {}
function convoFrameHeights() {}
function scheduleFrameViewports() {}
`
