import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';
import {test} from 'node:test';
import {FONT_AREAS, applyFonts, parseFonts, sanitizeFontFamily} from './appearance-fonts.ts';

const template = readFileSync(new URL('../../internal/wsdashboard/assets/dashboard.tmpl', import.meta.url), 'utf8');
const source = template.match(/{{define "appearance-fonts"}}<script>([\s\S]*?)<\/script>{{end}}/)![1]!;
const fixtures: unknown[] = [undefined, null, 7, false, {}, [], '', '  ', '  Menlo, serif  ',
  'a'.repeat(256), 'a'.repeat(257), ';', 'x{y', 'x}y', '<font', 'URL(test)', 'url(test)', '"Noto Sans KR", sans-serif'];
function style() {
  const values: Record<string, string> = {};
  return {values, setProperty(k: string, v: string) { values[k] = v; }, removeProperty(k: string) { delete values[k]; }};
}
function boot(raw: string | null, denied = false) {
  const root = {dataset: {hbStyle: ""}, style: style()};
  const listeners: Record<string, (e: {key: string | null}) => void> = {};
  const win = {
    get localStorage() { if (denied) throw new Error('blocked'); return {getItem: () => raw}; },
    addEventListener(k: string, fn: (e: {key: string | null}) => void) { listeners[k] = fn; },
    WsAppearanceFonts: undefined as unknown as {sanitize(v: unknown): string}
  };
  vm.runInNewContext(source, {window: win, document: {documentElement: root}});
  return {root, win, change(next: string | null, key: string | null = 'ws_dashboard_fonts') { raw = next; listeners.storage!({key}); }};
}
test('head bootstrap and TypeScript share sanitizer and application behavior', () => {
  for (const value of fixtures) {
    const raw = JSON.stringify(Object.fromEntries(FONT_AREAS.map(area => [area, value])));
    const {root, win} = boot(raw);
    assert.equal(win.WsAppearanceFonts.sanitize(value), sanitizeFontFamily(value));
    const expected = {style: style()};
    applyFonts(parseFonts(raw), expected);
    assert.deepEqual(root.style.values, expected.style.values, raw);
  }
  for (const raw of [null, '{', 'null', '[]', '5', '"Menlo"', '{"unknown":"serif"}']) {
    assert.deepEqual(boot(raw).root.style.values, {});
    assert.deepEqual(parseFonts(raw), {});
  }
  assert.deepEqual(boot('{"ui":"serif"}', true).root.style.values, {});
});
test('badge style is normalized before paint, including denied storage and resets', () => {
  for (const raw of [null, '', 's8', 'S0', 's03', ' s4', 's6 ']) {
    assert.equal(boot(raw).root.dataset.hbStyle, 's7');
  }
  assert.equal(boot('s1', true).root.dataset.hbStyle, 's7');
  const fixture = boot('s0');
  assert.equal(fixture.root.dataset.hbStyle, 's0');
  fixture.change('s5', 'ws_dashboard_hb_style');
  assert.equal(fixture.root.dataset.hbStyle, 's5');
  fixture.change(null, null);
  assert.equal(fixture.root.dataset.hbStyle, 's7');
});
test('storage updates reapply all five areas and remove stale overrides', () => {
  const fixture = boot('{"ui":"serif"}');
  fixture.change('{"chat":"cursive","term":"monospace"}');
  assert.deepEqual(fixture.root.style.values, {'--ws-font-chat':'cursive','--ws-font-term':'monospace'});
  fixture.change('{"ui":"serif"}', 'unrelated');
  assert.equal(Object.hasOwn(fixture.root.style.values, '--ws-font-ui'), false);
  fixture.change(null, null);
  assert.deepEqual(fixture.root.style.values, {});
});
test('dashboard defaults copy page stacks, with bootstrap before CSS in each host', () => {
  const css = ['dashboard.css', 'dashboard-status.css', 'dashboard-user-alert.css']
    .map(name => readFileSync(new URL(`../../internal/wsdashboard/assets/${name}`, import.meta.url), 'utf8')).join('');
  const shared = readFileSync(new URL('../../internal/wswhiteboard/assets/page.css', import.meta.url), 'utf8');
  const decl = (text: string, name: string) => text.match(new RegExp(name + ':\\s*([^;]+);'))![1]!.trim();
  assert.equal(decl(css, '--ws-font-ui'), decl(shared, '--wb-sans'));
  assert.equal(decl(css, '--ws-font-code'), decl(shared, '--wb-mono'));
  for (const name of ['session','shell','index','config-settings']) {
    const head = template.split('{{define "' + name + '"}}')[1]!.split('</head>')[0]!;
    assert(head.indexOf('{{template "appearance-fonts" .}}') < head.indexOf('rel="stylesheet"') ||
      head.indexOf('{{template "appearance-fonts" .}}') < head.indexOf('<style>'));
  }
});
