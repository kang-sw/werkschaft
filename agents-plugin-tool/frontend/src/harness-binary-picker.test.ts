import assert from "node:assert/strict";
import test from "node:test";
import {
  CUSTOM_OPTION_VALUE,
  HARNESS_BINARY_CONFIG_KEYS,
  applyHarnessBinaryStatusToSnapshot,
  binaryErrorKey,
  buildSelectOptions,
  formatCandidateLabel,
  hasBinaryDiscovery,
  isAbsoluteExecutablePath,
  isHarnessBinaryConfigKey,
  normalizeBinaryInfo,
  sourceLabelKey,
  validateCustomPath,
} from "./harness-binary-picker.ts";

const LABELS = {
  auto: "Auto (priority order)",
  enterCustom: "Enter custom path…",
  missingSuffix: "Missing",
  customSuffix: "Custom",
  recommended: "Recommended",
  sourceLabel: (source: string) => {
    const map: Record<string, string> = {
      path: "PATH",
      registry_path: "Registry PATH",
      heuristic: "Auto-detected",
      explicit: "Custom path",
    };
    return map[source] || "";
  },
};

test("normalizeBinaryInfo handles all six binary_source states accurately", () => {
  const heuristic = normalizeBinaryInfo({
    harness: "claude",
    available: true,
    configured_override: "",
    binary_path: "/Users/me/.local/bin/claude",
    binary_source: "heuristic",
    version: "1.0.34",
    discovered_binaries: [
      { path: "/Users/me/.local/bin/claude", source: "heuristic", version: "1.0.34", recommended: true },
      { path: "/opt/homebrew/bin/claude", source: "path", version: "1.0.30", recommended: false },
    ],
  });
  assert.equal(heuristic.stateKind, "auto");
  assert.equal(heuristic.isAvailable, true);
  assert.equal(heuristic.isMissingOverride, false);
  assert.equal(heuristic.isNotFound, false);
  assert.equal(heuristic.discovered.length, 2);

  const pathSource = normalizeBinaryInfo({
    harness: "codex",
    available: true,
    configured_override: "",
    binary_path: "/opt/homebrew/bin/codex",
    binary_source: "path",
    version: "0.91.0",
    discovered_binaries: [],
  });
  assert.equal(pathSource.stateKind, "auto");
  assert.equal(pathSource.binarySource, "path");

  const registry = normalizeBinaryInfo({
    harness: "codex",
    available: true,
    configured_override: "",
    binary_path: "C:\\Users\\me\\AppData\\Roaming\\npm\\codex.cmd",
    binary_source: "registry_path",
  });
  assert.equal(registry.stateKind, "auto");
  assert.equal(registry.binarySource, "registry_path");

  const explicit = normalizeBinaryInfo({
    harness: "claude",
    available: true,
    configured_override: "/custom/bin/claude",
    binary_path: "/custom/bin/claude",
    binary_source: "explicit",
    version: "1.0.35",
  });
  assert.equal(explicit.stateKind, "explicit");
  assert.equal(explicit.isCustomOverride, true);
  assert.equal(explicit.isAvailable, true);

  const missingOverride = normalizeBinaryInfo({
    harness: "agy",
    available: false,
    configured_override: "C:\\Old\\agy.exe",
    binary_path: "",
    binary_source: "missing_override",
    discovered_binaries: [{ path: "C:\\Users\\me\\agy.exe", source: "heuristic", recommended: true }],
  });
  assert.equal(missingOverride.stateKind, "missing_override");
  assert.equal(missingOverride.isMissingOverride, true);
  assert.equal(missingOverride.isAvailable, false);
  assert.equal(missingOverride.isCustomOverride, true);

  const notFound = normalizeBinaryInfo({
    harness: "codex",
    available: false,
    configured_override: "",
    binary_path: "",
    binary_source: "not_found",
    discovered_binaries: [],
  });
  assert.equal(notFound.stateKind, "not_found");
  assert.equal(notFound.isNotFound, true);
  assert.equal(notFound.isAvailable, false);

  const launchErr = normalizeBinaryInfo({
    harness: "codex",
    available: false,
    configured_override: "C:\\Users\\me\\AppData\\Roaming\\npm\\codex.cmd",
    binary_path: "C:\\Users\\me\\AppData\\Roaming\\npm\\codex.cmd",
    binary_source: "explicit",
    binary_error: "node interpreter not found",
  });
  assert.equal(launchErr.stateKind, "binary_error");
  assert.equal(launchErr.isAvailable, false);
  assert.equal(launchErr.binaryError, "node interpreter not found");
});

test("formatCandidateLabel shows recommended badge only when recommended is true (D7)", () => {
  assert.equal(
    formatCandidateLabel(
      { path: "/Users/me/.local/bin/claude", source: "heuristic", version: "1.0.34", recommended: true },
      LABELS,
    ),
    "/Users/me/.local/bin/claude   (Auto-detected · Recommended · 1.0.34)",
  );
  assert.equal(
    formatCandidateLabel(
      { path: "/opt/homebrew/bin/claude", source: "path", version: "1.0.30", recommended: false },
      LABELS,
    ),
    "/opt/homebrew/bin/claude   (PATH · 1.0.30)",
  );
  assert.equal(
    formatCandidateLabel({ path: "/usr/local/bin/agy", source: "registry_path" }, LABELS),
    "/usr/local/bin/agy   (Registry PATH)",
  );
});

test("buildSelectOptions includes Auto, discovered candidates, unmatched override, and custom sentinel", () => {
  const info = normalizeBinaryInfo({
    harness: "agy",
    available: false,
    configured_override: "/stale/bin/agy",
    binary_path: "",
    binary_source: "missing_override",
    discovered_binaries: [
      { path: "/opt/bin/agy", source: "heuristic", version: "0.4.2", recommended: true },
      { path: "/opt/bin/agy", source: "path", version: "0.4.2", recommended: false },
    ],
  });
  const opts = buildSelectOptions(info, LABELS);
  assert.deepEqual(
    opts.map((o) => o.value),
    ["", "/opt/bin/agy", "/stale/bin/agy", CUSTOM_OPTION_VALUE],
  );
  assert.deepEqual(
    opts.map((o) => o.label),
    [
      "Auto (priority order)",
      "/opt/bin/agy   (Auto-detected · Recommended · 0.4.2)",
      "/stale/bin/agy   (Missing)",
      "Enter custom path…",
    ],
  );
});

test("validateCustomPath accepts POSIX, Windows drive, and UNC absolute paths and rejects empty or relative", () => {
  assert.equal(isAbsoluteExecutablePath("/usr/local/bin/claude"), true);
  assert.equal(isAbsoluteExecutablePath("C:\\Tools\\claude.exe"), true);
  assert.equal(isAbsoluteExecutablePath("D:/bin/codex.cmd"), true);
  assert.equal(isAbsoluteExecutablePath("\\\\fileserver\\tools\\agy.exe"), true);

  assert.equal(validateCustomPath("  ").ok, false);
  assert.equal(validateCustomPath("  ").errorKey, "js.settings.account.binary_err_empty");

  assert.equal(validateCustomPath("bin/claude").ok, false);
  assert.equal(validateCustomPath("bin/claude").errorKey, "js.settings.account.binary_err_not_absolute");
  assert.equal(validateCustomPath("./claude").ok, false);
  assert.equal(validateCustomPath("C:relative.exe").ok, false);

  const ok = validateCustomPath("  /opt/homebrew/bin/codex  ");
  assert.deepEqual(ok, { ok: true, path: "/opt/homebrew/bin/codex", errorKey: "" });
});

test("config key matching, source label keys, binary discovery check, and backend error mapping", () => {
  assert.equal(isHarnessBinaryConfigKey(HARNESS_BINARY_CONFIG_KEYS.claude), true);
  assert.equal(isHarnessBinaryConfigKey(HARNESS_BINARY_CONFIG_KEYS.codex), true);
  assert.equal(isHarnessBinaryConfigKey(HARNESS_BINARY_CONFIG_KEYS.agy), true);
  assert.equal(isHarnessBinaryConfigKey("dashboard.port"), false);

  assert.equal(hasBinaryDiscovery({ harness: "claude", binary_source: "not_found" }), true);
  assert.equal(hasBinaryDiscovery({ harness: "agy", probed: true }), false);
  assert.equal(hasBinaryDiscovery(null), false);

  assert.equal(sourceLabelKey("path"), "js.settings.account.binary_source_path");
  assert.equal(sourceLabelKey("registry_path"), "js.settings.account.binary_source_registry_path");
  assert.equal(sourceLabelKey("heuristic"), "js.settings.account.binary_source_heuristic");
  assert.equal(sourceLabelKey("explicit"), "js.settings.account.binary_source_explicit");
  assert.equal(sourceLabelKey("not_found"), "");

  assert.equal(binaryErrorKey("binary_path_invalid"), "js.settings.account.binary_err_invalid");
  assert.equal(binaryErrorKey("harness_binary_unsupported"), "js.settings.account.binary_err_unsupported");
  assert.equal(binaryErrorKey("binary_config_failed"), "js.settings.account.binary_err_config_failed");
  assert.equal(binaryErrorKey("unknown"), "js.settings.account.request_failed");
});

test("applyHarnessBinaryStatusToSnapshot updates global layer and scope cleanly", () => {
  const entries = [
    {
      key: "dashboard.harness_binary_claude",
      value: "",
      source_scope: "builtin",
      layers: [{ scope: "global", present: false }],
    },
    {
      key: "dashboard.harness_binary_agy",
      value: "/old/agy",
      source_scope: "global",
      layers: [{ scope: "global", present: true, value: "/old/agy", selected: "/old/agy" }],
    },
  ];
  const changed = applyHarnessBinaryStatusToSnapshot(entries, [
    { harness: "claude", configured_override: "/opt/bin/claude" },
    { harness: "agy", configured_override: "" },
  ]);
  assert.equal(changed, true);
  assert.equal(entries[0]?.value, "/opt/bin/claude");
  assert.equal(entries[0]?.source_scope, "global");
  assert.equal(entries[0]?.layers?.[0]?.present, true);
  assert.equal(entries[1]?.value, "");
  assert.equal(entries[1]?.source_scope, "builtin");
  assert.equal(entries[1]?.layers?.[0]?.present, false);
  assert.equal(applyHarnessBinaryStatusToSnapshot(entries, []), false);
});
