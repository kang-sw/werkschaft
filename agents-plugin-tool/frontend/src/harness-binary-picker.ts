// Pure model, formatting, validation, and config-key helpers for the
// harness CLI binary picker in Settings -> Account.
// Compiled to harness-binary-picker-classic.mjs (window.WsHarnessBinaryPicker)
// and loaded ahead of dashboard-settings-account-binary.js in SettingsScript.
// No DOM or Node dependencies; unit-tested directly under node:test.

export type BinarySource =
  | "path"
  | "registry_path"
  | "heuristic"
  | "explicit"
  | "missing_override"
  | "not_found"
  | "";

export interface DiscoveredBinary {
  path: string;
  source: string;
  version?: string;
  recommended?: boolean;
}

export interface HarnessBinaryEntry {
  harness: string;
  label?: string;
  available?: boolean;
  probed?: boolean;
  probing?: boolean;
  auth_required?: boolean;
  status?: string;
  single_slot?: boolean;
  slot_id?: string;
  configured_override?: string;
  binary_path?: string;
  binary_source?: string;
  binary_error?: string;
  version?: string;
  discovered_binaries?: DiscoveredBinary[];
}

export interface NormalizedBinaryInfo {
  harness: string;
  configuredOverride: string;
  binaryPath: string;
  binarySource: BinarySource;
  binaryError: string;
  version: string;
  discovered: DiscoveredBinary[];
  isMissingOverride: boolean;
  isNotFound: boolean;
  isCustomOverride: boolean;
  isAvailable: boolean;
  stateKind: "missing_override" | "binary_error" | "not_found" | "explicit" | "auto";
}

export interface CandidateLabels {
  recommended: string;
  sourceLabel: (source: string) => string;
}

export interface SelectOptionLabels extends CandidateLabels {
  auto: string;
  enterCustom: string;
  missingSuffix: string;
  customSuffix: string;
}

export interface BinarySelectOption {
  value: string;
  label: string;
}

export interface CustomPathValidation {
  ok: boolean;
  path: string;
  errorKey: string;
}

export const CUSTOM_OPTION_VALUE = "__custom__";

export const HARNESS_BINARY_CONFIG_KEYS: Readonly<Record<string, string>> = {
  claude: "dashboard.harness_binary_claude",
  codex: "dashboard.harness_binary_codex",
  agy: "dashboard.harness_binary_agy",
};

const VALID_SOURCES = new Set<string>([
  "path",
  "registry_path",
  "heuristic",
  "explicit",
  "missing_override",
  "not_found",
]);

const KNOWN_BINARY_CONFIG_KEYS = new Set<string>(Object.values(HARNESS_BINARY_CONFIG_KEYS));

export function isHarnessBinaryConfigKey(key: string | null | undefined): boolean {
  return typeof key === "string" && KNOWN_BINARY_CONFIG_KEYS.has(key);
}

export function hasBinaryDiscovery(entry: HarnessBinaryEntry | null | undefined): boolean {
  if (!entry || typeof entry !== "object") return false;
  return (
    typeof entry.binary_source === "string" ||
    typeof entry.configured_override === "string" ||
    typeof entry.binary_path === "string" ||
    Array.isArray(entry.discovered_binaries)
  );
}

export function normalizeBinaryInfo(entry: HarnessBinaryEntry | null | undefined): NormalizedBinaryInfo {
  const harness = entry && typeof entry.harness === "string" ? entry.harness : "";
  const configuredOverride = typeof entry?.configured_override === "string" ? entry.configured_override.trim() : "";
  const binaryPath = typeof entry?.binary_path === "string" ? entry.binary_path.trim() : "";
  const rawSource = typeof entry?.binary_source === "string" ? entry.binary_source.trim() : "";
  const binarySource: BinarySource = VALID_SOURCES.has(rawSource) ? (rawSource as BinarySource) : "";
  const binaryError = typeof entry?.binary_error === "string" ? entry.binary_error.trim() : "";
  const version = typeof entry?.version === "string" ? entry.version.trim() : "";
  const discovered: DiscoveredBinary[] = Array.isArray(entry?.discovered_binaries)
    ? entry.discovered_binaries
        .filter((item): item is DiscoveredBinary => !!item && typeof item.path === "string" && item.path.trim() !== "")
        .map((item) => ({
          path: item.path.trim(),
          source: typeof item.source === "string" ? item.source.trim() : "",
          version: typeof item.version === "string" ? item.version.trim() : "",
          recommended: item.recommended === true,
        }))
    : [];

  const isMissingOverride = binarySource === "missing_override";
  const isNotFound = binarySource === "not_found" || (!isMissingOverride && !binaryPath && !binaryError && entry?.available === false);
  const isAvailable = !isMissingOverride && !isNotFound && !binaryError && (entry?.available !== false || binaryPath !== "");
  const isCustomOverride = configuredOverride !== "";

  let stateKind: NormalizedBinaryInfo["stateKind"];
  if (isMissingOverride) stateKind = "missing_override";
  else if (binaryError) stateKind = "binary_error";
  else if (!isAvailable) stateKind = "not_found";
  else if (isCustomOverride || binarySource === "explicit") stateKind = "explicit";
  else stateKind = "auto";

  return {
    harness,
    configuredOverride,
    binaryPath,
    binarySource,
    binaryError,
    version,
    discovered,
    isMissingOverride,
    isNotFound,
    isCustomOverride,
    isAvailable,
    stateKind,
  };
}

export function sourceLabelKey(source: string | null | undefined): string {
  switch (source) {
    case "path":
      return "js.settings.account.binary_source_path";
    case "registry_path":
      return "js.settings.account.binary_source_registry_path";
    case "heuristic":
      return "js.settings.account.binary_source_heuristic";
    case "explicit":
      return "js.settings.account.binary_source_explicit";
    default:
      return "";
  }
}

// Formats one candidate option label for the Option A native <select>.
// Per D7, the recommended badge appears only when candidate.recommended === true.
export function formatCandidateLabel(candidate: DiscoveredBinary, labels: CandidateLabels): string {
  const meta: string[] = [];
  const src = labels.sourceLabel(candidate.source);
  if (src) meta.push(src);
  if (candidate.recommended === true && labels.recommended) meta.push(labels.recommended);
  if (candidate.version && candidate.version.trim()) meta.push(candidate.version.trim());
  return meta.length > 0 ? `${candidate.path}   (${meta.join(" · ")})` : candidate.path;
}

export function buildSelectOptions(info: NormalizedBinaryInfo, labels: SelectOptionLabels): BinarySelectOption[] {
  const options: BinarySelectOption[] = [{ value: "", label: labels.auto }];
  const seen = new Set<string>();
  for (const candidate of info.discovered) {
    if (!candidate.path || seen.has(candidate.path)) continue;
    seen.add(candidate.path);
    options.push({
      value: candidate.path,
      label: formatCandidateLabel(candidate, labels),
    });
  }
  if (info.configuredOverride && !seen.has(info.configuredOverride)) {
    const suffix = info.isMissingOverride ? labels.missingSuffix : labels.customSuffix;
    options.push({
      value: info.configuredOverride,
      label: suffix ? `${info.configuredOverride}   (${suffix})` : info.configuredOverride,
    });
  }
  options.push({ value: CUSTOM_OPTION_VALUE, label: labels.enterCustom });
  return options;
}

export function isAbsoluteExecutablePath(value: string): boolean {
  if (!value) return false;
  // POSIX absolute path
  if (value.startsWith("/")) return value.length > 1;
  // Windows drive-letter absolute path (C:\... or C:/...)
  if (/^[A-Za-z]:[\\/]/.test(value)) return value.length > 3;
  // Windows UNC path (\\server\share\...)
  if (/^\\\\[^\\/\s]+\\[^\\/\s]+/.test(value)) return true;
  return false;
}

export function validateCustomPath(raw: string | null | undefined): CustomPathValidation {
  const trimmed = String(raw ?? "").trim();
  if (!trimmed) {
    return { ok: false, path: "", errorKey: "js.settings.account.binary_err_empty" };
  }
  if (!isAbsoluteExecutablePath(trimmed)) {
    return { ok: false, path: trimmed, errorKey: "js.settings.account.binary_err_not_absolute" };
  }
  return { ok: true, path: trimmed, errorKey: "" };
}

export interface SettingsSnapshotLayer {
  scope: string;
  present?: boolean;
  value?: unknown;
  selected?: unknown;
}

export interface SettingsSnapshotEntry {
  key: string;
  value?: unknown;
  source_scope?: string;
  layers?: SettingsSnapshotLayer[];
}

export function applyHarnessBinaryStatusToSnapshot(
  entries: SettingsSnapshotEntry[] | null | undefined,
  auths: HarnessBinaryEntry[] | null | undefined,
): boolean {
  if (!Array.isArray(entries) || !Array.isArray(auths) || auths.length === 0) return false;
  let changed = false;
  for (const item of auths) {
    if (!item || !item.harness) continue;
    const cfgKey = HARNESS_BINARY_CONFIG_KEYS[item.harness];
    if (!cfgKey) continue;
    const entry = entries.find((e) => e && e.key === cfgKey);
    if (!entry) continue;
    const val = typeof item.configured_override === "string" ? item.configured_override : "";
    entry.value = val;
    entry.source_scope = val ? "global" : "builtin";
    if (Array.isArray(entry.layers)) {
      const globalLayer = entry.layers.find((l) => l && l.scope === "global");
      if (globalLayer) {
        globalLayer.present = !!val;
        globalLayer.value = val || undefined;
        globalLayer.selected = val || undefined;
      }
    }
    changed = true;
  }
  return changed;
}

export function binaryErrorKey(code: string | null | undefined): string {
  switch (code) {
    case "binary_path_invalid":
      return "js.settings.account.binary_err_invalid";
    case "harness_binary_unsupported":
      return "js.settings.account.binary_err_unsupported";
    case "binary_config_failed":
      return "js.settings.account.binary_err_config_failed";
    default:
      return "js.settings.account.request_failed";
  }
}
