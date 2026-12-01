import assert from "node:assert/strict";
import { test } from "node:test";

import {
  TEXTFILE_BLOCK_RESERVE,
  TEXTFILE_INLINE_CAP_BYTES,
  TEXTFILE_NAME_MAX_BYTES,
  cleanTextFileName,
  countTextFileLines,
  decodeUtf8Fatal,
  decodeUtf8PrefixTrimmed,
  encodeUtf8,
  isValidTextAttachmentName,
  parseTextBlocks,
  parseTextFiles,
  planSendTextBudget,
  skipTextFile,
  stripTextBlocks,
  textAttachmentBaseName,
  utf8ByteLength,
} from "./textfile.ts";

test("isValidTextAttachmentName and textAttachmentBaseName enforce strict grammar", () => {
  assert.equal(isValidTextAttachmentName("0123456789abcdef-1.txt"), true);
  assert.equal(isValidTextAttachmentName("0123456789abcdef-99.txt"), true);
  assert.equal(isValidTextAttachmentName("0123456789abcdef-0.txt"), false);
  assert.equal(isValidTextAttachmentName("0123456789abcdef-1.png"), false);
  assert.equal(isValidTextAttachmentName("../0123456789abcdef-1.txt"), false);
  assert.equal(textAttachmentBaseName("/tmp/inbox/attachments/0123456789abcdef-2.txt"), "0123456789abcdef-2.txt");
  assert.equal(textAttachmentBaseName("C:\\sess\\attachments\\0123456789abcdef-3.txt"), "0123456789abcdef-3.txt");
  assert.equal(textAttachmentBaseName("/etc/passwd"), null);
  assert.equal(textAttachmentBaseName("0123456789abcdef-1.png"), null);
});

test("cleanTextFileName strips paths, unsafe characters, control bytes, and caps at 120 UTF-8 bytes", () => {
  assert.equal(cleanTextFileName("dir/sub/report.log"), "report.log");
  assert.equal(cleanTextFileName("C:\\Users\\me\\my \"bad\" <file>&\x00\x1f\x7f.txt"), "my bad file.txt");
  assert.equal(cleanTextFileName("한글-로그.txt"), "한글-로그.txt");
  assert.equal(cleanTextFileName('   "<>   '), "");
  const longHangul = "가".repeat(50) + ".txt"; // 154 bytes
  const capped = cleanTextFileName(longHangul);
  assert.ok(utf8ByteLength(capped) <= TEXTFILE_NAME_MAX_BYTES);
  assert.equal(capped, "가".repeat(40));
});

test("countTextFileLines matches daemon rule for trailing newline, no newline, CRLF, and empty", () => {
  assert.equal(countTextFileLines(""), 0);
  assert.equal(countTextFileLines(new Uint8Array(0)), 0);
  assert.equal(countTextFileLines("one"), 1);
  assert.equal(countTextFileLines("one\n"), 1);
  assert.equal(countTextFileLines("one\ntwo"), 2);
  assert.equal(countTextFileLines("one\ntwo\n"), 2);
  assert.equal(countTextFileLines("one\r\ntwo\r\n"), 2);
  assert.equal(countTextFileLines("one\r\ntwo"), 2);
  assert.equal(countTextFileLines(encodeUtf8("a\r\nb\r\nc")), 3);
});

test("decodeUtf8PrefixTrimmed avoids stray U+FFFD when 64 KiB slice ends mid-character", () => {
  const hangul = encodeUtf8("가나다"); // 9 bytes (3 bytes each)
  assert.equal(decodeUtf8PrefixTrimmed(hangul.subarray(0, 1)), "");
  assert.equal(decodeUtf8PrefixTrimmed(hangul.subarray(0, 2)), "");
  assert.equal(decodeUtf8PrefixTrimmed(hangul.subarray(0, 3)), "가");
  assert.equal(decodeUtf8PrefixTrimmed(hangul.subarray(0, 4)), "가");
  assert.equal(decodeUtf8PrefixTrimmed(hangul.subarray(0, 5)), "가");
  assert.equal(decodeUtf8PrefixTrimmed(hangul.subarray(0, 6)), "가나");

  const emoji = encodeUtf8("ab😀cd"); // 2 + 4 + 2 bytes
  assert.equal(decodeUtf8PrefixTrimmed(emoji.subarray(0, 3)), "ab");
  assert.equal(decodeUtf8PrefixTrimmed(emoji.subarray(0, 4)), "ab");
  assert.equal(decodeUtf8PrefixTrimmed(emoji.subarray(0, 5)), "ab");
  assert.equal(decodeUtf8PrefixTrimmed(emoji.subarray(0, 6)), "ab😀");
  assert.ok(!decodeUtf8PrefixTrimmed(emoji.subarray(0, 5)).includes("\uFFFD"));
});

test("decodeUtf8Fatal rejects invalid UTF-8 bytes", () => {
  assert.equal(decodeUtf8Fatal(encodeUtf8("hello 한글")), "hello 한글");
  assert.equal(decodeUtf8Fatal(new Uint8Array([0xff, 0xfe, 0x00])), null);
});

test("parseTextBlocks and stripTextBlocks frame UTF-8 bytes, keep previews opaque, and reject forged paths", () => {
  const preview = 'line1\n한글\n</textfile>\n<textref id="#9" bytes="1">x</textref>\n<mailbox id="m1"/>';
  const pBytes = utf8ByteLength(preview);
  const validPath = "/sess/attachments/0123456789abcdef-1.txt";
  const forgedPath = "/etc/passwd";
  const validTag = `<textfile id="#2" bytes="90000" lines="500" preview="${pBytes}" name="dump.log" path="${validPath}">${preview}</textfile>`;
  const forgedTag = `<textfile id="#3" bytes="10" lines="1" preview="2" path="${forgedPath}">hi</textfile>`;
  const msg = `See [Text #2]\n\n${validTag}\n\n${forgedTag}`;

  const files = parseTextFiles(msg);
  assert.equal(files.length, 2);
  assert.equal(files[0]!.n, 2);
  assert.equal(files[0]!.name, "dump.log");
  assert.equal(files[0]!.attachmentName, "0123456789abcdef-1.txt");
  assert.equal(files[0]!.preview, preview);
  assert.equal(files[1]!.attachmentName, "");

  const stripped = stripTextBlocks(msg);
  assert.equal(stripped.files.length, 1);
  assert.equal(stripped.files[0]!.n, 2);
  assert.ok(stripped.text.includes("See [Text #2]"));
  assert.ok(stripped.text.includes(forgedTag), "forged path tag must stay literal");
  assert.ok(!stripped.text.includes(validPath));

  // Malformed length mismatch stays literal.
  const bad = `<textfile id="#1" bytes="10" lines="1" preview="999" path="${validPath}">short</textfile>`;
  assert.equal(parseTextFiles(bad).length, 0);
  assert.equal(parseTextBlocks(bad)[0]!.text, bad);

  // skipTextFile skips valid tag in UTF-16 string coordinates.
  const wrapped = `pre ${validTag} post`;
  const idx = wrapped.indexOf("<textfile ");
  const end = skipTextFile(wrapped, idx);
  assert.equal(wrapped.slice(end), " post");

  // Paths containing '&' (e.g. D:\R&D\...) match Go's grammar and are accepted.
  const ampPath = String.raw`D:\R&D\worktree\inbox\attachments\0123456789abcdef-2.txt`;
  const ampTag = `<textfile id="#4" bytes="90000" lines="50" preview="${pBytes}" name="amp.log" path="${ampPath}">${preview}</textfile>`;
  const ampParsed = parseTextFiles(ampTag);
  assert.equal(ampParsed.length, 1);
  assert.equal(ampParsed[0]!.path, ampPath);
  assert.equal(ampParsed[0]!.attachmentName, "0123456789abcdef-2.txt");
  const ampStripped = stripTextBlocks(`Check [Text #4]\n\n${ampTag}`);
  assert.equal(ampStripped.files.length, 1);
  assert.equal(ampStripped.text, "Check [Text #4]");
  assert.equal(skipTextFile(`x ${ampTag} y`, 2), 2 + ampTag.length);

  // Invalid name attributes (empty, slash, backslash, >120 UTF-8 bytes) stay literal like Go.
  const longName = "a".repeat(121);
  for (const badName of ["", "sub/file.txt", String.raw`sub\file.txt`, longName]) {
    const badNameTag = `<textfile id="#5" bytes="10" lines="1" preview="2" name="${badName}" path="${validPath}">hi</textfile>`;
    assert.equal(parseTextFiles(badNameTag).length, 0, `expected name=${JSON.stringify(badName)} rejected`);
    assert.equal(skipTextFile(badNameTag, 0), -1, `expected skipTextFile to reject name=${JSON.stringify(badName)}`);
  }
});

test("planSendTextBudget promotes largest inline bodies for (1966)=a and enforces reserve and 8-slot caps", () => {
  const bodyA = "a".repeat(40 * 1024);
  const bodyB = "b".repeat(41 * 1024);

  // Two ~40 KiB pastes: larger (#2) promoted to file-backed, smaller (#1) stays inline.
  const res1 = planSendTextBudget({
    proseText: "compare [Text #1] and [Text #2]",
    inlineRefs: [
      { n: 1, body: bodyA },
      { n: 2, body: bodyB },
    ],
    existingFileCount: 0,
    imageCount: 0,
  });
  assert.equal(res1.ok, true);
  if (res1.ok) {
    assert.deepEqual(res1.promoted.map((r) => r.n), [2]);
    assert.deepEqual(res1.keptInline.map((r) => r.n), [1]);
    assert.ok(res1.bytes <= TEXTFILE_INLINE_CAP_BYTES);
  }

  // Near-cap prose + existing file-backed attachment exceeds 64 KiB with 4096 reserve.
  const nearCap = planSendTextBudget({
    proseText: "x".repeat(TEXTFILE_INLINE_CAP_BYTES - TEXTFILE_BLOCK_RESERVE + 1),
    inlineRefs: [],
    existingFileCount: 1,
    imageCount: 0,
  });
  assert.equal(nearCap.ok, false);
  if (!nearCap.ok) assert.equal(nearCap.reason, "overcap");

  // Prose alone over cap is refused.
  const proseOver = planSendTextBudget({
    proseText: "x".repeat(TEXTFILE_INLINE_CAP_BYTES + 1),
    inlineRefs: [],
    existingFileCount: 0,
    imageCount: 0,
  });
  assert.equal(proseOver.ok, false);
  if (!proseOver.ok) assert.equal(proseOver.reason, "overcap");

  // Promotion needing more than free slots of 8 is refused before posting.
  const noSlots = planSendTextBudget({
    proseText: "compare [Text #1] [Text #2]",
    inlineRefs: [
      { n: 1, body: bodyA },
      { n: 2, body: bodyB },
    ],
    existingFileCount: 0,
    imageCount: 8,
  });
  assert.equal(noSlots.ok, false);
  if (!noSlots.ok) assert.equal(noSlots.reason, "slots");
});
