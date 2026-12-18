const assert = require('node:assert/strict');
const {test} = require('node:test');
const vm = require('node:vm');
const {readAssetSource} = require('./asset-source.cjs');

function schema() {
  const window = {};
  vm.runInNewContext(readAssetSource('wsdashboard', 'shell.js'), {window, Blob, URL});
  return window.WsShell.message;
}

function attachment() {
  return {
    wsShell: 'camera-attach', captureId: 'freeze', requestId: 'apply-1', rid: 'session1', gen: 1,
    spec: {
      card: 'window', raster: 'ok', lineage: null, lineageState: 'empty', projection: null, note: 'note',
      image: new Blob(['png'], {type: 'image/png'}),
      rect: {x: 0, y: 0, width: 10, height: 10},
      context: {v: 1, source: 'main', partial: false, truncated: false, hits: [], nodes: []},
    },
  };
}

test('only correlated attachment and acknowledgement envelopes cross the camera bridge', () => {
  const message = schema();
  const request = attachment();
  const {captureId, requestId, rid, gen} = request;
  const ack = {wsShell: 'camera-ack', captureId, requestId, rid, gen, ok: true, reason: ''};
  for (const valid of [request, ack, {...ack, ok: false, reason: 'unsupported'}]) {
    assert.equal(message(valid), valid);
    for (const patch of [
      {captureId: ''}, {captureId: 'a'.repeat(129)}, {requestId: undefined}, {requestId: 'bad id'},
      {rid: 'Session1'}, {rid: 'bad-rid'}, {gen: -1}, {gen: 0.1}, {gen: Number.MAX_SAFE_INTEGER + 1},
    ]) assert.equal(message({...valid, ...patch}), null, Object.keys(patch)[0]);
  }
  for (const patch of [{ok: 1}, {reason: undefined}, {reason: 'error'}, {ok: false}, {ok: false, reason: 'a'.repeat(129)}]) {
    assert.equal(message({...ack, ...patch}), null);
  }
  assert.equal(message({wsShell: 'camera-frozen', id: captureId, gen, rid, source: 'main', label: 'main',
    recipient: 'session', viewport: {width: 10, height: 10}, png: request.spec.image, snapshot: null}), null);
});

test('the attachment requires a non-empty PNG no larger than 10 MiB', () => {
  const message = schema();
  const limit = 10 * 1024 * 1024;
  for (const size of [0, 1, limit, limit + 1]) {
    const request = attachment();
    Object.defineProperty(request.spec.image, 'size', {value: size});
    assert.equal(message(request), size > 0 && size <= limit ? request : null);
  }
  for (const image of [new Blob(['jpg'], {type: 'image/jpeg'}), {type: 'image/png', size: 10}]) {
    const request = attachment();
    request.spec.image = image;
    assert.equal(message(request), null);
  }
});

test('the camera schema bounds target coordinates, context, projection and note', () => {
  const message = schema();
  const m = attachment();
  const {rect, context} = m.spec;
  const projection = {
    v: 1, method: 'intersect', context: [], items: [{selector: 'button', text: 'Save'}],
    center: null, ancestorsTruncated: false, itemsTruncated: false, budgetTruncated: false,
  };
  const hit = {...m.spec, context: {...context, source: 'secondary', hits: [1], nodes: [{id: 1}]},
    projection, lineageState: 'ok'};
  const valid = {...m, spec: hit};
  assert.equal(message(valid), valid);
  for (const patch of [
    {card: 'web'}, {note: 'a'.repeat(65537)}, {rect: {...rect, width: 0}}, {rect: {...rect, height: 16385}},
    {rect: {...rect, x: -1}}, {rect: {...rect, y: NaN}}, {context: {...context, source: 'frame'}},
    {context: {...context, hits: Array(41)}}, {context: {...context, nodes: [{}]}},
    {lineageState: 'empty'}, {projection: null}, {projection: {...projection, items: Array(6)}},
    {projection: {...projection, context: Array(7)}},
  ]) assert.equal(message({...m, spec: {...hit, ...patch}}), null, Object.keys(patch)[0]);
});
