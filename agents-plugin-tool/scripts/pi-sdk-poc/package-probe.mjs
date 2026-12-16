import { spawnProcess } from "./node_modules/@earendil-works/pi-coding-agent/dist/utils/child-process.js";
import { killProcessTree } from "./node_modules/@earendil-works/pi-coding-agent/dist/utils/shell.js";

// Match the old spawnSync buffer limit. A limit or cancellation must not
// fall through to installing with the same stalled package manager.
const outputLimit = 1024 * 1024;
export class ProbeLimit extends Error {}

export function probePackageCommand(command, args, cwd, env, signal, timeoutMs) {
  return new Promise((resolve, reject) => {
    signal?.throwIfAborted();
    const child = spawnProcess(command, args, {
      cwd, env, stdio: ["ignore", "pipe", "pipe"],
      // Inherit the Unix SDK group so forced teardown also reaches probes.
      windowsHide: true,
    });
    const stdout = [], stderr = [];
    let bytes = 0, limited = false, failed = false, fallback;
    const stop = () => {
      if (limited) return;
      limited = true;
      if (child.pid && child.exitCode === null && child.signalCode === null) {
        if (process.platform === "win32") {
          // Fall back to the immediate child if taskkill /T is unavailable.
          killProcessTree(child.pid);
          fallback = setTimeout(() => child.kill("SIGKILL"), 1000);
        } else {
          // The group includes siblings. Only the owner can kill it. A wrapper's
          // descendants may survive individual cancellation until group teardown.
          child.kill("SIGKILL");
        }
      }
      // A descendant may hold either pipe after the command has exited.
      child.stdout.destroy();
      child.stderr.destroy();
    };
    const timer = setTimeout(stop, timeoutMs);
    signal?.addEventListener("abort", stop, { once: true });
    for (const [pipe, chunks] of [[child.stdout, stdout], [child.stderr, stderr]]) {
      pipe.on("data", chunk => {
        if ((bytes += chunk.length) > outputLimit) stop();
        else chunks.push(chunk);
      });
      pipe.on("error", stop);
    }
    child.once("error", () => { failed = true; });
    // Join the process before allowing a virtual exit to be published.
    child.once("close", code => {
      clearTimeout(timer);
      clearTimeout(fallback);
      signal?.removeEventListener("abort", stop);
      if (limited) reject(new ProbeLimit("Package lookup stopped"));
      else if (failed || code !== 0) reject(new Error("Package lookup failed"));
      else resolve(Buffer.concat(stdout.length ? stdout : stderr).toString("utf8").trim());
    });
  });
}
