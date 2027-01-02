// Run through TestBoardJSONPatcherBrowser against built board-json.mjs and golden-steps.json.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [baseUrl, modulePath] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({
      viewport: { width: 1280, height: 900 },
      locale: 'en-US',
      reducedMotion: 'reduce',
    });
    const page = await context.newPage();
    const pageErrors = [];
    page.on('pageerror', (e) => pageErrors.push(e.message));

    await page.goto(`${baseUrl}/harness.html`);

    const report = await page.evaluate(async ({ modUrl, goldenUrl }) => {
      const mod = await import(modUrl);
      const golden = await (await fetch(goldenUrl)).json();

      function fail(msg) {
        throw new Error(msg);
      }
      function expect(cond, msg) {
        if (!cond) fail(msg);
      }

      // Install layout-read spies on Element.prototype.getBoundingClientRect and
      // HTMLElement.prototype.offsetHeight so we can assert zero layout reads
      // during every patchTopic / retryDeferred / conflict dismiss call.
      let guardLayoutReads = false;
      let layoutReadCount = 0;
      const origRect = Element.prototype.getBoundingClientRect;
      Element.prototype.getBoundingClientRect = function patchedGetBoundingClientRect() {
        if (guardLayoutReads) layoutReadCount++;
        return origRect.apply(this, arguments);
      };
      const offsetHeightDesc = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight');
      if (offsetHeightDesc && offsetHeightDesc.get) {
        const origOffsetHeight = offsetHeightDesc.get;
        Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
          configurable: true,
          get() {
            if (guardLayoutReads) layoutReadCount++;
            return origOffsetHeight.call(this);
          },
        });
      }
      function withNoLayoutReads(label, fn) {
        layoutReadCount = 0;
        guardLayoutReads = true;
        try {
          return fn();
        } finally {
          guardLayoutReads = false;
          if (layoutReadCount !== 0) {
            fail(`${label}: expected 0 layout reads, got ${layoutReadCount}`);
          }
        }
      }

      const TRANSLATIONS = {
        'wb.csr.conflict_settled': 'This item was already settled.',
        'wb.csr.conflict_deleted': 'This item was removed from the board.',
        'js.wb.diff.modified': 'Modified',
        'js.wb.copy': 'Copy',
        'js.delivery.discard': 'Discard',
        'js.xhud.pk.copyfail': 'Copy failed',
        'js.wb.fold.count': '{0} events · {1}',
        'js.wb.fold.empty': 'System events only',
        'js.wb.fold.system': 'Show {0} system events',
        'js.wb.fold.system.hide': 'Hide system events',
      };
      function wsT(key, ...args) {
        if (!(key in TRANSLATIONS)) fail(`unexpected i18n key: ${key}`);
        return TRANSLATIONS[key].replace(/\{(\d+)\}/g, (_, i) => (i in args ? String(args[i]) : `{${i}}`));
      }

      const hydrateCounts = new Map();
      const allHydratedRoots = [];
      function hydrate(root) {
        const nextCount = (hydrateCounts.get(root) || 0) + 1;
        hydrateCounts.set(root, nextCount);
        allHydratedRoots.push(root);
        if (nextCount > 1) {
          fail(`hydrate called ${nextCount} times on same root <${root.tagName.toLowerCase()}>`);
        }
      }

      const replaceSlotCalls = [];
      const panelFrames = [];
      const dismissEvents = [];
      const tracker = mod.createCompositionTracker(document);

      const ctrl = mod.createBoardJson({
        hydrate,
        composing: tracker.isComposing,
        wsT,
        replacePanelFrame(outgoing, incoming) {
          // The harness has placeholders only. Observe the handoff before the
          // patcher returns the old body to its lazy historical state.
          panelFrames.push({ outgoing, incoming });
        },
        replaceSlot(host, newFrag, oldFrag, defaultReplace) {
          replaceSlotCalls.push({
            hostClass: host.className,
            oldHash: oldFrag ? oldFrag.hash : null,
            newHash: newFrag.hash,
            kind: newFrag.kind,
          });
          defaultReplace();
        },
        onConflictDismissed(topicName, key, result) {
          dismissEvents.push({ topicName, key, status: result.status });
        },
      });

      const steps = golden.steps;
      const step0 = steps[0];
      expect(step0 && step0.kind === 'snapshot', 'step 0 must be snapshot');

      // Render step-0 legacy board HTML into #board.
      const board = document.getElementById('board');
      board.innerHTML = step0.expected_board_html;

      // Mount a real <iframe> inside alpha's framed-doc placeholder, emulating dashboard-frames.js.
      const alphaSection = board.querySelector('section.topic[data-topic="alpha"]');
      const betaSection = board.querySelector('section.topic[data-topic="beta"]');
      expect(alphaSection && betaSection, 'alpha and beta sections must exist in step 0');

      const docPlaceholder = alphaSection.querySelector('.tdoc .doc-frame');
      expect(docPlaceholder, 'alpha framed-doc placeholder must exist');
      const expectedDocSrcdoc = docPlaceholder.getAttribute('data-srcdoc') || '';
      expect(expectedDocSrcdoc.length > 0, 'framed-doc data-srcdoc must be non-empty');
      const liveIframe = document.createElement('iframe');
      liveIframe.className = docPlaceholder.className;
      liveIframe.setAttribute('sandbox', docPlaceholder.getAttribute('data-sandbox') || 'allow-scripts');
      liveIframe.setAttribute('srcdoc', expectedDocSrcdoc);
      docPlaceholder.replaceWith(liveIframe);

      // Apply snapshot and adopt both sections.
      const snapRes = ctrl.applySnapshot(step0.snapshot);
      expect(snapRes.ok === true, `applySnapshot failed: ${JSON.stringify(snapRes)}`);
      expect(ctrl.adopt(alphaSection) === true, 'adopt(alpha) must return true');
      expect(ctrl.adopt(betaSection) === true, 'adopt(beta) must return true');

      // Locate alpha's open policy card dynamically from step 0 projection.
      const alphaProj0 = step0.snapshot.topics.alpha;
      const policyKey = Object.keys(alphaProj0.items).find(
        (k) => alphaProj0.items[k].class === 'policy' && alphaProj0.items[k].status === 'open',
      );
      expect(policyKey, 'alpha must have an open policy item');

      const savedSection = alphaSection;
      const savedCard = document.getElementById(policyKey);
      expect(savedCard, `policy card #${policyKey} must exist`);
      const savedOptA = savedCard.querySelector('.opt[data-opt="a"]');
      expect(savedOptA, 'policy option a must exist');
      savedOptA.setAttribute('aria-pressed', 'true');

      // Mount a live note textarea inside .bpc-pill-slot, focus it, set selection, and start IME composition.
      const pillSlot = savedCard.querySelector('.bpc-pill-slot');
      expect(pillSlot, 'policy card must have .bpc-pill-slot');
      const savedInput = document.createElement('textarea');
      savedInput.className = 'wb-test-note';
      savedInput.defaultValue = '';
      savedInput.value = 'unsent draft text';
      pillSlot.appendChild(savedInput);
      savedInput.focus();
      savedInput.setSelectionRange(7, 12);
      savedInput.dispatchEvent(new CompositionEvent('compositionstart', { bubbles: true, data: '한' }));
      savedInput.dispatchEvent(new CompositionEvent('compositionupdate', { bubbles: true, data: '한글' }));

      expect(document.activeElement === savedInput, 'note input must hold focus');
      expect(savedInput.selectionStart === 7 && savedInput.selectionEnd === 12, 'selection range must be set');
      expect(tracker.isComposing() === true, 'composition tracker must report composing=true');

      // Snapshot existing element set before deltas so we can prove reused nodes are never hydrated.
      const preExistingNodes = new Set(Array.from(alphaSection.querySelectorAll('*')));
      preExistingNodes.add(alphaSection);

      function serializeTree(node) {
        if (node.nodeType === 3) {
          const text = node.nodeValue || '';
          return text.trim() === '' ? null : { t: text };
        }
        if (node.nodeType !== 1) return null;
        const el = node;
        const attrs = {};
        for (const name of Array.from(el.getAttributeNames()).sort()) {
          const value = el.getAttribute(name);
          // A keyed morph can append a new class after a retained one.
          attrs[name] = name === 'class' ? value.trim().split(/\s+/).sort().join(' ') : value;
        }
        const children = [];
        for (const child of Array.from(el.childNodes)) {
          const s = serializeTree(child);
          if (s !== null) children.push(s);
        }
        return { tag: el.tagName.toLowerCase(), attrs, children };
      }

      function normalizeSectionForParity(sectionEl, { isLive, normalizePolicyOpt }) {
        const clone = sectionEl.cloneNode(true);
        // Normalize framed-doc body slot: live has mounted <iframe srcdoc>, expected has <div data-srcdoc>.
        const docBody = clone.querySelector('.tdoc .doc-body');
        if (docBody) {
          const frame = docBody.querySelector('.doc-frame');
          if (frame) {
            const payload = isLive
              ? (frame.getAttribute('srcdoc') || frame.getAttribute('data-srcdoc') || '')
              : (frame.getAttribute('data-srcdoc') || '');
            docBody.replaceChildren(document.createTextNode(`__FRAME__:${payload}`));
          }
        }
        // Client-owned .bpc-pill-slot children (our test note textarea / pills).
        for (const slot of clone.querySelectorAll('.bpc-pill-slot')) {
          slot.replaceChildren();
        }
        // Client-owned draft option state on focused policy card.
        if (normalizePolicyOpt) {
          const optA = clone.querySelector(`#${policyKey} .opt[data-opt="a"]`);
          if (optA) optA.setAttribute('aria-pressed', 'false');
        }
        return serializeTree(clone);
      }

      function assertTopicParity(stepName, liveSection, expectedHtml, normalizePolicyOpt) {
        const tpl = document.createElement('template');
        tpl.innerHTML = expectedHtml;
        const expectedSection = tpl.content.firstElementChild;
        expect(expectedSection, `${stepName}: expected HTML missing root element`);
        const liveTree = normalizeSectionForParity(liveSection, { isLive: true, normalizePolicyOpt });
        const wantTree = normalizeSectionForParity(expectedSection, { isLive: false, normalizePolicyOpt });
        const a = JSON.stringify(liveTree);
        const b = JSON.stringify(wantTree);
        if (a !== b) {
          let i = 0;
          while (i < a.length && i < b.length && a[i] === b[i]) i++;
          const lo = Math.max(0, i - 120);
          fail(
            `${stepName}: normalized DOM parity mismatch at offset ${i}\n` +
            `LIVE: ${a.slice(lo, i + 200)}\n` +
            `WANT: ${b.slice(lo, i + 200)}`,
          );
        }
      }

      const stepSummaries = [];
      const headBefore = alphaSection.querySelector('.tophead');
      const panel = alphaSection.querySelector('.entry-panel[id]');
      const previousVersion = panel.closest('.wb-entry');
      const previousBody = panel.querySelector('.entry-body');
      const previousFrame = previousBody.querySelector('.doc-frame');
      const pairedReply = panel.querySelector('.wb-pair-reply');
      const replyBody = pairedReply.querySelector('.wb-rbody');
      const currentLog = alphaSection.querySelector('.wb-entry.agent.current');
      const logBody = currentLog.querySelector('.entry-text');
      expect(logBody.querySelector('.ptag'), 'initial current log must have a tag');
      const historyAsk = alphaSection.querySelector('.timeline-ask[data-entry^="e"] .wb-hitem.policy');
      const askEntry = historyAsk.closest('.wb-entry');
      expect(historyAsk.dataset.state === 'ask', 'initial policy question must be open');

      // Apply steps 1..4: log_append, meta_relations, sibling_item_status, panel_version_update.
      for (let i = 1; i <= 4; i++) {
        const step = steps[i];
        const hydratedBefore = allHydratedRoots.length;
        const slotCallsBefore = replaceSlotCalls.length;
        const dRes = ctrl.applyDelta(step.delta);
        expect(dRes.ok === true, `step ${step.name}: applyDelta failed: ${JSON.stringify(dRes)}`);

        const pRes = withNoLayoutReads(`patchTopic(${step.name})`, () =>
          ctrl.patchTopic(alphaSection, 'alpha'),
        );
        expect(pRes.status === 'patched', `step ${step.name}: expected status=patched, got ${JSON.stringify(pRes)}`);

        // Identity assertions across every non-conflicting step.
        expect(board.querySelector('section.topic[data-topic="alpha"]') === savedSection, `${step.name}: section identity lost`);
        expect(document.getElementById(policyKey) === savedCard, `${step.name}: focused card identity lost`);
        expect(savedCard.querySelector('textarea.wb-test-note') === savedInput, `${step.name}: note input identity lost`);
        expect(savedCard.querySelector('.opt[data-opt="a"]') === savedOptA, `${step.name}: draft option identity lost`);
        expect(savedSection.querySelector('.tdoc iframe.doc-frame') === liveIframe, `${step.name}: framed-doc iframe identity lost`);

        expect(alphaSection.querySelector('#' + currentLog.id) === currentLog &&
          currentLog.querySelector('.entry-text') === logBody, step.name + ': historical log or body replaced');

        // Focus, selection range, IME composition, draft option, unsent text preserved.
        expect(document.activeElement === savedInput, `${step.name}: focus lost`);
        expect(savedInput.selectionStart === 7 && savedInput.selectionEnd === 12, `${step.name}: selection range lost`);
        expect(tracker.isComposing() === true, `${step.name}: IME composing state lost`);
        expect(savedInput.value === 'unsent draft text', `${step.name}: unsent text lost`);
        expect(savedOptA.getAttribute('aria-pressed') === 'true', `${step.name}: draft option aria-pressed lost`);

        // Hydrate called once per newly inserted root and never for pre-existing reused nodes.
        const newlyHydrated = allHydratedRoots.slice(hydratedBefore);
        expect(
          newlyHydrated.length === pRes.inserted.length,
          `${step.name}: hydrated count (${newlyHydrated.length}) !== inserted roots (${pRes.inserted.length})`,
        );
        for (const root of newlyHydrated) {
          expect(!preExistingNodes.has(root), `${step.name}: hydrate called on reused pre-existing element <${root.tagName}>`);
          expect(hydrateCounts.get(root) === 1, `${step.name}: hydrate count for inserted root !== 1`);
        }

        // Step-specific invariants.
        if (step.name === 'log_append') {
          expect(pRes.inserted.length >= 1, 'log_append must insert at least one new root');
          expect(!currentLog.classList.contains('current') && !logBody.querySelector('.ptag'),
            'log_append must retire the previous current tag');
          expect(alphaSection.querySelector('.wb-entry.agent.current .ptag'), 'appended log must be current');
        }
        if (step.name === 'meta_relations') {
          expect(alphaSection.querySelector('.tophead') === headBefore, 'meta_relations must morph .tophead in place');
        }
        if (step.name === 'panel_version_update') {
          expect(
            pRes.inserted.some((el) => el.matches && el.matches('.timeline-row')),
            'panel_version_update must insert the new panel version row',
          );
          const nextVersion = step.delta.topic_upserts.alpha.entries[panel.id].node;
          expect(panel.parentElement === document.getElementById(nextVersion) && panel.parentElement !== previousVersion,
            'panel shell must transfer to its new version');
          expect(document.getElementById(previousVersion.id) === previousVersion &&
            previousVersion.classList.contains('historical') && previousVersion.querySelector('.entry-body') === previousBody,
            'previous panel article and body must remain in place');
          expect(previousVersion.querySelector('.wb-pair-reply') === pairedReply &&
            pairedReply.querySelector('.wb-rbody') === replyBody, 'historical paired reply and body must survive');
          expect(panelFrames.length === 1 && panelFrames[0].outgoing === previousFrame &&
            panelFrames[0].incoming === panel.querySelector('.entry-body .doc-frame'),
            'panel_version_update must hand off the changed panel frame once');
          expect(
            replaceSlotCalls.slice(slotCallsBefore).every((c) => c.kind !== 'framed_doc'),
            'panel_version_update must not replace framed_doc slot',
          );
        }

        // Normalized DOM parity with legacy HTML for alpha.
        assertTopicParity(step.name, alphaSection, step.expected_topic_html.alpha, true);

        stepSummaries.push({
          name: step.name,
          status: pRes.status,
          inserted: pRes.inserted.length,
          mutations: pRes.mutations,
          slotReplaces: replaceSlotCalls.length - slotCallsBefore,
        });
      }

      // Step 5: focused_item_settle -> deferred with settled conflict banner, then dismiss!
      const step5 = steps[5];
      expect(step5.name === 'focused_item_settle', `expected step 5 to be focused_item_settle, got ${step5.name}`);
      const d5 = ctrl.applyDelta(step5.delta);
      expect(d5.ok === true, `step 5 applyDelta failed: ${JSON.stringify(d5)}`);

      const p5 = withNoLayoutReads('patchTopic(focused_item_settle)', () =>
        ctrl.patchTopic(alphaSection, 'alpha'),
      );
      expect(p5.status === 'deferred', `expected deferred on focused item settle, got ${JSON.stringify(p5)}`);
      expect(p5.deferred.includes(policyKey), `deferred keys must include ${policyKey}`);
      expect(
        p5.conflicts.some((c) => c.key === policyKey && c.kind === 'settled'),
        `conflicts must include settled for ${policyKey}: ${JSON.stringify(p5.conflicts)}`,
      );
      expect(savedCard.isConnected === true, 'settled focused card must stay in DOM while protected');
      expect(savedInput.value === 'unsent draft text', 'unsent text must survive settle conflict');
      expect(document.activeElement === savedInput, 'focus must survive settle conflict');
      expect(savedInput.selectionStart === 7 && savedInput.selectionEnd === 12, 'selection must survive settle conflict');
      expect(tracker.isComposing() === true, 'IME composing must survive settle conflict');

      const conflictBar = savedCard.querySelector(':scope > .wb-csr-conflict');
      expect(conflictBar, 'conflict indicator .wb-csr-conflict must be rendered inside protected card');
      expect(
        conflictBar.querySelector('.wb-csr-conflict-text')?.textContent === TRANSLATIONS['wb.csr.conflict_settled'],
        'conflict banner text must match wb.csr.conflict_settled',
      );
      expect(conflictBar.querySelector('.wb-csr-conflict-copy')?.textContent === TRANSLATIONS['js.wb.copy'],
        'copy action must use js.wb.copy');
      const dismissBtn = conflictBar.querySelector('.wb-csr-conflict-dismiss');
      expect(dismissBtn, 'dismiss button .wb-csr-conflict-dismiss must exist');
      expect(
        dismissBtn.textContent === TRANSLATIONS['js.delivery.discard'],
        'discard button label must match js.delivery.discard',
      );

      savedInput.dispatchEvent(new CompositionEvent('compositionend', { bubbles: true, data: '한글' }));
      expect(!tracker.isComposing(), 'composition tracker must clear after compositionend');
      // Explicit Discard releases the dirty draft and applies the canonical state.
      withNoLayoutReads('conflictDismissClick', () => {
        dismissBtn.click();
      });
      expect(dismissEvents.length === 1 && dismissEvents[0].status === 'patched', `dismiss callback: ${JSON.stringify(dismissEvents)}`);
      expect(savedCard.isConnected === false, 'dismissed settled card must be removed from live DOM');
      expect(alphaSection.querySelector('.wb-csr-conflict') === null, 'conflict banner must be gone after dismiss');
      expect(alphaSection.getAttribute('data-th') === step5.delta.topic_upserts.alpha.th, 'data-th must advance after dismiss');
      expect(savedSection.querySelector('.tdoc iframe.doc-frame') === liveIframe, 'iframe identity must survive dismiss');
      expect(alphaSection.querySelector('#' + askEntry.id) === askEntry &&
        askEntry.querySelector('.wb-hitem') === historyAsk && historyAsk.classList.contains('original-question') &&
        historyAsk.id === policyKey, 'settlement must transfer the item ID to the retained historical question');
      assertTopicParity('focused_item_settle_after_dismiss', alphaSection, step5.expected_topic_html.alpha, false);

      // An open, empty pen holds a deletion until closed. There is no draft to discard.
      const canonAlpha = ctrl.topic('alpha');
      const deleteKey = Object.keys(canonAlpha.items).find((k) => canonAlpha.items[k].status === 'open');
      expect(deleteKey, 'alpha must still have an open item for deleted-conflict check');
      const deleteCard = document.getElementById(deleteKey);
      expect(deleteCard, `card #${deleteKey} must exist`);
      const penBtn = deleteCard.querySelector('button[data-bpc-trigger]');
      expect(penBtn, `card #${deleteKey} must have a data-bpc-trigger button`);
      penBtn.setAttribute('aria-expanded', 'true');

      const deletedAlpha = structuredClone(canonAlpha);
      deletedAlpha.th = 'deadbeef01234567';
      delete deletedAlpha.items[deleteKey];
      deletedAlpha.items_order = deletedAlpha.items_order.filter((k) => k !== deleteKey);
      delete deletedAlpha.nodes[deleteKey];
      for (const node of Object.values(deletedAlpha.nodes)) {
        if (node.children) {
          node.children = node.children.filter((c) => c !== deleteKey);
        }
      }
      const dDel = ctrl.applyDelta({
        base_rev: ctrl.rev(),
        rev: 'bj1:synthetic-delete',
        topic_upserts: { alpha: deletedAlpha },
      });
      expect(dDel.ok === true, `synthetic delete delta failed: ${JSON.stringify(dDel)}`);

      const pDel = withNoLayoutReads('patchTopic(deleted_conflict)', () =>
        ctrl.patchTopic(alphaSection, 'alpha'),
      );
      expect(pDel.status === 'deferred', `expected deferred on deleted item, got ${JSON.stringify(pDel)}`);
      expect(pDel.deferred.includes(deleteKey) && deleteCard.isConnected, 'empty editor must protect the deleted item');
      expect(!pDel.conflicts.length && !deleteCard.querySelector('.wb-csr-conflict'), 'empty editor creates no draft conflict');

      // Clear protection and call retryDeferred() -> canonical state applies!
      penBtn.setAttribute('aria-expanded', 'false');
      const retryRes = withNoLayoutReads('retryDeferred', () => ctrl.retryDeferred());
      expect(
        retryRes.alpha && retryRes.alpha.status === 'patched',
        `retryDeferred must patch alpha once protection clears: ${JSON.stringify(retryRes)}`,
      );
      expect(deleteCard.isConnected === false, 'deleted card must be removed after retryDeferred');
      expect(alphaSection.getAttribute('data-th') === 'deadbeef01234567', 'data-th must update after retryDeferred');

      // Test explicit framed_doc slot replacement calls replaceSlot with old/new fragment metadata.
      const docSlotBefore = replaceSlotCalls.length;
      const docUpdatedAlpha = structuredClone(ctrl.topic('alpha'));
      const oldDocRef = docUpdatedAlpha.nodes.doc.slots[0];
      const newDocSlotRef = 'synthetic_framed_doc_v2';
      const newDocNodeRef = 'synthetic_doc_node_v2';
      docUpdatedAlpha.th = 'abcdef0123456789';
      docUpdatedAlpha.nodes.doc = {
        ...docUpdatedAlpha.nodes.doc,
        ref: newDocNodeRef,
        slots: [newDocSlotRef],
      };
      const dDoc = ctrl.applyDelta({
        base_rev: ctrl.rev(),
        rev: 'bj1:synthetic-framed-doc',
        topic_upserts: { alpha: docUpdatedAlpha },
        content_dict: {
          [newDocNodeRef]: {
            hash: newDocNodeRef,
            kind: 'node',
            html: `<div class="tdoc" data-body-at=""><div class="doc-body framed chg-stale"><wb-frag data-ref="${newDocSlotRef}"></wb-frag></div></div>`,
          },
          [newDocSlotRef]: {
            hash: newDocSlotRef,
            kind: 'framed_doc',
            html: `<div class="doc-frame" data-srcdoc="&lt;p&gt;Updated framed doc&lt;/p&gt;"></div>`,
            frame: { key: 'topic:alpha', topic: 'alpha', sandbox: 'allow-scripts' },
          },
        },
      });
      expect(dDoc.ok === true, `synthetic framed_doc delta failed: ${JSON.stringify(dDoc)}`);
      const pDoc = withNoLayoutReads('patchTopic(framed_doc_slot)', () =>
        ctrl.patchTopic(alphaSection, 'alpha'),
      );
      expect(pDoc.status === 'patched', `expected patched on framed_doc slot update, got ${JSON.stringify(pDoc)}`);
      const docCall = replaceSlotCalls.slice(docSlotBefore).find((c) => c.kind === 'framed_doc');
      expect(
        docCall && docCall.oldHash === oldDocRef && docCall.newHash === newDocSlotRef,
        `expected replaceSlot framed_doc call (${oldDocRef} -> ${newDocSlotRef}), got ${JSON.stringify(replaceSlotCalls.slice(docSlotBefore))}`,
      );

      // A missing keyed child invalidates the adopted baseline. Recovery must
      // inspect the mounted section and repair the header without replacing history.
      const betaHistory = betaSection.querySelector('.wb-history');
      const betaEntry = betaHistory.querySelector('.wb-entry');
      expect(betaEntry, 'beta history must contain a live entry');
      const betaHead = betaSection.querySelector('.tophead');
      expect(betaHead, 'beta .tophead must exist');
      betaHead.remove();
      const canonBeta = ctrl.topic('beta');
      const mutatedBeta = structuredClone(canonBeta);
      mutatedBeta.th = '1122334455667788';
      const newHeadRef = 'synthetic_beta_head_ref';
      mutatedBeta.nodes.head = { ...mutatedBeta.nodes.head, ref: newHeadRef };
      const dBeta = ctrl.applyDelta({
        base_rev: ctrl.rev(),
        rev: 'bj1:synthetic-beta-fallback',
        topic_upserts: { beta: mutatedBeta },
        content_dict: {
          [newHeadRef]: { hash: newHeadRef, kind: 'node', html: '<header class="tophead">Beta v2</header>' },
        },
      });
      expect(dBeta.ok === true, `synthetic beta delta failed: ${JSON.stringify(dBeta)}`);

      const pFallback = withNoLayoutReads('patchTopic(fallback)', () =>
        ctrl.patchTopic(betaSection, 'beta'),
      );
      expect(
        pFallback.status === 'fallback' && pFallback.mutations === 0,
        `expected fallback with 0 mutations, got ${JSON.stringify(pFallback)}`,
      );

      expect(ctrl.forgetApplied('beta'), 'retire the invalid beta baseline');
      const repaired = withNoLayoutReads('patchTopic(recovery)', () => ctrl.patchTopic(betaSection, 'beta'));
      expect(repaired.status === 'patched' && betaSection.dataset.th === mutatedBeta.th,
        `beta recovery failed: ${JSON.stringify(repaired)}`);
      expect(betaSection.querySelectorAll('.tophead').length === 1 &&
        betaSection.querySelector('.tophead').textContent === 'Beta v2', 'beta header must be repaired once');
      expect(board.querySelector('section.topic[data-topic="beta"]') === betaSection &&
        betaSection.querySelector('.wb-history') === betaHistory && betaHistory.contains(betaEntry),
        'beta recovery must preserve the mounted section and history');

      tracker.dispose();
      return {
        steps: stepSummaries,
        dismissEvents,
        totalHydrated: allHydratedRoots.length,
        replaceSlotCalls: replaceSlotCalls.length,
        stats: ctrl.stats(),
      };
    }, { modUrl: `${baseUrl}${modulePath}`, goldenUrl: `${baseUrl}/golden-steps.json` });

    assert.deepEqual(pageErrors, [], 'no page errors');
    console.log('board-json browser patcher OK:', JSON.stringify(report));
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
