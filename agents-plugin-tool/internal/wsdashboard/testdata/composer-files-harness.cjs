'use strict';

const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const textFile = require('../../../frontend/src/textfile.ts');

const read = name => readAssetSource('wsdashboard', name + '.js');

// Keep the restore codec and state in the caller's script scope. These
// partial composers have no file picker or large-paste event handlers.
function heldFilesSource(window) {
  window.WsTextFile = textFile;
  if (!window.WsCapsules) {
    vm.runInNewContext(read('capsules'), { window, document: {} });
  }
  const images = read('dashboard-composer-images');
  const refs = read('dashboard-composer-textrefs');
  const files = read('dashboard-composer-textfiles');
  return [
    images.match(/^  var IMG_MAX = .*$/m)[0],
    images.match(/  function attachmentMarkerNums\([^]*?\n  \}/)[0],
    refs.match(/^  var textRefs = .*$/m)[0],
    refs.match(/^  var TEXT_MARKER = .*$/m)[0],
    refs.match(/^  function textMarker\(.*$/m)[0],
    files.match(/^  var textFiles = .*$/m)[0],
    files.match(/  function stripTextBlocks\([^]*?\n  \}/)[0],
    files.match(/  function sharedAttachmentCount\([^]*?\n  \}/)[0],
    read('dashboard-composer-binfiles'),
  ].join('\n');
}

module.exports = { heldFilesSource };
