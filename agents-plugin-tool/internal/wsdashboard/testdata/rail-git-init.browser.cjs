// Run by TestGitInitBrowser against a disposable daemon, never the user's.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, light, dark, shots] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const [theme, folder] of [['light', light], ['dark', dark]]) {
      const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, colorScheme: theme });
      await context.addCookies([
        { name: 'ws_dashboard_lang', value: 'ko', url: base },
        { name: 'ws_dashboard_theme', value: theme, url: base }
      ]);
      const page = await context.newPage();
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      await page.goto(base + '/s/livesession');
      const workspaceSelector = `.rws[data-ws=${JSON.stringify(folder)}]`;
      const workspace = page.locator(workspaceSelector);
      const button = workspace.locator('.rmore');
      const dialog = page.locator('dialog.rgitdlg');
      const closed = async () => {
        await dialog.waitFor({ state: 'hidden' });
        // Native close() hides immediately; its queued close event then
        // restores the trigger's aria state and keyboard focus.
        await page.waitForFunction(selector => {
          const b = document.querySelector(selector);
          return b && b.getAttribute('aria-expanded') === 'false' && document.activeElement === b;
        }, workspaceSelector + ' .rmore');
      };
      const shot = async name => {
        if (shots) await page.screenshot({ path: path.join(shots, theme + '-' + name + '.png') });
      };
      // At 1280px the real rail is an overlay, opened through its header
      // control just as in the other rail browser tests.
      await button.waitFor({ state: 'attached' });
      if (!(await button.isVisible())) await page.locator('#railbtn').click();
      await button.waitFor({ state: 'visible' });
      const menu = page.locator('.rpop.rmenu [role=menu]');
      const init = menu.locator('[data-git-init]');
      const openMenu = async () => {
        await workspace.locator('.wsbar').hover();
        await button.click();
        await menu.waitFor();
      };
      const openInit = async () => {
        await openMenu();
        assert.equal(await init.innerText(), 'git init하기');
        await init.click();
      };
      assert.equal(await workspace.locator('.radd').count(), 0);
      assert.equal(await workspace.locator('.rnew').count(), 1);
      assert.equal(await workspace.locator('.rnew').getAttribute('data-branch'), '');
      await page.mouse.move(1250, 750);
      await shot('rest');
      await openInit();
      await dialog.waitFor({ state: 'visible' });
      assert.equal(await dialog.locator('.rdhd').innerText(), '이 폴더를 git 폴더로 만들까요?');
      assert.equal(await dialog.locator('.rdpath').innerText(), folder);
      assert.equal(await dialog.locator('.rdlead').innerText(), '이 폴더에서 git init을 실행합니다. 파일은 커밋하지 않으며, 끝나면 새 세션 버튼이 생깁니다.');
      assert.equal(await dialog.locator('.rdlead code').innerText(), 'git init');
      assert.equal(await dialog.locator('.pbtn.go').innerText(), 'git init');
      assert.equal(await dialog.locator('.pbtn:not(.go)').innerText(), '취소');
      assert.equal(await button.getAttribute('aria-expanded'), 'true');
      assert.equal(await dialog.locator('.rdhd .i').evaluate(i => getComputedStyle(i).color),
        await dialog.locator('.pbtn.go').evaluate(b => getComputedStyle(b).backgroundColor));
      await page.mouse.move(1250, 750);
      await shot('modal');

      await dialog.locator('.pbtn:not(.go)').click();
      await closed();
      assert.equal(await button.getAttribute('aria-expanded'), 'false');
      assert.equal(await button.evaluate(b => document.activeElement === b), true);
      await openInit();
      await page.keyboard.press('Escape');
      await closed();
      // Same sysopen visibility and dispatch gate as the other local controls.
      await page.evaluate(() => document.documentElement.removeAttribute('data-sysopen'));
      await openMenu();
      assert.equal(await init.count(), 0);
      await page.keyboard.press('Escape');
      assert.equal(await dialog.isVisible(), false);
      await page.evaluate(() => document.documentElement.setAttribute('data-sysopen', '1'));

      // Git-not-found uses the real modal's refusal box, not a toast.
      const missing = 'git을 찾을 수 없습니다. git을 설치한 뒤 다시 시도하세요.';
      await page.route('**/rail/workspaces/git-init', route => route.fulfill({ status: 502, contentType: 'text/plain', body: missing }));
      await openInit();
      await dialog.locator('.pbtn.go').click();
      await dialog.locator('.rdnote.bad:not([hidden])').waitFor();
      assert.equal(await dialog.locator('.rdnote.bad').innerText(), missing);
      assert.equal(await dialog.locator('.pbtn.go').isEnabled(), true);
      await page.mouse.move(1250, 750);
      await shot('error');
      await page.unroute('**/rail/workspaces/git-init');

      // Retrying executes the real route. The live rail must turn into a
      // repository with its unborn root and normal session/add controls.
      const response = page.waitForResponse(r => r.url().endsWith('/rail/workspaces/git-init'));
      await dialog.locator('.pbtn.go').click();
      assert.equal((await response).status(), 200);
      await dialog.waitFor({ state: 'hidden' });
      await workspace.locator('.rmore[data-wt-add]').waitFor();
      await workspace.locator('.rnew').waitFor({ state: 'visible' });
      assert.equal(await workspace.locator('.wsbar .wsi use').getAttribute('href'), '#i-repo');
      assert.equal(await workspace.locator('.rwt .wtroot').count(), 1);
      assert.ok(await workspace.locator('.rwt .br').innerText());
      assert.equal(await workspace.locator('.wsbar .rnew').count(), 0);
      assert.equal(await workspace.locator('.rnew').count(), 1);
      assert.equal(await page.locator('.wstoast').last().innerText(), 'notes을(를) git 폴더로 만들었습니다');
      // Hover the normal new-session button, matching the after mockup.
      await workspace.locator('.rnew').hover();
      await shot('after');
      await openMenu();
      assert.equal(await menu.locator('[data-k]').count(), 0);
      const add = menu.locator('[data-add=wt]');
      assert.equal(await add.getAttribute('title'), await button.getAttribute('data-wt-add'));
      assert.ok(!(await add.innerText()).includes('js.'));
      await add.click();
      await page.locator('.rpop .spq.mono:focus').waitFor();
      await page.keyboard.press('Escape');
      assert.ok(await button.evaluate(b => document.activeElement === b));
      assert.deepEqual(errors, []);
      console.log(theme + ': rest, confirm/cancel/Escape, local gate, error/retry, unborn rail and toast: ok');
      await context.close();
    }
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
