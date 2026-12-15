package wsdashboard

// convMotionCoreModule is the classic build of frontend/src/conv-motion
// (window.WsConvMotionCore): the DOM-free conversation-motion engine and its
// message port. It loads in the dashboard script ahead of
// dashboard-conv-motion.js, the DOM adapter that drives it and re-exports its
// pure helpers as WsConvMotion. A checkout without the frontend build serves
// it empty; the motion canvas then stays static (like reduced motion) while
// the ws/do spawn decoration keeps running.
const convMotionCoreModule = "conv-motion-classic.mjs"
