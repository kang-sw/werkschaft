const assert = require('node:assert/strict');
const {test} = require('node:test');
const vm = require('node:vm');
const {readAssetSource} = require('./asset-source.cjs');

test('shell camera PNG size stays within the host cap', () => {
  const window = {};
  vm.runInNewContext(readAssetSource('wsdashboard', 'shell.js'), {window, Blob, URL});
  for (const size of [0, 1, 64 * 1024 * 1024, 64 * 1024 * 1024 + 1]) {
    const png = new Blob(['png'], {type: 'image/png'});
    // Exercise the size boundary without allocating a 64 MiB test image.
    Object.defineProperty(png, 'size', {value: size});
    const message = {wsShell: 'camera-frozen', id: 'freeze', gen: 1, rid: 'livesession',
      source: 'main', label: 'main', recipient: 'session', viewport: {width: 10, height: 10}, png, snapshot: null};
    assert.equal(window.WsShell.message(message), size > 0 && size <= 64 * 1024 * 1024 ? message : null);
  }
});
