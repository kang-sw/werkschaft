import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  CopyFeedback,
  exportMessageHTML,
  exportThreadHTML,
  inlineImageLimitBytes,
  trimInlineImages,
} from './mail-export-html.ts';
import type { MailMessage } from './mail-list-model.ts';

const b64OfBytes = (bytes: number): string => Buffer.alloc(bytes, 0x42).toString('base64');

const msg = (extra: Partial<MailMessage> = {}): MailMessage => ({
  ext_msg_id: 'm1',
  folder_ext_id: 'inbox',
  thread_root_id: 't1',
  sent_at: '2026-12-20T09:30:00+09:00',
  sender_name: 'Ann',
  sender_email: 'ann@example.com',
  subject: 'Status',
  has_attachments: false,
  size_bytes: 100,
  is_starred: false,
  is_unread: false,
  server_state: 'live',
  ...extra,
});

test('exportMessageHTML follows payload sketch, escapes metadata, omits empty Cc/Attachments, and never includes Bcc', () => {
  const html = exportMessageHTML(msg({
    subject: 'Q&A <script>"alert"</script>',
    sender_name: 'Ann & "Co"',
    sender_email: 'ann@example.com',
    sent_at: '2026-12-20T09:30:00+09:00',
    mail_meta: {
      subject: 'Ignored',
      to: ['Bob <bob@example.com>'],
      cc: ['Carol <carol@example.com>'],
      bcc: ['Secret <secret@example.com>'],
    },
    attachments: [{ ext_ref: '', filename: 'report<1>.pdf', mime: 'application/pdf', size_bytes: 42 * 1024 }],
    body_html_sanitized: '<p>Hello world</p>',
  }));

  assert.match(html, /^<article data-mail-export="werkschaft">\n  <header>/);
  assert.ok(html.includes('<h1>Q&amp;A &lt;script&gt;&quot;alert&quot;&lt;/script&gt;</h1>'));
  assert.ok(html.includes('<dt>From</dt><dd>Ann &amp; &quot;Co&quot; &lt;ann@example.com&gt;</dd>'));
  assert.ok(html.includes('<dt>To</dt><dd>Bob &lt;bob@example.com&gt;</dd>'));
  assert.ok(html.includes('<dt>Cc</dt><dd>Carol &lt;carol@example.com&gt;</dd>'));
  assert.ok(html.includes('<dt>Date</dt><dd>2026-12-20T00:30:00.000Z</dd>'));
  assert.ok(html.includes('<dt>Attachments</dt><dd>report&lt;1&gt;.pdf (42 KB)</dd>'));
  assert.ok(html.includes('<section class="mail-body">\n    <p>Hello world</p>\n  </section>'));
  assert.ok(!html.includes('Secret'));
  assert.ok(!html.includes('secret@example.com'));
  assert.ok(!html.includes('Bcc'));

  const minimal = exportMessageHTML(msg({
    sent_at: 'not a <date>',
    mail_meta: { subject: '', to: ['bob@example.com'], cc: [], bcc: ['hidden@example.com'] },
    attachments: [],
    plain_fallback: 'Line 1 & <tag>',
    text_md: 'should not win over plain_fallback',
  }));
  assert.ok(!minimal.includes('<dt>Cc</dt>'));
  assert.ok(!minimal.includes('<dt>Attachments</dt>'));
  assert.ok(minimal.includes('<dt>Date</dt><dd>not a &lt;date&gt;</dd>'));
  assert.ok(minimal.includes('<pre>Line 1 &amp; &lt;tag&gt;</pre>'));
  assert.ok(!minimal.includes('should not win'));
  assert.ok(!minimal.includes('hidden@example.com'));
});

test('exportMessageHTML reads only body_html_sanitized, else escaped plain_fallback or text_md', () => {
  const sneaked = {
    ...msg({ plain_fallback: '', text_md: 'Markdown <raw> & body' }),
    body_html: '<b>RAW HTML MUST NEVER BE READ</b>',
  } as MailMessage;
  const fromMd = exportMessageHTML(sneaked);
  assert.ok(fromMd.includes('<pre>Markdown &lt;raw&gt; &amp; body</pre>'));
  assert.ok(!fromMd.includes('RAW HTML'));

  const emptyBody = exportMessageHTML(msg({ body_html_sanitized: '', plain_fallback: '', text_md: '' }));
  assert.ok(emptyBody.includes('<pre></pre>'));
});

test('trimInlineImages keeps exact 2 KiB and smaller payloads and omits payloads over 2 KiB across img src, srcset, and CSS url()', () => {
  const exact = 'data:image/png;base64,' + b64OfBytes(inlineImageLimitBytes);
  const over = 'data:image/png;base64,' + b64OfBytes(inlineImageLimitBytes + 1);
  const jpegOver = 'data:image/jpeg;base64,' + b64OfBytes(inlineImageLimitBytes + 100);
  const small = 'data:image/gif;base64,' + b64OfBytes(32);

  // Exact 2 KiB stays intact.
  assert.equal(trimInlineImages(`<img src="${exact}" alt="exact">`), `<img src="${exact}" alt="exact">`);

  // Double quotes, single quotes, and unquoted src.
  const dq = trimInlineImages(`<img src="${over}" alt="dq">`);
  assert.ok(!dq.includes(over));
  assert.ok(!dq.includes('src='));
  assert.ok(dq.includes('data-omitted-inline-image="image/png; 2049 B"'));
  assert.ok(dq.includes('alt="dq"'));

  const sq = trimInlineImages(`<img src='${over}' alt='sq'>`);
  assert.ok(!sq.includes(over));
  assert.ok(!sq.includes('src='));
  assert.ok(sq.includes('data-omitted-inline-image="image/png; 2049 B"'));
  assert.ok(sq.includes("alt='sq'"));

  const uq = trimInlineImages(`<img src=${over} alt=uq>`);
  assert.ok(!uq.includes(over));
  assert.ok(!uq.includes('src='));
  assert.ok(uq.includes('data-omitted-inline-image="image/png; 2049 B"'));

  // srcset keeps small and exact 2 KiB candidates while dropping oversized ones.
  const srcset = trimInlineImages(`<img srcset="${small} 1x, ${over} 2x, ${exact} 3x" alt="set">`);
  assert.ok(srcset.includes(small + ' 1x'));
  assert.ok(srcset.includes(exact + ' 3x'));
  assert.ok(!srcset.includes(over));
  assert.ok(srcset.includes('data-omitted-inline-image="image/png; 2049 B"'));

  // srcset containing only oversized candidates removes srcset completely.
  const allBig = trimInlineImages(`<img srcset='${over} 2x' alt='big' />`);
  assert.ok(!allBig.includes('srcset'));
  assert.ok(allBig.includes('data-omitted-inline-image="image/png; 2049 B"'));
  assert.ok(allBig.endsWith('/>'));

  // CSS url() in style attributes (double-quoted, single-quoted, entity-escaped, and unquoted URL).
  const styleSingle = trimInlineImages(`<div style="background-image: url('${over}'); color: red">x</div>`);
  assert.ok(!styleSingle.includes(over));
  assert.ok(styleSingle.includes('background-image: none'));
  assert.ok(styleSingle.includes('color: red'));
  assert.ok(styleSingle.includes('data-omitted-inline-image="image/png; 2049 B"'));

  const styleEntity = trimInlineImages(`<div style="background-image: url(&quot;${jpegOver}&quot;)">x</div>`);
  assert.ok(!styleEntity.includes(jpegOver));
  assert.ok(styleEntity.includes('background-image: none'));
  assert.ok(styleEntity.includes('data-omitted-inline-image="image/jpeg; 2148 B"'));

  const styleSqAttr = trimInlineImages(`<div style='background: url(${over})'>x</div>`);
  assert.ok(!styleSqAttr.includes(over));
  assert.ok(styleSqAttr.includes('background: none'));
  assert.ok(styleSqAttr.includes('data-omitted-inline-image="image/png; 2049 B"'));

  // Small CSS url() stays intact.
  const styleSmall = `<div style="background:url('${small}')">ok</div>`;
  assert.equal(trimInlineImages(styleSmall), styleSmall);

  // <style> element body.
  const styleEl = trimInlineImages(`<style>.a{background:url("${over}")} .b{background:url('${small}')}</style><p>hi</p>`);
  assert.ok(!styleEl.includes(over));
  assert.ok(styleEl.includes('data-omitted-inline-image: image/png; 2049 B'));
  assert.ok(styleEl.includes(small));
  assert.ok(styleEl.includes('</style><p>hi</p>'));

  // Existing data-omitted-inline-image is merged rather than duplicated.
  const merged = trimInlineImages(`<img data-omitted-inline-image="image/webp; 3000 B" src="${over}">`);
  assert.equal(merged.split('data-omitted-inline-image=').length - 1, 1);
  assert.ok(merged.includes('image/webp; 3000 B, image/png; 2049 B'));
});

test('trimInlineImages handles multi-megabyte input and an unterminated CSS string without throwing', () => {
  const huge = 'data:image/png;base64,' + 'A'.repeat(2_200_000);
  const input = `<p>${'x'.repeat(100_000)}</p><img src="${huge}"><style>.bad{background:url("${'u'.repeat(100_000)}`;
  const output = trimInlineImages(input);
  assert.ok(output.includes('data-omitted-inline-image="image/png; 1650000 B"'));
  assert.ok(!output.includes('AAAA'));
  assert.ok(output.includes('uuuu'));
});

test('exportThreadHTML sorts chronologically with stable ties and unparsable dates last', () => {
  const out = exportThreadHTML([
    msg({ ext_msg_id: 'bad1', subject: 'Bad 1', sent_at: 'unknown-a' }),
    msg({ ext_msg_id: 'late', subject: 'Late', sent_at: '2026-12-03T00:00:00Z' }),
    msg({ ext_msg_id: 'tie1', subject: 'Tie 1', sent_at: '2026-12-02T00:00:00Z' }),
    msg({ ext_msg_id: 'early', subject: 'Early', sent_at: '2026-12-01T00:00:00Z' }),
    msg({ ext_msg_id: 'tie2', subject: 'Tie 2', sent_at: '2026-12-02T00:00:00Z' }),
    msg({ ext_msg_id: 'bad2', subject: 'Bad 2', sent_at: 'unknown-b' }),
  ]);
  assert.ok(out.startsWith('<section data-mail-thread-export="werkschaft">\n'));
  assert.ok(out.endsWith('\n</section>'));
  const subjects = [...out.matchAll(/<h1>([^<]*)<\/h1>/g)].map(m => m[1]);
  assert.deepEqual(subjects, ['Early', 'Tie 1', 'Tie 2', 'Late', 'Bad 1', 'Bad 2']);
});

test('CopyFeedback updates only after copy resolves, reverts on timer, and clears on dispose', async () => {
  const timers = new Map<number, () => void>();
  let nextID = 0;
  const origWindow = Object.getOwnPropertyDescriptor(globalThis, 'window');
  const origClear = Object.getOwnPropertyDescriptor(globalThis, 'clearTimeout');
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      setTimeout: (fn: () => void) => { timers.set(++nextID, fn); return nextID; },
      clearTimeout: (id: number) => { timers.delete(id); },
    },
  });
  Object.defineProperty(globalThis, 'clearTimeout', {
    configurable: true,
    value: (id: number) => { timers.delete(id); },
  });
  const makeEl = () => {
    const attrs = new Map<string, string>();
    return {
      textContent: '',
      title: 'idle',
      dataset: {} as Record<string, string>,
      setAttribute: (k: string, v: string) => { attrs.set(k, v); },
      getAttribute: (k: string) => attrs.get(k) ?? null,
    };
  };
  try {
    const status = makeEl(), btn = makeEl();
    let resolveCopy!: (ok: boolean) => void;
    const fb = new CopyFeedback({
      status: status as unknown as HTMLElement,
      button: btn as unknown as HTMLButtonElement,
      copiedLabel: 'Copied',
      failedLabel: 'Failed',
      idleLabel: 'Copy HTML',
    });
    assert.equal(status.getAttribute('role'), 'status');

    const pending = fb.trigger(() => 'payload', () => new Promise<boolean>(r => { resolveCopy = r; }));
    assert.equal(status.textContent, '');
    assert.equal(timers.size, 0);

    resolveCopy(true);
    assert.equal(await pending, true);
    assert.equal(status.textContent, 'Copied');
    assert.equal(status.dataset.copyState, 'ok');
    assert.equal(btn.dataset.copyState, 'ok');
    assert.equal(btn.title, 'Copied');
    assert.equal(timers.size, 1);

    // Reverting timer clears state and restores idle label.
    for (const [id, fn] of [...timers]) { timers.delete(id); fn(); }
    assert.equal(status.textContent, '');
    assert.equal(status.dataset.copyState, undefined);
    assert.equal(btn.dataset.copyState, undefined);
    assert.equal(btn.title, 'Copy HTML');

    // A second copy retires the first result at once, so its timer cannot drop the second one.
    await fb.trigger(() => 'payload', () => Promise.resolve(true)); assert.equal(timers.size, 1);
    const again = fb.trigger(() => 'payload', () => new Promise<boolean>(r => { resolveCopy = r; }));
    assert.equal(status.textContent, ''); assert.equal(timers.size, 0);
    resolveCopy(false); await again; assert.equal(status.textContent, 'Failed'); assert.equal(timers.size, 1);

    // Rejection produces visible error state, cleared on dispose before timer fires.
    assert.equal(await fb.trigger(() => 'payload', () => Promise.reject(new Error('denied'))), false);
    assert.equal(status.textContent, 'Failed');
    assert.equal(status.dataset.copyState, 'error');
    assert.equal(timers.size, 1);
    fb.dispose();
    assert.equal(timers.size, 0);
    assert.equal(status.textContent, '');
    assert.equal(status.dataset.copyState, undefined);

    // Stale async result after dispose does nothing.
    assert.equal(await fb.trigger(() => 'payload', () => Promise.resolve(true)), false);
    assert.equal(status.textContent, '');
    assert.equal(timers.size, 0);

    // Inactive predicate skips updates and timers.
    const detached = makeEl();
    const gated = new CopyFeedback({
      status: detached as unknown as HTMLElement,
      copiedLabel: 'Copied',
      failedLabel: 'Failed',
      active: () => false,
    });
    await gated.trigger(() => 'x', () => Promise.resolve(true));
    assert.equal(detached.textContent, '');
    assert.equal(timers.size, 0);
  } finally {
    if (origWindow) Object.defineProperty(globalThis, 'window', origWindow);
    else delete (globalThis as { window?: unknown }).window;
    if (origClear) Object.defineProperty(globalThis, 'clearTimeout', origClear);
    else delete (globalThis as { clearTimeout?: unknown }).clearTimeout;
  }
});
