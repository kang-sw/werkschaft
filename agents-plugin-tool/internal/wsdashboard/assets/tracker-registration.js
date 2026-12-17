  // Registration handles share the tracker renderer's adapter and mount scope.
  // Native popovers provide Escape/outside dismissal and a top layer above drawers.
  var jobSlots = new Map(), jobTimer = 0, jobListening = false;
  var JOB_STATUS = { running: "js.tk.reg.job.preparing", failed: "js.tk.reg.job.failed", cancelled: "js.tk.reg.job.cancelled", succeeded: "js.tk.reg.job.succeeded" };
  var JOB_STAGE = { init: "js.tk.reg.job.stage.init", fetch: "js.tk.reg.job.stage.fetch", absorb: "js.tk.reg.job.stage.absorb", verify: "js.tk.reg.job.stage.verify", publish: "js.tk.reg.job.stage.publish", finalize: "js.tk.reg.job.stage.finalize" };
  function jobStatus(job) { return wsT(JOB_STATUS[job.state] || JOB_STATUS.running); }
  function jobStage(job) { return wsT(JOB_STAGE[job.stage] || JOB_STAGE.init); }
  function jobText(el, text) { if (el.textContent !== text) el.textContent = text; }
  function jobElapsed(slot) {
    var job = slot.job, end = job.state === 'running' ? Date.now() : Date.parse(job.updated_at);
    var seconds = Math.max(0, Math.floor(((end || Date.now()) - Date.parse(job.started_at)) / 1000)) || 0;
    var clock = Math.floor(seconds / 3600) + ':' + String(Math.floor(seconds / 60) % 60).padStart(2, '0') + ':' + String(seconds % 60).padStart(2, '0');
    jobText(slot.elapsed, wsT("js.tk.reg.job.elapsed", clock));
  }
  function jobTick() {
    clearTimeout(jobTimer); jobTimer = 0;
    if (document.hidden) return;
    var running = false;
    jobSlots.forEach(function (slot) {
      if (!slot.pop.matches(':popover-open')) return;
      jobElapsed(slot);
      if (slot.job.state === 'running') running = true;
    });
    // Only a visible, open progress popover schedules elapsed updates.
    if (running) jobTimer = setTimeout(jobTick, 1000);
  }
  function jobPlace(slot) {
    var id = slot.job.job_id, options = { owner: 'tracker', key: 'job-place:' + id };
    var request = slot.placement = {};
    function current() {
      return !document.hidden && slot.placement === request && jobSlots.get(id) === slot &&
        slot.button.isConnected && slot.pop.matches(':popover-open');
    }
    window.wsReadPhase(function () {
      if (!current()) return;
      var r = slot.button.getBoundingClientRect();
      var top = Math.max(0, r.bottom + 6), right = Math.max(8, window.innerWidth - r.right);
      window.wsWritePhase(function () {
        if (!current()) return;
        slot.pop.style.top = top + 'px';
        slot.pop.style.right = right + 'px';
      }, options);
    }, options);
  }
  function jobOpen(slot) {
    if (!slot.pop.matches(':popover-open')) slot.pop.showPopover();
    jobPlace(slot); jobElapsed(slot); jobTick();
  }
  function jobAction(slot, action) {
    if (!AD.jobAction || slot.busy) return;
    slot.busy = true;
    jobText(slot.actionError, '');
    jobPaint(slot);
    AD.jobAction(slot.job.job_id, action, function (res) {
      slot.busy = false;
      if (!res || !res.ok) jobText(slot.actionError, res && res.error || wsT("js.tk.toast.refused"));
      jobPaint(slot);
    });
  }
  function jobPaint(slot) {
    var j = slot.job, sig = JSON.stringify([j, !!slot.busy]);
    if (slot.paintSig === sig) { jobElapsed(slot); return; }
    slot.paintSig = sig;
    var running = j.state === 'running';
    var label = j.label || j.store_id;
    jobText(slot.label, label);
    jobText(slot.status, jobStatus(j));
    jobText(slot.stage, jobStage(j));
    jobText(slot.error, j.error || '');
    slot.error.hidden = !j.error;
    slot.node.setAttribute('data-state', j.state);
    slot.spinner.hidden = !running;
    slot.warning.hidden = running;
    slot.button.setAttribute('aria-label', label + ' — ' + jobStatus(j) + ' — ' + jobStage(j));
    slot.cancel.hidden = !(running && j.cancellable && j.stage !== 'publish' && j.stage !== 'finalize');
    slot.retry.hidden = slot.dismiss.hidden = j.state !== 'failed' && j.state !== 'cancelled';
    [slot.cancel, slot.retry, slot.dismiss].forEach(function (b) {
      b.disabled = !!slot.busy;
      if (b.hidden && document.activeElement === b) slot.button.focus();
    });
    jobElapsed(slot);
  }
  function jobMake(job) {
    var slot = { job: job, node: document.createElement('span'), busy: false };
    slot.node.className = 'tk-slot tk-job';
    slot.node.setAttribute('data-job-id', job.job_id);
    var key = 'tkjob-' + encodeURIComponent(job.job_id);
    slot.node.innerHTML = '<button type="button" class="tk-handle tk-job-handle" aria-haspopup="dialog" aria-expanded="false" aria-controls="' + esc(key) + '" popovertarget="' + esc(key) + '">' +
      '<span class="tk-job-spin" aria-hidden="true"></span><svg class="i tk-job-warning" aria-hidden="true"><use href="#tki-warn"/></svg><span class="hl"></span></button>' +
      '<section class="tk tk-job-pop" popover="auto" role="dialog" id="' + esc(key) + '" aria-label="' + esc(wsT("js.tk.reg.job.details")) + '">' +
      '<strong class="tk-job-status" role="status" aria-live="polite"></strong><div class="tk-job-stage" role="status" aria-live="polite"></div><div class="tk-job-elapsed"></div>' +
      '<pre class="tk-job-error"></pre><p class="tk-job-action-error" role="alert"></p><div class="tk-job-actions">' +
      '<button type="button" class="btn tk-job-cancel">' + esc(wsT("js.tk.reg.job.cancel")) + '</button>' +
      '<button type="button" class="btn tk-job-retry">' + esc(wsT("js.tk.reg.job.retry")) + '</button>' +
      '<button type="button" class="btn tk-job-dismiss">' + esc(wsT("js.tk.reg.job.dismiss")) + '</button></div></section>';
    function find(cls) { return slot.node.querySelector('.tk-job-' + cls); }
    slot.button = find('handle'); slot.pop = find('pop'); slot.label = slot.button.querySelector('.hl');
    slot.spinner = find('spin'); slot.warning = find('warning');
    ['status', 'stage', 'elapsed', 'error', 'cancel', 'retry', 'dismiss'].forEach(function (k) { slot[k] = find(k); });
    slot.actionError = find('action-error');
    ['cancel', 'retry', 'dismiss'].forEach(function (action) {
      slot[action].addEventListener('click', function () { jobAction(slot, action); });
    });
    slot.button.addEventListener('pointerenter', function (e) { if (e.pointerType !== 'touch') jobOpen(slot); });
    // Focus exposes the same progress and actions without relying on a tooltip.
    slot.button.addEventListener('keydown', function (e) {
      if (e.key === 'ArrowDown') { e.preventDefault(); jobOpen(slot); slot.pop.querySelector('button:not([hidden])')?.focus(); }
    });
    slot.node.addEventListener('pointerleave', function () {
      clearTimeout(slot.leaveTimer);
      // Bridge the gap between the handle and its top-layer popover.
      slot.leaveTimer = setTimeout(function () {
        slot.leaveTimer = 0;
        if (!slot.pinned && !slot.node.matches(':hover') && !slot.pop.matches(':hover') &&
            !slot.node.contains(document.activeElement) && slot.pop.matches(':popover-open')) slot.pop.hidePopover();
      }, 180);
    });
    slot.pop.addEventListener('pointerenter', function () { clearTimeout(slot.leaveTimer); slot.leaveTimer = 0; });
    slot.button.addEventListener('click', function (e) {
      // A hover-open popover becomes pinned on click instead of toggling shut.
      e.preventDefault(); slot.pinned = !slot.pinned;
      if (slot.pinned) jobOpen(slot); else slot.pop.hidePopover();
    });
    slot.pop.addEventListener('toggle', function (e) {
      var open = e.newState === 'open';
      slot.button.setAttribute('aria-expanded', String(open));
      if (!open) { slot.pinned = false; slot.placement = null; }
      jobTick();
    });
    return slot;
  }
  function syncJobHandles() {
    var handles = $('tkhandles'), keep = new Set();
    (AD.jobs() || []).forEach(function (job) {
      if (!job.job_id || (job.state === 'succeeded' && order.indexOf(job.store_id) >= 0)) return;
      keep.add(job.job_id);
      var slot = jobSlots.get(job.job_id);
      if (!slot) {
        slot = jobMake(job); jobSlots.set(job.job_id, slot);
        handles.insertBefore(slot.node, handles.querySelector('.ec-handles') || handles.querySelector('#tkadd'));
      }
      slot.job = job; jobPaint(slot);
      if (slot.pop.matches(':popover-open')) jobPlace(slot);
    });
    jobSlots.forEach(function (slot, id) {
      if (keep.has(id)) return;
      var focused = slot.node.contains(document.activeElement), store = slot.job.store_id;
      clearTimeout(slot.leaveTimer); slot.node.remove(); jobSlots.delete(id);
      if (focused) {
        var ready = $('tkh-' + store);
        jobSlots.forEach(function (s) { if (s.job.store_id === store && keep.has(s.job.job_id)) ready = s.button; });
        (ready || $('tkadd'))?.focus();
      }
    });
    if (!jobListening) {
      jobListening = true;
      function placeOpenJobs() {
        if (!document.hidden) jobSlots.forEach(function (s) { if (s.pop.matches(':popover-open')) jobPlace(s); });
      }
      document.addEventListener('visibilitychange', function () { jobTick(); placeOpenJobs(); });
      window.addEventListener('resize', placeOpenJobs);
    }
    jobTick();
  }
