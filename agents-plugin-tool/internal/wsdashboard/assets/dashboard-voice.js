// Voice input/controller (PTT in dashboard-voice-ptt.js; native/duck relay in dashboard-voice-native.js).
(function () {
  "use strict";
  var MIME_PREFERENCES = ["audio/webm;codecs=opus", "audio/webm", "audio/mp4", "audio/ogg;codecs=opus"];
  var MIME_EXT = { "audio/webm": "webm", "audio/mp4": "m4a", "audio/m4a": "m4a", "audio/x-m4a": "m4a", "audio/ogg": "ogg",
    "audio/mpeg": "mp3", "audio/mp3": "mp3", "audio/wav": "wav", "audio/x-wav": "wav", "audio/wave": "wav" };
  var hop = Object.prototype.hasOwnProperty;
  function noop() {}
  function isFn(v) { return typeof v === "function"; }
  function isStr(v) { return typeof v === "string"; }
  function isBool(v) { return typeof v === "boolean"; }
  function isActiveState(s) { return s === "recording" || s === "transcribing" || s === "refining"; }
  function emptyVA() { return { active: false, stage: "idle", source: "none", surface: "none" }; }
  function pttCall(name, args, fb) { var p = typeof window !== "undefined" && window.WsVoicePTT; return p && isFn(p[name]) ? p[name].apply(p, args) : fb; }
  function detectVoiceSource(b, o) { return pttCall("detectVoiceSource", [b, o], "browser"); }
  function detectVoiceSurface(t, o) { return pttCall("detectVoiceSurface", [t, o], "none"); }
  function reportVoiceActivity(st, info) { return pttCall("reportVoiceActivity", [st, info], emptyVA()); }
  function extensionForMime(mime) {
    var base = String(mime || "").split(";")[0].trim().toLowerCase();
    return hop.call(MIME_EXT, base) ? MIME_EXT[base] : "webm";
  }
  // Looked up per call so load order with voice-chunker-classic does not matter.
  function chunkerApi() { return window.WsVoiceChunker || null; }
  function clampSilenceThresholdMs(v) {
    var c = chunkerApi();
    if (c && isFn(c.clampSilenceThresholdMs)) return c.clampSilenceThresholdMs(v);
    var n = typeof v === "number" ? v : (isStr(v) && v.trim() ? Number(v) : NaN);
    return isFinite(n) ? Math.min(3000, Math.max(200, Math.round(n))) : 500;
  }
  function selectRecorderCodec(MR) {
    if (MR && !isFn(MR.isTypeSupported)) return { mode: "recorder", mime: "", ext: "webm" };
    for (var i = 0; MR && i < MIME_PREFERENCES.length; i++) {
      try { if (MR.isTypeSupported(MIME_PREFERENCES[i])) return { mode: "recorder", mime: MIME_PREFERENCES[i], ext: extensionForMime(MIME_PREFERENCES[i]) }; } catch (e) {}
    }
    return { mode: "pcm", mime: "audio/wav", ext: "wav" };
  }
  function encodeWavPCM16(chunks, sampleRate) {
    var c = chunkerApi();
    if (c && isFn(c.encodeWavPCM16)) return c.encodeWavPCM16(chunks, sampleRate);
    var total = 0, rate = sampleRate || 16000, i, j;
    for (i = 0; i < chunks.length; i++) total += chunks[i].length;
    var view = new DataView(new ArrayBuffer(44 + total * 2)), off = 44;
    [[0, "RIFF"], [8, "WAVE"], [12, "fmt "], [36, "data"]].forEach(function (t) {
      for (var k = 0; k < 4; k++) view.setUint8(t[0] + k, t[1].charCodeAt(k));
    });
    [[4, 36 + total * 2, 4], [16, 16, 4], [20, 1], [22, 1], [24, rate, 4], [28, rate * 2, 4], [32, 2], [34, 16], [40, total * 2, 4]].forEach(function (h) {
      view[h[2] ? "setUint32" : "setUint16"](h[0], h[1], true);
    });
    for (i = 0; i < chunks.length; i++) {
      for (j = 0; j < chunks[i].length; j++, off += 2) {
        var s = Math.max(-1, Math.min(1, chunks[i][j]));
        view.setInt16(off, s < 0 ? s * 0x8000 : s * 0x7fff, true);
      }
    }
    return new Blob([view.buffer], { type: "audio/wav" });
  }
  function stopStreamTracks(stream) {
    try { if (stream && isFn(stream.getTracks)) stream.getTracks().forEach(function (t) { try { t.stop(); } catch (e) {} }); } catch (e) {}
  }
  // Single active recorder lock shared with same-origin ?frame=1 composers.
  function lockHost() { try { if (window.top && window.top.document) return window.top; } catch (e) {} return window; }
  function acquireRecorderLock(owner) { var h = lockHost(), cur = h.__wsVoiceActiveOwner; return (!cur || cur === owner) && !!(h.__wsVoiceActiveOwner = owner); }
  function releaseRecorderLock(owner) { var h = lockHost(); if (h.__wsVoiceActiveOwner === owner) h.__wsVoiceActiveOwner = null; }
  function hasActiveRecorderLock() { return !!lockHost().__wsVoiceActiveOwner; }
  function voiceError(code, message) { var err = new Error(message || code || "upstream_error"); err.code = code || "upstream_error"; return err; }
  function parseSSEFrames(buffer, onEvent) {
    var rest = buffer.replace(/\r\n/g, "\n"), idx;
    while ((idx = rest.indexOf("\n\n")) !== -1) {
      var name = "", data = [];
      rest.slice(0, idx).split("\n").forEach(function (line) {
        if (line.indexOf("event:") === 0) name = line.slice(6).trim();
        else if (line.indexOf("data:") === 0) data.push(line.slice(5).trim());
      });
      rest = rest.slice(idx + 2);
      data = data.join("\n").trim();
      if (data && data !== "[DONE]") onEvent(name, data);
    }
    return rest;
  }
  function readTranscribeResponse(response, onPartial) {
    var ctype = "";
    try { ctype = String(response.headers.get("content-type") || ""); } catch (e) {}
    if (!response.ok) {
      return response.json().catch(function () { return {}; }).then(function (body) {
        var code = (body && (body.code || body.error)) || (response.status === 504 ? "upstream_timeout" : response.status === 413 ? "audio_too_large" : "upstream_error");
        throw voiceError(code, (body && body.message) || code);
      });
    }
    if (ctype.toLowerCase().indexOf("text/event-stream") === -1) {
      return response.json().then(function (body) { return { text: String((body && body.text) || "") }; });
    }
    var accumulated = "", finalText = null, streamErr = null;
    function handleEvent(eventName, raw) {
      var p;
      try { p = JSON.parse(raw); } catch (e) { return; }
      var kind = (eventName && eventName !== "message") ? eventName : ((p && p.type) || "");
      if (kind === "transcript.text.delta" && isStr(p.delta) && p.delta) {
        accumulated += p.delta;
        if (isFn(onPartial)) onPartial(accumulated);
      } else if (kind === "transcript.text.done") finalText = isStr(p.text) ? p.text : accumulated;
      else if (kind === "error") streamErr = voiceError((p && p.code) || "upstream_error", p && p.message);
    }
    function settle(tail) {
      parseSSEFrames(tail + "\n\n", handleEvent);
      if (streamErr) throw streamErr;
      if (finalText === null) throw voiceError("stream_incomplete", "Transcription stream closed before completion");
      return { text: finalText };
    }
    if (!response.body || !isFn(response.body.getReader)) return response.text().then(settle);
    var reader = response.body.getReader(), pending = "", decoder = typeof TextDecoder === "function" ? new TextDecoder("utf-8") : null;
    function pump() {
      return reader.read().then(function (chunk) {
        if (chunk.done) return settle(decoder ? pending + decoder.decode() : pending);
        var v = chunk.value;
        pending = parseSSEFrames(pending + (isStr(v) ? v : decoder ? decoder.decode(v, { stream: true }) : String(v || "")), handleEvent);
        if (streamErr) { try { reader.cancel(); } catch (e) {} throw streamErr; }
        return pump();
      });
    }
    return pump();
  }
  function createExternalBackend(descriptor, deps) {
    deps = deps || {};
    var getFetch = function () { return deps.fetch || window.fetch; };
    var getMediaDevices = function () { return deps.mediaDevices || (window.navigator && window.navigator.mediaDevices); };
    var getMediaRecorder = function () { return deps.MediaRecorder !== undefined ? deps.MediaRecorder : window.MediaRecorder; };
    var getAudioContext = function () { return deps.AudioContext || window.AudioContext || window.webkitAudioContext; };
    var partialCb = null, saturatedCb = null, activeStream = null, activeRecorder = null, activePCM = null, activeAbort = null;
    var recordedChunks = [], chosenCodec = null, startPromise = null, cancelled = false, captureGeneration = 0, activeCtx = null;
    var lastAudio = null; // Memory-only; never persisted.
    var activeSession = null, lastSession = null, lastOwner = null;
    function ownedBy(o) { return !o || o === lastOwner; }
    function stale(gen) { return cancelled || gen !== captureGeneration; }
    function rejectErr(code, msg) { return Promise.reject(voiceError(code, msg)); }
    function pickModel(ctx) { return (ctx && ctx.model) || (descriptor.models && descriptor.models.length ? descriptor.models[0].id : ""); }
    function cleanupCapture() {
      if (activePCM) { [activePCM.processor, activePCM.source].forEach(function (n) { try { n.disconnect(); } catch (e) {} }); try { activePCM.ctx.close(); } catch (e) {} }
      stopStreamTracks(activeStream); activePCM = activeRecorder = activeStream = null;
    }
    function uploadBlob(entry, gen, reqOpts) {
      var fetchFn = getFetch();
      if (!isFn(fetchFn)) return rejectErr("no_fetch");
      var form = new FormData(), file = entry.blob;
      if (typeof File === "function" && !(file instanceof File)) { try { file = new File([entry.blob], entry.filename, { type: entry.contentType }); } catch (e) {} }
      form.append("audio", file, entry.filename); form.append("backend", descriptor.id);
      if (entry.model) form.append("model", entry.model);
      if (entry.language) form.append("language", entry.language);
      var sink = reqOpts && reqOpts.onPartial, controller = null, signal = reqOpts && reqOpts.signal;
      if (!signal) { controller = activeAbort = typeof AbortController === "function" ? new AbortController() : null; signal = controller && controller.signal; }
      var init = { method: "POST", credentials: "same-origin", cache: "no-store", body: form };
      if (signal) init.signal = signal;
      return fetchFn("/api/voice/transcribe", init).then(function (res) {
        return readTranscribeResponse(res, function (partial) {
          if (sink) sink(partial);
          else if (gen === captureGeneration && partialCb) partialCb(partial);
        });
      }).finally(function () { if (controller && activeAbort === controller) activeAbort = null; });
    }
    function dropSession() { var s = lastSession || activeSession; lastSession = activeSession = null; if (s) s.cancel(); }
    // Session identity lets retry() resume previews without bumping captureGeneration.
    function startChunked(chunker, stream) {
      var model = pickModel(activeCtx), language = activeCtx.language || "", session;
      var live = function () { return session === lastSession && !cancelled; };
      session = chunker.createChunkedExternalSession(Object.assign({
        stream: stream, silenceThresholdMs: activeCtx.silenceThresholdMs, AudioContext: getAudioContext(), stopStreamTracks: stopStreamTracks,
        uploadChunk: function (blob, signal, onPartial) {
          return uploadBlob({ blob: blob, contentType: "audio/wav", filename: "recording.wav", model: model, language: language }, 0, { signal: signal, onPartial: onPartial });
        },
        onPreview: function (text) { if (live() && partialCb) partialCb(text); },
        onSaturated: function (drain) { if (live() && saturatedCb) saturatedCb(drain); else drain.catch(noop); }
      }, deps.chunkTuning));
      activeSession = lastSession = session;
      return session.ready;
    }
    return {
      id: descriptor.id,
      label: descriptor.label || descriptor.id,
      kind: "external",
      models: descriptor.models || [],
      available: function () { return !!descriptor.available; },
      onPartial: function (cb) { partialCb = cb; },
      onSaturated: function (cb) { saturatedCb = cb; },
      hasLastAudio: function (o) { return ownedBy(o) && !!(lastAudio || (lastSession && lastSession.hasPending())); },
      hasSettledText: function (o) { return ownedBy(o) && !!(lastSession && lastSession.hasSettled()); },
      getSettledText: function (o) { return (ownedBy(o) && lastSession && lastSession.getSettledText()) || ""; },
      keepSettled: function (o) {
        if (!ownedBy(o)) return { text: "" };
        var s = lastSession; lastSession = activeSession = lastOwner = null;
        return s ? s.keepSettled() : { text: "" };
      },
      discardLast: function (o) { if (ownedBy(o)) { lastAudio = lastOwner = null; dropSession(); } },
      start: function (ctx) {
        var gen = ++captureGeneration; lastAudio = null; cancelled = false; recordedChunks = []; dropSession();
        lastOwner = (ctx && ctx.owner) || null; activeCtx = ctx || {};
        var chunker = deps.voiceChunker !== undefined ? deps.voiceChunker : chunkerApi();
        var chunked = activeCtx.silenceChunking !== false && !!chunker && isFn(chunker.createChunkedExternalSession) && !!getAudioContext();
        var md = getMediaDevices();
        if (!md || !isFn(md.getUserMedia)) return rejectErr("mic_unavailable");
        // Preserve synchronous WebView2/WKWebView user-gesture invocation.
        var gumPromise;
        try { gumPromise = md.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true } }); }
        catch (err) { return rejectErr("mic_denied", err && err.message); }
        startPromise = Promise.resolve(gumPromise).catch(function (err) {
          if (!stale(gen) && err && /^(OverconstrainedError|NotFoundError)$/.test(err.name)) return md.getUserMedia({ audio: true });
          throw err;
        }).then(function (stream) {
          if (stale(gen)) { stopStreamTracks(stream); throw voiceError("cancelled"); }
          if (chunked) return startChunked(chunker, stream);
          activeStream = stream;
          var MRCtor = getMediaRecorder(); chosenCodec = selectRecorderCodec(MRCtor);
          if (chosenCodec.mode === "recorder") {
            var rec = chosenCodec.mime ? new MRCtor(stream, { mimeType: chosenCodec.mime }) : new MRCtor(stream);
            rec.ondataavailable = function (ev) { if (gen === captureGeneration && ev && ev.data && ev.data.size > 0) recordedChunks.push(ev.data); };
            activeRecorder = rec; rec.start();
            return;
          }
          var AudioCtx = getAudioContext();
          if (!AudioCtx) { cleanupCapture(); throw voiceError("recorder_unsupported"); }
          var ac = new AudioCtx(), source = ac.createMediaStreamSource(stream), processor = ac.createScriptProcessor(4096, 1, 1), pcm = [];
          processor.onaudioprocess = function (ev) { if (ev && ev.inputBuffer) pcm.push(new Float32Array(ev.inputBuffer.getChannelData(0))); };
          source.connect(processor); processor.connect(ac.destination);
          activePCM = { ctx: ac, source: source, processor: processor, chunks: pcm, sampleRate: ac.sampleRate || 16000 };
        }, function (err) { if (gen === captureGeneration) cleanupCapture(); throw voiceError("mic_denied", err && err.message); });
        return startPromise;
      },
      stop: function () {
        var gen = captureGeneration;
        var ready = startPromise || Promise.resolve();
        startPromise = null;
        return ready.then(function () {
          if (stale(gen)) throw voiceError("cancelled");
          // Flushes the speech tail and resolves once every queued chunk settled.
          if (activeSession) return activeSession.stop();
          return new Promise(function (resolve, reject) {
            var rec = activeRecorder, pcm = activePCM;
            if (rec) {
              var mime = rec.mimeType || (chosenCodec && chosenCodec.mime) || "audio/webm";
              var done = function () {
                if (gen !== captureGeneration) return reject(voiceError("cancelled"));
                var blob = new Blob(recordedChunks, { type: mime });
                cleanupCapture();
                resolve({ blob: blob, contentType: mime, ext: extensionForMime(mime) });
              };
              rec.onstop = done;
              rec.onerror = function (ev) {
                if (gen === captureGeneration) cleanupCapture();
                reject(voiceError("recorder_error", ev && ev.error && ev.error.message));
              };
              if (rec.state === "inactive") return done();
              try { rec.stop(); } catch (e) { cleanupCapture(); reject(voiceError("recorder_error", e.message)); }
              return;
            }
            cleanupCapture();
            if (pcm) resolve({ blob: encodeWavPCM16(pcm.chunks, pcm.sampleRate), contentType: "audio/wav", ext: "wav" });
            else reject(voiceError("not_recording"));
          }).then(function (captured) {
            if (stale(gen)) throw voiceError("cancelled");
            var entry = { blob: captured.blob, contentType: captured.contentType, filename: "recording." + captured.ext,
              model: pickModel(activeCtx), language: (activeCtx && activeCtx.language) || "" };
            lastAudio = entry;
            return uploadBlob(entry, gen);
          });
        });
      },
      retry: function (o) {
        if (!ownedBy(o)) return rejectErr("no_recording");
        cancelled = false;
        if (lastSession && lastSession.hasPending()) return (activeSession = lastSession).retry();
        return lastAudio ? uploadBlob(lastAudio, ++captureGeneration) : rejectErr("no_recording");
      },
      cancel: function () {
        captureGeneration++; cancelled = true; startPromise = null;
        try { if (activeAbort) activeAbort.abort(); } catch (e) {}
        activeAbort = null;
        if (activeRecorder && activeRecorder.state !== "inactive") {
          activeRecorder.onstop = activeRecorder.onerror = null;
          try { activeRecorder.stop(); } catch (e) {}
        }
        cleanupCapture();
        if (activeSession) { activeSession.cancel(); activeSession = null; }
      }
    };
  }
  var registry = Object.create(null), globalPostProcess = null;
  function registerBackend(backend) {
    if (!backend || !isStr(backend.id) || !backend.id) throw new Error("Voice backend must have a non-empty id");
    return (registry[backend.id] = backend);
  }
  function unregisterBackend(id) { delete registry[id]; }
  function getBackend(id) { return id && registry[id] ? registry[id] : null; }
  function listBackends() { return Object.keys(registry).map(function (k) { return registry[k]; }); }
  function setPostProcess(fn) { globalPostProcess = isFn(fn) ? fn : null; }
  function getPostProcess() { return globalPostProcess; }
  function isAvailable(b) { return !!(b && isFn(b.available) && b.available()); }
  function resolveOrder(order, fallbackId) {
    if (Array.isArray(order) && order.length) {
      for (var i = 0; i < order.length; i++) if (isAvailable(getBackend(order[i]))) return getBackend(order[i]);
      return null;
    }
    return fallbackId && isAvailable(getBackend(fallbackId)) ? getBackend(fallbackId) : null;
  }
  function str(v) { return isStr(v) ? v : ""; }
  function parseSelection(sel) {
    var obj = sel && typeof sel === "object";
    return { id: obj ? str(sel.backend) : str(sel), model: obj ? str(sel.model) : "", language: obj ? str(sel.language) : "" };
  }
  function cleanOrder(order, selId) {
    return Array.isArray(order) ? order.filter(function (id) { return isStr(id) && id.length > 0; }) : (selId ? [selId] : []);
  }
  function normalizeCapabilities(data, eligible) {
    data = data || {};
    var rawSelected = data.selected || null, sel = parseSelection(rawSelected);
    var model = sel.model || (isStr(rawSelected) ? str(data.model) : ""), language = str(data.language) || sel.language;
    var order = cleanOrder(data.order, sel.id), resolved = resolveOrder(order, sel.id);
    return {
      eligible: !!eligible, backends: Array.isArray(data.backends) ? data.backends : [], order: order,
      selected: resolved ? resolved.id : null, rawSelected: rawSelected,
      legacyBackend: str(data.legacy_backend) || sel.id, legacyModel: str(data.legacy_model) || model,
      model: model, language: language, openrouterSharedKey: !!data.openrouter_shared_key,
      pttDuckVolumePercent: duckPercent(data.ptt_duck_volume_percent),
      silenceChunking: isBool(data.silence_chunking) ? data.silence_chunking : true,
      silenceThresholdMs: clampSilenceThresholdMs(data.silence_threshold_ms)
    };
  }
  function duckPercent(v) { return typeof v === "number" && isFinite(v) ? Math.max(0, Math.min(100, Math.round(v))) : 15; }
  function discoverCapabilities(opts) {
    opts = opts || {};
    var fetchFn = opts.fetch || window.fetch;
    if (!isFn(fetchFn)) return Promise.resolve(normalizeCapabilities(null, false));
    return fetchFn("/api/voice/capabilities", { method: "GET", credentials: "same-origin", cache: "no-store" }).then(function (res) {
      if (!res || !res.ok) return { ok: false, data: null };
      return res.json().then(function (data) { return { ok: true, data: data }; }, function () { return { ok: true, data: {} }; });
    }, function () { return { ok: false, data: null }; }).then(function (res) {
      if (!res.ok) return normalizeCapabilities(null, false);
      var data = res.data || {}, ext = Object.create(null);
      (Array.isArray(data.backends) ? data.backends : []).forEach(function (b) {
        if (b && b.id && b.kind === "external") registerBackend(createExternalBackend(b, opts)), ext[b.id] = true;
      });
      listBackends().forEach(function (b) { if (b.kind === "external" && !ext[b.id]) unregisterBackend(b.id); });
      return normalizeCapabilities(data, true);
    });
  }
