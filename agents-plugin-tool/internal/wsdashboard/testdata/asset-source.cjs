const fs = require('node:fs');
const path = require('node:path');

// Read the same ordered fragments as Go, without introducing separators.
function readAssetSource(pkg, name) {
  const root = path.resolve(__dirname, '../..', pkg);
  const declarations = {
    'wsdashboard/rail.js': ['pages.go', 'railScriptFiles'],
    'wsdashboard/dashboard.js': ['pages.go', 'dashboardScriptFiles'],
    'wsdashboard/dashboard.css': ['pages.go', 'dashboardStyleFiles'],
    'wsdashboard/tracker.css': ['pages.go', 'trackerStyleFiles'],
    'wsdashboard/tracker.js': ['pages.go', 'trackerScriptFiles'],
    'wsdashboard/usage.css': ['pages.go', 'usageStyleFiles'],
    'wsdashboard/usage.js': ['pages.go', 'usageScriptFiles'],
    'wsdashboard/cards.js': ['pages.go', 'cardsScriptFiles'],
    'wsdashboard/preview.js': ['pages.go', 'previewScriptFiles'],
    'wsdashboard/files.js': ['pages.go', 'filesScriptFiles'],
    'wswhiteboard/page.css': ['render_assets.go', 'pageStyleFiles'],
    'wswhiteboard/stream.js': ['render_assets.go', 'pageStreamFiles'],
  };
  const fragments = {"tracker-render.js": ["tracker-render.js", "tracker-search.js"], "tracker-forms.js": ["tracker-forms.js", "tracker-dialogs.js", "tracker-org-dialog.js"], "dashboard-rail-popovers.js": ["dashboard-rail-popovers.js", "dashboard-rail-popover-actions.js", "dashboard-rail-row-menu.js", "dashboard-rail-worktree-actions.js"]};
  if (pkg === 'wsdashboard' && fragments[name]) return fragments[name].map(n => fs.readFileSync(path.join(root, 'assets', n), 'utf8').replace(/\r\n/g, '\n')).join('');
  const declaration = declarations[pkg + '/' + name];
  if (!declaration) return fs.readFileSync(path.join(root, 'assets', name), 'utf8').replace(/\r\n/g, '\n');
  const [file, variable] = declaration;
  const go = fs.readFileSync(path.join(root, file), 'utf8').replace(/\r\n/g, '\n');
  const match = go.match(new RegExp('var ' + variable + ' = \\[\\]string\\{([^}]*)\\}'));
  if (!match) throw new Error(file + ' has no explicit ' + variable + ' string list');
  const entries = [...match[1].matchAll(/"([^"\\]+)"\s*,/g)];
  if (!entries.length || match[1].replace(/"([^"\\]+)"\s*,/g, '').trim()) {
    throw new Error(file + ' has an unsupported ' + variable + ' string list');
  }
  return entries.map(entry => fs.readFileSync(path.join(root, 'assets', entry[1]), 'utf8').replace(/\r\n/g, '\n')).join('');
}

module.exports = { readAssetSource };
