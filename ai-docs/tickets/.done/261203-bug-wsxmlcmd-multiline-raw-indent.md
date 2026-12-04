---
title: "wsxmlcmd 멀티라인 <prefix:raw> 앞뒤 XML 들여쓰기 공백 보존 버그 수정"
completed: 2026-12-03
---

# wsxmlcmd: Strip Multiline XML Indentation Around `<prefix:raw>`

## Context

When a caller formats multi-line XML commands with standard indentation before `<prefix:raw>` — for example:

```xml
<wb:panel name="example" recap="...">
    <wb:raw><ws:view>
<v:article title="...">
...
```

`internal/wsxmlcmd/wsxmlcmd.go` (`joinBody`, lines 1017–1024; `stripLeadingNewline`, lines 1053–1058) strips only a single leading `\r\n` or `\n` from the first non-raw text segment and leaves the horizontal indentation (`"    "`) prepended to the raw content. `internal/wswhiteboard/entries.go:216,315` stores `cmd.Body` verbatim without trimming, so the panel payload starts with `"    <ws:view>\n..."`.

Because `internal/wswhiteboard/ws_view.go:21,48-54` sets `CanAcceptIndentedLine() == false` and requires column-0 `^<ws:view(?:\s|>)`, 1–3 leading spaces silently fail `ws:view` detection and 4+ leading spaces cause goldmark to parse `<ws:view>` as an indented `<pre><code>` block, breaking the entire `<ws:view>` panel render. The same phantom leading indentation also corrupts indented Markdown tables/fences inside `<wb:raw>`.

## Decisions

- **(42)=a (Track B lightweight fix):** Fix in `internal/wsxmlcmd/wsxmlcmd.go` via Track B (`todo/` ticket executed directly by Main via lightweight `/lead-delegate` + unit tests + `tickets.close`).
- **Compatibility tier: T0.** No wire protocol, tool schema, or persisted data format change. Single-line intentional whitespace (e.g., `<wb:old>  <wb:raw>foo</wb:raw></wb:old>`) and all whitespace *inside* `<prefix:raw>...</prefix:raw>` remain untouched.

## Constraints

- Read `ai-docs/manuals/testing.md` and `ai-docs/manuals/release-compatibility.md` before editing under `agents-plugin-tool/internal/`.
- Never alter whitespace *inside* `<prefix:raw>...</prefix:raw>` or single-line whitespace not preceded by a newline (`\r?\n`).
- Follow w5090 verification policy: run targeted `go test ./internal/wsxmlcmd/... ./internal/wswhiteboard/...` on w5090 (no local `go test`).

## Phases

### Phase 1: Strip Pure Multiline XML-Indentation Boundary Segments Around `<prefix:raw>`

**Goal:** Ensure multi-line indented `<prefix:raw>` blocks do not inject phantom leading/trailing XML indentation spaces into decoded command bodies.

**Changes:**
- In `agents-plugin-tool/internal/wsxmlcmd/wsxmlcmd.go` (`joinBody` around lines 1015–1066):
  - When the first segment is a non-raw text segment immediately followed by a raw segment and consists solely of a leading newline plus horizontal whitespace (`^\r?\n[ \t]*$`), strip the entire indentation segment instead of stripping only the newline.
  - Symmetrically, when the last segment is a non-raw text segment immediately preceded by a raw segment and consists solely of a newline plus horizontal whitespace (`^\r?\n[ \t]*$`), strip the trailing XML-indentation segment before the closing element tag.
  - Keep single-line non-raw segments (no newline, e.g., `<wb:old>  <wb:raw>x</wb:raw></wb:old>`) and all bytes inside `<prefix:raw>...</prefix:raw>` verbatim.
- In `agents-plugin-tool/internal/wsxmlcmd/wsxmlcmd_test.go`:
  - Add unit tests covering:
    1. Multi-line indented `<wb:panel ...>\n    <wb:raw><ws:view>\n...</ws:view></wb:raw>\n  </wb:panel>` produces body starting at column 0 (`<ws:view>\n...`) with no trailing indent spaces.
    2. Single-line leading/trailing spaces before/after `<wb:raw>` (no newline) are preserved verbatim.
    3. Leading spaces *inside* `<wb:raw>    indented</wb:raw>` are preserved verbatim.
    4. CRLF (`\r\n`) and tab indentation behave identically.

**Verification:**
- Targeted w5090 run: `go test -v ./internal/wsxmlcmd/... ./internal/wswhiteboard/...` passes.


## Resolution (2026-12-03)

Completed via Track B lightweight delegate fast-track: updated `wsxmlcmd.go` `joinBody` to strip only exact multiline XML indentation boundaries adjacent to edge `<*:raw>` segments while excluding explicit CDATA (`!cdata`) and preserving single-line whitespace (`10a6f0da`, `f14cc887`; merged to `develop` in `3ae5de1862c7`). Verified with remote `w5090` `go vet`, `wswhiteboard -race`, focused `wsxmlcmd -race` (1.020s), and clean `code-review-lite` (`4b7151b9-01-findings.md`).
