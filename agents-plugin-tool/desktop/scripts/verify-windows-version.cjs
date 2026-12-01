'use strict';
const fs = require('node:fs');
const { verify } = require('./windows-version-info.cjs');
if (require.main === module) {
  try {
    const [file, version, kind] = process.argv.slice(2);
    console.log(JSON.stringify(verify(fs.readFileSync(file), version, kind)));
  } catch (error) { console.error(error.message); process.exitCode = 1; }
}
module.exports = { verify };
