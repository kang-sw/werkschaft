import assert from "node:assert/strict";
import { test } from "node:test";

import {
  classifyDroppedFile,
  isAbsoluteFilePath,
  isValidBinaryAttachmentName,
  parseTextBlocks,
  planSendTextBudget,
  renumberDraftMarkers,
  skipBinFile,
  stripTextBlocks,
  utf8ByteLength,
} from "./textfile.ts";

const ref = "0123456789abcdef-1.bin";
const path = "/cache/dashboard/sessions/abc123/inbox/attachments/" + ref;
const tag = '<file id="#7" bytes="3" name="도면.zip" path="/cache/dashboard/sessions/abc123/inbox/attachments/0123456789abcdef-1.bin"/>';
const bin = { n: 7, bytes: 3, name: "도면.zip", path, attachmentName: ref };

test("Go binary tag fixture has a byte-framed parser and a UTF-16 skip cursor", () => {
  const prefix = "😀 [File #7]\n\n";
  const message = prefix + tag + "끝";
  assert.deepEqual(parseTextBlocks(message), [{ text: prefix }, { bin }, { text: "끝" }]);
  assert.equal(skipBinFile(message, prefix.length), prefix.length + tag.length);
  assert.equal(skipBinFile(message, utf8ByteLength(prefix)), -1);
  assert.deepEqual(stripTextBlocks(prefix + tag, undefined, "abc123"), {
    text: prefix.trim(), refs: [], files: [], bins: [bin],
  });
  const nameless = tag.replace(' name="도면.zip"', "").replace("#7", "#9999").replace('bytes="3"', 'bytes="0"');
  assert.deepEqual(parseTextBlocks(nameless), [{ bin: { ...bin, n: 9999, bytes: 0, name: "" } }]);
});

test("truncated, reordered, noncanonical and overlong file tags remain literal", () => {
  const maxName = "한".repeat(40);
  const longTag = tag.replace(path, "/" + "x".repeat(4094 - utf8ByteLength(tag) + path.length - 1));
  assert.equal(utf8ByteLength(longTag), 4094);
  for (const valid of [longTag, tag.replace("도면.zip", maxName), tag.replace('"3"', '"9223372036854775807"')]) {
    assert.ok(parseTextBlocks(valid)[0]?.bin);
    assert.equal(skipBinFile(valid, 0), valid.length);
  }
  for (const invalid of [
    tag.slice(0, -1), tag.replace("/>", "></file>"), tag.replace('id="#7" bytes="3"', 'bytes="3" id="#7"'),
    ...["#0", "#07", "#10000", "-7"].map((n) => tag.replace("#7", n)),
    ...["03", "-1", "3.0", "9223372036854775808"].map((n) => tag.replace('"3"', '"' + n + '"')),
    ...["", "dir/a", "dir\\a", "bad&", "bad\n", "bad\0", maxName + "x"].map((s) => tag.replace("도면.zip", s)),
    tag.replace(path, ""), tag.replace(path, path + "\n"), longTag.replace('path="/', 'path="/x'),
  ]) {
    assert.equal(skipBinFile(invalid, 0), -1, invalid);
    assert.deepEqual(parseTextBlocks(invalid + tag), [{ text: invalid }, { bin }]);
    assert.deepEqual(stripTextBlocks(invalid, undefined, "abc123"), { text: invalid, refs: [], files: [] });
  }
});

test("a syntactically valid tag needs a canonical session suffix before it can become a ref", () => {
  for (const allowed of [ref, ref.replace("-1", "-99")]) assert.ok(isValidBinaryAttachmentName(allowed));
  for (const bad of ["../" + ref, ref.toUpperCase(), ref.slice(1), ref + ".txt", ref.replace("-1", "-01"),
    ref.replace("-1", "-0"), ref.replace("-1", "-100")]) {
    assert.equal(isValidBinaryAttachmentName(bad), false, bad);
  }
  const win = "D:\\R&D\\sessions\\abc123\\inbox\\attachments\\" + ref;
  const unc = "\\\\host\\share\\sessions\\abc123\\inbox\\attachments\\" + ref;
  for (const local of [path, win, unc]) {
    assert.ok(isAbsoluteFilePath(local));
    assert.deepEqual(stripTextBlocks(tag.replace(path, local), undefined, "abc123").bins, [{ ...bin, path: local }]);
  }
  for (const other of [undefined, "", "abc", "ABC123", "other"]) {
    assert.equal(stripTextBlocks(tag, undefined, other).text, tag);
  }
  for (const forged of [
    path.slice(1), "/tmp/" + ref, path.replace("sessions/", "other/"), path.replace("abc123", "abc1234"),
    path.replace("inbox/", ""), path.replace("attachments", "elsewhere"), path.replace("/cache/", "/cache/../"),
    path.replace("/cache/", "/cache/./"), path.replace("/cache/", "/cache//"), path.replace("inbox/", "inbox\\"),
    path.replace(ref, ref + ".txt"), "//host/sessions/abc123/inbox/attachments/" + ref,
  ]) {
    const literal = tag.replace(path, forged);
    assert.deepEqual(stripTextBlocks("pre " + literal + " post\n\n" + tag, undefined, "abc123"), {
      text: "pre " + literal + " post", refs: [], files: [], bins: [bin],
    });
  }
});

test("binary tags inside textref bodies and textfile previews are opaque", () => {
  const body = "문서 😀 " + tag, len = utf8ByteLength(body);
  const inline = '<textref id="#7" bytes="' + len + '">' + body + "</textref>";
  const file = '<textfile id="#8" bytes="999" lines="1" preview="' + len +
    '" path="/tmp/0123456789abcdef-2.txt">' + body + "</textfile>";
  const blocks = stripTextBlocks("look\n\n" + inline + "\n\n" + file + "\n\n" + tag, undefined, "abc123");
  assert.equal(blocks.text, "look");
  assert.equal(blocks.refs[0]?.body, body);
  assert.equal(blocks.files[0]?.preview, body);
  assert.deepEqual(blocks.bins, [bin]);
});

const probe = 64 * 1024;
const limit = 10 * 1024 * 1024;
const read = async (blob: Blob) => new Uint8Array(await blob.arrayBuffer());

test("oversized files bypass slicing and reading even with an unusable bridge result", async () => {
  const file = new Blob();
  Object.defineProperty(file, "size", { value: limit + 1 });
  file.slice = () => assert.fail("oversized slice");
  const neverRead = async () => assert.fail("oversized read");
  for (const local of [path, "C:\\자료 폴더\\x.zip", "C:/a.zip", "\\\\host\\share\\x.zip"]) {
    assert.deepEqual(await classifyDroppedFile(file, local, neverRead), { kind: "path", path: local });
  }
  for (const bad of [null, undefined, "", "x.bin", "C:x", "/tmp/", "\\\\server\\share", "/a\nb", "/a\0b", "file:///x"]) {
    assert.equal(isAbsoluteFilePath(bad), false);
    assert.deepEqual(await classifyDroppedFile(file, bad, neverRead), { kind: "big" });
  }
});

test("exactly 10 MiB reads a disjoint 64 KiB head and tail and finds a final NUL", async () => {
  const bytes = new Uint8Array(limit).fill(65);
  bytes[limit - 1] = 0;
  const sizes: number[] = [];
  const result = await classifyDroppedFile(new Blob([bytes]), null, async (part) => {
    sizes.push(part.size);
    return read(part);
  });
  assert.deepEqual(sizes, [probe, limit - probe]);
  assert.deepEqual(result, { kind: "binary" });
});

test("head NUL or invalid UTF-8 stops early, tail errors still classify as binary", async () => {
  for (const [offset, octet] of [[0, 0], [probe - 1, 0], [probe, 0], [probe + 7, 0],
    [probe - 1, 0xff], [probe, 0xff], [probe + 7, 0xea]] as const) {
    const bytes = new Uint8Array(probe + 8).fill(65);
    bytes[offset] = octet;
    for (const local of [null, path]) {
      const sizes: number[] = [];
      const result = await classifyDroppedFile(new Blob([bytes]), local, async (part) => {
        sizes.push(part.size);
        return read(part);
      });
      assert.deepEqual(sizes, offset < probe ? [probe] : [probe, 8]);
      assert.deepEqual(result, local ? { kind: "path", path } : { kind: "binary" });
    }
  }
});

test("split UTF-8 retains one to three pending bytes, keeps an interior BOM, and flushes at EOF", async () => {
  for (const pending of [1, 2, 3]) {
    const head = "a".repeat(probe - pending);
    const text = head + "😀한글";
    const file = new Blob([text]);
    const result = await classifyDroppedFile(file, path, read);
    assert.equal(result.kind, "text");
    assert.equal(result.text, text);
    assert.deepEqual(result.bytes, await read(file));
    const truncated = file.slice(0, probe);
    assert.deepEqual(await classifyDroppedFile(truncated, null, read), { kind: "binary" });
    assert.deepEqual(await classifyDroppedFile(new Blob([truncated, "a"]), null, read), { kind: "binary" });
  }
  const content = "z".repeat(probe - 3) + "\ufeffok";
  const result = await classifyDroppedFile(new Blob(["\ufeff", content]), null, read);
  assert.equal(result.kind, "text");
  assert.equal(result.text, content);
});

test("probe and tail read failures or short reads reject even with a path", async () => {
  const file = new Blob(["x".repeat(probe + 4)]);
  for (const local of [null, path]) {
    for (const size of [probe, 4]) {
      await assert.rejects(classifyDroppedFile(file, local, async (part) => {
        if (part.size === size) throw new Error("disk error");
        return read(part);
      }), /disk error/);
      await assert.rejects(classifyDroppedFile(file, local, (part) =>
        read(part.size === size ? part.slice(1) : part)), /Incomplete file read/);
    }
  }
});

test("file reserves count before inline promotion and promotion needs a free slot", () => {
  const input = {
    proseText: "a".repeat(65536 - 3 * 4096), inlineRefs: [{ n: 1, body: "x".repeat(4096) }],
    existingFileCount: 2, imageCount: 5,
  };
  const exact = planSendTextBudget(input);
  assert.ok(exact.ok);
  assert.equal(exact.bytes, 65536);
  assert.deepEqual(exact.promoted, input.inlineRefs);
  const over = planSendTextBudget({ ...input, proseText: input.proseText + "x" });
  assert.ok(!over.ok);
  assert.equal(over.reason, "overcap");
  const full = planSendTextBudget({ ...input, imageCount: 6 });
  assert.ok(!full.ok);
  assert.equal(full.reason, "slots");
});

const scanFiles: Parameters<typeof renumberDraftMarkers>[1] =
  (text, visit) => text.replace(/\[File #(\d+)\]/g, visit);

function span(text: string, part: string) {
  const start = text.indexOf(part);
  assert.ok(start >= 0);
  return { start, end: start + part.length };
}

test("draft renumbering moves UTF-16 ranges through expanding and shrinking file markers", () => {
  const anchor = "📦 [File #9]", updated = "📦 [File #123]";
  const protectedText = "[capture:🖼️ [File #9]]";
  const text = "😀 " + anchor + " " + protectedText + " @한 [File #9999] 🚀 @end";
  const expected = "😀 " + updated + " " + protectedText + " @한 [File #2] 🚀 @end";
  const capture = { kind: "capture", key: "window", payload: {
    anchor: protectedText, capture: { card: "window", note: "keep [File #9]" },
  } };
  const draft = {
    text, sel: [text.indexOf("9]"), text.indexOf("9999]") + 3],
    mentions: [
      { ...span(text, "@한 [File #9999]"), text: "@한 [File #9999]", topic: "docs" },
      { ...span(text, "@end"), text: "@end", key: "last" },
    ],
    capsules: [
      { ...span(text, anchor), kind: "pick", key: "p", payload: { anchor, selector: "h1" } },
      { ...span(text, protectedText), ...capture },
    ],
    binFiles: [{ n: 9, name: "도면.zip" }], voiceInput: true,
  };
  const before = structuredClone(draft);
  const seen: number[] = [];
  const result = renumberDraftMarkers(draft, scanFiles, (_mark, n) => {
    seen.push(n);
    return n === 9 ? "[File #123]" : "[File #2]";
  });
  assert.deepEqual(seen, [9, 9999]);
  assert.deepEqual(result, {
    ...before, text: expected,
    // Keep the interior offset on expansion, clamp to the end on shrink.
    sel: [expected.indexOf("123]"), expected.indexOf(" 🚀")],
    mentions: [
      { ...span(expected, "@한 [File #2]"), text: "@한 [File #2]", topic: "docs" },
      { ...span(expected, "@end"), text: "@end", key: "last" },
    ],
    capsules: [
      { ...span(expected, updated), kind: "pick", key: "p", payload: { anchor: updated, selector: "h1" } },
      { ...span(expected, protectedText), ...capture },
    ],
  });
  assert.deepEqual(draft, before);
});

test("an unchanged marker or a protected capture alone retains draft identity", () => {
  const text = "🎞 [File #9]";
  const draft = { text, sel: [0, text.length], voiceInput: true };
  assert.strictEqual(renumberDraftMarkers(draft, scanFiles, mark => mark), draft);
  const protectedDraft = { ...draft, capsules: [{ kind: "capture", start: 0, end: text.length }] };
  assert.strictEqual(renumberDraftMarkers(protectedDraft, scanFiles, () => assert.fail("capture edit")), protectedDraft);
});
