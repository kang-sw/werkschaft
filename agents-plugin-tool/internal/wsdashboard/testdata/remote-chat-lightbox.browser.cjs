// Exercise the same timeline, viewer, gestures and history as the PWA and drawer.
// Playwright serves the document and sealed PNG locally. No adapter connects.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const frontend = path.resolve(__dirname, '../../../frontend');
const esbuild = require(path.join(frontend, 'node_modules/esbuild'));

async function bundle() {
  const built = await esbuild.build({
    stdin: {
      contents: `import { MemoryStore, RemoteChatBroker, mountMobilePwa, mountDesktopDrawer } from "./src/remote-chat.ts";
import * as blobs from "./src/remote-chat/blob-crypto.ts";
window.rc = { MemoryStore, RemoteChatBroker, mountMobilePwa, mountDesktopDrawer, blobs };`,
      resolveDir: frontend, loader: 'ts',
    },
    bundle: true, write: false, format: 'iife', platform: 'browser', target: 'es2022',
  });
  return built.outputFiles[0].text;
}

async function mount(page, script, mobile, imageSize) {
  const origin = 'https://chat.invalid';
  const host = mobile ? '<main id="rc-pwa-root" style="position:fixed;inset:0"></main>'
    : '<aside class="rc-drawer"><main class="rc-drawer-host"></main></aside>';
  const html = '<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">' +
    '<body style="margin:0">' + host;
  let blob;
  await page.route('**/*', route => {
    const url = route.request().url();
    if (url === origin + '/') return route.fulfill({ contentType: 'text/html', body: html });
    if (url === blob?.url) return route.fulfill({ contentType: 'application/octet-stream', body: Buffer.from(blob.bytes) });
    return route.abort();
  });
  await page.goto(origin);
  const initialLength = await page.evaluate(() => history.length);
  if (!mobile) await page.addStyleTag({ path: path.join(__dirname, '../assets/dashboard-remote-chat.css') });
  await page.addScriptTag({ content: script });
  blob = await page.evaluate(async imageSize => {
    const { MemoryStore, blobs } = window.rc;
    const canvas = new OffscreenCanvas(...imageSize);
    const ctx = canvas.getContext('2d');
    ctx.fillStyle = '#6280bf';
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    const png = new Uint8Array(await (await canvas.convertToBlob()).arrayBuffer());
    const key = blobs.newBlobKey();
    const attachment = {
      attach_id: blobs.newBlobID().slice(0, 16), blob_id: blobs.newBlobID(), kind: 'image', name: 'sample.png',
      mime: 'image/png', size: png.length, sha256: await blobs.sha256Hex(png),
      cek: blobs.encodeBase64URL(key.cek), nonce: blobs.encodeBase64URL(key.nonce),
    };
    const store = new MemoryStore();
    const ts = '2026-12-01T00:00:00Z';
    await store.putHost({ host_id: 'pc', host_name: 'PC', relay_url: location.origin, is_local: false,
      slot_id: 'fixture', slot_token: 'fixture', status: 'paired', attachments: true, last_seq: 0, updated_at: ts });
    const members = ['alpha', 'beta'].map(session_reply_id => ({ host_id: 'pc', session_reply_id }));
    for (const member of members) {
      await store.putContact({ ...member, session_label: member.session_reply_id, dir_name: 'project',
        branch_name: 'develop', harness: 'codex', hosted: true, binding_mode: 'remote_bound',
        delivery_mode: 'auto-wake', turn_state: 'idle', status: 'active', updated_at: ts });
    }
    await store.putConversation({ conv_id: 'room', conv_kind: 'group', room_title: 'Photos', members,
      hop_count: 0, hop_budget: 4, hop_paused: false, muted: false, auto_flush: false,
      pending_flush_event_ids: [], created_at: ts, updated_at: ts });
    await store.putMessage({ ...members[0], conv_id: 'room', event_id: 'photo', role: 'agent', ts, updated_at: ts,
      text: 'Photo', sender_label: 'Alpha', receipts: [], display_only: true, attachments: [attachment] });
    window.rc.store = store;
    return { url: location.origin + '/v1/blobs/' + attachment.blob_id, bytes: Array.from(blobs.sealBlob(png, key)) };
  }, imageSize);

  // Tablet layout selects the first room on mount, so its image must already be routable.
  await page.evaluate(async mobile => {
    const { store, RemoteChatBroker, mountMobilePwa, mountDesktopDrawer } = window.rc;
    const broker = new RemoteChatBroker({ store });
    await broker.ready;
    if (broker.listConversations().length !== 1) throw new Error('Expected one visible fixture room');
    const mount = mobile ? mountMobilePwa : mountDesktopDrawer;
    const view = mount(document.querySelector('main'), { broker, locale: 'en' });
    window.dispose = () => { view.destroy(); broker.close(); store.close(); };
  }, mobile);
  return initialLength;
}

function near(actual, expected, label) {
  assert.ok(Math.abs(actual - expected) <= 0.5, `${label}: expected ${expected}, got ${actual}`);
}

function sameBox(actual, expected, label) {
  for (const key of ['x', 'y', 'width', 'height']) near(actual[key], expected[key], label + ' ' + key);
}

async function geometry(page) {
  return page.locator('.rc-lightbox-img').evaluate(async img => {
    await img.decode();
    const box = selector => document.querySelector(selector).getBoundingClientRect().toJSON();
    const style = selector => getComputedStyle(document.querySelector(selector));
    const backdrop = style('.rc-lightbox-backdrop'), card = style('.rc-lightbox-card');
    const stage = style('.rc-lightbox-stage');
    return {
      root: box('.rc-root'), backdrop: box('.rc-lightbox-backdrop'), card: box('.rc-lightbox-card'),
      stage: box('.rc-lightbox-stage'), image: box('.rc-lightbox-img'),
      align: backdrop.alignItems, padding: backdrop.padding, cardMax: card.maxHeight,
      stageMax: stage.maxHeight, imageMax: getComputedStyle(img).maxHeight,
      overflow: stage.overflow, radius: stage.borderRadius,
    };
  });
}

// Double the finger separation about the center, using Chromium's touch event path.
async function pinch(page, viewport) {
  const session = await page.context().newCDPSession(page);
  const fingers = radius => [-1, 1].map((side, id) => ({
    id, x: viewport.width / 2 + side * radius, y: viewport.height / 2,
  }));
  try {
    await session.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: fingers(40) });
    await session.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: fingers(80) });
    await session.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
  } finally { await session.detach(); }
  return page.locator('.rc-lightbox-img').evaluate(img => new Promise(resolve => {
    // Chromium computes intersection after transforms and all ancestor clips.
    const observer = new IntersectionObserver(([entry]) => {
      observer.disconnect();
      const transform = new DOMMatrixReadOnly(getComputedStyle(img).transform);
      resolve({ image: entry.boundingClientRect.toJSON(), visible: entry.intersectionRect.toJSON(),
        imageScale: [transform.a, transform.d],
        stage: img.closest('.rc-lightbox-stage').getBoundingClientRect().toJSON(), scale: visualViewport.scale });
    });
    observer.observe(img);
  }));
}

function size(box) {
  return Math.round(box.width) + 'x' + Math.round(box.height);
}

async function checkMobile(page, g, viewport, [width, height]) {
  const screen = { x: 0, y: 0, ...viewport };
  for (const name of ['root', 'backdrop', 'card', 'stage']) sameBox(g[name], screen, name);
  assert.equal(g.align, 'stretch');
  assert.equal(g.padding, '0px');
  assert.equal(g.cardMax, 'none');
  assert.equal(g.stageMax, 'none');
  assert.equal(g.imageMax, '100%');
  assert.equal(g.overflow, 'hidden');
  assert.equal(g.radius, '0px');
  const fit = Math.min(viewport.width / width, viewport.height / height);
  sameBox(g.image, { width: width * fit, height: height * fit,
    x: (viewport.width - width * fit) / 2, y: (viewport.height - height * fit) / 2 }, 'fitted');

  const zoom = await pinch(page, viewport);
  assert.equal(zoom.scale, 1, 'pinch leaves the page at 1x');
  assert.deepEqual(zoom.imageScale, [2, 2], 'pinch scales the image transform');
  sameBox(zoom.stage, screen, 'pinched stage');
  near(zoom.image.width, g.image.width * 2, 'pinched width');
  near(zoom.image.height, g.image.height * 2, 'pinched height');
  assert.ok(zoom.image.x < 0 && zoom.image.y < 0 &&
    zoom.image.right > screen.width && zoom.image.bottom > screen.height, '2x image extends beyond every edge');
  sameBox(zoom.visible, screen, 'visible image after clipping');
  return ' 2x=' + size(zoom.image) + ' visible=' + size(zoom.visible);
}

function checkDrawer(g, viewport) {
  assert.ok(g.root.width < viewport.width && g.root.height < viewport.height);
  sameBox(g.backdrop, g.root, 'drawer backdrop');
  assert.equal(g.align, 'center');
  assert.equal(g.padding, '12px');
  assert.equal(g.cardMax, '94%');
  near(g.card.width, Math.min(960, g.root.width - 24), 'drawer card width');
  near(g.card.y + g.card.height / 2, g.root.y + g.root.height / 2, 'centered card');
  assert.ok(g.card.height <= (g.root.height - 24) * 0.94 + 0.5);
  near(parseFloat(g.stageMax), viewport.height * 0.72, 'drawer stage cap');
  near(parseFloat(g.imageMax), viewport.height * 0.70, 'drawer image cap');
  assert.ok(g.stage.height <= viewport.height * 0.72 && g.stage.width < g.card.width);
  near(g.image.height, viewport.height * 0.70, 'portrait image at drawer cap');
}

async function check(browser, script, viewport, imageSize, mobile = true) {
  const page = await browser.newPage({ viewport, hasTouch: mobile, isMobile: mobile, reducedMotion: 'reduce' });
  applyDefaultTimeouts(page);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  page.on('console', msg => {
    if (['error', 'warning'].includes(msg.type())) errors.push(msg.text());
  });
  try {
    const initialLength = await mount(page, script, mobile, imageSize);
    const phone = mobile && viewport.width < 768;
    const root = page.locator('.rc-root');
    assert.equal(await root.getAttribute('data-mode'), mobile ? 'mobile' : 'desktop');
    assert.equal(await root.getAttribute('data-layout'), phone ? 'mobile' : 'tablet');
    const list = page.locator('.rc-conv-item');
    const preview = page.locator('[data-event-id="photo"] button.rc-att-image');
    await list.click();
    await preview.click();
    const g = await geometry(page);
    const extra = mobile ? await checkMobile(page, g, viewport, imageSize) : '';
    if (!mobile) checkDrawer(g, viewport);

    const close = async selector => {
      const overlay = page.locator(selector);
      await overlay.waitFor({ state: 'visible' });
      if (mobile) {
        await page.evaluate(() => history.back());
      } else {
        assert.equal(await page.evaluate(() => history.length), initialLength, selector + ' pushed drawer history');
        await page.keyboard.press('Escape');
      }
      await overlay.waitFor({ state: 'hidden' });
      assert.equal(await page.locator('.rc-shell').getAttribute('data-pane'), 'chat', selector);
      assert.ok(await preview.isVisible(), 'the photo remains in the open chat');
    };
    await close('.rc-lightbox-backdrop');
    await page.locator('.rc-room-trigger').click();
    await close('.rc-room-panel-backdrop');
    if (phone) {
      await page.evaluate(() => history.back());
      await list.waitFor({ state: 'visible' });
      assert.equal(await page.locator('.rc-shell').getAttribute('data-pane'), 'list');
      assert.ok(await preview.isHidden());
    }
    if (!mobile) assert.equal(await page.evaluate(() => history.length), initialLength, 'drawer after Escape');
    await page.evaluate(() => window.dispose());
    assert.deepEqual(errors, []);
    const navigation = phone ? 'Back=chat,chat,list' : mobile ? 'Back=chat,chat' : 'history unchanged';
    console.log(`${mobile ? 'PWA' : 'drawer'} ${size(viewport)} backdrop=${size(g.backdrop)} card=${size(g.card)}` +
      ` stage=${size(g.stage)} fit=${size(g.image)}${extra} ${navigation}`);
  } finally { await page.close(); }
}

(async () => {
  const script = await bundle();
  const browser = await chromium.launch();
  try {
    await check(browser, script, { width: 390, height: 844 }, [1200, 2000]);
    await check(browser, script, { width: 844, height: 390 }, [2400, 900]);
    await check(browser, script, { width: 1024, height: 768 }, [1600, 1440]);
    await check(browser, script, { width: 1440, height: 900 }, [1200, 2000], false);
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
