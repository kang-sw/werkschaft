// Run locally: node --test agents-plugin-tool/internal/wsdashboard/testdata/update-failed-detail.test.cjs
// The desktop update check-error toast keys: every locale's *_detail string
// is its fallback, a separator, and {0}. The toast mapping itself moved to
// frontend/src/lib/updates-desktop.ts (sole onStatus listener of the
// Updates popover); updates-desktop.test.ts covers the detail/fallback
// choice for canary, stable-return, and generic checks.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');

test('every locale detail string is the failed string, a separator, and {0}', () => {
  // Pin the shape directly: detail == failed + separator-only + {0} in all locales.
  const locales = ['de', 'en', 'es', 'fr', 'it', 'ja', 'ko', 'pt-BR', 'ru', 'zh-Hans', 'zh-Hant'];
  const bases = ['js.update.canary.failed', 'js.update.stable.failed', 'js.update.failed'];
  for (const locale of locales) {
    const table = JSON.parse(fs.readFileSync(
      path.join(__dirname, '..', '..', 'wsi18n', 'tables', locale + '.json'), 'utf8'));
    for (const base of bases) {
      const detail = table[base + '_detail'];
      assert.equal(typeof detail, 'string', `${locale} ${base}_detail`);
      assert.ok(detail.startsWith(table[base]), `${locale} ${base}_detail prefix`);
      const middle = detail.slice(table[base].length, -'{0}'.length);
      assert.match(middle, /^\s*[:：]\s*$/, `${locale} ${base}_detail separator ${JSON.stringify(middle)}`);
      assert.ok(detail.endsWith('{0}'), `${locale} ${base}_detail placeholder`);
    }
  }
});
