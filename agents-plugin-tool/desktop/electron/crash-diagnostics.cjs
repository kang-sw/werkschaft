'use strict';
const fs = require('node:fs');
const path = require('node:path');
const { redact } = require('./diagnostics.cjs');

// A log message can contain a whole header list, a quoted JSON object, or
// several cookie values. Drop ambiguous credential-bearing fields as a unit.
const sensitive = /ws_dashboard_localhost|token|secret|passw|pwd|auth|cookie|bearer|credential|signature|ticket|session[-_. ]?(?:key|link)|(?:api|access|private)[-_. ]?key|code_challenge|(?:user|device)_?code|verifier|^(?:session|login|key|sig|code|state|otp|private)$/i;
function scrubText(value) {
  const text = String(value).slice(0, 16_384).replace(/[\x00-\x1f\x7f\u2028\u2029]/g, ' ')
    .replace(/(?:[a-z][a-z0-9+.-]{0,30}:)?\/\/[^\s"'<>]+|(?:data|blob):[^\s"'<>]+|[?#][^\s"'<>]*/gi, '[url]');
  if (/\b(?:bearer|basic|digest)\s+\S|(?:^|[\s"(/])[^\s:@/]+:[^\s@/]+@/i.test(text)) return '[redacted]';
  for (const match of text.matchAll(/(?<![\w.-])[\w.-]+(?: (?:key|link))?\\*["']?\s*[:=]/gi)) {
    if (sensitive.test(match[0].replace(/[\\"'\s:=]+$/, ''))) return '[redacted]';
  }
  return redact(text.replace(/\beyJ[\w-]+\.[\w-]+\.[\w-]*/g, '[jwt]'));
}

// Crashpad uses different subdirectories across platforms. Look for type 5
// blobs only on an incident, never read a dump or follow subdirectory links.
function latestDump(directory) {
  let latest = null;
  const dirs = [directory];
  for (const dir of dirs) {
    let entries;
    try { entries = fs.readdirSync(dir, { withFileTypes: true }); } catch { continue; }
    for (const entry of entries) {
      if (dir === directory && entry.isDirectory() && /^(reports|pending|completed|new)$/.test(entry.name)) {
        dirs.push(path.join(dir, entry.name));
      }
      if (!entry.isFile() || !/\.dmp$/i.test(entry.name)) continue;
      try {
        const { mtimeMs } = fs.statSync(path.join(dir, entry.name));
        if (!latest || mtimeMs > latest.mtimeMs) latest = { name: entry.name, mtimeMs };
      } catch {} // The report may have moved from pending to completed.
    }
  }
  return latest ? scrubText(latest.name) : null;
}

function loss(details) {
  return {
    reason: scrubText(details?.reason || 'unknown').slice(0, 256),
    exitCode: Number.isInteger(details?.exitCode) ? details.exitCode : null,
  };
}

function crashPayload(details, directory) {
  return {
    kind: 'renderer-crash-loop', ...loss(details),
    crashDumpsPath: scrubText(directory), latestDump: latestDump(directory),
  };
}

function incident(log, event, fields) {
  log(JSON.stringify({ event, ...fields }));
}

function installDiagnostics({ app, crashReporter, process, paths, log, fatal }) {
  const report = (event, error) => {
    let message = 'unprintable error';
    try { message = scrubText(error?.stack || error?.message || error); } catch {}
    try { incident(log, event, { processType: 'main', message }); } catch {}
  };
  const uncaught = (error) => {
    // A handler suppresses the default exit. Never resume in an unknown state.
    report('uncaughtException', error);
    fatal();
  };
  const rejected = (error) => report('unhandledRejection', error);
  process.on('uncaughtException', uncaught);
  process.on('unhandledRejection', rejected);
  incident(log, 'starting', {
    version: app.getVersion(), electron: process.versions.electron, chromium: process.versions.chrome,
    userData: scrubText(paths.userData), logs: scrubText(paths.logs),
  });
  try {
    fs.mkdirSync(paths.crashDumps, { recursive: true });
    app.setPath('crashDumps', paths.crashDumps);
    if (app.getPath('crashDumps') !== paths.crashDumps) throw new Error('Unexpected crashDumps path');
    crashReporter.start({ uploadToServer: false, compress: false });
  } catch (error) {
    report('Crashpad initialization failed', error);
  }

  // App observations include non-dashboard renderers. Only the owning view
  // handles recovery and counts failures.
  const rendererGone = (_event, contents, details) => {
    incident(log, 'render-process-gone', { processType: 'renderer', id: contents.id, ...loss(details) });
  };
  const childGone = (_event, details) => {
    const type = scrubText(details.type || 'unknown');
    incident(log, 'child-process-gone', {
      processType: type, type, ...loss(details),
      serviceName: scrubText(details.serviceName || ''), name: scrubText(details.name || ''),
    });
  };
  app.on('render-process-gone', rendererGone);
  app.on('child-process-gone', childGone);
  return () => {
    app.removeListener('render-process-gone', rendererGone);
    app.removeListener('child-process-gone', childGone);
    process.removeListener('uncaughtException', uncaught);
    process.removeListener('unhandledRejection', rejected);
  };
}

module.exports = { scrubText, latestDump, loss, crashPayload, incident, installDiagnostics };
