'use strict';
// Help > About support: the About panel text and the notices file fallback.
// Kept in electron/ because scripts/ is not packaged; test/about.test.cjs pins
// LEGAL_COPYRIGHT equal to scripts/package-app.cjs.
const path = require('node:path');

const LEGAL_COPYRIGHT = 'Copyright (c) 2026 Seungwoo Kang (GitHub: kang-sw). Licensed under the Apache License, Version 2.0.';
const ABOUT_PATH = '/settings?section=about';
const NOTICES_FILE = 'THIRD_PARTY_NOTICES.md';

// Built here, not in main.cjs: that file runs in a vm context without a URL global.
function aboutUrl(pin) { return new URL(ABOUT_PATH, pin).href; }

function aboutPanelOptions({ version }) {
  return {
    applicationName: 'Werkschaft',
    applicationVersion: String(version),
    copyright: LEGAL_COPYRIGHT,
    credits: 'Open Source Licenses: Settings → About, or ' + NOTICES_FILE + ' in the app resources.',
  };
}

// Packaged: <resources>/THIRD_PARTY_NOTICES.md. Dev runs have no staged copy,
// so fall back to the repository root file; null when neither exists.
function noticesPath({ isPackaged, resourcesPath, existsSync, devRoot = path.join(__dirname, '..', '..', '..') }) {
  const candidates = [];
  if (resourcesPath) candidates.push(path.join(resourcesPath, NOTICES_FILE));
  if (!isPackaged) candidates.push(path.join(devRoot, NOTICES_FILE));
  return candidates.find((file) => { try { return existsSync(file); } catch { return false; } }) || null;
}

module.exports = { LEGAL_COPYRIGHT, ABOUT_PATH, NOTICES_FILE, aboutUrl, aboutPanelOptions, noticesPath };
