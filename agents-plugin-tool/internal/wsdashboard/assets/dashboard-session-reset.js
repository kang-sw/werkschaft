  // --- session reset ---------------------------------------------------------
  // resetSession ends the session a framed page shows, before a swap
  // (dashboard-session-swap.js) boots the next one in place: the stream
  // closes, whatever the session registered (dashboard-session-scope.js)
  // is disposed of newest first, every module's reset hook runs, and the
  // per-session state the page keeps in its own variables starts over. The
  // regions and slots, except the board content BoardViewport.reset drops,
  // stay as they are until the swap writes the next
  // session's over them; what it reads from them at boot is the next
  // session's. It runs to the end however often it is called (a second
  // call finds nothing left to dispose of), and every name a page variant
  // may lack is guarded, so one missing module never stops the rest.
  function resetSession() {
    boardSwapGen++;
    sessionEpoch++;
    if (typeof document !== "undefined") document.dispatchEvent(new CustomEvent("ws-session-reset"));
    if (typeof stopMainStream === "function") stopMainStream();
    if (typeof mainPaused !== "undefined") mainPaused = false;
    // Nothing the old session drafted is saved again under the next one:
    // the swap saved it before this ran, and boot loads the next one's.
    if (typeof draftLoaded !== "undefined") {
      clearTimeout(draftTimer);
      draftTimer = null; draftLoaded = false; draftReady = null; draftUnsaved = false;
      draftLegacy = draftCommitted = draftWrite = draftRetained = null; draftWriteKey = "";
      if (typeof draftInputKey !== "undefined") draftInputKey = null;
      draftDeliveryState = new Map(); draftRetainedImages = [];
      if (typeof draftRetainedTextFiles !== "undefined") draftRetainedTextFiles = [];
      draftKnownImages = new Map(); draftTombstoned = new Set();
      if (typeof draftPageID !== "undefined") {
        releaseUnloadLiveLock();
        draftPageID = nextUnloadPageID();
        draftUnloadBase = draftUnloadCommitted = ""; draftUnloadInFlight = new Map();
        if (draftStore) acquireUnloadLiveLock();
      }
    }
    sessionDispose();
    sessionRun(sessionResetHooks);
    if (window.WsOverview && window.WsOverview.reset) window.WsOverview.reset();
    // Release native frame owners while their windows still exist, then let
    // cards snapshot live geometry before document teardown collapses it.
    var outgoingFrames = q("iframe.doc-frame");
    outgoingFrames.forEach(function (f) {
      try { if (window.WsNativeBrowser && window.WsNativeBrowser.release) window.WsNativeBrowser.release(f.contentWindow); } catch (e) { /* unloading */ }
    });
    if (typeof resetBoardCards === "function") resetBoardCards();
    resetSessionDoc(outgoingFrames);
    BoardViewport.reset();
    resetSessionComposer();
    resetSessionCommands();
    resetSessionState();
  }
  // resetSessionCommands ends the old session's `!` commands and user
  // commands: every tracked submission settles with its poll timer cleared
  // (a poll in flight finds it settled), and the generations (cexecGen,
  // ucmdGen) move on, so a send or read in flight never lands in the next
  // session. The next session's boot reads its own attempt, token and list.
  function resetSessionCommands() {
    if (typeof cexecSubs !== "undefined") {
      cexecGen++;
      Object.keys(cexecSubs).forEach(function (id) { var sub = cexecSubs[id]; sub.settled = true; clearTimeout(sub.timer); });
      cexecSubs = Object.create(null);
      cexecBusy = false; cexecTrack = null; cexecToken = ""; cexecPending = null;
    }
    if (typeof ucmdList !== "undefined") {
      ucmdGen++;
      if (ucmdOpen) ucmdClosePopover(false);
      ucmdList = []; ucmdRev = ""; ucmdDrawer = null; ucmdInst = null;
      ucmdDirty = ucmdDenied = ucmdFetching = ucmdAdding = ucmdAgentSending = false;
      ucmdBusy = Object.create(null); ucmdDrafts = Object.create(null);
      if (ucmdAgentSend) ucmdAgentSend.disabled = false;
      if (ucmdForm) {
        ucmdForm.querySelectorAll("[data-f]").forEach(function (f) { f.readOnly = false; });
        if (ucmdFormSave) ucmdFormSave.disabled = false;
      }
      ucmdRender();
    }
    if (typeof userAlarmsReset === "function") userAlarmsReset();
  }
  // The next session's commands: its recorded attempt, admission token and
  // user-command list, as a page load reads them.
  onSessionBoot(function () {
    if (typeof cexecPrime === "function") cexecPrime();
    if (typeof ucmdFetch === "function") ucmdFetch();
    if (typeof userAlarmsBoot === "function") userAlarmsBoot();
  });
  if (typeof composerCanAlarm === "function" && composerCanAlarm() && typeof userAlarmsBoot === "function") {
    userAlarmsBoot();
  }
  // resetSessionDoc ends what the old session's nodes hold outside the
  // script's variables: its body frames and their pending mounts, sizes and
  // viewport bands, the conversation's scroll follow, and the reveal pass.
  function resetSessionDoc(outgoingFrames) {
    if (typeof convoFramesReset === "function") convoFramesReset();
    // The column survives a swap. Release its outgoing owners while the
    // board is intact, before BoardViewport.reset removes their targets.
    if (window.wbPanelDiff && window.wbPanelDiff.reset) window.wbPanelDiff.reset();
    if (window.wbRail && window.wbRail.off) window.wbRail.off();
    if (typeof disposeDocFrames === "function") disposeDocFrames(outgoingFrames);
    if (typeof ConvoScroll !== "undefined" && ConvoScroll && ConvoScroll.reset) ConvoScroll.reset();
    if (window.wbHistory && window.wbHistory.reset) window.wbHistory.reset();
    if (typeof boardRevealRaf !== "undefined" && boardRevealRaf) { cancelAnimationFrame(boardRevealRaf); boardRevealRaf = 0; }
    if (typeof stubState !== "undefined" && stubState) {
      if (stubState.drain && typeof cancelAnimationFrame === "function") cancelAnimationFrame(stubState.drain);
      stubState = undefined;
    }
    if (typeof clearBanner === "function") clearBanner();
    else {
      var banner = $("dash-banner");
      if (banner) { banner.hidden = true; banner.textContent = ""; }
    }
    var mmwbox = $("mmwbox");
    if (mmwbox) { mmwbox.hidden = true; mmwbox.textContent = ""; }
    var apbox = $("apbox");
    if (apbox) { apbox.hidden = true; apbox.textContent = ""; }
    var qcbox = $("qcbox");
    if (qcbox) { qcbox.hidden = true; qcbox.textContent = ""; }
    if (typeof convo !== "undefined" && convo) convo.classList.remove("ap-on");
  }
  // resetSessionComposer empties the composer of the old session's draft
  // (saved under it already): its text, command, images and their object
  // URLs, its board picks and its delivered rows.
  function resetSessionComposer() {
    if (typeof ctext !== "undefined" && ctext && ctext.value) ctext.value = "";
    if (typeof cmdSel !== "undefined" && cmdSel && typeof clearCommand === "function") clearCommand();
    if (typeof textRefs !== "undefined") textRefs = [];
    if (typeof textFiles !== "undefined") textFiles = [];
    if (typeof binFiles !== "undefined") { binFiles = []; binSeq = 0; }
    if (typeof imgs !== "undefined") {
      imgs.slice().forEach(function (it) { if (typeof release === "function") release(it); });
      imgs.length = 0;
      if (typeof clearTrash === "function") clearTrash();
      if (typeof renderImgs === "function") renderImgs();
    }
    if (typeof clearMentions === "function") clearMentions();
    if (typeof grow === "function") grow();
    bmentions = []; bselections = []; closeRequests = []; stagedActions = []; wpicks = []; wconsoles = [];
    chips = {}; chipOrder = [];
    resettingVoiceInput = true;
    if (window.BoardPopupComposer) window.BoardPopupComposer.shared().reset();
    if (window.WsBoardNotes) window.WsBoardNotes.clear();
    if (typeof voiceInput !== "undefined") composerVoiceInput = voiceInputDismissed = voiceInput = false;
    resettingVoiceInput = false;
    if (typeof ctext !== "undefined" && ctext && ctext.wsc && typeof ctext.wsc.setPin === "function") ctext.wsc.setPin(null);
    if (typeof cchips !== "undefined" && cchips) {
      cchips.textContent = "";
      cchips.hidden = true;
    }
    if (typeof outbox !== "undefined") { outbox = []; outboxPosting = false; outboxRows = recoveredRows = null; }
  }
  // resetSessionState starts the region, board, view and lead state over,
  // as a page load declares it.
  function resetSessionState() {
    // bcol survives a fragment swap. End the pill before fetching, including
    // on a failed swap; bootSession's wbForm rebuilds it from the new board.
    if (window.wbPill) {
      window.wbPill.pending = 0;
      if (window.wbPill.off) window.wbPill.off();
    }
    modeHash = ""; hiddenRegions = {}; treeRendered = entryRendered = panelRendered = null;
    [boardReleaseFrame, swapDotFrame].forEach(function (id) { if (id) cancelAnimationFrame(id); });
    [boardReleaseTimer, swapDotTimer, boardReturnTimer].forEach(clearTimeout);
    boardReleaseFrame = swapDotFrame = boardReleaseTimer = swapDotTimer = boardReturnTimer = 0;
    boardSeen = {}; boardRendered = boardLatest = boardOffered = boardSnap = null;
    boardPending = Object.create(null); boardOwn = Object.create(null); boardImmediate = Object.create(null);
    boardPaged = Object.create(null); boardLone = Object.create(null); swapDotPending = Object.create(null);
    boardAfterApply = []; boardChanges = []; boardRelease = boardReturnFresh = false;
    deferred = headHeld = boardDragHeld = null;
    openState = {};
    tlHeld = {}; tlPill = 0; tlAsks = -1; tlPerm = 0; tlN = -1; tlBase = null;
    if (typeof lead !== "undefined") {
      lead.st = lead.need = null; lead.busy = lead.again = lead.gone = false;
      lead.key = ""; lead.cards = {}; lead.answered = {}; lead.approvalChanged = false;
    }
    if (typeof sessionViewReady !== "undefined") sessionViewReady = false;
  }
  // WsSessionState is a read-only snapshot of the per-session state a swap
  // starts over, for the Frontend dump and the swap's leak check: it
  // mutates nothing.
  if (framed) window.WsSessionState = function () {
    return { rid: rid, epoch: sessionEpoch, scoped: sessionScope.length, open: Object.keys(openState), held: Object.keys(hiddenRegions),
      tl: { held: Object.keys(tlHeld), pill: tlPill, asks: tlAsks, perm: tlPerm, n: tlN }, draftLoaded: typeof draftLoaded !== "undefined" && draftLoaded };
  };
  // bindSession takes the next session's identity from the page's address
  // and <html> attributes, which the swap has already rewritten: every
  // variable a page load reads from them once.
  function bindSession(boot, boardInput) {
    rid = boot.rid;
    boardIncarnation = root.getAttribute("data-board-incarnation");
    cardIdentity = worktree ? "wt:" + worktree : rid;
    if (typeof handedPage !== "undefined") handedPage = mode !== "index" && root.hasAttribute("data-handed");
    if (typeof cexecAttemptKey !== "undefined") {
      cexecAttemptKey = "ws.cexec.attempt." + rid;
      cexecPending = cexecEnabled ? cexecLoadAttempt() : null;
    }
    if (typeof ucmdAttemptKey !== "undefined") ucmdAttemptKey = "ws.ucmd.attempt." + rid;
    // The board's served state is its new record (boardSeed, dashboard-board.js).
    if (typeof boardSeed === "function") boardSeed(boardInput);
  }
