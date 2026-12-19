// From agents-plugin-tool run node scripts/pi-sdk-poc/build.mjs, then verify.mjs.
// Rebuild with --refresh when reviewing a source or pin change. Commit the
// updated audit and all five archives together after verify.mjs succeeds.
// The audit manifest doubles as an npm v3 lock (all platforms, exact tarball SRIs).
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import { gzipSync } from "node:zlib";
import { createRequire, isBuiltin } from "node:module";
import { tmpdir } from "node:os";
import { basename, join, resolve } from "node:path";

const source = import.meta.dirname;
const dist = resolve(source, "../../dist/pi-sdk-poc");
const runtime = resolve(source, "../../internal/wspiruntime");
const embedded = join(runtime, "sdk");
const manifestPath = join(source, "manifest.json");
const manifest = JSON.parse(fs.readFileSync(manifestPath));
const { audit, ...lock } = structuredClone(manifest);
const refresh = process.argv.includes("--refresh");
const root = fs.mkdtempSync(join(tmpdir(), "pi-sdk-poc-"));
const modules = join(root, "node_modules");
const entry = "pi-mux-host.mjs";
const sdk = "@earendil-works/pi-coding-agent";
const sha256 = bytes => createHash("sha256").update(bytes).digest("hex");

// Adapt only the pinned build copy. Keep Pi's RPC command handlers, UI dialogs,
// event serialization and model selection, but leave process I/O, shutdown and
// signals to the shard. Fail closed when an SDK upgrade moves a splice.
function adapt(file, replacements) {
  adaptModule(join(sdk, "dist", file), replacements);
}

function adaptModule(file, replacements) {
  const path = join(modules, file);
  let code = fs.readFileSync(path, "utf8");
  for (const [before, after] of replacements) {
    assert.equal(code.split(before).length, 2, file + " needs re-audit: " + before);
    code = code.replace(before, () => after);
  }
  fs.writeFileSync(path, code);
}

// Check the exact upstream inputs before replacing whole blocks in the temporary install.
function patchPinned(file, expected, patch) {
  const path = join(modules, file);
  const code = fs.readFileSync(path, "utf8");
  assert.equal(sha256(code), expected, file + " needs re-audit");
  fs.writeFileSync(path, patch(code));
}

// Follow all callers through the CLI list command. The global lookup must
// stay lazy (only a missing user package), including pnpm list and Bun bin.
function adaptPackageProbes() {
  patchPinned(join(sdk, "dist/core/package-manager.js"),
    "4f80709eed43d5b0eaaa99ff690d3695445e506d76247444e61569fe7eb3cd4a",
    code => {
      // The digest pins every caller, including both sides of installMissing.
      for (const name of ["getPnpmGlobalPackagePath", "getGlobalNpmRoot", "getLegacyGlobalNpmInstallPath",
        "getNpmInstallPath", "getInstalledPath", "listConfiguredPackages"]) {
        code = code.replace("    " + name + "(", "    async " + name + "(")
          .replaceAll("this." + name + "(", "await this." + name + "(");
      }
      return code.replace(/    runCommandSync\(command, args\) \{[^]*?\n    \}/, "");
    });
  adapt("core/package-manager.js", [
    ['import { spawnProcess, spawnProcessSync } from "../utils/child-process.js";',
      `import { spawnProcess } from "../utils/child-process.js";
import { probePackageCommand, ProbeLimit } from "../../../../../package-probe.mjs";`],
    ["this.settingsManager = options.settingsManager;",
      "this.settingsManager = options.settingsManager; this.probeSignal = options.probeSignal;"],
    ["runNpmCommandSync(args) {", "probeNpmCommand(args) {"],
    ["return this.runCommandSync(npmCommand.command, [...npmCommand.args, ...args]);",
      "return probePackageCommand(npmCommand.command, [...npmCommand.args, ...args], this.cwd, getEnv(), this.probeSignal, NETWORK_TIMEOUT_MS);"],
    ...['["pm", "bin", "-g"]', '["root", "-g"]', '["list", "-g", "--depth", "0", "--json"]']
      .map(args => [`this.runNpmCommandSync(${args})`, `(await this.probeNpmCommand(${args}))`]),
    [`join(await this.getGlobalNpmRoot(), source.name);
        }
        catch {`,
      `join(await this.getGlobalNpmRoot(), source.name);
        }
        catch (error) {
            this.probeSignal?.throwIfAborted();
            if (error instanceof ProbeLimit) throw error;`],
  ]);
  adapt("package-manager-cli.js", [
    ["packageManager.listConfiguredPackages()", "await packageManager.listConfiguredPackages()"],
  ]);
  adapt("core/resource-loader.js", [
    ["new DefaultPackageManager({", "new DefaultPackageManager({ probeSignal: options.probeSignal,"],
  ]);
}

function adaptSubprocesses() {
  patchPinned("cross-spawn/lib/util/resolveCommand.js",
    "e525fe739aba01cf5eee6473df449cdda93df6266effa8eae0fcfb9a4e6c5de6",
    () => fs.readFileSync(join(source, "resolve-command.cjs")));
  // Pass the resolved path through cross-spawn's existing cmd/shim escaping.
  // Otherwise Windows performs a second lookup with different search rules.
  adaptModule("cross-spawn/lib/parse.js", [
    ["const commandFile = detectShebang(parsed);",
      "const commandFile = detectShebang(parsed); if (commandFile) parsed.command = commandFile;"],
  ]);
  // graceful-fs installs a pre-Node-12 process-wide cwd cache and invalidator.
  patchPinned("graceful-fs/polyfills.js",
    "66ea1687ed5edf39d67296d26edccc8da695d9a869303a78d0e580cd770aca27",
    code => code.replace(/var origCwd[^]*?var platform/, "var platform")
      .replace(/process\.cwd = function[^]*?module\.exports/, "module.exports"));

  // Keep the slot home and native login controls out of child environments.
  const scrub = `for (const key of Object.keys(env)) {
        if (/^(PI_CODING_AGENT_DIR$|WS_(PI_LOGIN_|MCP_|HOSTED_))/i.test(key)) delete env[key];
    }`;
  adaptModule("@earendil-works/pi-mcp/dist/transports/stdio.js", [
    ["const child = crossSpawn(", scrub + "\n        const child = crossSpawn("],
  ]);
  adaptPackageProbes();
  // Git uses explicit checkout directories. Other operations default to the
  // session. Only the interactive CLI can inherit our file descriptors.
  adapt("core/package-manager.js", [
    ["function getEnv() {", `function getEnv() {
    const env = { ...packageEnv() };
    ${scrub}
    return env;
}
function packageEnv() {`],
    ['cwd: options?.cwd,\n            stdio: isStdoutTakenOver() ? ["ignore", 2, 2] : "inherit",',
      'cwd: options?.cwd ?? this.cwd,\n            stdio: process.argv[2] === "--pty" && !isStdoutTakenOver() ? "inherit" : "ignore",'],
    ['cwd: options?.cwd,\n            stdio: ["ignore", "pipe", "pipe"],',
      'cwd: options?.cwd ?? this.cwd,\n            stdio: ["ignore", "pipe", "pipe"],'],
  ]);
}

function adaptSdk() {
  adaptSubprocesses();
  // Both lookups receive canonical URL hosts. NO_PROXY has no portable
  // notation for 127/8, and appending entries can invalidate a bare "*".
  // Keep the caller's exclusions intact, including for WebSocket providers.
  const loopback = /^(?:localhost\.?|127(?:\.\d+){3}|::1|::ffff:7f[0-9a-f]{2}:[0-9a-f]{1,4})$/i;
  adaptModule("undici/lib/dispatcher/env-http-proxy-agent.js", [
    ["#shouldProxy (hostname, port) {", `#shouldProxy (hostname, port) {
    if (${loopback}.test(hostname)) return false`],
  ]);
  adaptModule("@earendil-works/pi-ai/dist/utils/node-http-proxy.js", [
    ["function shouldProxyHostname(hostname, port, env) {", `function shouldProxyHostname(hostname, port, env) {
    if (${loopback}.test(stripBrackets(hostname))) return false;`],
  ]);
  adapt("main.js", [["function buildSessionOptions(", "export function buildSessionOptions("]]);
  // The Google adapters reduce a terminal HTTP failure to errorMessage and
  // never invoke onResponse, although simple-options propagates it. Observe
  // only the structured terminal status there; bodies stay in the adapter.
  // Conflicting structured status fields fail closed (no observation):
  // normalizeProviderError picks the first numeric hit, so a divergent
  // later field would otherwise mint an authoritative-looking stamp.
  for (const file of ["google-generative-ai.js", "google-vertex.js"]) {
    adaptModule("@earendil-works/pi-ai/dist/api/" + file, [[
      "output.errorMessage = formatProviderError(normalizeProviderError(error));",
      `{ const wsNorm = normalizeProviderError(error); const wsCandidates = [error?.statusCode, error?.status, error?.$metadata?.httpStatusCode, error?.$response?.statusCode].filter(v => typeof v === "number" && Number.isFinite(v)); const wsDistinct = [...new Set(wsCandidates)]; const wsStatus = wsDistinct.length <= 1 ? wsNorm.status : undefined; if (Number.isInteger(wsStatus) && wsStatus >= 100 && wsStatus <= 599 && (wsDistinct.length === 0 || wsDistinct[0] === wsStatus)) { try { await options?.onResponse?.({ status: wsStatus, headers: {} }, model); } catch { /* Observation must not replace the provider error. */ } } output.errorMessage = formatProviderError(wsNorm); }`,
    ]]);
  }
  // A session overlay consists of fully composed models. Reapplying JSON
  // overrides could replace a verified limit, and rebuilding definitions would
  // lose model headers. Leave auth, routing and provider methods to Pi.
  adapt("core/provider-composer.js", [
    ["const getAllModels = () => {", "const getAllModels = () => { if (extension?.wsComposed) return extension.models;"],
  ]);
  adapt("modes/rpc/rpc-mode.js", [
    ["runRpcMode(runtimeHost)", "runRpcMode(runtimeHost, channel)"],
    ["    takeOverStdout();", "    if (!channel) takeOverStdout();"],
    ["writeRawStdout(serializeJsonLine(obj));", "if (channel) channel.send(obj); else writeRawStdout(serializeJsonLine(obj));"],
    ["const pendingExtensionRequests = new Map();", "const pendingExtensionRequests = channel?.dialogs ?? new Map();"],
    ["parsed = JSON.parse(line);", "parsed = channel ? line : JSON.parse(line);"],
    ["    registerSignalHandlers();", "    if (!channel) registerSignalHandlers();"],
    ["        shuttingDown = true;", "        if (channel) return channel.close();\n        shuttingDown = true;"],
    ["    process.stdin.on(\"end\", onInputEnd);", `    if (channel) {
        inputReady = true;
        checkShutdownRequested();
        return { handleInputLine, busy: () => activeCommands !== 0 };
    }
    process.stdin.on("end", onInputEnd);`],
    // Return synchronous command responses to the private adapter so a
    // failed model selection can be rolled back before acknowledging it.
    ["if (response) {\n                output(response);", "if (response && !channel) {\n                output(response);"],
    ["checkShutdownRequested();\n        }\n        catch (commandError) {",
      "checkShutdownRequested(); if (channel) return response;\n        }\n        catch (commandError) { if (channel) throw commandError;"],
    // runtime.newSession() already invokes the rebind callback.
    ["if (!result.cancelled) {\n                    await rebindSession();\n                }\n                return success(id, \"new_session\",",
      "return success(id, \"new_session\","],
  ]);
  // Preserve the SDK's builtin tool classification (including -nbt and
  // --exclude-tools) and configured shell. Bash and PowerShell share this path.
  adapt("core/tools/bash.js", [
    ["options?.exposeSessionEnvironment ?? true", "false"],
    ["delete env.PI_SESSION_ID;", "delete env.PI_CODING_AGENT_DIR; delete env.PI_SESSION_ID;"],
  ]);
  // Pi tests a CLI prompt for file existence relative to process.cwd().
  // Only resolve file candidates against the session directory.
  adapt("core/resource-loader.js", [
    ["function resolvePromptInput(input, description)", "function resolvePromptInput(input, description, cwd)"],
    ["if (existsSync(input)) {", "if (existsSync(resolve(cwd, input))) { input = resolve(cwd, input);"],
    ['resolvePromptInput(s, "append system prompt")', 'resolvePromptInput(s, "append system prompt", this.cwd)'],
    ['resolvePromptInput(systemPromptSource, "system prompt")', 'resolvePromptInput(systemPromptSource, "system prompt", this.cwd)'],
    [".filter((source) => existsSync(source))", ".map(source => resolve(this.cwd, source)).filter(source => existsSync(source))"],
  ]);
}

try {
  const dependencies = lock.packages[""].dependencies;
  assert.equal(dependencies[sdk], "1.5.2");
  fs.writeFileSync(join(root, "package.json"), JSON.stringify({ name: lock.name, private: true, dependencies }));
  // The pinned Google SDK pulls this shim, which returns native DOMException on Node >=22.
  delete lock.packages["node_modules/node-domexception"].deprecated;
  fs.writeFileSync(join(root, "package-lock.json"), JSON.stringify(lock));
  execFileSync("npm", ["ci", "--ignore-scripts", "--no-fund", "--no-audit", "--prefer-offline"], {
    cwd: root, stdio: "inherit", shell: process.platform === "win32",
  });

  const addons = fs.readdirSync(modules, { recursive: true })
    .filter(name => name.endsWith(".node")).map(name => name.replaceAll("\\", "/")).sort();
  assert.deepEqual(addons, audit.nativeAddonsExcluded, "Unexpected native dependency");
  const pkg = JSON.parse(fs.readFileSync(join(modules, sdk, "package.json")));
  assert.equal(pkg.version, dependencies[sdk]);
  const esbuild = createRequire(join(root, "package.json"))("esbuild");
  adaptSdk();
  for (const file of [entry, "rpc-session.mjs", "session-checkpoint.mjs", "model-metadata.mjs", "compaction-policy.mjs", "package-probe.mjs"]) fs.copyFileSync(join(source, file), join(root, file));
  for (const file of ["pirpc_bridge.mjs", "pi_login_bridge.mjs"]) fs.copyFileSync(join(runtime, file), join(root, file));
  const result = await esbuild.build({
    absWorkingDir: root, entryPoints: [entry], outfile: "bundle.mjs",
    bundle: true, format: "esm", platform: "node", target: "node22.19",
    write: false, metafile: true, minify: true, legalComments: "eof",
    // CommonJS dependencies use require for Node builtins and __dirname for Photon.
    banner: { js: 'import {createRequire as makeRequire} from "node:module";const require=makeRequire(import.meta.url),__dirname=import.meta.dirname,__filename=import.meta.filename;' },
    define: {
      "process.env.WS_NO_BUFFER_UTIL": '"1"',
      "process.env.WS_NO_UTF_8_VALIDATE": '"1"',
    },
  });
  assert.equal(result.outputFiles.length, 1);
  for (const item of Object.values(result.metafile.outputs)[0].imports) {
    // debug probes supports-color in a try/catch. No other package may be external.
    assert.ok(isBuiltin(item.path) || item.path === "supports-color", "External dependency " + item.path);
  }

  const js = result.outputFiles[0].contents;
  assert.ok(!result.outputFiles[0].text.includes("process.chdir"), "Unexpected process.chdir in SDK");

  const files = new Map([[entry, js]]);
  for (const [file, expected] of Object.entries(audit.wasmSha256)) {
    const bytes = fs.readFileSync(join(modules, file));
    assert.equal(sha256(bytes), expected);
    files.set(basename(file), bytes);
  }
  // Pi reads package metadata relative to the entry point at startup.
  const { name, version, piConfig, license } = pkg;
  files.set("package.json", Buffer.from(JSON.stringify({ name, version, piConfig, license })));
  let notices = audit.piLicense.join("\n") + "\n";
  for (const [dir, info] of Object.entries(lock.packages)) {
    if (!dir || info.optional || dir === "node_modules/esbuild") continue;
    notices += "\n" + dir + "@" + info.version + " " + info.license + "\n";
    const folder = join(root, dir);
    for (const file of fs.readdirSync(folder).filter(f => /^(licen[cs]e|notice)(\..*)?$/i.test(f)).sort()) {
      if (fs.statSync(join(folder, file)).isFile()) notices += fs.readFileSync(join(folder, file), "utf8") + "\n";
    }
  }
  files.set("NOTICES.txt", Buffer.from(notices));
  const hashes = { bundleSha256: sha256(js), noticesSha256: sha256(files.get("NOTICES.txt")),
    packageSha256: sha256(files.get("package.json")) };
  if (refresh) {
    Object.assign(manifest.audit, hashes);
    fs.writeFileSync(manifestPath, JSON.stringify(manifest, null, 2) + "\n");
    fs.mkdirSync(embedded, { recursive: true });
    for (const [file, bytes] of files) {
      const compressed = gzipSync(bytes, { level: 9 });
      compressed[9] = 255; // Platform-independent OS byte. Node writes mtime=0.
      fs.writeFileSync(join(embedded, file + ".gz"), compressed);
    }
  }
  for (const [key, hash] of Object.entries(hashes)) {
    assert.equal(hash, manifest.audit[key], "Re-audit " + key + " with --refresh");
  }
  fs.rmSync(dist, { recursive: true, force: true });
  fs.mkdirSync(dist, { recursive: true });
  for (const [file, bytes] of files) {
    fs.writeFileSync(join(dist, file), bytes);
    console.log(file, bytes.length, sha256(bytes));
  }
  console.log("Excluded", addons.length, "native addons. Bundle has no native inputs.");
} finally {
  fs.rmSync(root, { recursive: true, force: true });
}
