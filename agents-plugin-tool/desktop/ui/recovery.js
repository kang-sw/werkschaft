(() => {
  'use strict';

  // The DOM is built once in index.html; every update patches text or `hidden`
  // on the nodes found here by key.
  const el = {};
  document.querySelectorAll('[data-k]').forEach((node) => { el[node.dataset.k] = node; });
  const notices = Array.from(document.querySelectorAll('[data-notice]'));

  const text = (key, value) => {
    if (el[key] && el[key].textContent !== value) el[key].textContent = value;
  };
  const show = (key, visible) => {
    if (el[key]) el[key].hidden = !visible;
  };
  const str = (value) => (typeof value === 'string' && value.trim() ? value : null);
  const ver = (value) => {
    const v = str(value);
    return v ? (/^v/i.test(v) ? v : 'v' + v) : null;
  };

  // ---- Native actions -----------------------------------------------------

  // electron/local-preload.cjs exposes `werkschaftLocal` on this page only.
  const local = () => window.werkschaftLocal || null;
  const post = (act) => {
    try {
      const api = local();
      if (api && typeof api.action === 'function') api.action(act);
    } catch (_) { /* no transport: the buttons do nothing */ }
  };

  document.addEventListener('click', (event) => {
    const button = event.target instanceof Element ? event.target.closest('[data-act]') : null;
    if (!button || navigator.userActivation?.isActive === false) return;
    post(button.dataset.act);
  });

  window.__werkschaftRecoveryNotice = (message) => {
    const line = str(message) || '';
    for (const node of notices) {
      if (node.textContent !== line) node.textContent = line;
      node.hidden = !line;
    }
  };

  // ---- Failure payload & startup progress ---------------------------------

  let payload = null;
  let startupProgress = null;

  // A progress push can change locale without carrying a new splashStrings bundle.
  const fallback = {
    en: {
      connectingTitle: 'Connecting to your dashboard…',
      connectingCopy: 'Waiting for the background service to become ready.',
      startingTitle: 'Starting your dashboard',
      stepOf: 'Step {seq} of {total}',
      retry: 'Retry',
      copyDiagnostics: 'Copy Diagnostics',
      openLogs: 'Open Logs',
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
    },
    ko: {
      connectingTitle: '대시보드에 연결하는 중…',
      connectingCopy: '백그라운드 서비스가 준비되기를 기다리는 중입니다.',
      startingTitle: '대시보드를 시작하는 중',
      stepOf: '{total}단계 중 {seq}단계',
      retry: '다시 시도',
      copyDiagnostics: '진단 정보 복사',
      openLogs: '로그 열기',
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
    },
  };
  const api = local();
  const resolveLocale = (tag) => typeof tag === 'string' && /^ko(?:$|[-_])/i.test(tag.trim()) ? 'ko' : 'en';
  const initialLocale = resolveLocale(api?.locale ?? api?.strings?.locale);
  let strings;
  const setLocale = (locale) => {
    const bundle = locale === initialLocale ? api?.strings : null;
    strings = bundle || fallback[locale];
    document.documentElement.lang = locale;
    const labels = { retry: strings.retry, 'copy-diagnostics': strings.copyDiagnostics, 'open-logs': strings.openLogs };
    for (const button of document.querySelectorAll('[data-act]')) {
      button.textContent = labels[button.dataset.act];
    }
    text('idleCopy', strings.connectingCopy);
  };
  setLocale(initialLocale);

  const renderStartupProgress = () => {
    const stage = !payload && startupProgress ? str(startupProgress.stage) : null;
    if (stage) {
      text('idleTitle', strings.startingTitle);
      show('idleCopy', false);
      show('startupProgress', true);
      const key = stage.trim();
      text('startupLabel', Object.hasOwn(strings.stages, key) ? strings.stages[key] : strings.stageFallback);
      const seq = startupProgress.seq;
      const total = startupProgress.total;
      if (Number.isInteger(seq) && Number.isInteger(total) && seq > 0 && total > 0) {
        const clamped = Math.min(seq, total);
        text('startupStep', strings.stepOf.replace('{seq}', clamped).replace('{total}', total));
        show('startupStep', true);
        el.startupFill.className = 'progress-fill startup-fill';
        el.startupFill.style.width = Math.round((clamped / total) * 100) + '%';
      } else {
        text('startupStep', '');
        show('startupStep', false);
        el.startupFill.className = 'progress-fill startup-fill is-indeterminate';
        el.startupFill.style.width = '';
      }
      return;
    }
    text('idleTitle', strings.connectingTitle);
    show('idleCopy', true);
    show('startupProgress', false);
    text('startupLabel', '');
    text('startupStep', '');
    el.startupFill.className = 'progress-fill startup-fill';
    el.startupFill.style.width = '0%';
  };

  const lkgLabel = (p) => {
    const v = ver(p.lkgVersion);
    switch (p.lkg) {
      case 'none': return 'None';
      case 'blocked': return v ? v + ' (blocked)' : 'Blocked';
      case 'invalid': return 'Invalid';
      case 'failed': return v ? v + ' failed' : 'Failed';
      case 'running': return v ? v + ' (running)' : 'Running';
      default: return 'Not tried';
    }
  };

  const lkgDetail = (p) => {
    const v = ver(p.lkgVersion) || 'The recorded stage';
    switch (p.lkg) {
      case 'none': return 'None available';
      case 'blocked': return v + ' blocked by the minor floor';
      case 'invalid': return 'Recorded stage failed revalidation';
      case 'failed': return v + ' did not become healthy';
      case 'running': return 'Running on ' + v;
      default: return 'Not attempted';
    }
  };

  const lkgClause = (p) => {
    const v = ver(p.lkgVersion);
    switch (p.lkg) {
      case 'none': return 'and no previous Last-Known-Good (LKG) stage is available on this machine.';
      case 'invalid': return 'and the recorded Last-Known-Good (LKG) stage failed revalidation.';
      case 'failed': return v
        ? 'and the Last-Known-Good (LKG) stage ' + v + ' did not become healthy.'
        : 'and the Last-Known-Good (LKG) stage did not become healthy.';
      case 'running': return v
        ? 'so Werkschaft is running the Last-Known-Good (LKG) stage ' + v + '.'
        : 'so Werkschaft is running the Last-Known-Good (LKG) stage.';
      default: return null;
    }
  };

  const renderFailure = (p) => {
    const variant = str(p.variant);
    const bundled = ver(p.bundledVersion);
    const detail = str(p.detail);
    const path = str(p.path);
    const log = str(p.logPath);

    text('fTag', variant ? 'Daemon Package Error' : 'Start Failed');
    text('fBundle', (bundled ? 'Bundled ' + bundled + ' · ' : '') + 'LKG ' + lkgLabel(p));
    text('fReason', str(p.reason) || 'Werkschaft could not start the bundled daemon');
    const lead = variant
      ? 'Package integrity validation rejected the bundled runtime before launch'
      : 'Werkschaft could not bring the dashboard up';
    const clause = lkgClause(p);
    text('fCopy', clause ? lead + ', ' + clause : lead + '.');

    text('fVariant', variant ? 'DaemonPackageError::' + variant : '—');
    el.fVariant.className = variant ? 'code code-fail' : '';
    show('fPathRow', !!path);
    text('fPath', path || '');
    show('fBundledRow', !!(bundled || detail));
    text('fBundled', bundled || '');
    text('fDetail', detail ? '(' + detail + ')' : '');
    text('fLkg', lkgDetail(p));
    show('fLog', !!log);
    text('fLog', log || '');
  };

  const renderBlocked = (p) => {
    const floor = str(p.minorFloor);
    const unreadable = floor === 'unreadable';
    const bundled = ver(p.bundledVersion);
    const lkg = ver(p.lkgVersion);

    text('bFloorPill', 'daemon-minor-floor: ' + (floor || 'unknown'));
    text('bTitle', unreadable
      ? 'Cannot fall back: daemon-minor-floor is unreadable'
      : 'Cannot fall back to ' + (lkg || 'an earlier version') + ' to protect data compatibility');
    let copy = bundled ? 'Bundled ' + bundled + ' failed to start' : 'The bundled daemon failed to start';
    if (unreadable) {
      copy += ', and the daemon-minor-floor record could not be read, so Werkschaft cannot confirm that an earlier version is safe to run. Automatic fallback is blocked to protect your data.';
    } else {
      copy += floor
        ? ', and this profile has already advanced to minor floor ' + floor + '.'
        : ', and this profile has already advanced past the earlier version.';
      copy += lkg
        ? ' Rolling back to LKG ' + lkg + ' is blocked to prevent state corruption.'
        : ' Rolling back is blocked to prevent state corruption.';
    }
    text('bCopy', copy);
    show('bBundledRow', !!bundled);
    text('bBundled', bundled || '');
    show('bFloorRow', !!floor);
    text('bFloor', floor || '');
    show('bLkgRow', !!lkg);
    text('bLkg', lkg ? lkg + (unreadable ? ' (blocked · floor unreadable)' : ' (blocked · cross-minor)') : '');
  };

  const renderDiagnostics = (p) => {
    const exit = Number.isInteger(p.exitCode) ? String(p.exitCode) : null;
    const bundled = str(p.bundledVersion);
    const lkgV = str(p.lkgVersion);
    const floor = str(p.minorFloor);
    const log = str(p.logPath);
    const parts = [];
    if (exit !== null) parts.push('exit_code=' + exit);
    if (bundled) parts.push('bundled=' + bundled.replace(/^v/i, ''));
    parts.push('lkg=' + (str(p.lkg) || 'not-tried') + (lkgV ? ':' + lkgV.replace(/^v/i, '') : ''));
    if (floor) parts.push('minor_floor=' + floor);
    if (p.floorBlocked) parts.push('floor_blocked=true');

    show('dCode', exit !== null);
    text('dExit', exit || '');
    show('dLogRow', !!log);
    text('dLog', log || '');
    text('dStage', (exit !== null ? 'daemon-start' : 'startup') + ' (' + parts.join(', ') + ')');
    text('dTail', str(p.stderrTail) || 'No daemon-start output was captured.');
  };

  const isCrashLoop = (p) => !!(p && p.kind === 'renderer-crash-loop');

  const clearCrash = () => {
    text('cTag', '');
    show('cExitPill', false);
    text('cExitPill', '');
    text('cTitle', '');
    text('cCopy', '');
    text('cReason', '');
    show('cExitRow', false);
    text('cExit', '');
    show('cDumpsRow', false);
    text('cDumpsPath', '');
    show('cDumpRow', false);
    text('cLatestDump', '');
    if (el.cLatestDump) el.cLatestDump.className = '';
  };

  const renderCrash = (p) => {
    const reason = str(p.reason) || 'unknown';
    const exit = Number.isInteger(p.exitCode) ? String(p.exitCode) : null;
    const dumpsPath = str(p.crashDumpsPath);
    const latestDump = str(p.latestDump);

    text('cTag', 'Renderer Crash Loop');
    show('cExitPill', exit !== null);
    text('cExitPill', exit !== null ? 'Exit code ' + exit : '');
    text('cTitle', 'Dashboard renderer stopped repeatedly');
    text('cCopy', 'The dashboard closed unexpectedly several times within 60 seconds. Choose Retry to reload the dashboard, or copy diagnostics and open logs to inspect crash dumps.');
    text('cReason', reason);
    show('cExitRow', true);
    text('cExit', exit !== null ? exit : 'Unavailable');
    show('cDumpsRow', !!dumpsPath);
    text('cDumpsPath', dumpsPath || '');
    show('cDumpRow', true);
    text('cLatestDump', latestDump || 'None captured');
    if (el.cLatestDump) el.cLatestDump.className = latestDump ? 'code' : '';
  };

  const renderMain = () => {
    const p = payload;
    const crashLoop = isCrashLoop(p);
    const blocked = !crashLoop && !!(p && p.floorBlocked);
    show('idle', !p);
    show('crash', crashLoop);
    show('failure', !!p && !crashLoop && !blocked);
    show('blocked', blocked);
    show('diag', !!p && !crashLoop);
    renderStartupProgress();
    if (crashLoop) {
      renderCrash(p);
    } else {
      clearCrash();
      if (p) {
        if (blocked) renderBlocked(p); else renderFailure(p);
        renderDiagnostics(p);
      }
    }
    // One update card: inside the blocked card, else below the main card.
    if (blocked && el.update && el.blocked && el.update.parentNode !== el.blocked) {
      el.blocked.insertBefore(el.update, el.bActions);
    } else if (!blocked && el.update && el.diag && el.update.nextElementSibling !== el.diag) {
      el.diag.parentNode.insertBefore(el.update, el.diag);
    }
  };

  window.__werkschaftRecovery = (next) => {
    payload = next && typeof next === 'object' ? next : null;
    if (payload) startupProgress = null;
    renderMain();
    renderUpdate();
  };

  window.__werkschaftStartupProgress = (next) => {
    if (next?.locale) {
      const locale = resolveLocale(next.locale);
      if (locale !== document.documentElement.lang) setLocale(locale);
    }
    if (isCrashLoop(payload)) {
      startupProgress = null;
      renderStartupProgress();
      return;
    }
    startupProgress = next && typeof next === 'object' && str(next.stage) ? next : null;
    renderStartupProgress();
  };

  // ---- Self-update card ---------------------------------------------------

  const UNAVAILABLE = 'Self-update is unavailable in this build. Install a release build of Werkschaft to update.';
  const WAIT_MS = 1500;
  let status = null;
  let bound = false;
  let waited = false;

  const updateApi = () => window.werkschaftDesktop?.update || null;

  const kindOf = (s) => {
    if (!s || typeof s !== 'object') return 'unchecked';
    if (s.state === 'phase') return str(s.phase?.phase) || 'unchecked';
    return str(s.state) || 'unchecked';
  };

  const view = (blocked) => {
    if (!bound) {
      return { tone: '', pill: 'Unavailable', title: 'Self-Update', copy: UNAVAILABLE };
    }
    const kind = kindOf(status);
    const v = ver(status?.version) || ver(status?.phase?.version);
    const named = v ? 'Werkschaft ' + v : 'the new version';
    const generic = blocked
      ? 'Install this update directly from this screen, or open shell.log for full startup diagnostics.'
      : 'A signed update is ready on the update channel. Installing it replaces the bundled package without losing workspace state.';
    const title = blocked ? 'Install a compatible hotfix' : 'Update to ' + named;
    switch (kind) {
      case 'available':
        return { tone: 'ok', pill: 'Update Available' + (v ? ' · ' + v : ''), title, copy: generic, download: true };
      case 'downloading':
        return {
          tone: 'primary', pill: 'Downloading' + (v ? ' · ' + v : ''), title, copy: generic,
          progress: 'Downloading ' + (v || 'update') + '…',
        };
      case 'ready':
        return {
          tone: 'ok', pill: 'Ready to Install' + (v ? ' · ' + v : ''), title, copy: generic,
          restart: v ? 'Restart to Update (' + v + ')' : 'Restart to Update',
        };
      case 'error':
        return failureView('Check Failed', 'Could not check for updates', 'The update check failed. Try again in a moment.');
      case 'download-error':
        return failureView('Download Failed', 'Could not download ' + named, 'The update download failed. Try again in a moment.');
      case 'apply-error':
        return failureView('Install Failed', 'Could not install ' + named, 'The update could not be applied. Try again in a moment.');
      case 'unchecked':
        return {
          tone: '', pill: 'Not Checked',
          title: blocked ? 'Look for a compatible hotfix' : 'Check for a Werkschaft update',
          copy: 'A signed update can replace the bundled package without losing workspace state.', check: true,
        };
      default:
        return {
          tone: '', pill: 'No Update Found',
          title: blocked ? 'No compatible hotfix yet' : 'No update is available right now',
          copy: 'No newer release is available on the update channel yet. Check again later.', check: true,
        };
    }
  };

  const failureView = (pill, title, fallback) => ({
    tone: 'fail', pill, title,
    copy: str(status?.message) || fallback,
    check: true,
    link: str(status?.downloadPage),
  });

  const TONE = { ok: 'pill pill-ok', fail: 'pill pill-fail', primary: 'pill pill-primary', '': 'pill' };

  function renderUpdate() {
    if (isCrashLoop(payload)) {
      show('update', false);
      return;
    }
    // Until the bridge shows up the card stays out, so a release build never
    // flashes the development notice.
    const known = bound || waited;
    show('update', known);
    if (!known) return;
    const blocked = !!(payload && payload.floorBlocked);
    const s = view(blocked);
    const pill = TONE[s.tone] || 'pill';
    if (el.uPill.className !== pill) el.uPill.className = pill;
    text('uPill', s.pill);
    text('uTag', blocked && (s.download || s.restart) ? 'Recommended Recovery' : 'Self-Update Recovery');
    text('uTitle', s.title);
    text('uCopy', s.copy);
    show('uProgress', !!s.progress);
    text('uProgressLabel', s.progress || '');
    show('uDownload', !!s.download);
    show('uRestart', !!s.restart);
    text('uRestart', s.restart || '');
    show('uCheck', !!s.check);
    show('uLink', !!s.link);
    if (s.link) el.uLink.href = s.link; else el.uLink.removeAttribute('href');
    show('uActions', !!(s.download || s.restart || s.check));
  }

  const bind = () => {
    const api = updateApi();
    if (!api || bound) return;
    bound = true;
    if (typeof api.onStatus === 'function') {
      api.onStatus((next) => {
        status = next;
        renderUpdate();
      });
    }
    renderUpdate();
  };

  const call = (name) => () => {
    const api = updateApi();
    if (api && typeof api[name] === 'function') api[name]();
  };
  el.uDownload.addEventListener('click', call('download'));
  el.uRestart.addEventListener('click', call('restart'));
  el.uCheck.addEventListener('click', call('check'));

  window.addEventListener('werkschaft-update-ready', bind);
  bind();
  setTimeout(() => {
    waited = true;
    renderUpdate();
  }, WAIT_MS);

  renderMain();
  renderUpdate();

  // The shell pushes the recorded failure and notices through the preload,
  // which replays the latest of each to these late registrations.
  if (api) {
    if (typeof api.onNotice === 'function') api.onNotice(window.__werkschaftRecoveryNotice);
    if (typeof api.onRecovery === 'function') api.onRecovery(window.__werkschaftRecovery);
    if (typeof api.onStartupProgress === 'function') api.onStartupProgress(window.__werkschaftStartupProgress);
  }
})();
