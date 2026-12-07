(function () {
  "use strict";
  const C = window.WsCompanion || (window.WsCompanion = {});
  // Shared input state for the classic dashboard fragments and their VM hosts.
  C.createStateMachineInput = function (attachment) {
    const INPUT_SOURCES = new Set(["browser", "desktop", "none"]);
    const INPUT_SURFACES = new Set(["main-composer", "companion-messenger", "whiteboard", "none"]);
    const VOICE_STAGES = new Set(["idle", "recording", "transcribing", "refining"]);
    let liveInput = {
      voice: { active: false, stage: "idle", source: "none", surface: "none" },
      typing: { active: false, lastTypedMs: 0, source: "none", surface: "none" }
    };
    let liveInputSet = { voice: false, typing: false };
    let inputSeq = 0;
    let liveInputSeq = { voice: 0, typing: 0 };
    let lastEmitVoiceEdge = "";
    let lastEmitTypingEdge = "";
  
    function resetLiveInput() {
      liveInput = {
        voice: { active: false, stage: "idle", source: "none", surface: "none" },
        typing: { active: false, lastTypedMs: 0, source: "none", surface: "none" }
      };
      liveInputSet = { voice: false, typing: false };
      liveInputSeq = { voice: 0, typing: 0 };
      lastEmitVoiceEdge = "";
      lastEmitTypingEdge = "";
      inputSeq = 0;
    }
  
    function cleanEnum(value, allowed, fallback) {
      return typeof value === "string" && allowed.has(value) ? value : fallback;
    }
  
    function cleanTimestamp(value) {
      return typeof value === "number" && Number.isFinite(value) && value >= 0
        ? Math.min(Math.round(value), 8.64e15) : 0;
    }
  
    function cleanVoiceState(raw) {
      const r = raw && typeof raw === "object" ? raw : {};
      const stage = cleanEnum(r.stage, VOICE_STAGES, "idle");
      const active = stage !== "idle" && r.active !== false;
      return {
        active,
        stage: active ? stage : "idle",
        source: cleanEnum(r.source, INPUT_SOURCES, "none"),
        surface: cleanEnum(r.surface, INPUT_SURFACES, "none")
      };
    }
  
    function cleanTypingState(raw) {
      const r = raw && typeof raw === "object" ? raw : {};
      return {
        active: r.active === true,
        lastTypedMs: cleanTimestamp(r.lastTypedMs),
        source: cleanEnum(r.source, INPUT_SOURCES, "none"),
        surface: cleanEnum(r.surface, INPUT_SURFACES, "none")
      };
    }
  
    function voiceEdgeKey(v) {
      return (v.active ? "1" : "0") + "|" + v.stage;
    }
  
    function voiceValueSig(v) {
      return voiceEdgeKey(v) + "|" + v.source + "|" + v.surface;
    }
  
    function typingValueSig(t) {
      return (t.active ? "1" : "0") + "|" + t.lastTypedMs + "|" + t.source + "|" + t.surface;
    }
  
    function createInputTracker() {
      return { rawVoiceSig: "", rawVoiceSeq: 0, rawTypingSig: "", rawTypingSeq: 0 };
    }
  
    function pickInputChannel(raw, rawSeq, direct, directSet, directSeq) {
      if (!raw) return directSet ? { ...direct } : null;
      if (!directSet || rawSeq >= directSeq) {
        if (directSet && direct.active && !raw.active &&
            direct.surface === "companion-messenger" && raw.surface !== "companion-messenger") {
          return { ...direct };
        }
        return { ...raw };
      }
      return { ...direct };
    }
  
    function readInputState(S, tracker) {
      const raw = S?.state?.input && typeof S.state.input === "object" ? S.state.input : null;
      const rawVoice = raw?.voice ? cleanVoiceState(raw.voice) : null;
      const rawTyping = raw?.typing ? cleanTypingState(raw.typing) : null;
      if (tracker) {
        const nextVSig = rawVoice ? voiceValueSig(rawVoice) : "";
        if (nextVSig !== tracker.rawVoiceSig) {
          tracker.rawVoiceSig = nextVSig;
          tracker.rawVoiceSeq = nextVSig ? ++inputSeq : 0;
        }
        const nextTSig = rawTyping ? typingValueSig(rawTyping) : "";
        if (nextTSig !== tracker.rawTypingSig) {
          tracker.rawTypingSig = nextTSig;
          tracker.rawTypingSeq = nextTSig ? ++inputSeq : 0;
        }
      }
      const rawVoiceSeq = tracker ? tracker.rawVoiceSeq : 0;
      const rawTypingSeq = tracker ? tracker.rawTypingSeq : 0;
      const voice = pickInputChannel(rawVoice, rawVoiceSeq, liveInput.voice, liveInputSet.voice, liveInputSeq.voice);
      const typing = pickInputChannel(rawTyping, rawTypingSeq, liveInput.typing, liveInputSet.typing, liveInputSeq.typing);
      return {
        voice: cleanVoiceState(voice),
        typing: cleanTypingState(typing)
      };
    }
  
    function emitDirectInputEvent(kind, payload) {
      const att = attachment();
      const st = att?.S;
      if (!st) return;
      const now = Number.isFinite(st.now) ? st.now : Date.now();
      if (payload.active === true && Number.isFinite(st.now)) {
        st.lastBusy = st.now;
        st.nextIdle = st.now + 45000;
      }
      if (typeof st.runner?.fire === "function") {
        const stamp = cleanTimestamp(now);
        st.runner.fire(kind, now, st.guards, {
          kind,
          token: kind + ":direct:" + stamp,
          source: "direct",
          payload
        });
      }
    }
  
    function reportInput(patch, opts) {
      if (!patch || typeof patch !== "object") {
        return { voice: { ...liveInput.voice }, typing: { ...liveInput.typing } };
      }
      const prevVoiceEdge = lastEmitVoiceEdge || voiceEdgeKey(liveInput.voice);
      const prevTypingEdge = lastEmitTypingEdge || (liveInput.typing.active ? "1" : "0");
      if (patch.voice !== undefined) {
        liveInput.voice = cleanVoiceState(patch.voice);
        liveInputSet.voice = true;
        liveInputSeq.voice = ++inputSeq;
        lastEmitVoiceEdge = voiceEdgeKey(liveInput.voice);
      }
      if (patch.typing !== undefined) {
        liveInput.typing = cleanTypingState(patch.typing);
        liveInputSet.typing = true;
        liveInputSeq.typing = ++inputSeq;
        lastEmitTypingEdge = liveInput.typing.active ? "1" : "0";
      }
      if (opts && opts.emit) {
        if (Array.isArray(opts.events) && opts.events.length) {
          let voiceEdge = prevVoiceEdge, typingEdge = prevTypingEdge;
          for (const ev of opts.events) {
            if (!ev || (ev.kind !== "user:voice_activity" && ev.kind !== "user:typing_activity")) continue;
            const payload = ev.kind === "user:voice_activity"
              ? cleanVoiceState(ev.payload || liveInput.voice)
              : cleanTypingState(ev.payload || liveInput.typing);
            if (ev.kind === "user:voice_activity") {
              const next = voiceEdgeKey(payload);
              if (next === voiceEdge) continue;
              lastEmitVoiceEdge = voiceEdge = next;
            } else {
              const next = payload.active ? "1" : "0";
              if (next === typingEdge) continue;
              lastEmitTypingEdge = typingEdge = next;
            }
            emitDirectInputEvent(ev.kind, payload);
          }
        } else {
          if (patch.voice !== undefined && lastEmitVoiceEdge !== prevVoiceEdge) {
            emitDirectInputEvent("user:voice_activity", { ...liveInput.voice });
          }
          if (patch.typing !== undefined && lastEmitTypingEdge !== prevTypingEdge) {
            emitDirectInputEvent("user:typing_activity", { ...liveInput.typing });
          }
        }
      }
      return { voice: { ...liveInput.voice }, typing: { ...liveInput.typing } };
    }
    return { resetLiveInput, cleanTimestamp, cleanVoiceState, cleanTypingState, createInputTracker, readInputState, reportInput };
  };
})();
