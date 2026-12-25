'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const tm = require('../electron/tray-menu.cjs');

test('tray.rs action: ids map to show / check / exit kinds', () => {
  assert.deepEqual(tm.action('tray_show'), { kind: 'show' });
  assert.deepEqual(tm.action('tray_check_updates'), { kind: 'check-updates' });
  assert.deepEqual(tm.action('tray_close'), { kind: 'exit', exit: 'close' });
  assert.deepEqual(tm.action('tray_full_quit'), { kind: 'exit', exit: 'full-quit' });
  assert.deepEqual(tm.action(tm.TRAY.FORCE_RELOAD), { kind: 'force-reload' });
  assert.deepEqual(tm.action(tm.TRAY.REOPEN_WINDOW), { kind: 'reopen-window' });
  assert.equal('exit' in tm.action(tm.TRAY.FORCE_RELOAD), false);
  assert.equal('exit' in tm.action(tm.TRAY.REOPEN_WINDOW), false);
  assert.equal(tm.TRAY.FORCE_RELOAD, 'tray_force_reload');
  assert.equal(tm.TRAY.REOPEN_WINDOW, 'tray_reopen_window');
  assert.equal(tm.action('retry'), null);
  assert.equal(tm.action(undefined), null);
});

test('a left click restores except on macOS', () => {
  assert.equal(tm.menuOnLeftClick('darwin'), true);
  assert.equal(tm.menuOnLeftClick('win32'), false);
  assert.equal(tm.restores('win32', 'left'), true);
  assert.equal(tm.restores('win32', 'right'), false);
  assert.equal(tm.restores('darwin', 'left'), false);
});

test('tray template: labels, order and the update label', () => {
  const clicks = [];
  const items = tm.trayTemplate('Restart to Update (v1.2.3)', (id) => clicks.push(id));
  assert.deepEqual(items.map((i) => i.type === 'separator' ? '-' : i.label),
    ['Show Werkschaft', 'Restart to Update (v1.2.3)', 'Diagnostics', '-', 'Force Reload', 'Reopen Window', '-',
      'Close Werkschaft', 'Quit Werkschaft and Stop the Background Service…']);
  assert.deepEqual(items.map((i) => i.id).filter(Boolean),
    [tm.TRAY.SHOW, tm.TRAY.CHECK_UPDATES, tm.TRAY.FORCE_RELOAD, tm.TRAY.REOPEN_WINDOW, tm.TRAY.CLOSE, tm.TRAY.FULL_QUIT]);
  const byId = (id) => items.find((i) => i.id === id);
  byId(tm.TRAY.SHOW).click();
  byId(tm.TRAY.FULL_QUIT).click();
  assert.deepEqual(clicks, ['tray_show', 'tray_full_quit']);
});

test('tray template: Force Reload and Reopen Window recovery items', () => {
  for (const [locale, forceLabel, reopenLabel] of [['en', 'Force Reload', 'Reopen Window'], ['ko', '강제 새로고침', '창 다시 열기']]) {
    const clicks = [];
    const items = tm.trayTemplate('x', (id) => clicks.push(id), null, locale);
    const force = items.find((i) => i.id === tm.TRAY.FORCE_RELOAD);
    const reopen = items.find((i) => i.id === tm.TRAY.REOPEN_WINDOW);
    assert.equal(force.label, forceLabel, locale);
    assert.equal(reopen.label, reopenLabel, locale);
    assert.equal(force.accelerator, 'CmdOrCtrl+Shift+R');
    assert.equal(force.registerAccelerator, false);
    assert.equal(reopen.accelerator, undefined);
    const at = items.indexOf(force);
    assert.equal(items[at - 1].type, 'separator');
    assert.equal(items[at + 1], reopen);
    assert.equal(items[at + 2].type, 'separator');
    assert.equal(items[at + 3].id, tm.TRAY.CLOSE);
    force.click();
    reopen.click();
    assert.deepEqual(clicks, [tm.TRAY.FORCE_RELOAD, tm.TRAY.REOPEN_WINDOW], locale);
  }
});

function ids(template) {
  const out = [];
  const walk = (items) => {
    for (const item of items) {
      if (item.id) out.push(item.id);
      if (Array.isArray(item.submenu)) walk(item.submenu);
    }
  };
  walk(template);
  return out;
}

test('app menu: Connection and View items on both platforms', () => {
  for (const platform of ['darwin', 'win32']) {
    const template = tm.appMenuTemplate({ platform, updateLabel: tm.CHECK_LABEL, click: () => {}, devTools: true });
    assert.deepEqual(ids(template).sort(), Object.values(tm.MENU).sort(), platform);
    const connection = template.find((m) => m.label === 'Connection');
    assert.deepEqual(connection.submenu.filter((i) => i.label).map((i) => i.label),
      ['Retry', 'Replace background service (same version)', 'Copy Browser Login Link to Clipboard', tm.CHECK_LABEL]);
  }
  const mac = tm.appMenuTemplate({ platform: 'darwin', updateLabel: 'x', click: () => {} });
  assert.deepEqual(mac[0], { role: 'appMenu' });
  assert.equal(mac.find((m) => m.label === 'View').submenu[0].role, 'togglefullscreen');
  const win = tm.appMenuTemplate({ platform: 'win32', updateLabel: 'x', click: () => {} });
  assert.equal(win.at(-2).label, 'View');
  for (const platform of ['darwin', 'win32', 'linux']) {
    const template = tm.appMenuTemplate({ platform, updateLabel: 'x', click: () => {} });
    const help = template.at(-1);
    assert.equal(help.label, 'Help', platform);
    assert.deepEqual(help.submenu.map(i => [i.id, i.label]), [[tm.MENU.ABOUT, 'About Werkschaft']], platform);
  }
  assert.equal(tm.devtoolsItem('darwin').label, 'Toggle Developer Tools');
  assert.equal(tm.devtoolsItem('win32').accelerator, 'Ctrl+Shift+I');
});

test('app menu: developer tools items and F12 only when devTools is allowed', () => {
  const accelerators = template => template.flatMap(m => (Array.isArray(m.submenu) ? m.submenu : [])).map(i => i.accelerator).filter(Boolean);
  for (const platform of ['darwin', 'win32']) {
    const on = tm.appMenuTemplate({ platform, updateLabel: 'x', click: () => {}, devTools: true });
    const view = on.find(m => m.label === 'View').submenu.filter(i => i.id);
    assert.deepEqual(view.slice(0, 2).map(i => i.id), [tm.MENU.DEVTOOLS, tm.MENU.DEVTOOLS_F12], platform);
    assert.ok(accelerators(on).includes('F12'));
    for (const off of [tm.appMenuTemplate({ platform, updateLabel: 'x', click: () => {} }),
      tm.appMenuTemplate({ platform, updateLabel: 'x', click: () => {}, devTools: false })]) {
      const offIds = ids(off);
      assert.ok(!offIds.includes(tm.MENU.DEVTOOLS) && !offIds.includes(tm.MENU.DEVTOOLS_F12), platform);
      assert.ok(!accelerators(off).includes('F12'));
      assert.ok(!accelerators(off).includes(tm.devtoolsItem(platform).accelerator));
      const offView = off.find(m => m.label === 'View').submenu;
      assert.notEqual(offView[platform === 'darwin' ? 2 : 0].type, 'separator', 'no dangling separator');
      assert.equal(offView.filter(i => i.id).length, 6);
    }
  }
});

test('installMenus builds the app menu with or without developer tools', () => {
  for (const devTools of [true, false, undefined]) {
    const e = fakeElectron();
    tm.installMenus({ ...e, platform: 'win32', onAction: () => {}, ...(devTools === undefined ? {} : { devTools }) });
    assert.equal(ids(e.appMenu().template).includes(tm.MENU.DEVTOOLS_F12), devTools === true, String(devTools));
  }
});

test('app menu clicks pass the id and the focused window', () => {
  const seen = [];
  const template = tm.appMenuTemplate({ platform: 'win32', updateLabel: 'x', click: (id, w) => seen.push([id, w]) });
  const view = template.find((m) => m.label === 'View');
  view.submenu.find((i) => i.id === 'zoom_in').click({}, 'window-1');
  assert.deepEqual(seen, [['zoom_in', 'window-1']]);
});

function fakeElectron() {
  const built = [];
  let appMenu = null;
  const trays = [];
  const Menu = {
    buildFromTemplate: (template) => { built.push(template); return { template }; },
    setApplicationMenu: (menu) => { appMenu = menu; },
  };
  class Tray {
    constructor(image) { this.image = image; this.handlers = {}; this.destroyed = false; trays.push(this); }
    setToolTip(text) { this.tooltip = text; }
    setContextMenu(menu) { this.menu = menu; }
    on(name, fn) { this.handlers[name] = fn; }
    destroy() { this.destroyed = true; }
  }
  const image = { isEmpty: () => false, resize: (size) => ({ resized: size, isEmpty: () => false }) };
  const nativeImage = { createFromPath: () => image, createEmpty: () => ({ empty: true }) };
  return { Menu, Tray, nativeImage, built, trays, appMenu: () => appMenu };
}

test('installMenus: tray, tooltip, left click and relabel rebuilding both menus', () => {
  const e = fakeElectron();
  const actions = [];
  const menus = tm.installMenus({ ...e, platform: 'win32', iconPath: '/icon.png', onAction: (id) => actions.push(id) });
  const tray = e.trays[0];
  assert.equal(tray.tooltip, 'Werkschaft');
  assert.equal(menus.tray, tray);
  tray.handlers.click();
  assert.deepEqual(actions, ['tray_show']);
  const before = e.built.length;
  menus.relabelUpdate('Restart to Update (v2.0.0)');
  assert.equal(e.built.length, before + 2);
  assert.equal(tray.menu.template.find((i) => i.id === tm.TRAY.CHECK_UPDATES).label, 'Restart to Update (v2.0.0)');
  menus.relabelUpdate('Restart to Update (v2.0.0)');
  assert.equal(e.built.length, before + 2, 'an unchanged label rebuilds nothing');
  menus.destroy();
  assert.ok(tray.destroyed);
  assert.equal(menus.tray, null);
});

test('installMenus on macOS: resized icon, no left-click handler; a failing action is logged', () => {
  const e = fakeElectron();
  const logs = [];
  tm.installMenus({ ...e, platform: 'darwin', iconPath: '/icon.png', log: (m) => logs.push(m), onAction: () => { throw new Error('boom'); } });
  const tray = e.trays[0];
  assert.deepEqual(tray.image.resized, { width: 18, height: 18 });
  assert.equal(tray.handlers.click, undefined);
  tray.menu.template.find((i) => i.id === tm.TRAY.SHOW).click();
  assert.match(logs[0], /tray_show failed: boom/);
});

test('installMenus survives a Tray that cannot be created', () => {
  const e = fakeElectron();
  const logs = [];
  class Broken { constructor() { throw new Error('no tray'); } }
  const menus = tm.installMenus({ ...e, Tray: Broken, platform: 'win32', onAction: () => {}, log: (m) => logs.push(m) });
  assert.equal(menus.tray, null);
  assert.ok(e.appMenu());
  assert.match(logs[0], /no tray/);
});

test('partially created Linux tray is disposed and unavailable, while app menu remains usable', () => {
  const e = fakeElectron();
  class Broken extends e.Tray { setContextMenu() { throw new Error('no tray host'); } }
  const menus = tm.installMenus({ ...e, Tray: Broken, platform: 'linux', onAction() {} });
  assert.equal(menus.tray, null);
  assert.equal(e.trays[0].destroyed, true);
  assert.ok(e.appMenu().template.find(m => m.label === 'Connection'));
});

test('menuLabel', () => {
  assert.equal(tm.menuLabel(null), 'Check for Updates…');
  assert.equal(tm.menuLabel('1.2.3'), 'Restart to Update (v1.2.3)');
});


test('reload accelerators belong to View and Retry stays explicit', () => {
  for (const platform of ['darwin', 'win32', 'linux']) {
    const clicks = [];
    const menu = tm.appMenuTemplate({ platform, click: (id) => clicks.push(id) });
    const view = menu.find(m => m.label === 'View').submenu;
    const reload = view.find(i => i.id === tm.MENU.RELOAD);
    assert.equal(reload.accelerator, undefined);
    reload.click({}, 'window-1');
    assert.deepEqual(clicks, [tm.MENU.RELOAD]);
    assert.equal(view.find(i => i.id === tm.MENU.FORCE_RELOAD).accelerator, 'CmdOrCtrl+Shift+R');
    assert.equal(menu.find(m => m.label === 'Connection').submenu.find(i => i.id === tm.MENU.RETRY).accelerator, undefined);
  }
});

test('trace Diagnostics status and meeting indicator remain independent without competing accelerators', () => {
  const e = fakeElectron(), actions = [];
  e.Tray.prototype.setImage = function(image) { this.image = image; };
  const menus = tm.installMenus({ ...e, platform: 'win32', onAction: id => actions.push(id) });
  const tray = e.trays[0], meetingImage = {};
  menus.setRecording(true, meetingImage);
  menus.setTraceState({ phase: 'recording', revision: 2 });
  assert.match(tray.tooltip, /Meeting recording.*Perfetto trace recording/);
  assert.equal(tray.image, meetingImage);
  const item = e.appMenu().template.find(m => m.label === 'Diagnostics').submenu[0];
  assert.match(item.label, /Stop and Save/);
  assert.equal(item.accelerator, undefined, 'input handler is the sole physical shortcut route');
  item.click();
  assert.deepEqual(actions, [tm.MENU.TRACE_TOGGLE]);
  for (const phase of ['starting', 'stopping']) {
    menus.setTraceState({ phase });
    assert.equal(e.appMenu().template.find(m => m.label === 'Diagnostics').submenu[0].enabled, false);
  }
  menus.setTraceState({ phase: 'idle' });
  assert.match(tray.tooltip, /Meeting recording/);
  assert.doesNotMatch(tray.tooltip, /Perfetto/);
  assert.equal(tray.image, meetingImage);
  menus.setTraceState({ phase: 'recording' });
  menus.setRecording(false);
  assert.match(tray.tooltip, /Perfetto trace recording/);
  assert.doesNotMatch(tray.tooltip, /Meeting/);
  menus.destroy();
});
