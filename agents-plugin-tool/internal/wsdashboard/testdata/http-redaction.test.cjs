'use strict';

// Pins the dashboard's browser credential-redaction mirrors to the shared
// wsredact fixture. Secret values are generated at runtime and never printed.

const test = require('node:test');
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const fixture = JSON.parse(fs.readFileSync(
  path.resolve(__dirname, '../../wsredact/testdata/http_redaction.json'), 'utf8'));

function extract(asset, rulesName, fnName) {
  const src = fs.readFileSync(path.resolve(__dirname, '../assets', asset), 'utf8');
  const rulesStart = src.indexOf('var ' + rulesName + ' = [');
  const rulesEnd = src.indexOf('\n  ];\n', rulesStart);
  const fnStart = src.indexOf('function ' + fnName + '(s) {');
  const fnEnd = src.indexOf('\n  }\n', fnStart);
  assert.ok(rulesStart >= 0 && rulesEnd > rulesStart, asset + ': ' + rulesName + ' not found');
  assert.ok(fnStart >= 0 && fnEnd > fnStart, asset + ': ' + fnName + ' not found');
  const code = src.slice(rulesStart, rulesEnd + 5) + '\n' + src.slice(fnStart, fnEnd + 4) +
    '\nthis.redact = ' + fnName + ';';
  const ctx = {};
  vm.runInNewContext(code, ctx);
  return ctx.redact;
}

function chars(n) {
  const bytes = crypto.randomBytes(n);
  let out = '';
  for (const b of bytes) out += fixture.charset[b % fixture.charset.length];
  return out;
}

function fill(c) {
  const values = {};
  const input = c.input.replace(/\{\{([a-z_]+)\}\}/g, (_, name) => {
    if (!(name in values)) {
      const gen = fixture.generators[name];
      assert.ok(gen && gen.length > 0, c.name + ': unknown generator ' + name);
      values[name] = gen.prefix + chars(gen.length);
    }
    return values[name];
  });
  return { input, values };
}

// conceal puts generated values back as placeholders and hides any partial
// run of one, so an assertion message never prints synthetic secret material.
function conceal(s, values) {
  for (const [name, v] of Object.entries(values)) s = s.split(v).join('{{' + name + '}}');
  return s.replace(/[A-Za-z0-9_-]{6,}/g, (run) =>
    Object.values(values).some((v) => v.includes(run)) ? '<partial>' : run);
}

const mirrors = [
  ['dashboard-settings.js', 'dcSettingsRedactRules', 'dcSettingsRedact'],
  ['dashboard-daemon-bridge-frame.js', 'DC_REDACT_RULES', 'dcRedactText'],
];

for (const [asset, rulesName, fnName] of mirrors) {
  test(asset + ' ' + fnName + ' matches the shared credential fixture', () => {
    assert.equal(fixture.mask, '[REDACTED]');
    const redact = extract(asset, rulesName, fnName);
    let checked = 0;
    for (const c of fixture.cases) {
      // Browser mirrors hold no request-local active secrets.
      if (c.active && c.active.length) continue;
      const { input, values } = fill(c);
      const got = redact(input);
      const leaked = Object.entries(values).filter(([, v]) => got.includes(v)).map(([name]) => name);
      assert.deepEqual(leaked, [], c.name + ': leaked ' + leaked.join(','));
      assert.ok(got === c.want, c.name + ': got ' + JSON.stringify(conceal(got, values)) +
        ', want ' + JSON.stringify(c.want));
      checked++;
    }
    assert.ok(checked > 20, 'too few fixture cases checked: ' + checked);
  });
}
