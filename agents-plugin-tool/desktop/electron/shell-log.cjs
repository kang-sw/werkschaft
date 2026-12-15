'use strict';
// Port of desktop/src/shell_log.rs: the persistent shell log,
// `<paths.logs>/shell.log`. Storage type 1 (append-only log): one file handle
// is opened at startup and held; each line is one append; at 256 KiB the file
// becomes `shell.log.1` (replacing the previous one) and a new file starts,
// so at most two segments exist.
const nodeFs = require('node:fs');
const nodePath = require('node:path');

const { scrubText } = require('./crash-diagnostics.cjs');

const FILE = 'shell.log';
const ROTATED = 'shell.log.1';
const SEGMENT = 256 * 1024;

// RFC 3339 UTC to the second.
function timestamp(ms) {
  return new Date(Math.floor(ms / 1000) * 1000).toISOString().replace(/\.\d{3}Z$/, 'Z');
}

class Log {
  constructor(directory, fs = nodeFs) {
    this.fs = fs;
    this.directory = directory;
    fs.mkdirSync(directory, { recursive: true });
    this.fd = fs.openSync(nodePath.join(directory, FILE), 'a');
    this.size = fs.fstatSync(this.fd).size;
  }

  append(line) {
    const record = `${line}\n`;
    const bytes = Buffer.byteLength(record);
    if (this.size > 0 && this.size + bytes > SEGMENT) this.rotate();
    if (this.fd == null) return;
    try {
      this.fs.writeSync(this.fd, record);
      this.size += bytes;
    } catch {}
  }

  // Best effort: a failed rotation keeps appending to the current file rather
  // than losing the line.
  rotate() {
    const { fs } = this;
    // Windows cannot rename a file this process holds open.
    this.closeHandle();
    const current = nodePath.join(this.directory, FILE);
    const rotated = nodePath.join(this.directory, ROTATED);
    try { fs.rmSync(rotated, { force: true }); } catch {}
    let renamed = false;
    try {
      fs.renameSync(current, rotated);
      renamed = true;
    } catch {}
    const open = (flags) => {
      try { return fs.openSync(current, flags); } catch { return null; }
    };
    this.fd = renamed ? (open('w') ?? open('a')) : open('a');
    // A failed rename (a scanner holding the old segment) is retried only
    // after another segment's worth of lines, never on every line.
    if (renamed && this.fd != null) {
      try { this.size = fs.fstatSync(this.fd).size; } catch { this.size = 0; }
    } else {
      this.size = 0;
    }
  }

  closeHandle() {
    if (this.fd == null) return;
    try { this.fs.closeSync(this.fd); } catch {}
    this.fd = null;
  }
}

/**
 * createShellLog({ directory, fs, now, stderr }) -> log(...parts)
 * The returned function writes one line to stderr and, when the file opened,
 * to shell.log; it also carries `.path`, `.directory` and `.close()`.
 */
function createShellLog({ directory, fs = nodeFs, now = Date.now, stderr = process.stderr } = {}) {
  let file = null;
  if (directory) {
    try {
      file = new Log(directory, fs);
    } catch (error) {
      try { stderr.write(`Werkschaft: Could not open the shell log: ${scrubText(error.message || error)}\n`); } catch {}
    }
  }
  const log = (...parts) => {
    let message;
    try {
      // Scrub after joining too, since a header and its value may be separate arguments.
      message = scrubText(parts.map((part) =>
        part instanceof Error ? part.message : typeof part === 'string' ? part : safeJson(part)).join(' '));
    } catch { message = '[unprintable]'; }
    try { stderr.write(`Werkschaft: ${message}\n`); } catch {}
    if (file) file.append(`[${timestamp(now())}] ${message}`);
  };
  log.directory = file ? directory : null;
  log.path = file ? nodePath.join(directory, FILE) : null;
  log.close = () => {
    if (file) file.closeHandle();
    file = null;
  };
  return log;
}

function safeJson(value) {
  try { return JSON.stringify(value); } catch { return String(value); }
}

module.exports = { FILE, ROTATED, SEGMENT, Log, timestamp, createShellLog };
