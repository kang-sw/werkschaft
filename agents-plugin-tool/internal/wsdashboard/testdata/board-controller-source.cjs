'use strict';
// The BoardViewport controller fragments (controller, DOM adapter, model) for
// offline worlds that host no board region: the board and anchor hooks the
// controller calls become inert stand-ins. anchorUserScroll counts the user
// input the controller attributed, as the anchor fragment's counter does.
const { readAssetSource } = require('./asset-source.cjs');

const BOARDLESS = `
var anchorSized = { w: 0, h: 0, bar: 0, reply: 0, padTop: 0, inset: 0, bounded: false }, anchorUserScroll = 0, ANCHOR_STORE = '';
function region() { return null; }
function anchorStoreKey() { return 'ws.dashboard.board-card.test'; }
function anchorId() { return null; }
function anchorTakeOrderChange() { return false; }
function anchorMark() {}
function anchorRailInset() { return 0; }
function anchorDiscardMutations() {}
function freeFlushScrolledOutHeld() {}
function virtualReset() {}
`;

function boardControllerSource() {
  return BOARDLESS + 'window.requestAnimationFrame = requestAnimationFrame; window.cancelAnimationFrame = cancelAnimationFrame;\n' +
    readAssetSource('wswhiteboard', 'layout-phase.js') + ['dashboard-board-gesture.js', 'dashboard-board-free-canvas.js', 'dashboard-board-scroll.js']
    .map(file => readAssetSource('wsdashboard', file)).join('');
}

module.exports = { boardControllerSource };
