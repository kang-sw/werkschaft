const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

test('ordinary Send reaches delivery without cancellation-only variables', () => {
  const source = fs.readFileSync(path.join(__dirname, 'assets/dashboard-composer-delivery.js'), 'utf8');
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
