const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = () => fs.readFileSync(path.join(__dirname, '../assets/generated/command-shortcut-classic.mjs'), 'utf8');
exports.install = context => { vm.runInContext(source(), context); return context.window.WsCommandShortcut; };
exports.source = source;
