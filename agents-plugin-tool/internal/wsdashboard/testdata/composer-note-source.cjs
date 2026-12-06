const { readAssetSource } = require('./asset-source.cjs');
const source = readAssetSource('wsdashboard', 'dashboard.js');
module.exports = ['parseTypedNoteKey', 'boardNoteMeta', 'topicNoteEntries', 'wireTopicNotes'].map(name => {
  const start = source.indexOf('  function ' + name + '(');
  if (start < 0) throw new Error('missing composer helper ' + name);
  return source.slice(start, source.indexOf('\n  }', start) + 4);
}).join('\n');
