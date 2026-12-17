// Byte-framed parsing and stripping for inline text and file attachments,
// text previews and send-cap overflow promotion.
import {
  FILE_BLOCK_RESERVE as TEXTFILE_BLOCK_RESERVE,
  FILE_NAME_MAX_BYTES as TEXTFILE_NAME_MAX_BYTES,
  isSessionBinFile,
  tryParseBinFileAt,
  type ParsedBinFile,
} from "./lib/binfile.ts";

export {
  FILE_MAX_BYTES as TEXTFILE_MAX_BYTES,
  classifyDroppedFile,
  isAbsoluteFilePath,
  isValidBinaryAttachmentName,
  skipBinFile,
  type DroppedFile,
  type ParsedBinFile,
} from "./lib/binfile.ts";
export { renumberDraftMarkers } from "./lib/draft-markers.ts";
export { TEXTFILE_BLOCK_RESERVE, TEXTFILE_NAME_MAX_BYTES };

export const TEXTFILE_INLINE_CAP_BYTES = 64 * 1024;
export const TEXTFILE_PREVIEW_SLICE_BYTES = 64 * 1024;
export const TEXTFILE_MAX_ATTACHMENTS = 8;

const TEXT_ATTACHMENT_NAME_RE = /^[0-9a-f]{16}-[1-9][0-9]?\.txt$/;
const TEXTREF_HEADER_RE = /^<textref id="#([1-9][0-9]{0,5})" bytes="(0|[1-9][0-9]{0,8})">$/;
const TEXTFILE_HEADER_RE =
  /^<textfile id="#([1-9][0-9]{0,5})" bytes="(0|[1-9][0-9]{0,8})" lines="(0|[1-9][0-9]{0,8})" preview="(0|[1-9][0-9]{0,8})"(?: name="([^"<>&/\\\x00-\x1f\x7f]+)")? path="([^"<>\x00\r\n]+)">$/;

const utf8Encoder = new TextEncoder();
const utf8Decoder = new TextDecoder("utf-8", { fatal: false });
const utf8FatalDecoder = new TextDecoder("utf-8", { fatal: true });

export interface ParsedTextRef {
  n: number;
  body: string;
  bytes: number;
  lines: number;
}

export interface ParsedTextFile {
  n: number;
  bytes: number;
  lines: number;
  previewBytes: number;
  preview: string;
  name: string;
  path: string;
  attachmentName: string;
}

export interface TextBlockPart {
  text?: string;
  ref?: ParsedTextRef;
  file?: ParsedTextFile;
  bin?: ParsedBinFile;
}

export interface InlineTextCandidate {
  n: number;
  body: string;
}

export interface SendTextBudgetInput {
  proseText: string;
  mentions?: readonly string[];
  closeReasons?: readonly string[];
  inlineRefs: readonly InlineTextCandidate[];
  /** File-backed text plus binary uploads and refs. Local path mentions count as prose. */
  existingFileCount: number;
  imageCount: number;
  maxBytes?: number;
  blockReserve?: number;
  maxAttachments?: number;
}

export type SendTextBudgetResult =
  | {
      ok: true;
      keptInline: InlineTextCandidate[];
      promoted: InlineTextCandidate[];
      bytes: number;
    }
  | {
      ok: false;
      reason: "overcap" | "slots";
      bytes: number;
      maxBytes: number;
      maxAttachments: number;
    };

export function encodeUtf8(s: string): Uint8Array {
  return utf8Encoder.encode(s);
}

export function utf8ByteLength(s: string): number {
  return utf8Encoder.encode(s).length;
}

/** Validates a daemon-assigned text attachment basename (<16 hex>-<1..99>.txt). */
export function isValidTextAttachmentName(name: string): boolean {
  return TEXT_ATTACHMENT_NAME_RE.test(name);
}

/**
 * Extracts and validates the text attachment basename from a serialized path.
 * Returns null if the basename does not match the text attachment grammar.
 */
export function textAttachmentBaseName(filePath: string): string | null {
  if (!filePath) return null;
  const slash = Math.max(filePath.lastIndexOf("/"), filePath.lastIndexOf("\\"));
  const base = slash >= 0 ? filePath.slice(slash + 1) : filePath;
  return isValidTextAttachmentName(base) ? base : null;
}

/**
 * Cleans a dropped/picked filename to match wsinbox.CleanTextFileName:
 * basename after / or \, removes ", <, >, &, ASCII control chars, and path
 * separators, keeps valid UTF-8, trims whitespace, caps at 120 UTF-8 bytes
 * on a codepoint boundary.
 */
export function cleanTextFileName(raw: string): string {
  if (!raw) return "";
  const slash = Math.max(raw.lastIndexOf("/"), raw.lastIndexOf("\\"));
  const base = slash >= 0 ? raw.slice(slash + 1) : raw;
  let cleaned = "";
  for (const ch of base) {
    const cp = ch.codePointAt(0);
    if (cp === undefined) continue;
    if (cp < 0x20 || cp === 0x7f) continue;
    if (ch === '"' || ch === "<" || ch === ">" || ch === "&" || ch === "/" || ch === "\\") {
      continue;
    }
    cleaned += ch;
  }
  cleaned = cleaned.trim();
  if (!cleaned) return "";
  if (utf8ByteLength(cleaned) <= TEXTFILE_NAME_MAX_BYTES) {
    return cleaned;
  }
  let out = "";
  let used = 0;
  for (const ch of cleaned) {
    const chBytes = utf8ByteLength(ch);
    if (used + chBytes > TEXTFILE_NAME_MAX_BYTES) break;
    out += ch;
    used += chBytes;
  }
  return out.trim();
}

/**
 * Counts lines identically to wsinbox.CountTextFileLines:
 * count of '\n' bytes, plus 1 when non-empty and not ending in '\n'.
 * CRLF contains one '\n' so it counts once; empty returns 0.
 */
export function countTextFileLines(input: string | Uint8Array): number {
  if (typeof input === "string") {
    if (input.length === 0) return 0;
    let lines = 0;
    for (let i = 0; i < input.length; i++) {
      if (input.charCodeAt(i) === 10) lines++;
    }
    if (input.charCodeAt(input.length - 1) !== 10) lines++;
    return lines;
  }
  if (input.length === 0) return 0;
  let lines = 0;
  for (let i = 0; i < input.length; i++) {
    if (input[i] === 10) lines++;
  }
  if (input[input.length - 1] !== 10) lines++;
  return lines;
}

/**
 * Decodes a UTF-8 byte slice non-fatally after trimming any incomplete
 * trailing multi-byte UTF-8 sequence, so slicing a valid UTF-8 file at an
 * arbitrary byte offset (e.g. 64 KiB) never produces a stray U+FFFD.
 */
export function decodeUtf8PrefixTrimmed(bytes: Uint8Array): string {
  const len = bytes.length;
  if (len === 0) return "";
  let end = len;
  // Walk back over at most 3 trailing continuation bytes (10xxxxxx).
  let i = len - 1;
  while (i >= 0 && len - 1 - i < 3 && (bytes[i]! & 0xc0) === 0x80) {
    i--;
  }
  if (i >= 0) {
    const lead = bytes[i]!;
    let expected = 0;
    if ((lead & 0x80) === 0) {
      expected = 1;
    } else if (lead >= 0xc2 && lead <= 0xdf) {
      expected = 2;
    } else if (lead >= 0xe0 && lead <= 0xef) {
      expected = 3;
    } else if (lead >= 0xf0 && lead <= 0xf4) {
      expected = 4;
    }
    if (expected > 1 && len - i < expected) {
      end = i;
    }
  }
  return utf8Decoder.decode(bytes.subarray(0, end));
}

/** Validates UTF-8 bytes with a fatal decoder, returning decoded text or null. */
export function decodeUtf8Fatal(bytes: Uint8Array): string | null {
  try {
    return utf8FatalDecoder.decode(bytes);
  } catch {
    return null;
  }
}

function matchBytesAt(haystack: Uint8Array, at: number, needle: Uint8Array): boolean {
  if (at + needle.length > haystack.length) return false;
  for (let k = 0; k < needle.length; k++) {
    if (haystack[at + k] !== needle[k]) return false;
  }
  return true;
}

const OPEN_BINFILE = utf8Encoder.encode("<file ");
const OPEN_TEXTREF = utf8Encoder.encode("<textref ");
const CLOSE_TEXTREF = utf8Encoder.encode("</textref>");
const OPEN_TEXTFILE = utf8Encoder.encode("<textfile ");
const CLOSE_TEXTFILE = utf8Encoder.encode("</textfile>");

function tryParseTextRefAt(
  raw: Uint8Array,
  openIdx: number,
): { ref: ParsedTextRef; end: number } | null {
  const scanLim = Math.min(raw.length, openIdx + 64);
  let gt = -1;
  for (let j = openIdx + OPEN_TEXTREF.length; j < scanLim; j++) {
    if (raw[j] === 62) {
      gt = j;
      break;
    }
  }
  if (gt < 0) return null;
  const header = utf8Decoder.decode(raw.subarray(openIdx, gt + 1));
  const m = TEXTREF_HEADER_RE.exec(header);
  if (!m) return null;
  const num = Number(m[1]);
  const byteLen = Number(m[2]);
  const bodyStart = gt + 1;
  const bodyEnd = bodyStart + byteLen;
  if (bodyEnd + CLOSE_TEXTREF.length > raw.length || !matchBytesAt(raw, bodyEnd, CLOSE_TEXTREF)) {
    return null;
  }
  const body = utf8Decoder.decode(raw.subarray(bodyStart, bodyEnd));
  const lines = body ? body.split("\n").length : 0;
  return {
    ref: { n: num, body, bytes: byteLen, lines },
    end: bodyEnd + CLOSE_TEXTREF.length,
  };
}

function tryParseTextFileAt(
  raw: Uint8Array,
  openIdx: number,
): { file: ParsedTextFile; end: number } | null {
  const scanLim = Math.min(raw.length, openIdx + 4096);
  let gt = -1;
  for (let j = openIdx + OPEN_TEXTFILE.length; j < scanLim; j++) {
    if (raw[j] === 62) {
      gt = j;
      break;
    }
  }
  if (gt < 0) return null;
  const header = utf8Decoder.decode(raw.subarray(openIdx, gt + 1));
  const m = TEXTFILE_HEADER_RE.exec(header);
  if (!m) return null;
  const num = Number(m[1]);
  const bytes = Number(m[2]);
  const lines = Number(m[3]);
  const previewBytes = Number(m[4]);
  const name = m[5] ?? "";
  if (name && utf8ByteLength(name) > TEXTFILE_NAME_MAX_BYTES) return null;
  const filePath = m[6] ?? "";
  const bodyStart = gt + 1;
  const bodyEnd = bodyStart + previewBytes;
  if (bodyEnd + CLOSE_TEXTFILE.length > raw.length || !matchBytesAt(raw, bodyEnd, CLOSE_TEXTFILE)) {
    return null;
  }
  const preview = utf8Decoder.decode(raw.subarray(bodyStart, bodyEnd));
  return {
    file: {
      n: num,
      bytes,
      lines,
      previewBytes,
      preview,
      name,
      path: filePath,
      attachmentName: textAttachmentBaseName(filePath) ?? "",
    },
    end: bodyEnd + CLOSE_TEXTFILE.length,
  };
}

/**
 * Single-pass byte-framed parser matching wsinbox.ParseTextBlocks.
 * Skips whole <textref> bodies and <textfile> previews before looking for more tags.
 */
export function parseTextBlocks(text: string): TextBlockPart[] {
  return scanTextBlocks(text);
}

function scanTextBlocks(text: string, acceptBin?: (bin: ParsedBinFile) => boolean): TextBlockPart[] {
  if (!text) return [];
  if (!text.includes("<textref ") && !text.includes("<textfile ") && !text.includes("<file ")) {
    return [{ text }];
  }
  const raw = utf8Encoder.encode(text);
  const parts: TextBlockPart[] = [];
  let plainStart = 0;
  let pos = 0;
  while (pos < raw.length) {
    if (raw[pos] !== 60) {
      pos++;
      continue;
    }
    let parsed: (TextBlockPart & { end: number }) | null = null;
    if (matchBytesAt(raw, pos, OPEN_TEXTREF)) {
      parsed = tryParseTextRefAt(raw, pos);
    } else if (matchBytesAt(raw, pos, OPEN_TEXTFILE)) {
      parsed = tryParseTextFileAt(raw, pos);
    } else if (matchBytesAt(raw, pos, OPEN_BINFILE)) {
      parsed = tryParseBinFileAt(raw, pos);
      if (parsed?.bin && acceptBin && !acceptBin(parsed.bin)) {
        // Keep the original tag in the plain span, without re-serializing its metadata.
        pos = parsed.end;
        continue;
      }
    }
    if (!parsed) {
      pos++;
      continue;
    }
    if (pos > plainStart) {
      parts.push({ text: utf8Decoder.decode(raw.subarray(plainStart, pos)) });
    }
    const { end, ...part } = parsed;
    parts.push(part);
    pos = end;
    plainStart = pos;
  }
  if (plainStart < raw.length) {
    parts.push({ text: utf8Decoder.decode(raw.subarray(plainStart, raw.length)) });
  }
  return parts;
}

/** Parses <textfile> blocks while respecting opaque <textref> envelopes. */
export function parseTextFiles(text: string): ParsedTextFile[] {
  const out: ParsedTextFile[] = [];
  for (const part of parseTextBlocks(text)) {
    if (part.file) out.push(part.file);
  }
  return out;
}

function formatTextFileRaw(tf: ParsedTextFile): string {
  const nameAttr = tf.name ? ` name="${tf.name}"` : "";
  return `<textfile id="#${tf.n}" bytes="${tf.bytes}" lines="${tf.lines}" preview="${tf.previewBytes}"${nameAttr} path="${tf.path}">${tf.preview}</textfile>`;
}

/**
 * Strip inline refs, accepted text files and binary files belonging to rid.
 * Without a session ID, all binary tags stay literal.
 */
export function stripTextBlocks(
  text: string,
  acceptFile: (tf: ParsedTextFile) => boolean = (tf) => tf.attachmentName !== "",
  rid?: string,
): { text: string; refs: ParsedTextRef[]; files: ParsedTextFile[]; bins?: ParsedBinFile[] } {
  const parts = scanTextBlocks(text, (bin) => isSessionBinFile(bin, rid));
  const refs: ParsedTextRef[] = [];
  const files: ParsedTextFile[] = [];
  const bins: ParsedBinFile[] = [];
  let kept = "";
  for (const part of parts) {
    if (part.ref) {
      refs.push(part.ref);
      continue;
    }
    if (part.bin) {
      bins.push(part.bin);
      continue;
    }
    if (part.file) {
      if (acceptFile(part.file)) {
        files.push(part.file);
        continue;
      }
      const literal = formatTextFileRaw(part.file);
      kept += literal;
      continue;
    }
    let seg = part.text ?? "";
    if (kept && kept.charAt(kept.length - 1) === "\n") {
      seg = seg.replace(/^\r?\n+/, "");
    }
    kept += seg;
  }
  if (refs.length === 0 && files.length === 0 && bins.length === 0) {
    return { text, refs: [], files: [] };
  }
  return {
    text: kept.replace(/^(?:\r?\n)+|(?:\r?\n)+$/g, ""),
    refs,
    files,
    ...(bins.length ? { bins } : {}),
  };
}

/** Skips a valid byte-framed <textfile ...>...</textfile> at UTF-16 offset start. */
export function skipTextFile(s: string, start: number): number {
  if (!s || s.slice(start, start + 10) !== "<textfile ") return -1;
  const gt = s.indexOf(">", start + 10);
  if (gt < 0 || gt - start > 4096) return -1;
  const header = s.slice(start, gt + 1);
  const m = TEXTFILE_HEADER_RE.exec(header);
  if (!m) return -1;
  if (m[5] && utf8ByteLength(m[5]) > TEXTFILE_NAME_MAX_BYTES) return -1;
  const targetBytes = Number(m[4]);
  if (!Number.isFinite(targetBytes) || targetBytes < 0) return -1;
  let pos = gt + 1;
  let bytes = 0;
  while (bytes < targetBytes && pos < s.length) {
    const code = s.charCodeAt(pos);
    if (code <= 0x7f) {
      bytes += 1;
      pos += 1;
    } else if (code <= 0x7ff) {
      bytes += 2;
      pos += 1;
    } else if (
      code >= 0xd800 &&
      code <= 0xdbff &&
      pos + 1 < s.length &&
      s.charCodeAt(pos + 1) >= 0xdc00 &&
      s.charCodeAt(pos + 1) <= 0xdfff
    ) {
      bytes += 4;
      pos += 2;
    } else {
      bytes += 3;
      pos += 1;
    }
  }
  if (bytes !== targetBytes || s.slice(pos, pos + 11) !== "</textfile>") {
    return -1;
  }
  return pos + 11;
}

function serializeTextRefBlock(ref: InlineTextCandidate): string {
  const body = String(ref.body ?? "");
  return `<textref id="#${ref.n}" bytes="${utf8ByteLength(body)}">${body}</textref>`;
}

function measureSendBytes(
  proseText: string,
  extraBytes: number,
  keptInline: readonly InlineTextCandidate[],
  fileCount: number,
  blockReserve: number,
): number {
  let serialized = proseText;
  if (keptInline.length > 0) {
    const blocks = [...keptInline]
      .sort((a, b) => a.n - b.n)
      .map(serializeTextRefBlock)
      .join("\n\n");
    serialized = proseText ? `${proseText}\n\n${blocks}` : blocks;
  }
  return utf8ByteLength(serialized.trim()) + extraBytes + fileCount * blockReserve;
}

/**
 * Plans send-time inline-vs-file-backed budgeting for (1966)=a:
 * promotes the largest inline <textref> bodies to file-backed attachments
 * (swapping each inline block for one 4096-byte reserve) until the total
 * fits in 64 KiB, enforcing the shared 8-attachment slot limit before posting.
 */
export function planSendTextBudget(input: SendTextBudgetInput): SendTextBudgetResult {
  const maxBytes = input.maxBytes ?? TEXTFILE_INLINE_CAP_BYTES;
  const blockReserve = input.blockReserve ?? TEXTFILE_BLOCK_RESERVE;
  const maxAttachments = input.maxAttachments ?? TEXTFILE_MAX_ATTACHMENTS;
  let extraBytes = 0;
  for (const m of input.mentions ?? []) {
    extraBytes += utf8ByteLength(String(m || "").trim());
  }
  for (const r of input.closeReasons ?? []) {
    extraBytes += utf8ByteLength(String(r || "").trim());
  }

  const kept: InlineTextCandidate[] = [...input.inlineRefs];
  const promoted: InlineTextCandidate[] = [];
  let totalBytes = measureSendBytes(
    input.proseText,
    extraBytes,
    kept,
    input.existingFileCount,
    blockReserve,
  );

  if (input.imageCount + input.existingFileCount > maxAttachments) {
    return { ok: false, reason: "slots", bytes: totalBytes, maxBytes, maxAttachments };
  }

  while (totalBytes > maxBytes && kept.length > 0) {
    // Pick the largest inline body (tie-break by smallest n for determinism).
    let bestIdx = 0;
    let bestBytes = utf8ByteLength(serializeTextRefBlock(kept[0]!));
    for (let i = 1; i < kept.length; i++) {
      const candBytes = utf8ByteLength(serializeTextRefBlock(kept[i]!));
      if (candBytes > bestBytes || (candBytes === bestBytes && kept[i]!.n < kept[bestIdx]!.n)) {
        bestIdx = i;
        bestBytes = candBytes;
      }
    }
    const candidate = kept[bestIdx]!;
    const trialKept = kept.filter((_, idx) => idx !== bestIdx);
    const trialBytes = measureSendBytes(
      input.proseText,
      extraBytes,
      trialKept,
      input.existingFileCount + promoted.length + 1,
      blockReserve,
    );
    // Stop if promoting the largest remaining inline ref does not reduce budget.
    if (trialBytes >= totalBytes) {
      break;
    }
    if (input.imageCount + input.existingFileCount + promoted.length + 1 > maxAttachments) {
      return { ok: false, reason: "slots", bytes: totalBytes, maxBytes, maxAttachments };
    }
    kept.splice(bestIdx, 1);
    promoted.push(candidate);
    totalBytes = trialBytes;
  }

  if (totalBytes > maxBytes) {
    return { ok: false, reason: "overcap", bytes: totalBytes, maxBytes, maxAttachments };
  }
  return {
    ok: true,
    keptInline: kept.sort((a, b) => a.n - b.n),
    promoted: promoted.sort((a, b) => a.n - b.n),
    bytes: totalBytes,
  };
}
