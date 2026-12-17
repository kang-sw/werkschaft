// Shared limits for file-backed text and binary uploads, including re-sent refs.
export const FILE_MAX_BYTES = 10 * 1024 * 1024;
export const FILE_BLOCK_RESERVE = 4096;
export const FILE_NAME_MAX_BYTES = 120;

const MAX_TAG_BYTES = FILE_BLOCK_RESERVE - 2; // Leave room for the blank line.
const PROBE_BYTES = 64 * 1024;
const BIN_TAG_RE =
  /^<file id="#([1-9][0-9]{0,3})" bytes="(0|[1-9][0-9]{0,18})"(?: name="([^"<>&/\\\x00-\x1f\x7f]+)")? path="([^"<>\x00\r\n]+)"\/>$/;
const encoder = new TextEncoder();
const decoder = new TextDecoder();

export interface ParsedBinFile {
  n: number;
  bytes: number;
  name: string;
  path: string;
  attachmentName: string;
}

export function isValidBinaryAttachmentName(name: string): boolean {
  return /^[0-9a-f]{16}-[1-9][0-9]?\.bin$/.test(name);
}

// Syntax only, like wsinbox.ParseBinFileAt. The basename alone cannot
// authorize a reference in the current session.
function parseBinTag(tag: string): ParsedBinFile | null {
  const m = BIN_TAG_RE.exec(tag);
  if (!m) return null;
  const size = m[2]!;
  // Match the daemon's signed integer range before converting for display.
  if (size.length === 19 && size > "9223372036854775807") return null;
  const name = m[3] ?? "";
  if (name && encoder.encode(name).length > FILE_NAME_MAX_BYTES) return null;
  const path = m[4]!;
  const base = path.slice(Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\")) + 1);
  return {
    n: Number(m[1]),
    bytes: Number(size),
    name,
    path,
    attachmentName: isValidBinaryAttachmentName(base) ? base : "",
  };
}

export function tryParseBinFileAt(
  raw: Uint8Array,
  start: number,
): { bin: ParsedBinFile; end: number } | null {
  const span = raw.subarray(start, start + MAX_TAG_BYTES);
  const gt = span.indexOf(62);
  if (gt < 0) return null;
  const bin = parseBinTag(decoder.decode(span.subarray(0, gt + 1)));
  return bin ? { bin, end: start + gt + 1 } : null;
}

/** Skip a complete binary tag at a UTF-16 offset, including non-ASCII labels. */
export function skipBinFile(s: string, start: number): number {
  if (!s || start < 0 || !s.startsWith("<file ", start)) return -1;
  const span = s.slice(start, start + MAX_TAG_BYTES);
  const gt = span.indexOf(">");
  if (gt < 0) return -1;
  const tag = span.slice(0, gt + 1);
  if (!parseBinTag(tag) || encoder.encode(tag).length > MAX_TAG_BYTES) return -1;
  return start + tag.length;
}

/** Accept POSIX, drive-rooted and UNC file paths from the local desktop bridge. */
export function isAbsoluteFilePath(path: unknown): path is string {
  if (typeof path !== "string" || /[\0\r\n]|[\\/]$/.test(path)) return false;
  if (path.startsWith("\\\\") || path.startsWith("//")) {
    return /^(?:\\\\|\/\/)[^\\/?]+[\\/][^\\/]+[\\/][^\\/]/.test(path);
  }
  return path.startsWith("/") || /^[a-zA-Z]:[\\/]/.test(path);
}

/** The browser knows the session suffix but only the daemon knows its cache root. */
export function isSessionBinFile(bin: ParsedBinFile, rid?: string): boolean {
  const { path, attachmentName } = bin;
  if (!rid || !/^[a-z0-9]{1,64}$/.test(rid) || !attachmentName || !isAbsoluteFilePath(path)) {
    return false;
  }
  // Reject traversal, repeated or mixed separators before comparing components.
  if (path.includes("/") && path.includes("\\")) return false;
  const normalized = path.replaceAll("\\", "/");
  const unc = normalized.startsWith("//");
  const parts = normalized.slice(unc ? 2 : normalized.indexOf("/") + 1).split("/");
  if (parts.some((p) => !p || p === "." || p === "..")) return false;
  if (unc && parts.length < 7) return false; // server and share precede sessions
  return parts.at(-5) === "sessions" && parts.at(-4) === rid &&
    parts.at(-3) === "inbox" && parts.at(-2) === "attachments";
}

export type DroppedFile =
  | { kind: "path"; path: string }
  | { kind: "big" }
  | { kind: "binary" }
  | { kind: "text"; text: string; bytes: Uint8Array };

/**
 * Classify a non-image drop after directory and local bridge checks.
 * Read failures reject even with a usable path. Binary results retain no bytes.
 */
export async function classifyDroppedFile(
  file: Blob,
  localPath: string | null | undefined,
  readBlobBytes: (blob: Blob) => Promise<Uint8Array>,
): Promise<DroppedFile> {
  const path = isAbsoluteFilePath(localPath) ? localPath : "";
  const size = file.size;
  if (size > FILE_MAX_BYTES) return path ? { kind: "path", path } : { kind: "big" };

  const binary: DroppedFile = path ? { kind: "path", path } : { kind: "binary" };
  const more = size > PROBE_BYTES;
  const head = await readBlobBytes(more ? file.slice(0, PROBE_BYTES) : file);
  if (head.length !== Math.min(size, PROBE_BYTES)) throw new Error("Incomplete file read");
  if (head.includes(0)) return binary;

  // A streaming decoder carries up to three incomplete bytes into the tail
  // and consumes a BOM only at the beginning of the original file.
  const utf8 = new TextDecoder("utf-8", { fatal: true });
  let text: string;
  try {
    text = utf8.decode(head, { stream: more });
  } catch {
    return binary;
  }
  if (!more) return { kind: "text", text, bytes: head };

  const tail = await readBlobBytes(file.slice(PROBE_BYTES, size));
  if (tail.length !== size - PROBE_BYTES) throw new Error("Incomplete file read");
  if (tail.includes(0)) return binary;
  try {
    text += utf8.decode(tail);
  } catch {
    return binary;
  }
  const bytes = new Uint8Array(size);
  bytes.set(head);
  bytes.set(tail, head.length);
  return { kind: "text", text, bytes };
}
