// Pre-attempt conversation checkpoint capture and verified restore for private
// Pi RPC sessions. Checkpoints are leaf pointers on the SDK session tree, so
// restoring never rewrites the append-only session file.
import { isDeepStrictEqual } from "node:util";

export const RESTORE_COMMAND = "ws_restore_checkpoint";

const RESTORE_MARKER_TYPE = "ws.checkpoint.restore";
const RESTORE_MARKER_VERSION = 1;
const TOOL_BLOCK_TYPES = new Set(["toolCall", "toolResult", "tool_use", "tool_result"]);
const ATTEMPT_STOP_REASONS = new Set(["aborted", "error", "stop", "length"]);

function isPlainObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function validCheckpointFields(sessionId, leafId) {
  return typeof sessionId === "string" && sessionId.length > 0 && sessionId.length <= 1024 &&
    (leafId === null || (typeof leafId === "string" && leafId.length > 0 && leafId.length <= 1024));
}

function sameCheckpoint(a, b) {
  return a.sessionId === b.sessionId && a.leafId === b.leafId;
}

function captureCheckpoint(sessionManager) {
  const sessionId = sessionManager.getSessionId();
  const leafId = sessionManager.getLeafId();
  if (!validCheckpointFields(sessionId, leafId)) throw Error("Invalid checkpoint evidence");
  return { sessionId, leafId };
}

function validateCheckpoint(value) {
  if (!isPlainObject(value)) throw Error("Invalid checkpoint");
  const keys = Object.keys(value);
  if (keys.length !== 2 || !keys.includes("sessionId") || !keys.includes("leafId")) {
    throw Error("Invalid checkpoint");
  }
  const { sessionId, leafId } = value;
  if (!validCheckpointFields(sessionId, leafId)) throw Error("Invalid checkpoint");
  return { sessionId, leafId };
}

function isRestoreMarker(entry, checkpoint) {
  return isPlainObject(entry) && entry.type === "custom" &&
    entry.customType === RESTORE_MARKER_TYPE && isPlainObject(entry.data) &&
    entry.data.version === RESTORE_MARKER_VERSION &&
    entry.data.sessionId === checkpoint.sessionId && entry.data.leafId === checkpoint.leafId;
}

function hasToolEvidence(message) {
  if (message.role === "toolResult" || message.stopReason === "toolUse") return true;
  if (Array.isArray(message.toolCalls) && message.toolCalls.length > 0) return true;
  if (!Array.isArray(message.content)) return false;
  return message.content.some(block => isPlainObject(block) && TOOL_BLOCK_TYPES.has(block.type));
}

function validateAttemptSuffix(suffix) {
  let users = 0;
  for (const entry of suffix) {
    if (!isPlainObject(entry)) return { ok: false, reason: "Invalid checkpoint suffix" };
    if (entry.type === "thinking_level_change") continue;
    if (entry.type !== "message") {
      return { ok: false, reason: "Unexpected checkpoint suffix entry" };
    }
    const message = entry.message;
    if (!isPlainObject(message)) return { ok: false, reason: "Invalid checkpoint suffix message" };
    if (hasToolEvidence(message)) {
      return { ok: false, reason: "Tool activity after checkpoint" };
    }
    if (message.role === "user") {
      users++;
      if (users > 1) return { ok: false, reason: "Unexpected additional input after checkpoint" };
    } else if (message.role === "assistant") {
      if (users === 0) return { ok: false, reason: "Unexpected message after checkpoint" };
      if (!ATTEMPT_STOP_REASONS.has(message.stopReason)) {
        return { ok: false, reason: "Completed output after checkpoint" };
      }
    } else if (message.role !== "system") {
      return { ok: false, reason: "Unexpected message after checkpoint" };
    }
  }
  if (suffix.length > 0 && users !== 1) {
    return { ok: false, reason: "Missing attempt input after checkpoint" };
  }
  return { ok: true };
}

function sameIds(entries, expected) {
  if (entries.length !== expected.length) return false;
  for (let i = 0; i < entries.length; i++) {
    if (!entries[i] || entries[i].id !== expected[i].id) return false;
  }
  return true;
}

export class SessionCheckpoint {
  pending = null;
  candidate = null;
  inputSeq = 0;

  constructor(getSession) {
    this.getSession = getSession;
  }

  // Called before the prompt command reaches Pi's RPC handler. The checkpoint
  // therefore precedes every entry the attempt can append. A new prompt
  // supersedes any earlier pending acknowledgement or active candidate.
  preparePrompt(command) {
    const seq = ++this.inputSeq;
    this.pending = null;
    this.candidate = null;
    let checkpoint = null;
    try {
      const session = this.getSession();
      if (session?.sessionManager) checkpoint = captureCheckpoint(session.sessionManager);
    } catch {
      checkpoint = null;
    }
    this.pending = { id: command.id, seq, checkpoint };
  }

  noteInput() {
    this.inputSeq++;
    this.pending = null;
    this.candidate = null;
  }

  observe(event) {
    if (!isPlainObject(event) || event.type !== "response" || event.command !== "prompt") return event;
    const pending = this.pending;
    if (!pending || event.id !== pending.id) return event;
    this.pending = null;
    if (!event.success || !isPlainObject(event.data) || event.data.disposition !== "started" ||
        !pending.checkpoint || pending.seq !== this.inputSeq) {
      return event;
    }
    this.candidate = { checkpoint: pending.checkpoint, seq: pending.seq };
    return { ...event, data: { ...event.data, wsCheckpoint: pending.checkpoint } };
  }

  restore(command, busy) {
    const fail = reason => ({
      type: "response", id: command?.id, command: RESTORE_COMMAND, success: false, error: reason,
    });
    try {
      if (!isPlainObject(command)) return fail("Invalid checkpoint restore request");
      const checkpoint = validateCheckpoint(command.checkpoint);
      const session = this.getSession();
      const sm = session?.sessionManager;
      if (!session || !sm || !session.agent) return fail("Session checkpoint evidence unavailable");
      if (sm.getSessionId() !== checkpoint.sessionId) return fail("Checkpoint session mismatch");
      if ((typeof busy === "function" ? busy() : true) ||
          !session.isIdle || session.isStreaming || session.isCompacting ||
          session._promptPreflightCount !== 0 || session._isAgentRunActive === true ||
          session._isEmittingAgentSettled === true ||
          (Array.isArray(session._deferredSettledActions) && session._deferredSettledActions.length > 0)) {
        return fail("Pi session is busy");
      }
      const candidate = this.candidate;
      if (candidate
        ? this.inputSeq !== candidate.seq || !sameCheckpoint(candidate.checkpoint, checkpoint)
        : this.inputSeq !== 0) {
        return fail("Unexpected additional input or steer after checkpoint");
      }
      if (typeof session._refreshFinalizedContext !== "function" ||
          typeof session._restoreToolsFromTranscript !== "function" ||
          typeof session.clearQueue !== "function" ||
          typeof sm.getBranch !== "function" || typeof sm.getEntry !== "function" ||
          typeof sm.branch !== "function" || typeof sm.resetLeaf !== "function" ||
          typeof sm.appendCustomEntry !== "function" || typeof sm.buildSessionProjection !== "function") {
        return fail("Session restore evidence unavailable");
      }

      const currentBranch = sm.getBranch();
      let expectedBranch, suffix;
      if (checkpoint.leafId === null) {
        expectedBranch = [];
        suffix = currentBranch;
      } else {
        if (!sm.getEntry(checkpoint.leafId)) return fail("Checkpoint entry missing");
        const index = currentBranch.findIndex(entry => entry && entry.id === checkpoint.leafId);
        if (index < 0) return fail("Checkpoint is not on the active branch");
        expectedBranch = currentBranch.slice(0, index + 1);
        suffix = currentBranch.slice(index + 1);
      }
      let alreadyRestored = false;
      if (suffix.length > 0 && isRestoreMarker(suffix[0], checkpoint)) {
        if (suffix.length !== 1) return fail("Stale checkpoint boundary");
        alreadyRestored = true;
      } else {
        const validation = validateAttemptSuffix(suffix);
        if (!validation.ok) return fail(validation.reason);
      }

      const oldLeafId = sm.getLeafId();
      let mutated = false;
      let markerId = null;
      try {
        if (!alreadyRestored) {
          if (checkpoint.leafId === null) sm.resetLeaf();
          else sm.branch(checkpoint.leafId);
          mutated = true;
        } else {
          markerId = suffix[0].id;
        }
        session._refreshFinalizedContext();
        session._restoreToolsFromTranscript();

        const hadQueue = session.pendingMessageCount > 0 ||
          (typeof session.agent.hasQueuedMessages === "function" && session.agent.hasQueuedMessages());
        if (hadQueue) session.clearQueue();
        for (const field of ["_pendingCustomMessages", "_pendingNextTurnMessages", "_pendingBashMessages"]) {
          if (Array.isArray(session[field])) session[field].length = 0;
        }
        session._lastAssistantMessage = undefined;
        session._failedResponse = undefined;
        session._retryAttempt = 0;
        session._overflowRecoveryAttempted = false;

        const prove = marker => {
          const activeBranch = sm.getBranch();
          const prefix = marker ? activeBranch.slice(0, expectedBranch.length) : activeBranch;
          if (!sameIds(prefix, expectedBranch)) throw Error("branch proof failed");
          if (marker) {
            if (activeBranch.length !== expectedBranch.length + 1) throw Error("branch proof failed");
            const entry = activeBranch[expectedBranch.length];
            if (!entry || entry.id !== marker || !isRestoreMarker(entry, checkpoint) ||
                entry.parentId !== checkpoint.leafId || sm.getLeafId() !== marker) {
              throw Error("branch proof failed");
            }
          } else if (activeBranch.length !== expectedBranch.length || sm.getLeafId() !== checkpoint.leafId) {
            throw Error("branch proof failed");
          }
          const projection = sm.buildSessionProjection();
          const messages = session.agent.state.messages;
          if (!Array.isArray(messages) || messages.length !== projection.messages.length ||
              messages.some((message, index) => !isDeepStrictEqual(message, projection.messages[index]))) {
            throw Error("context proof failed");
          }
          if (session.pendingMessageCount !== 0 ||
              (typeof session.agent.hasQueuedMessages === "function" && session.agent.hasQueuedMessages()) ||
              (session._steeringMessages?.length ?? 0) !== 0 || (session._followUpMessages?.length ?? 0) !== 0 ||
              (session._pendingCustomMessages?.length ?? 0) !== 0 ||
              (session._pendingNextTurnMessages?.length ?? 0) !== 0 ||
              (session._pendingBashMessages?.length ?? 0) !== 0) {
            throw Error("queue proof failed");
          }
          if ((typeof busy === "function" ? busy() : false) ||
              !session.isIdle || session.isStreaming || session.isCompacting) {
            throw Error("idle proof failed");
          }
        };

        if (!alreadyRestored) {
          prove(null);
          if (suffix.length > 0) {
            markerId = sm.appendCustomEntry(RESTORE_MARKER_TYPE, {
              version: RESTORE_MARKER_VERSION, sessionId: checkpoint.sessionId, leafId: checkpoint.leafId,
            });
            session._refreshFinalizedContext();
          }
        }
        prove(markerId);
        return { type: "response", id: command.id, command: RESTORE_COMMAND, success: true, data: { restored: true } };
      } catch {
        if (mutated) {
          try {
            if (oldLeafId === null) sm.resetLeaf();
            else sm.branch(oldLeafId);
            session._refreshFinalizedContext();
            session._restoreToolsFromTranscript();
          } catch { /* Keep the failed restore closed. */ }
        }
        return fail("Checkpoint restore verification failed");
      }
    } catch {
      return fail("Checkpoint restore failed");
    }
  }
}
