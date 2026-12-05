// Voice input/controller (PTT in dashboard-voice-ptt.js; native/duck relay in dashboard-voice-native.js).
(function () {
  "use strict";
  var MIME_PREFERENCES = ["audio/webm;codecs=opus", "audio/webm", "audio/mp4", "audio/ogg;codecs=opus"];
  var MIME_EXT = { "audio/webm": "webm", "audio/mp4": "m4a", "audio/m4a": "m4a", "audio/x-m4a": "m4a", "audio/ogg": "ogg",
    "audio/mpeg": "mp3", "audio/mp3": "mp3", "audio/wav": "wav", "audio/x-wav": "wav", "audio/wave": "wav" };
  function noop() {}
  function isFn(v) { return typeof v === "function"; }
  function isStr(v) { return typeof v === "string"; }
  function isBool(v) { return typeof v === "boolean"; }
  function isActiveState(s) { return s === "recording" || s === "transcribing" || s === "refining"; }
  function extensionForMime(mime) {
    var base = String(mime || "").split(";")[0].trim().toLowerCase();
    return Object.prototype.hasOwnProperty.call(MIME_EXT, base) ? MIME_EXT[base] : "webm";
  }
  // window.WsVoiceChunker (voice-chunker-classic.mjs) is looked up per call, so
  // load order does not matter and a page without it keeps single-shot upload.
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
      var m = MIME_PREFERENCES[i];
      try { if (MR.isTypeSupported(m)) return { mode: "recorder", mime: m, ext: extensionForMime(m) }; } catch (e) {}
    }
    return { mode: "pcm", mime: "audio/wav", ext: "wav" };
  }
  // Mono PCM16 WAV; the chunker's encoder shares this exact header layout.
  function encodeWavPCM16(chunks, sampleRate) {
    var c = chunkerApi();
    if (c && isFn(c.encodeWavPCM16)) return c.encodeWavPCM16(chunks, sampleRate);
    var total = 0, rate = sampleRate || 16000, i, j;
    for (i = 0; i < chunks.length; i++) total += chunks[i].length;
    var view = new DataView(new ArrayBuffer(44 + total * 2)), off = 44;
    [[0, "RIFF"], [8, "WAVE"], [12, "fmt "], [36, "data"]].forEach(function (t) {
      for (var k = 0; k < 4; k++) view.setUint8(t[0] + k, t[1].charCodeAt(k));
    });
    // Little-endian [offset, value, 32-bit?] header fields.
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
    if (!stream || !isFn(stream.getTracks)) return;
    try { stream.getTracks().forEach(function (t) { try { t.stop(); } catch (e) {} }); } catch (e) {}
  }
  // Single active recorder lock across top-level and same-origin ?frame=1 composers.
  function lockHost() {
    try { if (window.top && window.top.document) return window.top; } catch (e) {}
    return window;
  }
  function acquireRecorderLock(owner) {
    var host = lockHost(), cur = host.__wsVoiceActiveOwner;
    return (!cur || cur === owner) && !!(host.__wsVoiceActiveOwner = owner);
  }
  function releaseRecorderLock(owner) {
    var host = lockHost();
    if (host.__wsVoiceActiveOwner === owner) host.__wsVoiceActiveOwner = null;
  }
  function hasActiveRecorderLock() { return !!lockHost().__wsVoiceActiveOwner; }
  function voiceError(code, message) {
    var err = new Error(message || code || "upstream_error");
    err.code = code || "upstream_error";
    return err;
  }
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
    var reader = response.body.getReader(), pending = "";
    var decoder = typeof TextDecoder === "function" ? new TextDecoder("utf-8") : null;
    function pump() {
      return reader.read().then(function (chunk) {
        if (chunk.done) return settle(decoder ? pending + decoder.decode() : pending);
        var v = chunk.value;
        pending = parseSSEFrames(pending + (isStr(v) ? v : decoder ? decoder.decode(v, { stream: true }) : String(v || "")), handleEvent);
        if (streamErr) {
          try { reader.cancel(); } catch (e) {}
          throw streamErr;
        }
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
    var lastAudio = null; // Memory-only; never written to storage or disk.
    // Silence-chunked utterance: activeSession while capturing or uploading;
    // lastSession survives a failure so retry/keepSettled can reach it.
    var activeSession = null, lastSession = null, lastOwner = null;
    function ownedBy(o) { return !o || o === lastOwner; }
    function stale(gen) { return cancelled || gen !== captureGeneration; }
    function rejectErr(code, msg) { return Promise.reject(voiceError(code, msg)); }
    function pickModel(ctx) {
      return (ctx && ctx.model) || (descriptor.models && descriptor.models.length ? descriptor.models[0].id : "");
    }
    function cleanupCapture() {
      if (activePCM) {
        [activePCM.processor, activePCM.source].forEach(function (n) { try { n.disconnect(); } catch (e) {} });
        try { activePCM.ctx.close(); } catch (e) {}
      }
      stopStreamTracks(activeStream);
      activePCM = activeRecorder = activeStream = null;
    }
    // reqOpts carries a chunk's own abort signal and partial sink (the queue
    // composes its SSE delta onto the settled prefix).
    function uploadBlob(entry, gen, reqOpts) {
      var fetchFn = getFetch();
      if (!isFn(fetchFn)) return rejectErr("no_fetch");
      var form = new FormData(), file = entry.blob;
      if (typeof File === "function" && !(file instanceof File)) {
        try { file = new File([entry.blob], entry.filename, { type: entry.contentType }); } catch (e) {}
      }
      form.append("audio", file, entry.filename);
      form.append("backend", descriptor.id);
      if (entry.model) form.append("model", entry.model);
      if (entry.language) form.append("language", entry.language);
      var sink = reqOpts && reqOpts.onPartial, controller = null, signal = reqOpts && reqOpts.signal;
      if (!signal) {
        controller = activeAbort = typeof AbortController === "function" ? new AbortController() : null;
        signal = controller && controller.signal;
      }
      var init = { method: "POST", credentials: "same-origin", cache: "no-store", body: form };
      if (signal) init.signal = signal;
      return fetchFn("/api/voice/transcribe", init).then(function (res) {
        return readTranscribeResponse(res, function (partial) {
          if (sink) sink(partial);
          else if (gen === captureGeneration && partialCb) partialCb(partial);
        });
      }).finally(function () {
        if (controller && activeAbort === controller) activeAbort = null;
      });
    }
    function dropSession() {
      var s = lastSession || activeSession;
      lastSession = activeSession = null;
      if (s) s.cancel();
    }
    // Callbacks check session identity, not captureGeneration: retry() resumes
    // the same session, so its previews must still reach partialCb.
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
        var gen = ++captureGeneration;
        lastAudio = null; cancelled = false; recordedChunks = []; dropSession();
        lastOwner = (ctx && ctx.owner) || null; activeCtx = ctx || {};
        var chunker = deps.voiceChunker !== undefined ? deps.voiceChunker : chunkerApi();
        var chunked = activeCtx.silenceChunking !== false && !!chunker &&
          isFn(chunker.createChunkedExternalSession) && !!getAudioContext();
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
          if (stale(gen)) {
            stopStreamTracks(stream);
            throw voiceError("cancelled");
          }
          // The session owns the stream and stops its tracks on stop/cancel.
          if (chunked) return startChunked(chunker, stream);
          activeStream = stream;
          var MRCtor = getMediaRecorder();
          chosenCodec = selectRecorderCodec(MRCtor);
          if (chosenCodec.mode === "recorder") {
            var rec = chosenCodec.mime ? new MRCtor(stream, { mimeType: chosenCodec.mime }) : new MRCtor(stream);
            rec.ondataavailable = function (ev) {
              if (gen === captureGeneration && ev && ev.data && ev.data.size > 0) recordedChunks.push(ev.data);
            };
            activeRecorder = rec;
            rec.start();
            return;
          }
          var AudioCtx = getAudioContext();
          if (!AudioCtx) {
            cleanupCapture();
            throw voiceError("recorder_unsupported");
          }
          var ac = new AudioCtx(), source = ac.createMediaStreamSource(stream), processor = ac.createScriptProcessor(4096, 1, 1), pcm = [];
          processor.onaudioprocess = function (ev) { if (ev && ev.inputBuffer) pcm.push(new Float32Array(ev.inputBuffer.getChannelData(0))); };
          source.connect(processor);
          processor.connect(ac.destination);
          activePCM = { ctx: ac, source: source, processor: processor, chunks: pcm, sampleRate: ac.sampleRate || 16000 };
        }, function (err) {
          if (gen === captureGeneration) cleanupCapture();
          throw voiceError("mic_denied", err && err.message);
        });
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
      // A failed chunked utterance resumes from its earliest failed chunk;
      // settled chunks are never uploaded again.
      retry: function (o) {
        if (!ownedBy(o)) return rejectErr("no_recording");
        cancelled = false;
        if (lastSession && lastSession.hasPending()) return (activeSession = lastSession).retry();
        return lastAudio ? uploadBlob(lastAudio, ++captureGeneration) : rejectErr("no_recording");
      },
      cancel: function () {
        captureGeneration++;
        cancelled = true;
        startPromise = null;
        try { if (activeAbort) activeAbort.abort(); } catch (e) {}
        activeAbort = null;
        if (activeRecorder && activeRecorder.state !== "inactive") {
          activeRecorder.onstop = activeRecorder.onerror = null;
          try { activeRecorder.stop(); } catch (e) {}
        }
        cleanupCapture();
        // Aborts the in-flight chunk, drops queued audio and stops the mic.
        if (activeSession) { activeSession.cancel(); activeSession = null; }
      }
    };
  }
  // Provider-agnostic registry & optional post-processing hook.
  var registry = Object.create(null);
  var globalPostProcess = null;
  function registerBackend(backend) {
    if (!backend || !isStr(backend.id) || !backend.id) throw new Error("Voice backend must have a non-empty id");
    registry[backend.id] = backend;
    return backend;
  }
  function unregisterBackend(id) { delete registry[id]; }
  function getBackend(id) { return id && registry[id] ? registry[id] : null; }
  function listBackends() { return Object.keys(registry).map(function (k) { return registry[k]; }); }
  function setPostProcess(fn) { globalPostProcess = isFn(fn) ? fn : null; }
  function getPostProcess() { return globalPostProcess; }
  // First available backend in order; the legacy selected id when order is empty.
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
      // Silence chunking defaults on; duck volume defaults to 15% when omitted.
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
    }, function () {
      return { ok: false, data: null };
    }).then(function (res) {
      if (!res.ok) return normalizeCapabilities(null, false);
      var data = res.data || {}, ext = Object.create(null);
      (Array.isArray(data.backends) ? data.backends : []).forEach(function (b) {
        if (b && b.id && b.kind === "external") registerBackend(createExternalBackend(b, opts)), ext[b.id] = true;
      });
      listBackends().forEach(function (b) { if (b.kind === "external" && !ext[b.id]) unregisterBackend(b.id); });
      return normalizeCapabilities(data, true);
    });
  }
  function createController(opts) {
    opts = opts || {};
    var owner = {}, state = "idle", eligible = false, order = [], fallbackSelectedId = null;
    var legacyBackend = "", legacyModel = "", configuredLanguage = "", lastCaps = null;
    var silenceChunking = true, silenceThresholdMs = 500;
    var activeBackend = null, lastBackend = null, generation = 0, duckPct = 15, duckGuard;
    function duck() {
      var api = (opts.window || window).WsVoiceAudioDuck;
      if (!duckGuard && api) duckGuard = api.createGuard(opts, function () { return duckPct; }, function () { return state === "recording"; });
      if (duckGuard) duckGuard.engage();
    }
    function setState(next, detail) {
      if (state === "recording" && next !== state && duckGuard) duckGuard.release();
      state = next;
      if (isFn(opts.onStateChange)) opts.onStateChange(state, detail || {});
    }
    function resolvedBackend() { return resolveOrder(order, fallbackSelectedId); }
    function modelForBackend(backend) {
      return backend && legacyBackend && backend.id === legacyBackend ? legacyModel || "" : "";
    }
    function setCapabilities(caps) {
      var c = caps || {}, sel = parseSelection(c.selected);
      var chunking = isBool(c.silenceChunking) ? c.silenceChunking : c.silence_chunking;
      silenceChunking = isBool(chunking) ? chunking : true;
      silenceThresholdMs = clampSilenceThresholdMs(c.silenceThresholdMs !== undefined ? c.silenceThresholdMs : c.silence_threshold_ms);
      duckPct = duckPercent(c.pttDuckVolumePercent !== undefined ? c.pttDuckVolumePercent : c.ptt_duck_volume_percent);
      order = cleanOrder(c.order, sel.id);
      fallbackSelectedId = sel.id || null;
      legacyBackend = str(c.legacyBackend) || str(c.legacy_backend) || sel.id;
      legacyModel = str(c.legacyModel) || str(c.legacy_model) || sel.model || c.model || "";
      configuredLanguage = sel.language || c.language || "";
      eligible = isBool(c.eligible) ? c.eligible : !!(sel.id || order.length);
      lastCaps = caps || null;
      if (isFn(opts.onCapabilities)) opts.onCapabilities(caps, resolvedBackend(), eligible);
    }
    function refreshCapabilities() {
      return discoverCapabilities(opts).then(function (caps) { setCapabilities(caps); return caps; });
    }
    function discardLast() { if (lastBackend && lastBackend.discardLast) lastBackend.discardLast(owner); lastBackend = null; }
    function release() { releaseRecorderLock(owner); activeBackend = null; }
    function finishResult(gen, backend, result) {
      if (gen !== generation) return null;
      var rawText = result && isStr(result.text) ? result.text : "";
      var pp = isFn(opts.postProcess) ? opts.postProcess : globalPostProcess;
      function commit(finalText) {
        if (gen !== generation) return null;
        release();
        discardLast();
        setState("idle");
        if (isFn(opts.onFinal)) opts.onFinal(finalText);
        return { text: finalText };
      }
      if (!pp || !rawText) return commit(rawText);
      setState("refining", { backend: backend.id });
      return Promise.resolve().then(function () {
        if (gen === generation) return pp(rawText, { backend: backend.id });
      }).then(function (refined) { return commit(isStr(refined) ? refined : rawText); }, function () { return commit(rawText); });
    }
    function showFailure(err) {
      setState("error", { error: err });
      if (isFn(opts.onError)) opts.onError(err);
    }
    // fail ends the attempt in error (or idle for a user cancel); null for chaining.
    function fail(gen, err) {
      if (gen !== generation) return null;
      release();
      var c = chunkerApi();
      if ((err && err.code === "cancelled") || (c && c.isQueueCancelledError && c.isQueueCancelledError(err))) setState("idle");
      else showFailure(err);
      return null;
    }
    // Only an unavailable OS Native (not mic-denied) falls back, while the gesture
    // is held and nothing was transcribed; the next available backend takes over once.
    var partialSeen = false, startCtx;
    var UNAVAILABLE = /^(recognizer_unavailable|unavailable|privacy_disabled|language_unavailable|bridge_error)$/;
    function fallback(backend, gen, err) {
      if (gen !== generation || backend.id !== "native" || state !== "recording" || partialSeen || !err || !UNAVAILABLE.test(err.code)) return null;
      for (var i = order.indexOf("native") + 1; i > 0 && i < order.length; i++) {
        var next = getBackend(order[i]);
        if (!isAvailable(next)) continue;
        generation++;
        try { if (backend.cancel) backend.cancel(); } catch (e) {}
        return begin(next, startCtx, false);
      }
      return null;
    }
    function wireBackendCallbacks(backend, gen) {
      if (isFn(backend.onPartial)) backend.onPartial(function (text) {
        if (gen !== generation) return;
        partialSeen = true;
        if ((state === "recording" || state === "transcribing") && isFn(opts.onPartial)) opts.onPartial(text);
      });
      if (isFn(backend.onError)) backend.onError(function (err) {
        if (gen !== generation || fallback(backend, gen, err)) return;
        release();
        showFailure(err);
      });
      if (isFn(backend.onAutoFinal)) backend.onAutoFinal(function (text) {
        if (gen === generation && state === "recording") finishResult(gen, backend, { text: text });
      });
      // The chunk queue filled while the mic was live: capture already stopped,
      // so commit once the queued uploads drain (or fail into the error banner).
      if (isFn(backend.onSaturated)) backend.onSaturated(function (drain) {
        if (gen !== generation || state !== "recording") return;
        setState("transcribing", { backend: backend.id, saturated: true });
        settle(gen, backend, function () { return drain; });
      });
      if (isFn(backend.onHidden)) backend.onHidden(function () {
        if (gen !== generation) return;
        generation++;
        release();
        discardLast();
        if (state !== "idle") setState("idle", { cancelled: true, hidden: true });
      });
    }
    function busy() { return isActiveState(state); }
    function lockBusy() {
      if (acquireRecorderLock(owner)) return null;
      var err = voiceError("recorder_busy");
      if (isFn(opts.onError)) opts.onError(err);
      return err;
    }
    function start(ctx) {
      if (busy()) return Promise.reject(voiceError("recorder_busy"));
      var backend = resolvedBackend();
      if (!backend) return Promise.reject(voiceError("backend_unavailable"));
      var err = lockBusy();
      if (err) return Promise.reject(err);
      discardLast();
      startCtx = ctx;
      return begin(backend, ctx, true);
    }
    function settle(gen, backend, call) {
      var p;
      try { p = Promise.resolve(call()); } catch (err) { p = Promise.reject(err); }
      return p.then(function (result) { return finishResult(gen, backend, result); }, function (err) { return fail(gen, err); });
    }
    // begin runs one attempt under a new generation; a fallback is already "recording".
    function begin(backend, ctx, fresh) {
      var gen = ++generation;
      partialSeen = false;
      activeBackend = lastBackend = backend;
      wireBackendCallbacks(backend, gen);
      var p;
      try {
        // In the try so a throwing onStateChange cannot leave the lock held in "recording".
        if (fresh) setState("recording", { backend: backend.id });
        p = Promise.resolve(backend.start(Object.assign({ model: modelForBackend(backend), language: configuredLanguage,
          silenceChunking: silenceChunking, silenceThresholdMs: silenceThresholdMs }, ctx || {}, { owner: owner })));
        if (fresh && state === "recording") duck();
      } catch (err) {
        var next = fallback(backend, gen, err);
        if (next) { if (fresh && state === "recording") duck(); return next; }
        release();
        try { showFailure(err); } catch (e) {}
        return Promise.reject(err);
      }
      return p.catch(function (err) { return fallback(backend, gen, err) || fail(gen, err); });
    }
    function stop() {
      if (state !== "recording" || !activeBackend) return Promise.resolve(null);
      var backend = activeBackend;
      setState("transcribing", { backend: backend.id });
      return settle(generation, backend, function () { return backend.stop(); });
    }
    function canRetry() { return !!(lastBackend && lastBackend.retry && (!lastBackend.hasLastAudio || lastBackend.hasLastAudio(owner))); }
    function retry() {
      if (busy() || !canRetry() || lockBusy()) return Promise.resolve(null);
      var backend = lastBackend, gen = ++generation;
      activeBackend = backend; wireBackendCallbacks(backend, gen);
      setState("transcribing", { backend: backend.id, retry: true });
      return settle(gen, backend, function () { return backend.retry(owner); });
    }
    function cancel(options) {
      generation++;
      var backend = activeBackend;
      release();
      try { if (backend && backend.cancel) backend.cancel(); } catch (e) {}
      if (options && options.discardLast) discardLast();
      if (state !== "idle") setState("idle", { cancelled: true });
    }
    function canKeepSettled() { return !!(lastBackend && lastBackend.hasSettledText && lastBackend.keepSettled && lastBackend.hasSettledText(owner)); }
    function getSettledText() { return (lastBackend && lastBackend.getSettledText && lastBackend.getSettledText(owner)) || ""; }
    function keepSettled() {
      if (busy() || !canKeepSettled() || lockBusy()) return Promise.resolve(null);
      var backend = lastBackend, gen = ++generation;
      try { return Promise.resolve(finishResult(gen, backend, backend.keepSettled(owner))); }
      catch (err) { return Promise.resolve(fail(gen, err)); }
    }
    return {
      getState: function () { return state; },
      isEligible: function () { return !!eligible; },
      getResolvedBackend: resolvedBackend, getSelectedBackend: resolvedBackend,
      getCapabilities: function () { return lastCaps; },
      getOrder: function () { return order.slice(); },
      setCapabilities: setCapabilities, refreshCapabilities: refreshCapabilities,
      start: start, stop: stop, retry: retry, cancel: cancel, discardLast: discardLast,
      canRetry: canRetry, canKeepSettled: canKeepSettled, getSettledText: getSettledText, keepSettled: keepSettled,
      destroy: function () { cancel({ discardLast: true }); if (duckGuard) duckGuard.destroy(); }
    };
  }
  function attachComposer(opts) {
    opts = opts || {};
    var doc = opts.document || document, win = opts.window || window, root = doc.documentElement;
    var byId = function (id) { return doc.getElementById(id); };
    var composer = opts.composer || byId("composer"), ctext = opts.ctext || byId("ctext"), csend = opts.csend || byId("csend");
    var btn = opts.button || byId("cvox"), cap = opts.capsule || byId("cvox-cap");
    if (!composer || !ctext || !btn || !cap) return null;
    var pttMod = win.WsVoicePTT || null, pttHandle = null, showWhenEligible = opts.showWhenEligible !== false;
    var has = function (name) { return !!(pttMod && isFn(pttMod[name])); };
    var setComposerLock = has("createComposerLock") ? pttMod.createComposerLock(composer, ctext, csend, function () { return pttHandle; }) : noop;
    var syncButton = function (state, backend, isEligible) {
      if (has("syncMicButton")) pttMod.syncMicButton(btn, state, backend, isEligible, showWhenEligible);
      else btn.hidden = !(showWhenEligible ? !!isEligible : !!backend);
    };
    var dismiss = function () { controller.cancel({ discardLast: true }); };
    var spanCtrl = has("createSpanController") ? pttMod.createSpanController({
      document: doc, ctext: ctext, capsule: cap, errorLabel: pttMod.errorLabel, onCancel: dismiss, onDismiss: dismiss,
      onRetry: function () { controller.retry(); }, onKeepSettled: function () { controller.keepSettled(); },
      canRetry: function () { return controller.canRetry(); }, canKeepSettled: function () { return controller.canKeepSettled(); },
      getSettledText: function () { return controller.getSettledText(); }
    }) : null;
    var controller = createController(Object.assign({}, opts, {
      onCapabilities: function (caps, backend, isEligible) { syncButton(controller.getState(), backend, isEligible); },
      onStateChange: function (next, detail) {
        setComposerLock(isActiveState(next));
        syncNow();
        if (!spanCtrl) return;
        if (next === "recording") spanCtrl.beginListening();
        else if (next === "transcribing" || next === "refining") spanCtrl.setRefining(detail);
        else if (next === "error") spanCtrl.showError(detail && detail.error);
        else spanCtrl.reset();
      },
      onPartial: function (partialText) { if (spanCtrl) spanCtrl.setPartial(partialText); },
      onFinal: function (finalText) {
        setComposerLock(false);
        if (spanCtrl) spanCtrl.commitFinal(finalText);
        if (!String(finalText || "").trim()) return;
        if (isFn(opts.onVoiceCommitted)) opts.onVoiceCommitted(finalText);
        else if (win.WsComposer && win.WsComposer.setVoiceInput) win.WsComposer.setVoiceInput(true);
      },
      onError: function (err) {
        setComposerLock(false);
        // A failed attempt already showed its error through onStateChange.
        if (spanCtrl && controller.getState() !== "error") spanCtrl.showError(err);
      }
    }));
    function startDictation() {
      if (spanCtrl) spanCtrl.captureCaret();
      controller.start().catch(noop);
    }
    var micPTT = null, staleMicClick = false;
    function onMicPointerDown() { staleMicClick = false; }
    function onMicClick(e) {
      if (staleMicClick && e && e.detail !== 0) { staleMicClick = false; return; }
      if (micPTT && micPTT.consumeClick(e)) return;
      var st = controller.getState();
      if (st === "recording") controller.stop();
      else if (st === "transcribing" || st === "refining") controller.cancel({ discardLast: false });
      else if (controller.getResolvedBackend()) startDictation();
      else if (isFn(opts.onUnconfiguredClick)) opts.onUnconfiguredClick();
      else if (has("openVoiceSettings")) pttMod.openVoiceSettings(win, btn);
    }
    function onKeyDown(e) {
      if (!e || e.key !== "Escape" || !isActiveState(controller.getState())) return;
      if (isFn(e.preventDefault)) e.preventDefault();
      if (pttHandle) pttHandle.disarm();
      dismiss();
    }
    function onPageVisibility() {
      if (doc.hidden || (root && isFn(root.hasAttribute) && root.hasAttribute("data-animation-paused"))) teardownActive();
    }
    function teardownActive() {
      if (pttHandle) pttHandle.disarm();
      controller.cancel({ discardLast: true });
      // Pointer PTT has no disarm API. Rewire only that gesture, after
      // cancellation so its release cannot start transcription.
      if (micPTT) {
        staleMicClick = staleMicClick || micPTT.isHeld();
        micPTT.destroy(); micPTT = null; bindMicPTT();
      }
      setComposerLock(false);
      if (spanCtrl) spanCtrl.reset();
    }
    function syncNow() { syncButton(controller.getState(), controller.getResolvedBackend(), controller.isEligible()); }
    function stopNow() { controller.stop(); }
    if (has("attachSpacebarPTT")) {
      pttHandle = pttMod.attachSpacebarPTT({
        document: doc, window: win, ctext: ctext, controller: controller, holdMs: opts.holdMs,
        setTimeout: opts.setTimeout, clearTimeout: opts.clearTimeout, onStartPTT: startDictation,
        onStopPTT: stopNow, onHoldingChange: opts.onHoldingChange
      });
    }
    // Pointer press-and-hold on the mic button; click stays for keyboard and the non-idle states.
    function bindMicPTT() {
      if (!has("attachMicPointerPTT") || !win.addEventListener) return;
      micPTT = pttMod.attachMicPointerPTT({
        button: btn, document: doc, window: win, setTimeout: opts.setTimeout, clearTimeout: opts.clearTimeout,
        canStart: function () { var st = controller.getState(); return (st === "idle" || st === "error") && !!controller.getResolvedBackend(); },
        onStart: startDictation, onStop: stopNow
      });
    }
    bindMicPTT();
    function onCapabilitiesRefresh() { controller.refreshCapabilities(); }
    var wired = [[btn, "click", onMicClick], [btn, "pointerdown", onMicPointerDown], [doc, "keydown", onKeyDown], [doc, "ws-page-visibility", onPageVisibility],
      [doc, "visibilitychange", onPageVisibility], [doc, "ws-native-speech-hidden", teardownActive], [doc, "ws-account-changed", onCapabilitiesRefresh]];
    if (win.addEventListener) wired.push([win, "ws-native-speech-status", syncNow], [win, "ws-voice-capabilities-refresh", onCapabilitiesRefresh],
      [win, "pagehide", teardownActive], [win, "beforeunload", teardownActive]);
    wired.forEach(function (w) { w[0].addEventListener(w[1], w[2]); });
    if (opts.autoDiscover !== false) controller.refreshCapabilities();
    return {
      controller: controller, span: spanCtrl, ptt: pttHandle,
      reset: teardownActive,
      destroy: function () {
        if (pttHandle) pttHandle.destroy();
        if (micPTT) micPTT.destroy();
        controller.destroy();
        wired.forEach(function (w) { w[0].removeEventListener(w[1], w[2]); });
      }
    };
  }
  window.WsVoiceInput = {
    registerBackend: registerBackend, unregisterBackend: unregisterBackend, getBackend: getBackend, listBackends: listBackends,
    discoverCapabilities: discoverCapabilities, resolveOrder: resolveOrder, createController: createController,
    createExternalBackend: createExternalBackend, attachComposer: attachComposer, selectRecorderCodec: selectRecorderCodec,
    extensionForMime: extensionForMime, encodeWavPCM16: encodeWavPCM16, hasActiveRecorderLock: hasActiveRecorderLock,
    setPostProcess: setPostProcess, getPostProcess: getPostProcess
  };
  var composerAttachment = null;
  window.WsVoiceInput.resetSession = function () {
    if (composerAttachment) composerAttachment.reset();
    var hub = typeof document !== "undefined" && document.__wsVoiceFieldHub;
    if (hub && hub.reset) hub.reset();
  };
  if (typeof onSessionReset === "function") onSessionReset(window.WsVoiceInput.resetSession);
  if (typeof document !== "undefined" && document.getElementById && document.getElementById("cvox")) {
    composerAttachment = attachComposer();
  }
})();
