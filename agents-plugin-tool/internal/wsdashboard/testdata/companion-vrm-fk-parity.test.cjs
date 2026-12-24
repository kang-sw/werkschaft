const assert = require('node:assert/strict');
const test = require('node:test');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { pathToFileURL } = require('node:url');
const { readAssetSource } = require('./asset-source.cjs');

test('live mixed FK is immediate and seeds smooth procedural fallback', async () => {
  const assets = path.join(__dirname, '..', 'assets');
  const { THREE } = await import(pathToFileURL(path.join(assets, 'companion-vrm-runtime.mjs')).href);
  const source = readAssetSource('wsdashboard', 'dashboard-companion-vrm-avatar.js');
  // Execute the production closure with real quaternion/Euler nodes.
  const start = source.indexOf('    function followPose(');
  const end = source.indexOf('\n    function updatePoseAndLook', start);
  for (const isVrm0 of [false, true]) {
    const node = new THREE.Bone(), boneRotations = new Map([['hips', [0, 0, 0]]]);
    const ctx = vm.createContext({ S: { runtime: { THREE }, vrm: { humanoid: {
      getNormalizedBoneNode: () => node,
    } } }, isVrm0, boneRotations, POSE_BONES: ['hips'], ZERO_EULER: [0, 0, 0] });
    vm.runInContext('let clipFollowQ, clipFollowEuler, clipFollowCur;\n' + source.slice(start, end), ctx);
    const follow = ctx.followPose;
    const target = new THREE.Quaternion().setFromEuler(new THREE.Euler(66 * Math.PI / 180, 0, 0));
    for (const dt of [0, .001, 1 / 60]) {
      follow(null, dt, new Map([['hips', target.toArray()]]));
      assert.ok(node.quaternion.angleTo(target) < 1e-7, 'zero FK attenuation');
      assert.ok(Math.abs(boneRotations.get('hips')[0] - 66 * Math.PI / 180) < 1e-10);
    }
    follow({ hips: [0, 0, 0] }, 0);
    assert.ok(node.quaternion.angleTo(target) < 1e-7, 'no exit jump');
    follow({ hips: [0, 0, 0] }, .016);
    assert.ok(Math.abs(node.rotation.x - 66 * Math.PI / 180 * Math.exp(-8.5 * .016)) < 1e-10,
      'procedural fallback retains exponential smoothing from actual orientation');
  }
});
