const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

test('ordinary Send reaches delivery without cancellation-only variables', () => {
  const source = readAssetSource('wsdashboard', 'dashboard-composer-delivery.js');
  const gate = source.slice(source.indexOf('  var studioSendPending'), source.indexOf('  function sendMessageNow('));
  const sends = [], accepted = [];
  const context = vm.createContext({
    rid: 'session', composerInputEpoch: 4, deliverySequence: 0,
    location: { search: '?frame=1' },
    sendMessageNow(opts) { sends.push(opts); context.deliverySequence++; },
  });
  vm.runInContext(gate, context);
  const opts = { steer: true };
  context.sendMessage(value => accepted.push(value), opts);
  assert.deepEqual(sends, [opts]);
  assert.deepEqual(accepted, [true]);
});
