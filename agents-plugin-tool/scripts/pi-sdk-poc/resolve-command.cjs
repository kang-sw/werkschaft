"use strict";

// Windows-only replacement for cross-spawn's lookup, used for both the
// original command and the interpreter from its shebang.
const { statSync } = require("node:fs");
const { win32: path } = require("node:path");

function isFile(file) {
  try {
    return statSync(file, { throwIfNoEntry: false })?.isFile();
  } catch {
    return false; // An inaccessible PATH entry must not mask later ones.
  }
}

module.exports = function resolveCommand({ command, options }, exists = isFile) {
  const cwd = options.cwd ?? process.cwd();
  const env = options.env ?? process.env;
  const keys = Object.keys(env).reverse();
  const get = name => env[keys.find(key => key.toUpperCase() === name) ?? name] ?? process.env[name];
  const exts = (get("PATHEXT") || ".EXE;.CMD;.BAT;.COM").split(";");
  // A drive-relative path on another drive would otherwise consult the
  // host's per-drive working directory. Anchor it at that drive's root.
  function absolute(value) {
    if (/^[a-z]:(?![\\/])/i.test(value) && value.slice(0, 2).toLowerCase() !== cwd.slice(0, 2).toLowerCase()) {
      return path.resolve(value.slice(0, 2) + "\\", value.slice(2));
    }
    return path.resolve(cwd, value);
  }
  const dirs = new Set([cwd]);
  if (!/[\\/]/.test(command) && !/^[a-z]:/i.test(command)) {
    for (const part of (get("PATH") ?? "").split(";")) {
      dirs.add(absolute(part.replace(/^"(.*)"$/, "$1")));
    }
  } else {
    command = absolute(command);
  }

  // Match which + isexe. Try an explicit executable suffix first, then
  // PATHEXT in directory order. Bare scripts are a second pass, so a shim
  // without an extension cannot shadow a later executable.
  const exact = command.includes(".") && exts.some(ext => command.toLowerCase().endsWith(ext.toLowerCase()));
  for (const dir of dirs) {
    const base = path.resolve(dir, command);
    if (exact && exists(base)) return base;
    for (const ext of exts) {
      if ((ext || !exact) && exists(base + ext)) return base + ext;
    }
  }
  if (!exact && !exts.includes("")) {
    for (const dir of dirs) {
      const base = path.resolve(dir, command);
      if (exists(base)) return base;
    }
  }
};
