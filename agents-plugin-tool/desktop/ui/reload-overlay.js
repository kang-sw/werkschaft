(() => {
  'use strict';

  // Only the subset of splashStrings used by this page is needed without IPC.
  const fallback = {
    en: {
      stepOf: 'Step {seq} of {total}',
      stages: {
        lock: 'Acquiring daemon lock',
        metadata: 'Loading workspace metadata',
        subsystems: 'Initializing subsystems',
        agents: 'Reattaching sessions',
        server: 'Starting dashboard server',
        index: 'Refreshing session index',
        ready: 'Ready',
        cutover: 'Upgrading background service',
        'cutover-recovered': 'Resuming sessions after upgrade',
      },
      stageFallback: 'Starting dashboard…',
      overlay: {
        badge: 'Reconnecting',
        badgeFailed: 'Connection Interrupted',
        badgeDraft: 'Unsaved Changes',
        title: 'Reconnecting to background service',
        subtitle: 'Your current dashboard view and drafts are preserved.',
        indeterminate: 'Waiting for the background service to restart…',
        draining: 'Waiting for the previous background service to finish stopping…',
        failedTitle: 'Could not reconnect to the background service',
        failedCopy: 'Your dashboard view is still open. Retry now, or wait while Werkschaft keeps checking in the background.',
        draftVetoTitle: 'Background service moved to a new port',
        draftVetoCopy: 'The background service is ready on a new address, but this page reported unsaved changes. Reload when you are ready to switch over.',
        retry: 'Retry',
        connectView: 'Open Connection View',
        reloadNow: 'Reload Dashboard',
      },
    },
    ko: {
      stepOf: '{total}단계 중 {seq}단계',
      stages: {
        lock: '백그라운드 서비스 잠금 확보 중',
        metadata: '워크스페이스 메타데이터 불러오는 중',
        subsystems: '하위 시스템 초기화 중',
        agents: '실행 중인 세션 다시 연결하는 중',
        server: '대시보드 서버 시작하는 중',
        index: '세션 목록 새로고침 중',
        ready: '준비 완료',
        cutover: '백그라운드 서비스 업그레이드 중',
        'cutover-recovered': '업그레이드 후 세션 복구 중',
      },
      stageFallback: '대시보드를 시작하는 중…',
      overlay: {
        badge: '다시 연결 중',
        badgeFailed: '연결 중단됨',
        badgeDraft: '저장되지 않은 변경 사항',
        title: '백그라운드 서비스에 다시 연결하는 중',
        subtitle: '현재 대시보드 화면과 작성 중인 초안은 그대로 유지됩니다.',
        indeterminate: '백그라운드 서비스가 다시 시작되기를 기다리는 중…',
        draining: '이전 백그라운드 서비스가 종료되기를 기다리는 중…',
        failedTitle: '백그라운드 서비스에 다시 연결하지 못했습니다',
        failedCopy: '현재 대시보드 화면은 그대로 유지됩니다. 지금 다시 시도하거나 백그라운드에서 자동 재연결을 기다릴 수 있습니다.',
        draftVetoTitle: '백그라운드 서비스가 새 포트로 이동했습니다',
        draftVetoCopy: '백그라운드 서비스가 새 주소에서 준비되었지만 이 페이지에 저장되지 않은 변경 사항이 있습니다. 준비되면 새로고침하여 전환하세요.',
        retry: '다시 시도',
        connectView: '연결 화면 열기',
        reloadNow: '대시보드 새로고침',
      },
    },
  };
  const api = window.werkschaftReloadOverlay;
  const tag = api?.locale ?? api?.strings?.locale;
  const locale = typeof tag === 'string' && /^ko(?:$|[-_])/i.test(tag.trim()) ? 'ko' : 'en';
  document.documentElement.lang = locale;
  const { stages, stageFallback, stepOf, overlay } = api?.strings || fallback[locale];

  const el = {};
  document.querySelectorAll('[data-k]').forEach((node) => { el[node.dataset.k] = node; });
  const text = (key, value) => {
    if (el[key].textContent !== value) el[key].textContent = value;
  };
  for (const key of ['retry', 'connectView', 'reloadNow']) {
    const button = el[key];
    text(key, overlay[key]);
    button.addEventListener('click', () => {
      if (el.actions.hidden || button.hidden || navigator.userActivation?.isActive === false) return;
      api?.action(button.dataset.act);
    });
  }

  function renderState(next) {
    const state = next || {};
    const { mode, seq, total } = state;
    const failed = mode === 'failed';
    const draft = mode === 'draft-veto';
    const waiting = mode === 'draining' || mode === 'indeterminate';

    text('badge', draft ? overlay.badgeDraft : failed ? overlay.badgeFailed : overlay.badge);
    text('title', draft ? overlay.draftVetoTitle : failed ? overlay.failedTitle : overlay.title);
    text('subtitle', draft ? overlay.draftVetoCopy : failed ? overlay.failedCopy :
      waiting ? overlay[mode] : overlay.subtitle);

    el.actions.hidden = !failed && !draft;
    el.draft.hidden = !draft;
    el.reloadNow.hidden = !draft || state.canReloadNow === false;
    el.connectView.hidden = state.canConnectView === false;
    el.progress.hidden = failed || draft;
    if (el.progress.hidden) return;

    const stage = typeof state.stage === 'string' ? state.stage.trim() : '';
    const label = Object.hasOwn(stages, stage) ? stages[stage] : stageFallback;
    text('label', waiting ? overlay[mode] : stage ? label : overlay.indeterminate);

    const measured = !waiting && Number.isInteger(seq) && seq > 0 && Number.isInteger(total) && total > 0;
    el.step.hidden = el.fill.hidden = !measured;
    el.waiting.hidden = measured;
    if (measured) {
      const clamped = Math.min(seq, total);
      text('step', stepOf.replace('{seq}', clamped).replace('{total}', total));
      el.fill.style.width = Math.round((clamped / total) * 100) + '%';
    } else {
      text('step', '');
    }
  }

  window.__werkschaftReloadOverlayState = renderState;
  renderState(api?.initialState);
  api?.onState?.(renderState);
})();
