// Use the production scheduler at either side of its source relocation.
const fs = require('node:fs');
const path = require('node:path');
module.exports = function schedulerSource() {
  const current = path.join(__dirname, '../../wswhiteboard/assets/layout-phase.js');
  const legacy = path.join(__dirname, '../assets/dashboard-layout-phase.js');
  return fs.readFileSync(fs.existsSync(current) ? current : legacy, 'utf8');
};
