'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const context = vm.createContext({ console, setTimeout, clearTimeout });
// No real DOM: DOMPurify can throw after grammar acceptance. Never classify
// that failure as a syntax rejection; the invalid control proves parser access.
vm.runInContext(fs.readFileSync(path.join(__dirname, '../assets/mermaid/mermaid.min.js'), 'utf8'), context);
const mermaid = context.__esbuild_esm_mermaid_nm.mermaid.default;
mermaid.initialize({ startOnLoad: false });
const fixtures = JSON.parse(fs.readFileSync(path.join(__dirname, 'mermaid-lint-fixtures.json'), 'utf8'));

async function rejection(source) {
  try {
    await mermaid.parse(source);
    return '';
  } catch (error) {
    return String(error.message || error);
  }
}

test('stub reaches the real Mermaid grammar', async () => {
  assert.match(await rejection('flowchart TD\nA -> B'), /Parse error|Lexical error/);
});

for (const [i, fixture] of fixtures.entries()) {
  test(`${i}: ${fixture.source.replace(/\n/g, ' / ')}`, async () => {
    assert.ok(fixture.expect === 'warn' || fixture.expect === 'clean', 'fixture expectation');
    const error = await rejection(fixture.source);
    const rejected = /Parse error|Lexical error/.test(error);
    assert.equal(rejected, fixture.expect === 'warn', error || 'grammar accepted');
  });
}
