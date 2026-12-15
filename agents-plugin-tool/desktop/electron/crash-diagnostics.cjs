'use strict';
const fs = require('node:fs');
const path = require('node:path');
const { redact } = require('./diagnostics.cjs');

// Ambiguous short names are credentials only in structured assignments or
// queries. Header lists and complex values still fail closed as a unit.
const sensitive = /ws_dashboard_(?:localhost|screenshot_render)|token|secret|passw|pwd|auth|cookie|bearer|credential|signature|ticket|session[-_. ]?(?:key|link)|(?:api|access|private)[-_. ]?key|code_challenge|(?:user|device)_?code|verifier/i;
const shortSensitive = /^(?:session|login|key|link|sig|code|state|otp|private)$/i;
function scrubText(value) {
  let text = String(value).slice(0, 16_384).replace(/[\x00-\x1f\x7f\u2028\u2029]/g, ' ')
    .replace(/(?:[a-z][a-z0-9+.-]{0,30}:)?\/\/[^\s"'<>]+|(?:data|blob):[^\s"'<>]+|[?#][^\s"'<>]+/gi,
      (part, index, input) => /^#\d+$/.test(part) && (index === 0 || /\s/.test(input[index - 1])) ? part : '[url]');
  if (/\bbearer\s+\S|\bbasic\s+\S+\s*$|\bdigest\s+\w+\s*=|(?:^|[\s"(/])[^\s:@/]+:[^\s@/]+@|<(?:input|script|style)\b/i.test(text)) return '[redacted]';
  for (const match of text.matchAll(/\b(basic|digest)\s+([a-z0-9+/=_-]+)/gi)) {
    const [, scheme, token] = match;
    if (/[A-Z0-9+/=]/.test(token) ||
        (/^basic$/i.test(scheme) && (/^[A-Z]/.test(scheme) || token.length >= 8 ||
          !/^\s+[a-z]/i.test(text.slice(match.index + match[0].length))))) {
      return '[redacted]';
    }
  }
  const parts = [];
  let cursor = 0;
  // Scan keys independently so an ordinary outer JSON field cannot hide a
  // nested credential. Each sensitive scalar is consumed at most once.
  for (const match of text.matchAll(/(?<![\w.-])([\w.-]+(?: (?:key|link))?)(\\*["']?\s*[:=]\s*)/gi)) {
    const [field, name, separator] = match;
    const offset = match.index;
    if (offset < cursor) continue;
    const structured = /["'=]/.test(separator) ||
      /[{,]\s*["']?$/.test(text.slice(Math.max(0, offset - 32), offset));
    if (!sensitive.test(name) && !(structured && (shortSensitive.test(name) ||
        /(?:^|[-_. ])(?:state|otp|private)(?:$|[-_. ])/i.test(name)))) continue;
    const start = offset + field.length;
    const raw = /^(?:"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^,;}\s]*)/.exec(text.slice(start))[0];
    if (/auth|cookie/i.test(name) || /\\/.test(separator + raw) ||
        !raw || /^[{[]/.test(raw) ||
        (/^["']/.test(raw) && raw.at(-1) !== raw[0]) ||
        (!/^["']/.test(raw) && /^\s+[^,;}\s]/.test(text.slice(start + raw.length)))) return '[redacted]';
    const quote = /^["']/.test(raw) ? raw[0] : '';
    parts.push(text.slice(cursor, start), quote + '[redacted]' + quote);
    cursor = start + raw.length;
  }
  text = parts.join('') + text.slice(cursor);
  return redact(text.replace(/\beyJ[\w-]+\.[\w-]+\.[\w-]*/g, '[jwt]')
    .replace(/\b(?:sk-[\w-]{16,}|ghp_\w{20,}|AIza[\w-]{20,})/g, '[redacted]')
    .replace(/[a-f0-9]{32,}/gi, '[hex]'));
}

// Crashpad uses different subdirectories across platforms. Look for type 5
// blobs only on an incident, never read a dump or follow subdirectory links.
async function latestDump(directory) {
  let latest = null;
  const dirs = [directory];
  for (const dir of dirs) {
    let entries;
    try { entries = await fs.promises.readdir(dir, { withFileTypes: true }); } catch { continue; }
    // Workers share one cursor so a large directory never queues a stat per file at once.
    const pending = entries.values();
    async function inspect() {
      for (const entry of pending) {
        if (dir === directory && entry.isDirectory() && /^(reports|pending|completed|new)$/.test(entry.name)) {
          dirs.push(path.join(dir, entry.name));
        }
        if (!entry.isFile() || !/\.dmp$/i.test(entry.name)) continue;
        try {
          const { mtimeMs } = await fs.promises.stat(path.join(dir, entry.name));
          if (!latest || mtimeMs > latest.mtimeMs) latest = { name: entry.name, mtimeMs };
        } catch {} // The report may have moved from pending to completed.
      }
    }
    await Promise.all(Array.from({ length: Math.min(4, entries.length) }, inspect));
  }
  return latest ? dumpName(latest.name) : null;
}

function dumpName(name) {
  return typeof name === 'string' && name ? scrubText(path.win32.basename(name)) : null;
}

function loss(details) {
  return {
    reason: scrubText(details?.reason || 'unknown').slice(0, 256),
    exitCode: Number.isInteger(details?.exitCode) ? details.exitCode : null,
  };
}

function crashPayload(details, directory, latestDump = null) {
  return {
    kind: 'renderer-crash-loop', ...loss(details),
    crashDumpsPath: scrubText(directory), latestDump: dumpName(latestDump),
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
