//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestPreviewEditBrowser exercises the real file routes and gallery lifecycle.
// The script lives here so its fixture, assertions and optional captures remain
// one reviewable unit. Race fixtures gate real JSON responses at the client;
// only the explicit error and old-daemon cases replace response status/data.
func TestPreviewEditBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t, func(o *DaemonOptions) { o.Config, _ = workflowModeTestBackend(t) })
	addLivePeer(t, f)
	bindTestAlertHistory(t, f.d)
	projection, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer projection.Close()
	f.d.SetLockService(wakeLockService{projection})
	script := filepath.Join(t.TempDir(), "preview-edit.cjs")
	if err := os.WriteFile(script, []byte(previewEditBrowserScript), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{
		"locked_feedback", "explicit_save_revert_cache", "markdown_draft",
		"conflict_actions", "deleted_recreation", "eye_reload_close_guards",
		"slot_same_file_guards", "promote_global_guards", "global_sse",
		"beforeunload", "unlock_fresh_source", "promote_pending_draft", "session_leave", "explorer_pane", "outside_readonly",
		"old_daemon", "narrow_scroll", "reload_intervening_200", "reload_intervening_500",
		"cached_preview_intervening", "close_conflict_retry_keep", "close_conflict_retry_save",
		"close_save_intervening", "close_save_error", "demote_same_file_guard",
	} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, node, script, f.base, f.project, scenario).CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("Chromium preview editing %s: %v", scenario, err)
			}
		})
	}
}

const previewEditBrowserScript = `
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, root, scenario] = process.argv.slice(2);
const budget = process.env.CI && !/^(0|false)$/i.test(process.env.CI) ? 45000 : 15000;
const shots = process.env.WS_PREVIEW_EDIT_SHOT_DIR;
const prefix = 'preview-edit-' + scenario;
const textName = prefix + '.txt', mdName = prefix + '.md';
const original = 'name: preview editor\nmode: explicit-save\n';
const read = name => fs.readFileSync(path.join(root, name), 'utf8');
const write = (name, text) => fs.writeFileSync(path.join(root, name), text);
const errors = [], dialogs = [], saves = [], panelMutations = [], markdownRequests = [];
let browser, ctx, tab, page;
const card = () => page.locator('.bcard[data-kind="preview"]:not([data-global-card])');
const eye = c => c.locator('[data-pv-eye]');
const editor = c => c.locator('textarea.pv-editor');
const guard = c => c.locator('[data-pv-banner="guard"]');
const conflict = c => c.locator('[data-pv-banner="conflict"]');
async function wait(fn, label) {
  const deadline = Date.now() + budget;
  let value;
  do {
    value = await fn();
    if (value) return value;
    // Bounded condition polling, never a fixed settling sleep.
    await new Promise(resolve => setTimeout(resolve, 25));
  } while (Date.now() < deadline);
  throw new Error('timed out: ' + label);
}
async function frames() {
  await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
}
async function hasClass(c, cls, expected = true) {
  await wait(async () => (await c.evaluate((el, name) => el.classList.contains(name), cls)) === expected, cls + '=' + expected);
}
async function value(c, expected) {
  await wait(async () => await editor(c).inputValue() === expected, 'exact editor buffer ' + JSON.stringify(expected));
}
async function clean(c) {
  await hasClass(c, 'pv-is-dirty', false);
  assert.equal(await c.locator('[data-pv-act="save"]').isDisabled(), true);
}
async function dirty(c, text) {
  await editor(c).fill(text);
  await hasClass(c, 'pv-is-dirty');
  assert.equal(await c.locator('[data-state="dirty"]').textContent(), '미저장');
  assert.equal(await c.locator('[data-pv-act="revert"]').isVisible(), true);
  assert.equal(await c.locator('[data-pv-act="save"]').isEnabled(), true);
}
async function open(name = textName, options = {}) {
  await page.evaluate(({ name, options }) => { window.previewTestCard = WsPreview.open(name, options); }, { name, options });
  const c = card();
  await eye(c).waitFor({ state: 'visible' });
  await wait(async () => await eye(c).isEnabled() || await eye(c).getAttribute('title'), 'preview metadata');
  return c;
}
async function unlock(c) {
  await eye(c).click();
  await editor(c).waitFor({ state: 'visible' });
  await hasClass(c, 'pv-is-editing');
  assert.equal(await eye(c).getAttribute('aria-pressed'), 'false');
}
async function save(c, name, text, shortcut = false) {
  const count = saves.length;
  if (shortcut) await editor(c).press('Control+s');
  else await c.locator('[data-pv-act="save"]').click();
  await wait(() => saves.length > count, 'save request dispatched');
  await clean(c);
  assert.equal(read(name), text, 'exact disk bytes after explicit save');
}
async function shot(c, name) {
  if (!shots) return;
  fs.mkdirSync(shots, { recursive: true });
  await c.screenshot({ path: path.join(shots, 'live-' + name + '.png'), animations: 'allow' });
  console.log('capture live-' + name + '.png');
}
async function comfortable(c, width = 600) {
  await c.evaluate((el, w) => {
    el.style.setProperty('width', w + 'px', 'important');
    el.style.setProperty('min-width', w + 'px', 'important');
    el.style.setProperty('max-width', w + 'px', 'important');
  }, width);
  await frames();
}
async function chooseGuard(c, action) {
  await guard(c).waitFor({ state: 'visible' });
  const labels = { save: '저장 후 계속', discard: '변경 버리고 계속', cancel: '취소' };
  assert.equal(await c.locator('[data-pv-guard="' + action + '"]').textContent(), labels[action]);
  await c.locator('[data-pv-guard="' + action + '"]').click();
  await guard(c).waitFor({ state: 'hidden' });
}
async function reload(c) {
  // Match the real icon action, not an implementation-only reload helper. A
  // trackable card keeps one persistent Refresh node whose title names the hold.
  const refresh = c.locator('.bc-acts [data-pv-refresh]');
  if (await refresh.count()) await refresh.click();
  else await c.getByTitle(await page.evaluate(() => wsT('js.preview.reload')), { exact: true }).click();
}
async function close(c) {
  await c.locator('.bc-close').click();
}
async function globalAPI(body) {
  return page.evaluate(async body => {
    const res = await fetch('/api/gallery/global-panels', body ? {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body)
    } : {});
    if (!res.ok) throw new Error('global panels HTTP ' + res.status);
    return res.json();
  }, body);
}
async function clearGlobals() {
  for (const p of (await globalAPI()).panels || []) await globalAPI({ action: 'remove', id: p.id });
}
async function globalCard(name) {
  const res = await globalAPI({ action: 'add', kind: 'preview', title: name, data: { root, path: name } });
  const id = res.panel.id;
  await page.locator('.gal-dot.global[data-global="' + id + '"]').click();
  const c = page.locator('.bcard[data-global-card="' + id + '"]');
  await eye(c).waitFor({ state: 'visible' });
  return { c, id };
}
async function promote(c) {
  await page.evaluate(() => previewTestCard.menuBtn.click());
  await page.locator('.lmenu [data-act="promote"]').click();
}
// Hold one real response after its body is read. Supplying an already-parsed
// JSON promise makes release deterministic: the next MessageChannel task runs
// only after the application's promise continuations have consumed the result.
async function holdJSON(endpoint, status) {
  await page.evaluate(({ endpoint, status }) => {
    const nativeFetch = window.fetch;
    window.previewHeld = { ready: false };
    window.fetch = function(input, options) {
      if (!String(input).split('?')[0].endsWith(endpoint)) return nativeFetch(input, options);
      window.fetch = nativeFetch;
      return nativeFetch(input, options).then(async response => {
        const json = await response.json();
        return new Promise(resolve => {
          previewHeld.release = () => resolve({
            status: status || response.status,
            ok: status ? status >= 200 && status < 300 : response.ok,
            json: () => Promise.resolve(json)
          });
          previewHeld.ready = true;
        });
      });
    };
  }, { endpoint, status });
}
async function heldReady() {
  await page.waitForFunction(() => previewHeld.ready);
}
async function releaseJSON() {
  await page.evaluate(() => new Promise(resolve => {
    const channel = new MessageChannel();
    channel.port1.onmessage = () => { channel.port1.close(); channel.port2.close(); resolve(); };
    previewHeld.release();
    channel.port2.postMessage(null);
  }));
}
async function reloadIntervening(status) {
  const c = await open(); await unlock(c);
  const baseline = await page.evaluate(() => previewTestCard._pvEdit.sha256);
  await holdJSON('/fs/source', status);
  await reload(c); await heldReady();
  const draft = original + 'typed during reload\n';
  await dirty(c, draft); await releaseJSON();
  await value(c, draft); await hasClass(c, 'pv-is-editing'); await hasClass(c, 'pv-is-dirty');
  assert.equal(await page.evaluate(() => WsPreview.hasDirty()), true);
  assert.equal(await page.evaluate(() => previewTestCard._pvEdit.sha256), baseline);
  assert.equal(await eye(c).isEnabled(), true, 'typing supersedes reload immediately');
  // The preserved draft still compares against its original SHA, never unseen disk bytes.
  write(textName, 'external edit after reload\n');
  await c.locator('[data-pv-act="save"]').click(); await conflict(c).waitFor();
  await value(c, draft);
}
const tests = {
  reload_intervening_200: () => reloadIntervening(200),
  reload_intervening_500: () => reloadIntervening(500),
  async cached_preview_intervening() {
    let c = await open(); await close(c); await c.waitFor({ state: 'detached' });
    write(textName, 'changed background preview\n');
    await holdJSON('/fs/preview');
    c = await open(); await heldReady();
    assert((await c.locator('.bc-body').textContent()).includes(original), 'cached render precedes fresh response');
    await unlock(c); await dirty(c, 'cached preview draft\n');
    await releaseJSON();
    await value(c, 'cached preview draft\n'); await hasClass(c, 'pv-is-editing');
    assert.equal(await page.evaluate(() => WsPreview.hasDirty()), true);
  },
  async close_conflict_retry_keep() {
    const c = await open(); await unlock(c); await dirty(c, 'conflict close draft\n');
    write(textName, 'external conflict\n');
    await close(c); await chooseGuard(c, 'save'); await conflict(c).waitFor();
    await holdJSON('/fs/save');
    await editor(c).press('Control+s'); await heldReady();
    await releaseJSON(); await conflict(c).waitFor();
    assert.equal(saves.length, 2, 'ordinary retry receives a second real 409');
    await c.locator('[data-pv-conflict="keep"]').click();
    await page.waitForFunction(() => !previewTestCard._closingAsk);
    await close(c); await guard(c).waitFor();
    await chooseGuard(c, 'cancel'); await value(c, 'conflict close draft\n');
  },
  async close_conflict_retry_save() {
    const c = await open(); await unlock(c); await dirty(c, 'retry saved cleanly\n');
    write(textName, 'external conflict\n');
    await close(c); await chooseGuard(c, 'save'); await conflict(c).waitFor();
    write(textName, original); // Align disk with the SHA the editor actually loaded.
    await c.locator('[data-pv-act="save"]').click();
    await c.waitFor({ state: 'detached' });
    assert.equal(read(textName), 'retry saved cleanly\n'); assert.equal(saves.length, 2);
  },
  async close_save_intervening() {
    const c = await open(); await unlock(c); await dirty(c, 'first save\n');
    await holdJSON('/fs/save');
    await close(c); await chooseGuard(c, 'save'); await heldReady();
    await editor(c).fill('typed during save\n');
    await editor(c).press('Control+s'); // Must not steal the active save's resolver.
    await releaseJSON();
    await page.waitForFunction(() => !previewTestCard._closingAsk);
    await value(c, 'typed during save\n'); await hasClass(c, 'pv-is-dirty');
    assert.equal(read(textName), 'first save\n'); assert.equal(saves.length, 1);
    await close(c); await chooseGuard(c, 'cancel');
  },
  async close_save_error() {
    const c = await open(); await unlock(c); await dirty(c, 'error draft\n');
    await holdJSON('/fs/save', 500);
    await close(c); await chooseGuard(c, 'save'); await heldReady(); await releaseJSON();
    await c.locator('[data-pv-banner="error"]').waitFor();
    await page.waitForFunction(() => !previewTestCard._closingAsk);
    await value(c, 'error draft\n'); await close(c); await chooseGuard(c, 'cancel');
  },
  async demote_same_file_guard() {
    await clearGlobals();
    const c = await open(textName, { root, keep: true });
    await unlock(c); await dirty(c, 'existing session draft\n');
    const { c: g, id } = await globalCard(textName);
    await unlock(g); await dirty(g, 'global discarded draft\n');
    await page.evaluate(() => {
      const prepare = WsPreview.prepareOpen;
      window.previewPrepareCalls = 0;
      WsPreview.prepareOpen = function(...args) {
        previewPrepareCalls++;
        return window.previewPrepareDone = prepare.apply(this, args);
      };
    });
    async function demote() {
      await page.locator('.gal-dot.global[data-global="' + id + '"]').click();
      await g.locator('.bc-menu').click();
      await page.locator('.lmenu [data-act="demote"]').click();
    }
    const mutations = panelMutations.length;
    await demote(); await chooseGuard(g, 'discard');
    await guard(c).waitFor(); await chooseGuard(c, 'cancel');
    assert.equal(await page.evaluate(() => previewPrepareDone), false);
    assert.equal(panelMutations.length, mutations, 'cancelling session guard sends zero remove POSTs');
    assert.equal(await page.evaluate(() => !!previewTestCard.pinned), false);
    await value(c, 'existing session draft\n'); await hasClass(c, 'pv-is-dirty');
    assert.equal(await g.count(), 1, 'global remains mounted after cancelling second guard');
    assert((await globalAPI()).panels.some(p => p.id === id), 'global remains on server');
    await demote(); await chooseGuard(c, 'discard');
    assert.equal(await page.evaluate(() => previewPrepareDone), true);
    await g.waitFor({ state: 'detached' });
    await wait(() => page.evaluate(() => previewTestCard.pinned), 'session pinned after guarded demotion');
    assert.equal(await guard(c).count(), 0, 'discard does not reopen a duplicate guard');
    assert.equal(await page.evaluate(() => WsPreview.hasDirty()), false);
    assert.equal(await page.evaluate(() => previewPrepareCalls), 2);
    assert.equal(panelMutations.slice(mutations).filter(p => p.action === 'remove' && p.id === id).length, 1);
    assert.equal((await globalAPI()).panels.some(p => p.id === id), false);
  },
  async locked_feedback() {
    const c = await open();
    await comfortable(c);
    await hasClass(c, 'pv-is-view-only');
    assert.equal(await eye(c).getAttribute('aria-pressed'), 'true');
    assert.equal(await c.locator('.bc-edbar').isVisible(), false);
    assert.equal(await c.locator('.pv-foot').isVisible(), false);
    assert.equal(await c.locator('.bc-body').getAttribute('tabindex'), '0');
    // The blue pressed color must differ from the released editing button.
    const lockedColor = await eye(c).evaluate(el => getComputedStyle(el).backgroundColor);
    await shot(c, 'view-locked');
    const body = c.locator('.bc-body');
    for (const key of ['Control+c', 'Control+a']) {
      await body.focus(); await body.press(key); await frames();
      assert.equal(await eye(c).evaluate(el => el.classList.contains('is-denied-flash')), false);
      assert.equal(await c.locator('.pv-eye-pop.is-open').count(), 0);
    }
    for (const key of ['a', 'Backspace', 'Delete', 'Enter']) {
      await body.focus(); await body.press(key);
      await hasClass(eye(c), 'is-denied-flash');
      await c.locator('.pv-eye-pop.is-open').waitFor({ state: 'visible' });
      assert((await c.locator('.pv-eye-pop').textContent()).includes('보기 전용 모드입니다 · 눌러서 해제하기'));
      if (key === 'a') await shot(c, 'denied-flash');
      // Closing and waiting for the prior pulse makes every key prove a new pulse.
      await c.locator('.pv-eye-pop-x').click();
      await hasClass(eye(c), 'is-denied-flash', false);
    }
    await body.press('a');
    await c.locator('.pv-eye-pop-act').click();
    await editor(c).waitFor({ state: 'visible' });
    assert.equal(await editor(c).evaluate(el => document.activeElement === el), true);
    assert.equal(await eye(c).getAttribute('aria-pressed'), 'false');
    assert.notEqual(await eye(c).evaluate(el => getComputedStyle(el).backgroundColor), lockedColor);
    await eye(c).click(); await hasClass(c, 'pv-is-view-only');
    await unlock(c);
  },
  async explicit_save_revert_cache() {
    const c = await open(); await comfortable(c); await unlock(c);
    await dirty(c, original + 'draft: unsaved\n'); await frames();
    assert.equal(saves.length, 0, 'typing sends no saves');
    await shot(c, 'edit-text');
    await c.locator('[data-pv-act="revert"]').click();
    await value(c, original); await clean(c);
    assert.equal(await c.locator('[data-pv-act="revert"]').isVisible(), false);
    assert.equal(saves.length, 0, 'revert sends no saves');
    const updated = original + 'saved: 한글 ✓\n';
    await dirty(c, updated); await save(c, textName, updated, true);
    assert.equal(await c.locator('[data-state="saved"]').textContent(), '저장됨');
    const count = saves.length, stat = fs.statSync(path.join(root, textName));
    await editor(c).press('Control+s'); await frames();
    assert.equal(saves.length, count, 'clean Ctrl+S is a no-op');
    assert.equal(fs.statSync(path.join(root, textName)).mtimeMs, stat.mtimeMs);
    await eye(c).click(); await hasClass(c, 'pv-is-view-only');
    assert((await c.locator('.bc-body').textContent()).includes(updated), 'relocking uses fresh cache');
    await reload(c);
    await wait(async () => (await c.locator('.bc-body').textContent()).includes(updated), 'reload shows saved content');
  },
  async markdown_draft() {
    const c = await open(mdName); await comfortable(c); await unlock(c);
    const draft = '# 새 제목\n\n**굵은 초안**\n\n<script>alert(1)</script>\n';
    await dirty(c, draft);
    assert.equal(read(mdName), '# Original\n\nMarkdown baseline.\n');
    await c.locator('[data-pv-md-mode="preview"]').click();
    await c.locator('.pv-draft-note').waitFor({ state: 'visible' });
    await c.locator('article.pv-md h1').filter({ hasText: '새 제목' }).waitFor();
    assert.equal(await c.locator('article.pv-md strong').textContent(), '굵은 초안');
    assert.equal(await c.locator('article.pv-md script').count(), 0);
    assert.equal(dialogs.length, 0, 'raw script never executes');
    assert.equal(markdownRequests.length, 1);
    assert.equal(saves.length, 0); assert.equal(read(mdName), '# Original\n\nMarkdown baseline.\n');
    await shot(c, 'edit-md-preview');
    await c.locator('[data-pv-md-mode="edit"]').click(); await value(c, draft);
    await c.locator('[data-pv-md-mode="preview"]').click();
    await c.locator('.bc-body').focus();
    await c.locator('.bc-body').press('Control+s');
    await clean(c); assert.equal(read(mdName), draft);
    await eye(c).click(); await hasClass(c, 'pv-is-view-only');
    assert.equal(await c.locator('article.pv-md h1').textContent(), '새 제목');
  },
  async conflict_actions() {
    const c = await open(); await comfortable(c); await unlock(c);
    const draft = original + 'my draft\n';
    await dirty(c, draft); write(textName, 'external one\n');
    await c.locator('[data-pv-act="save"]').click(); await conflict(c).waitFor();
    for (const [action, label] of [['reload', '디스크 버전 다시 불러오기'], ['force', '내 변경으로 덮어쓰기'], ['keep', '계속 편집']])
      assert.equal(await c.locator('[data-pv-conflict="' + action + '"]').textContent(), label);
    await shot(c, 'conflict-409');
    await c.locator('[data-pv-conflict="keep"]').click();
    await conflict(c).waitFor({ state: 'hidden' }); await value(c, draft);
    assert.equal(read(textName), 'external one\n');
    await c.locator('[data-pv-act="save"]').click(); await conflict(c).waitFor();
    await c.locator('[data-pv-conflict="reload"]').click();
    await value(c, 'external one\n'); await clean(c);
    await dirty(c, 'my forced edit\n'); write(textName, 'external two\n');
    await c.locator('[data-pv-act="save"]').click(); await conflict(c).waitFor();
    await c.locator('[data-pv-conflict="force"]').click(); await clean(c);
    assert.equal(read(textName), 'my forced edit\n');
    assert.equal(saves.at(-1).force, true);
  },
  async deleted_recreation() {
    const c = await open(); await unlock(c); await dirty(c, 'recreated\n');
    fs.unlinkSync(path.join(root, textName));
    await c.locator('[data-pv-act="save"]').click();
    await c.locator('[data-pv-banner="conflict"][data-pv-missing="1"]').waitFor();
    assert.match(await conflict(c).textContent(), /삭제/);
    await c.locator('[data-pv-conflict="force"]').click(); await clean(c);
    assert.equal(read(textName), 'recreated\n');
    assert.equal(saves.at(-1).force, true);
  },
  async eye_reload_close_guards() {
    for (const trigger of ['eye', 'reload', 'close']) {
      let c = await open(); await unlock(c);
      for (const action of ['cancel', 'save', 'discard']) {
        if (action === 'discard' && trigger === 'close') { c = await open(); await unlock(c); }
        if (await eye(c).getAttribute('aria-pressed') === 'true') await unlock(c);
        const before = read(textName), draft = before + trigger + ':' + action + '\n';
        await dirty(c, draft);
        const n = saves.length;
        if (trigger === 'eye') await eye(c).click();
        else if (trigger === 'reload') await reload(c);
        else await close(c);
        await chooseGuard(c, action);
        if (action === 'cancel') {
          await value(c, draft); await hasClass(c, 'pv-is-dirty');
          assert.equal(read(textName), before); assert.equal(saves.length, n);
        } else if (trigger === 'close') {
          await c.waitFor({ state: 'detached' });
          assert.equal(read(textName), action === 'save' ? draft : before);
        } else {
          await hasClass(c, 'pv-is-dirty', false);
          if (trigger === 'eye') await hasClass(c, 'pv-is-view-only');
          else await value(c, action === 'save' ? draft : before);
          assert.equal(read(textName), action === 'save' ? draft : before);
        }
      }
      if (trigger !== 'close') await close(c);
    }
  },
  async slot_same_file_guards() {
    const other = prefix + '-other.txt'; write(other, 'other file\n');
    let c = await open(); await unlock(c); await dirty(c, 'slot draft\n');
    await page.evaluate(name => WsPreview.open(name), other);
    await chooseGuard(c, 'cancel'); await value(c, 'slot draft\n');
    await page.evaluate(name => WsPreview.open(name), other);
    await chooseGuard(c, 'discard');
    await wait(async () => (await c.locator('.bc-body').textContent()).includes('other file'), 'slot replaced with B');
    c = await open(); await unlock(c); await dirty(c, 'same-file draft\n');
    await page.evaluate(name => WsPreview.open(name, { line: 1 }), textName);
    await chooseGuard(c, 'cancel'); await value(c, 'same-file draft\n');
    await page.evaluate(name => WsPreview.open(name, { line: 1 }), textName);
    await chooseGuard(c, 'discard'); await hasClass(c, 'pv-is-dirty', false);
    assert.equal(read(textName), original);
  },
  async promote_global_guards() {
    await clearGlobals();
    const c = await open(textName, { keep: true }); await unlock(c); await dirty(c, 'promoted save\n');
    const n = panelMutations.length;
    await promote(c); await chooseGuard(c, 'cancel'); await value(c, 'promoted save\n');
    assert.equal(panelMutations.length, n, 'cancel promotion sends no panel-add POST');
    await promote(c); await chooseGuard(c, 'save');
    await c.waitFor({ state: 'detached' });
    assert.equal(read(textName), 'promoted save\n');
    const panels = (await globalAPI()).panels;
    assert.equal(panels.length, 1); assert.equal(panels[0].kind, 'preview');
    const id = panels[0].id;
    const g = page.locator('.bcard[data-global-card="' + id + '"]');
    await eye(g).waitFor(); await unlock(g); await dirty(g, 'global Ctrl+S\n');
    await save(g, textName, 'global Ctrl+S\n', true);
    assert(saves.some(s => s.__url.includes('/s/host0/fs/save')));
    await dirty(g, 'global close draft\n');
    const mutations = panelMutations.length;
    await close(g); await chooseGuard(g, 'cancel'); await value(g, 'global close draft\n');
    assert.equal(panelMutations.length, mutations, 'cancel global close sends no delete');
    await close(g); await chooseGuard(g, 'discard'); await g.waitFor({ state: 'detached' });
    assert.equal((await globalAPI()).panels.length, 0);
  },
  async global_sse() {
    await clearGlobals();
    const { c, id } = await globalCard(textName);
    await unlock(c); await dirty(c, 'focused dirty SSE buffer\n'); await editor(c).focus();
    await editor(c).evaluate(el => { window.originalPreviewEditor = el; });
    // The mutation goes through the server; the active page learns it by SSE.
    const other = await globalAPI({ action: 'add', kind: 'scratchpad', title: 'SSE sentinel', data: { text: 'another panel' } });
    await page.locator('.gal-dot.global[data-global="' + other.panel.id + '"]').waitFor();
    await value(c, 'focused dirty SSE buffer\n');
    assert.equal(await editor(c).evaluate(el => el === window.originalPreviewEditor && el === document.activeElement), true);
    await globalAPI({ action: 'remove', id });
    await chooseGuard(c, 'cancel'); await value(c, 'focused dirty SSE buffer\n');
    assert.equal(await c.isVisible(), true);
    // Cancelling retains this already-removed card without repeated prompts.
    // Close that retained local card, then exercise discard on a fresh remote
    // removal so both decisions enter through actual SSE reconciliation.
    await close(c); await chooseGuard(c, 'discard'); await c.waitFor({ state: 'detached' });
    const next = await globalCard(mdName);
    await unlock(next.c); await dirty(next.c, '# remote removal draft\n');
    await globalAPI({ action: 'remove', id: next.id });
    await chooseGuard(next.c, 'discard'); await next.c.waitFor({ state: 'detached' });
    await clearGlobals();
  },
  async promote_pending_draft() {
    await clearGlobals();
    const c = await open(textName, { keep: true }); await unlock(c);
    await holdJSON('/api/gallery/global-panels');
    await promote(c); await heldReady();
    await dirty(c, 'typed during promotion\n');
    await releaseJSON();
    await chooseGuard(c, 'cancel'); await value(c, 'typed during promotion\n');
    await hasClass(c, 'pv-is-dirty');
  },
  async unlock_fresh_source() {
    const c = await open(mdName);
    write(mdName, '# External document\n');
    await unlock(c); await value(c, '# External document\n');
    await c.locator('[data-pv-md-mode="preview"]').click();
    await c.locator('article.pv-md h1').filter({ hasText: 'External document' }).waitFor();
    await eye(c).click(); await hasClass(c, 'pv-is-view-only');
    await c.locator('article.pv-md h1').filter({ hasText: 'External document' }).waitFor();
  },
  async beforeunload() {
    for (const global of [false, true]) {
      const c = global ? (await globalCard(textName)).c : await open();
      await unlock(c); await dirty(c, 'native leave draft\n');
      await editor(c).click();
      const prompt = tab.waitForEvent('dialog');
      await tab.close({ runBeforeUnload: true });
      const dialog = await prompt;
      assert.equal(dialog.type(), 'beforeunload');
      await value(c, 'native leave draft\n');
      assert.equal(tab.isClosed(), false);
      assert.match(dialogs.pop(), /^beforeunload:/);
      await c.locator('[data-pv-act="revert"]').click(); await clean(c);
      await close(c);
    }
    await tab.close({ runBeforeUnload: true });
    await wait(() => tab.isClosed(), 'clean navigation closes without native prompt');
  },
  async session_leave() {
    const c = await open(); await unlock(c); await dirty(c, 'session A dirty\n');
    assert.equal(await page.evaluate(() => wsHoldsDraft()), true);
    assert.equal(await page.evaluate(() => wsCanSwapSession()), false);
    const before = await page.getAttribute('html', 'data-rid');
    // Use the actual rail link so the shell owns the leave-confirmation path.
    const link = tab.locator('.rail a[href*="/s/livepeer"]').first();
    await link.click();
    const cancel = tab.getByRole('button', { name: '머무르기', exact: true });
    await cancel.waitFor(); await cancel.click();
    assert.equal(await page.getAttribute('html', 'data-rid'), before);
    await value(c, 'session A dirty\n');
  },
  async explorer_pane() {
    await page.evaluate(name => {
      const host = document.createElement('section'); host.id = 'preview-test-pane'; document.body.appendChild(host);
      window.testPreviewPane = WsPreview.createPane(host, null, { renderActions: true });
      testPreviewPane.open(name);
    }, textName);
    const pane = page.locator('#preview-test-pane');
    await pane.locator('.pv-txt').waitFor();
    assert.equal(await pane.locator('[data-pv-eye], textarea.pv-editor').count(), 0);
    assert((await pane.textContent()).includes(original));
    await page.evaluate(() => testPreviewPane.destroy());
  },
  async outside_readonly() {
    const external = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-preview-external-'));
    try {
      const file = path.join(external, 'outside.txt'); fs.writeFileSync(file, 'outside readonly\n');
      const c = await open(file, { out: true });
      assert.equal(await eye(c).isDisabled(), true);
      assert.match(await eye(c).getAttribute('title'), /[가-힣]/);
      await c.locator('.bc-body').focus(); await c.locator('.bc-body').press('a'); await frames();
      assert.equal(await editor(c).count(), 0); await hasClass(c, 'pv-is-view-only');
    } finally { fs.rmSync(external, { recursive: true, force: true }); }
  },
  async old_daemon() {
    await ctx.route(/\/fs\/preview\?/, async route => {
      const response = await route.fetch(), json = await response.json();
      delete json.editable; delete json.readonly_reason;
      await route.fulfill({ response, json });
    });
    let c = await open();
    assert.equal(await eye(c).isDisabled(), true); assert.equal(await editor(c).count(), 0);
    await close(c);
    await ctx.unroute(/\/fs\/preview\?/);
    await ctx.route(/\/fs\/source\?/, route => route.fulfill({ status: 404, contentType: 'text/plain', body: '404 page not found' }));
    c = await open(mdName); await eye(c).click();
    await wait(() => eye(c).isDisabled(), 'old daemon source 404 locks Eye');
    await hasClass(c, 'pv-is-view-only'); assert.equal(await editor(c).count(), 0);
  },
  async narrow_scroll() {
    const layoutFailures = [];
    for (const name of [textName, mdName]) {
      const c = await open(name); await unlock(c); await dirty(c, 'narrow draft\n');
      await comfortable(c, 360);
      for (const sel of ['.bc-sub', '.pv-kbd'])
        for (const el of await c.locator(sel).all()) assert.equal(await el.isVisible(), false, sel + ' hidden at 360');
      const geometry = await c.evaluate(el => {
        const right = el.querySelector('.bc-in').getBoundingClientRect().right;
        return ['.bc-hd', '.bc-edbar'].map(sel => Array.from(el.querySelectorAll(sel + ' button'))
          .filter(b => b.getClientRects().length && getComputedStyle(b).visibility !== 'hidden')
          .map(b => { const r = b.getBoundingClientRect(); return { class: b.className, title: b.title, top: r.top, bottom: r.bottom, left: r.left, right: r.right, limit: right }; }));
      });
      for (const row of geometry) {
        assert(row.length > 0);
        if (!(Math.max(...row.map(r => r.top)) < Math.min(...row.map(r => r.bottom))))
          layoutFailures.push({ name, error: 'buttons must share one horizontal band', row });
        if (!row.every(r => r.right <= r.limit + 1))
          layoutFailures.push({ name, error: 'buttons must never clip beyond .bc-in', row });
      }
      if (name === mdName) await shot(c, 'narrow-360');
      await close(c); await chooseGuard(c, 'discard');
    }
    const name = prefix + '-long.txt';
    const long = Array.from({ length: 500 }, (_, i) => 'Line ' + i + ': long scroll preservation sentinel').join('\n') + '\n';
    write(name, long);
    const c = await open(name); await comfortable(c);
    await c.locator('.bc-body').evaluate(el => { el.style.height = '300px'; el.style.maxHeight = '300px'; el.scrollTop = 600; });
    assert(await c.locator('.bc-body').evaluate(el => el.scrollTop > 0));
    await unlock(c);
    await wait(() => editor(c).evaluate(el => el.scrollTop > 0), 'view scroll carried into editor');
    // Append with input rather than fill, which deliberately resets selection/scroll.
    await editor(c).evaluate(el => { el.value += 'saved tail\n'; el.dispatchEvent(new Event('input', { bubbles: true })); });
    await save(c, name, long + 'saved tail\n', true);
    assert(await editor(c).evaluate(el => el.scrollTop > 0), 'save preserves editor scroll');
    assert.deepEqual(layoutFailures, [], '360px geometry: ' + JSON.stringify(layoutFailures));
  }
};
(async () => {
  write(textName, original); write(mdName, '# Original\n\nMarkdown baseline.\n');
  browser = await chromium.launch({ headless: true });
  try {
    ctx = await browser.newContext({ viewport: { width: 1920, height: 1100 }, locale: 'ko-KR', colorScheme: 'dark', deviceScaleFactor: 1 });
    ctx.setDefaultTimeout(budget);
    await ctx.addCookies([
      { name: 'ws_dashboard_lang', value: 'ko', url: base },
      { name: 'ws_dashboard_theme', value: 'dark', url: base }
    ]);
    tab = await ctx.newPage();
    tab.on('pageerror', e => errors.push(e.message));
    tab.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
    tab.on('console', m => {
      if (m.type() !== 'error') return;
      const location = m.location().url || '';
      // These optional services are absent in startGalleryFixture. Source 404
      // is intentional only in the old-daemon case, and conflict 409 is asserted.
      if (/favicon|\/tracker\/stores|\/tickets\/graph|\/api\/voice\/capabilities/.test(location)) return;
      if (/\/fs\/save/.test(location) && /409/.test(m.text())) return;
      if (scenario === 'old_daemon' && /\/fs\/source/.test(location) && /404/.test(m.text())) return;
      errors.push(m.text() + ' ' + location);
    });
    tab.on('dialog', async d => { dialogs.push(d.type() + ': ' + d.message()); await d.dismiss(); });
    tab.on('request', r => {
      if (r.method() !== 'POST') return;
      if (/\/fs\/save$/.test(r.url())) saves.push({ ...r.postDataJSON(), __url: r.url() });
      if (/\/fs\/preview-markdown$/.test(r.url())) markdownRequests.push(r.postDataJSON());
      if (/\/api\/gallery\/global-panels$/.test(r.url())) panelMutations.push(r.postDataJSON());
    });
    await tab.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
    await tab.locator('iframe.sframe.on').waitFor();
    page = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await page.waitForFunction(() => window.WsPreview && window.WsCards && WsCards.gallery() && window.wsCanSwapSession);
    assert.equal(await page.getAttribute('html', 'data-theme'), 'dark');
    assert.equal(await page.evaluate(() => wsI18n.lang), 'ko');
    await tests[scenario]();
    assert.deepEqual(dialogs, [], 'no native confirm or script dialogs');
    assert.deepEqual(errors, [], 'no pageerror or unexpected console.error');
    console.log('PASS ' + scenario + '; save POSTs=' + saves.length + '; native dialogs=0; JS errors=0');
  } finally {
    if (errors.length) console.log('Observed JS errors: ' + JSON.stringify(errors));
    if (page && !page.isDetached()) await page.evaluate(() => WsPreview.allowUnload(true)).catch(() => {});
    await browser.close();
  }
})().catch(e => { console.error(e.stack || e); process.exitCode = 1; });
`
