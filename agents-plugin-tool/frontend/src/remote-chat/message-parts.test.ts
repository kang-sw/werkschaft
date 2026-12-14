import assert from "node:assert/strict";
import test from "node:test";
import { splitMessageParts } from "./message-parts.ts";

test("empty and whitespace-only inputs yield no parts; no-op messages preserve original text unchanged", () => {
  assert.deepEqual(splitMessageParts(""), []);
  assert.deepEqual(splitMessageParts("   \r\n\t \n "), []);
  assert.deepEqual(splitMessageParts(" \r\n\t\n<ws:split/>"), []);

  const unchanged = "\n  one\n\n two  \n";
  assert.deepEqual(splitMessageParts(unchanged), [{ kind: "prose", text: unchanged }]);
  assert.deepEqual(splitMessageParts("one <ws:split/> two"), [{ kind: "prose", text: "one <ws:split/> two" }]);
  assert.deepEqual(splitMessageParts("one\n\\<ws:split/>\ntwo"), [{ kind: "prose", text: "one\n\\<ws:split/>\ntwo" }]);
});

test("standalone <ws:split/> splits prose and handles 0-3 space indents, trailing whitespace, and 4-space/tab code indents", () => {
  assert.deepEqual(splitMessageParts("one\r\n   <ws:split/> \t\r\ntwo"), [
    { kind: "prose", text: "one" },
    { kind: "prose", text: "two" },
  ]);
  assert.deepEqual(splitMessageParts("one\n<ws:split/>\n    code\n  <ws:split/>  \nend  "), [
    { kind: "prose", text: "one" },
    { kind: "prose", text: "    code" },
    { kind: "prose", text: "end  " },
  ]);
  // 4+ spaces or leading tab is an indented code line, not a split tag.
  assert.deepEqual(splitMessageParts("    <ws:split/>\n\t<ws:split/>"), [
    { kind: "prose", text: "    <ws:split/>\n\t<ws:split/>" },
  ]);
});

test("empty prose parts and leading/trailing blank lines around splits are dropped/trimmed", () => {
  assert.deepEqual(splitMessageParts("<ws:split/>\n \n<ws:split/>\n\tone\n<ws:split/>\n<ws:split/>"), [
    { kind: "prose", text: "\tone" },
  ]);
  assert.deepEqual(splitMessageParts("\n\nfirst\n\n<ws:split/>\n\nsecond\n\n"), [
    { kind: "prose", text: "first" },
    { kind: "prose", text: "second" },
  ]);
});

test("<ws:split/> inside backtick and tilde fences is ignored until matching same-char closing fence >= opening length", () => {
  const backtick = "````go\r\n```\r\n<ws:split/>\r\n`````\r\n<ws:split/>\r\nend";
  assert.deepEqual(splitMessageParts(backtick), [
    { kind: "prose", text: "````go\r\n```\r\n<ws:split/>\r\n`````" },
    { kind: "prose", text: "end" },
  ]);

  const tilde = "~~~lang\n```\n<ws:split/>\n   ~~~~  \n<ws:split/>\nend";
  assert.deepEqual(splitMessageParts(tilde), [
    { kind: "prose", text: "~~~lang\n```\n<ws:split/>\n   ~~~~  " },
    { kind: "prose", text: "end" },
  ]);

  const unclosed = "~~~\n<ws:split/>";
  assert.deepEqual(splitMessageParts(unclosed), [{ kind: "prose", text: unclosed }]);

  const listFence = "1) ~~~\n   <ws:split/>\n   ~~~\n<ws:split/>\nAfter";
  assert.deepEqual(splitMessageParts(listFence), [
    { kind: "prose", text: "1) ~~~\n   <ws:split/>\n   ~~~" },
    { kind: "prose", text: "After" },
  ]);
});

test("<ws:split/> inside inline code spans is treated as literal prose", () => {
  assert.deepEqual(splitMessageParts("`<ws:split/>`"), [{ kind: "prose", text: "`<ws:split/>`" }]);
  assert.deepEqual(splitMessageParts("before\n`<ws:split/>`\n<ws:split/>\nafter"), [
    { kind: "prose", text: "before\n`<ws:split/>`" },
    { kind: "prose", text: "after" },
  ]);
  for (const count of [1, 2, 3, 4]) {
    const ticks = "`".repeat(count);
    const span = `one ${ticks}\n<ws:split/>\nmiddle ${ticks}\`\n<ws:split/>\nend ${ticks}`;
    assert.deepEqual(splitMessageParts(`${span}\n<ws:split/>\ntwo`), [
      { kind: "prose", text: span },
      { kind: "prose", text: "two" },
    ]);
  }
});

test("top-level <ws:view> blocks at column 0 are extracted for single-line, multi-line, and same-line trailing prose", () => {
  assert.deepEqual(splitMessageParts("<ws:view><v:card>Hi</v:card></ws:view>"), [
    { kind: "view", source: "<ws:view><v:card>Hi</v:card></ws:view>" },
  ]);

  assert.deepEqual(splitMessageParts("Intro\n\n<ws:view state=\"tab=a\">\n<v:card>`</v:card>\n</ws:view>\n\nOutro"), [
    { kind: "prose", text: "Intro" },
    { kind: "view", source: "<ws:view state=\"tab=a\">\n<v:card>`</v:card>\n</ws:view>" },
    { kind: "prose", text: "Outro" },
  ]);

  assert.deepEqual(splitMessageParts("<ws:view><v:card>A</v:card></ws:view> trailing prose\nNext line"), [
    { kind: "view", source: "<ws:view><v:card>A</v:card></ws:view>" },
    { kind: "prose", text: " trailing prose\nNext line" },
  ]);

  assert.deepEqual(splitMessageParts("<WS:VIEW\n  state=\"a=1\">\n<ws:split/>\n</WS:VIEW >\n<ws:split/>\nTail"), [
    { kind: "view", source: "<WS:VIEW\n  state=\"a=1\">\n<ws:split/>\n</WS:VIEW >" },
    { kind: "prose", text: "Tail" },
  ]);
});

test("<ws:view> inside fenced code or not at column 0 stays prose", () => {
  const fencedBacktick = "```xml\n<ws:view><v:card/></ws:view>\n```\n<ws:split/>\nAfter";
  assert.deepEqual(splitMessageParts(fencedBacktick), [
    { kind: "prose", text: "```xml\n<ws:view><v:card/></ws:view>\n```" },
    { kind: "prose", text: "After" },
  ]);

  const fencedTilde = "~~~\n<ws:view>\n<v:card/>\n</ws:view>\n~~~";
  assert.deepEqual(splitMessageParts(fencedTilde), [{ kind: "prose", text: fencedTilde }]);

  const indented = "  <ws:view>\n<ws:split/>\n</ws:view>";
  assert.deepEqual(splitMessageParts(indented), [
    { kind: "prose", text: "  <ws:view>" },
    { kind: "prose", text: "</ws:view>" },
  ]);

  const midLine = "Example: <ws:view><v:card/></ws:view>";
  assert.deepEqual(splitMessageParts(midLine), [{ kind: "prose", text: midLine }]);
});

test("unterminated <ws:view> stays prose and protects contained <ws:split/>", () => {
  const solo = "Before\n<ws:view>\n<v:card>\n<ws:split/>\nstill inside";
  assert.deepEqual(splitMessageParts(solo), [{ kind: "prose", text: solo }]);

  const afterSplit = "Before\n<ws:split/>\n<ws:view>\n<v:card>\n<ws:split/>\nstill inside";
  assert.deepEqual(splitMessageParts(afterSplit), [
    { kind: "prose", text: "Before" },
    { kind: "prose", text: "<ws:view>\n<v:card>\n<ws:split/>\nstill inside" },
  ]);
});

test("mixed prose, <ws:view>, and <ws:split/> preserve exact ordering and keep splits inside views", () => {
  const input = [
    "Part 1",
    "<ws:split/>",
    "Part 2",
    "",
    "<ws:view>",
    "<v:card>",
    "<ws:split/>",
    "</v:card>",
    "</ws:view>",
    "<ws:view><v:metric value=\"1\"/></ws:view>",
    "",
    "<ws:split/>",
    "Part 3",
  ].join("\n");

  assert.deepEqual(splitMessageParts(input), [
    { kind: "prose", text: "Part 1" },
    { kind: "prose", text: "Part 2" },
    { kind: "view", source: "<ws:view>\n<v:card>\n<ws:split/>\n</v:card>\n</ws:view>" },
    { kind: "view", source: "<ws:view><v:metric value=\"1\"/></ws:view>" },
    { kind: "prose", text: "Part 3" },
  ]);
});
