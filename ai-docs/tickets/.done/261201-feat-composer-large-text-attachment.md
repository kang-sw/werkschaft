---
title: "컴포저 대용량(64 KiB 초과) 텍스트 첨부: 파일 기반 전달과 지연 미리보기"
related:
  261125-feat-composer-long-paste-textref: "builds on; keeps its inline <textref> path for <= 64 KiB bodies and shares its [Text #N] numbering, .txtchip tile, and preview popover"
  261107-feat-ws-dashboard-composer-image-attach: "prior art; send-time upload, attachments directory, refs on cancel, IndexedDB draft blobs"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: aba2324536ff425c
sage-review-completeness-reviewed: aba2324536ff425c
completed: 2026-12-01
---

# Composer Large Text Attachment (> 64 KiB, File-Backed)

## Background

The composer collapses long pastes into `[Text #N]` markers with an inline,
length-framed `<textref id="#n" bytes="N">…</textref>` block
(`261125-feat-composer-long-paste-textref`). That block travels inside the
message text, so a send whose text exceeds the 64 KiB cap
(`wsinbox.maxTextBytes`, `wslive.TextBytes`) is refused (`(1614)=a`). Users
need to hand the agent larger logs, dumps, and documents, and to drop or pick
text files, which the composer does not accept today: `#cimgs` is the tile
container, not a file input, and no composer file picker exists; drop and paste
admit only PNG, JPEG, GIF, and WebP files (`IMG_TYPES`,
`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-images.js#L24-L24`,
`#L189-L189`, `#L337-L337`; a search for `type="file"` and `accept=` in
`agents-plugin-tool/internal/wsdashboard/assets/dashboard*.js` and
`dashboard.tmpl` found only the unrelated `companion-rig-studio.tmpl` input).

Inlining larger bodies would flood the agent's first-turn context, exceed the
~5 MiB `localStorage` draft quota, overflow `wslive` ring segments and SSE
payloads, and duplicate multi-megabyte `<pre>` bodies in the DOM. This ticket
adds a file-backed path for bodies over 64 KiB: the browser holds the blob
until send, the daemon writes it under the session's inbox attachments
directory on send, and the agent receives a path plus metadata and a short
preview it can read selectively.

## Decisions

- **Hybrid storage and delivery (`(1956)=a`, owner-confirmed):**
  - A text attachment body of at most 64 KiB (UTF-8 bytes) keeps the existing
    inline `<textref>` path unchanged: no extra tool call, no attachment file,
    no schema change.
  - A body over 64 KiB is file-backed. Before send the browser holds it in
    IndexedDB (`ws.dashboard.recovery`, the image draft-blob pattern) with only
    metadata in the `localStorage` projection, so an abandoned draft never
    touches disk (`ai-docs/manuals/performance.md`, Windows AV file touches)
    and never hits the `localStorage` quota. On send the daemon writes it
    under `<sessionDir>/inbox/attachments/` beside images.
  - The agent receives the file path, byte size, line count, and a short
    head/tail preview, and reads only the slices it needs.
  - Chips and bubbles show metadata (label, size, line count); the full or
    sliced body is fetched lazily on click from the attachment route, never
    duplicated into DOM, SSE, entry cache, or the ring.
  - Compatibility stays T0: the reference lives inside `Parts`; no new
    `wsinbox.Entry` field (`SteerWithAdmission` re-marshals `Entry`, so an
    older daemon would drop an added field on steer).
- **Input surfaces and size cap (`(1957)=a`, owner-confirmed):** Both a plain
  text paste over 64 KiB and a text file drop or pick (`.txt`, `.md`, `.log`,
  `.json`, and similar) are supported. A file-backed attachment holds at most
  10 MiB, matching `maxImageBytes = 10 << 20`.
- **Authorization (`(1958)=a`, owner-confirmed):** One ticket, sage design
  and completeness review, promotion to `ready/`.
- **Send-cap overflow promotes inline bodies (`(1966)=a`, owner-confirmed):**
  When every attachment body is at most 64 KiB but the inline `<textref>`
  blocks plus prose exceed the 64 KiB send cap, the composer promotes inline
  bodies to file-backed (`textFiles`) at send time, largest first, until the
  text fits. This narrows `(1614)=a`: the send is refused with an inline
  error (draft kept) only when the text still exceeds the cap with every
  body promoted, i.e. the prose alone is too long; "fits" is measured with
  the fixed 4096-byte reserve per file-backed block (see the per-block
  reserve decision below). No extra wire change.
  The per-paste 64 KiB split of `(1956)=a` is unchanged, and promotion
  happens only at send (a draft never writes a file).
  - Rejected: Keeping `(1614)=a` unchanged (`(1966)=b`), which still refuses
    sends the file-backed path can carry.
- **Shared composer attach button (`(1967)=a`, owner-confirmed):** The
  composer action bar gains one attach button that opens a hidden
  `<input type="file" multiple>` accepting images and text files; picked
  files take the same routing as dropped files (images to the image path,
  text of at most 64 KiB to inline `<textref>`, larger text file-backed).
  Icon, tooltip and `aria-label` follow `ai-docs/manuals/dashboard-style.md`
  with strings in all 11 locales. The composer had no file picker before
  (images arrived by paste and drop only).
  - Rejected: Drop and paste only (`(1967)=b`).
- **Distinct `<textfile>` tag in `Parts` (technical):** The daemon, never the
  page, serializes each file-backed attachment into the entry's text as one
  length-framed block with a fixed attribute order:
  `<textfile id="#n" bytes="B" lines="L" preview="P"[ name="…"] path="…">`
  followed by exactly `P` UTF-8 bytes of preview and `</textfile>`. `B` is
  the file's byte size, `L` its line count, `path` the absolute file path in
  the attachments directory. The `[Text #N]` marker in prose pairs with it as
  it pairs with `<textref>`; both share one `#N` sequence per draft.
  - Rationale: The agent sees a self-describing reference in the delivered
    text on every daemon version; dashboard parsers frame the preview by
    length exactly as `(1613)=a` frames textref bodies, so no escaping is
    needed and a preview containing tags stays inert.
  - Rejected: Adding `src="…"` to `<textref>` (the textref grammar is
    positional and `bytes` there means body length; an older parser would
    fall back to literal text anyway, and new parsers would become dual-mode).
    Rejected: a plain `Text #N: <path>` line like `ImageLine` (carries no size,
    line count, or preview, and cannot be told apart from typed prose).
- **Server-authoritative metadata (technical):** The daemon computes `B`,
  `L`, and the preview from the bytes it writes (or, for a re-sent reference,
  re-reads), and the page never sends a `<textfile>` tag. A tag in prose is
  hydrated in the dashboard only when its `path` names a valid text
  attachment: server hydration checks that it lies directly inside that
  session's attachments directory (`wsinbox.AttachmentName`-style check);
  the client twin, which knows attachments only by name, checks the
  basename against the text attachment name grammar, since the attachment
  route already confines reads to the session's own directory. Otherwise
  it stays literal text.
  - Rejected: Trusting page-supplied metadata or paths.
- **Preview size (technical):** Head of at most 20 lines and 2 KiB, then the
  omission line `[... <k> lines omitted ...]` (ASCII, its own line, `k` the
  count of lines left out), then a tail of at most 10 lines and 1 KiB, cut on
  UTF-8 and line boundaries; a file that fits in head plus tail is previewed
  whole with no omission line (still file-backed).
- **Per-block text-cap reserve (technical, review-raised):** The daemon's
  `<textfile>` blocks live in `Parts`, so `wsinbox.Normalize` counts them
  toward `maxTextBytes`, and `wslive.TextBytes` truncates ring user text at
  64 KiB (exempting the blocks would let truncation cut a tag into literal
  text). Every serialized block, together with any separator the daemon
  inserts to join it to the prose or the next block, is therefore at most
  4096 bytes: the daemon shrinks the preview (tail first, then head) when
  the path and name leave less room. The page budgets the text it sends as prose (including
  mentions and close-request reasons, which `Normalize` sums too) plus every
  inline `<textref>` block plus 4096 bytes per file-backed attachment, and
  that sum must fit in 64 KiB.
  - Consequence for `(1966)=a`: promotion runs against that budget
    (promoting a body swaps its inline block for one 4096-byte reserve),
    largest first; the send is refused with an inline error and the draft
    kept only when the budget is still exceeded with every promotable body
    promoted, i.e. when prose plus the fixed reserves is too long. The same
    rule refuses a send of near-cap prose plus a file-backed attachment.
  - Rejected: Exempting `<textfile>` blocks from `maxTextBytes` (ring
    truncation at `wslive.TextBytes`), and page-side estimates of exact
    block sizes (metadata is server-authoritative).
- **Line count (technical):** `L` is the number of `\n` bytes, plus one when
  the file is non-empty and does not end in `\n` (CRLF counts once). The
  page computes pending-tile line counts by the same rule, so a cancel
  round-trip never changes the shown count.
- **`name` attribute (technical):** Carried only for a dropped or picked
  file: its basename with `"`, `<`, `>`, `&`, ASCII control characters, and
  path separators removed, other UTF-8 kept, capped at 120 bytes; omitted for
  pastes and when empty after cleaning.
  - Rejected: Percent-encoding (unreadable for the agent), and dropping the
    label entirely (the agent loses the file's identity).
- **Upload wire (technical):** `messageRequest` gains `textFiles` (new
  uploads: `{name, data, n}`, `data` standard base64 of the UTF-8 bytes) and
  `textFileRefs` (`{ref, n}`, files a cancel returned). The route validates
  base64, the 10 MiB cap, `utf8.Valid`, the name grammar, and that each `n`
  has a `[Text #n]` marker; it refuses a send over the cap with 413 and
  invalid UTF-8 with 415, keeping the draft.
  - Base64 over a raw JSON string: base64 has a fixed 4/3 bound, while JSON
    escaping of control characters can grow text up to 6x and break the body
    limit math.
- **Shared per-message attachment count (technical):** Images, image refs,
  text files, and text-file refs together count toward `wsinbox.MaxImages`
  (8) per send, so `messageBodyLimit` (already sized for 8 × 10 MiB base64)
  stays unchanged and a single request never reads more into memory than
  today. The text-only body limit branch must admit a send carrying text
  files. The page enforces the count before sending: adding a ninth
  attachment (image or file-backed text) is refused with an inline error,
  and a `(1966)=a` promotion that would need more slots than remain refuses
  the send with an inline error and keeps the draft, rather than posting a
  request the daemon answers with 413.
  - Rejected: A separate text-file count (raises the worst-case in-memory
    body read, `ai-docs/manuals/performance.md`).
- **File name grammar (technical):** Text attachments are written as
  `<upload-id>-<k>.txt` with the request's single upload id, `k` continuing
  after the request's images. A separate validator (for example
  `ValidTextAttachmentName`) admits `.txt` only where text is meant:
  image refs, `Entry.Images`, and image rendering keep accepting image
  extensions only, so a `.txt` can never become an `Image #N` line.
- **Lazy preview fetch (technical):** The attachment route serves a valid
  text attachment as `text/plain; charset=utf-8` with `nosniff`, a
  `default-src 'none'; sandbox` CSP, no-referrer, and `http.ServeContent`
  Range support. Clicking a sent tile fetches the first 64 KiB with a
  `Range` request into a `textContent`-filled `<pre>` with a "showing X of Y"
  note and a link that opens the raw file. A pending composer tile previews
  from `Blob.slice(0, 64 KiB)` without the network. Either slice is decoded
  non-fatally with an incomplete trailing UTF-8 sequence trimmed.
- **Text file detection (technical):** A dropped or picked file whose type
  is not one of the image types is admitted as text when its bytes decode
  as UTF-8 with a fatal `TextDecoder`; extension and MIME type do not gate
  it (the picker's `accept` lists `image/*`, `text/*`, and common text
  extensions only as a hint). The daemon applies `utf8.Valid` to the same
  bytes.
- **Small dropped files (technical):** A dropped or picked text file of at
  most 64 KiB becomes an inline `<textref>` like a long paste, regardless of
  the 1024-character paste threshold; its file name is not carried on the
  wire (the textref grammar is fixed by `(1613)=a`).
- **Skew guard (technical):** A page whose `onAssets` saw a different
  daemon asset id (the "updated" banner state, `dashboard-stream.js`) refuses
  to send a file-backed attachment and asks for a reload (drafts survive in
  IndexedDB). The daemon's 200 response carries `"textFiles": <count>`, the
  number of text files (new and referenced) it serialized; a page that sent text files and finds no echo (an older daemon
  ignored `textFiles`) cancels the just-held entry through the cancel route
  and restores the draft with an inline error.
  - Rejected: Accepting silent loss when a newer page meets a downgraded
    daemon, and smuggling text through `images` so an older daemon refuses
    it (couples unrelated validation).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- New pure frontend logic, such as the `<textfile>` parser and name cleaning, is TypeScript under `agents-plugin-tool/frontend/src/`; existing classic `.js` fragments are extended, not converted.
- **Compatibility tier T0:** no `wsinbox.Entry` or `wslive.RingEntry` field.
  Older daemons: steer and cancel keep `Parts` verbatim; their
  `SweepAttachments` and `trimDrained` match only image names, so they never
  delete a `.txt` (a leak until a newer daemon sweeps, never a loss); their
  pages show the tag as literal text. `messageRequest` additions are
  ignored by an older daemon, covered by the skew guard.
- **Opaque bodies:** `<textfile>` extraction runs with `<textref>` first, on
  ingest (`wsinbox.Normalize` / `walkSelections` skip its preview), in
  `ParseSelections`, `Excerpt`, server hydration (`pageview_inbox.go`), and
  the client twin. A preview containing `<wb:selection`, `<textref`,
  `[Image #N]`, `<mailbox`, or `</textfile` text never parses as markup.
  Malformed, length-mismatched, or truncated tags stay literal.
- **Cleanup:** `referencedAttachments` and `trimDrained` collect text
  attachment names from valid `<textfile>` tags in `Parts` (held, claimed,
  drained); `SweepAttachments` considers text names too and spares
  `textFileRefs` like image refs. A refused send removes the files it wrote.
- **Cancel round-trip:** `heldAnswer` keeps returning the joined `Parts`; the
  page turns each valid `<textfile>` back into a file-backed tile holding
  its attachment name as a ref (metadata from the tag) and removes the tag
  from the restored text, keeping `[Text #N]`. A re-send references the file
  by `textFileRefs`; the daemon re-reads it and re-serializes the tag.
- **Drafts and outbox:** The draft record stores each pending large body as
  a Blob in IndexedDB with an id (like `savedImage`); the `localStorage`
  projection carries metadata only (`n`, label, bytes, lines) in a field
  older pages ignore; `WsRail.emptyDraft` treats it as content; a body
  whose blob is missing on restore is reported like `lost` images. Outbox
  delivery records strip `textFiles` data from the body and keep the blobs
  beside it, as they do for images.
- **Byte accounting:** The 64 KiB split is measured in UTF-8 bytes
  (`TextEncoder`), as `bytes="N"` is.
- **No polling, no new SSE payload:** tiles render from the tag's metadata;
  bodies load only on click (`ai-docs/manuals/performance.md`).
- **i18n:** every new UI string goes into all 11 `wsi18n` locale tables.
- **Fragment size and CSS guard:** put the composer large-text logic in its
  own classic fragment rather than growing `dashboard-composer-textrefs.js`
  (no enforced line cap exists; `dashboard-drafts.js` is already 630 lines
  and is extended in place), and add no new `:has()` selector (existing ones
  in other stylesheets stay).
- **Out of scope:** changing the inline `<textref>` path for bodies of at
  most 64 KiB, binary or non-UTF-8 files, server-side text search or
  pagination beyond Range slices, and editing an attached body in place.

## Prior Art

- Inline textref grammar and opaque precedence: search `wsinbox/textref.go`
  (`TextRefBlock`, `parseTextRefAt`, `ParseTextRefs`, `StripTextRefs`) and
  `wsinbox/selections.go` (`walkSelections`).
- Image send path: search `wsdashboard/inbox_routes.go` (`messageRequest`,
  `decodeImage`, `sendMessage`, `writeAttachments`, `heldAnswer`,
  `messageBodyLimit`).
- Attachment naming and cleanup: search `wsinbox/inbox.go`
  (`attachmentNamePattern`, `ValidAttachmentName`, `AttachmentName`) and
  `wsinbox/attachments_cleanup.go` (`trimDrained`, `referencedAttachments`,
  `SweepAttachments`).
- Attachment serving: search `wsdashboard/attachment_route.go`
  (`handleAttachment`, `openAttachment`).
- Composer and drafts: search `dashboard-composer-textrefs.js`,
  `dashboard-composer-images.js` (`addFiles`, `pasteImages`, `renderImgs`),
  `dashboard-drafts.js` (`draftDatabase`, `savedImage`, `readDraft`,
  `commitDraft`), and `dashboard-stream.js` (`onAssets`).

## Prior Decisions

- 261125-feat-composer-long-paste-textref (2026-11-25, Decisions): "(1614)=a (owner): refuse send with inline error and keep draft when textref payloads plus prose exceed the 64 KiB cap, plus early per-paste warning." — bearing: constrains
- 1cfbccf0 (2026-11-25, commit): "Made walkSelections split ParseTextRefs first so nested <wb:selection>, [Image #N], mentions, and CRLF inside <textref> bodies remain opaque during Normalize, ParseSelections, and Excerpt." — bearing: constrains
- 9195b264 (2026-11-25, commit): "Respected opaque byte-framed <textref id=\"#n\" bytes=\"N\">...</textref> envelopes in both composer paste scanning and #convo SSR/client hydration so mailbox tags inside textref bodies remain literal." — bearing: constrains
- 261125-feat-composer-mailbox-badge (2026-11-25, Decisions): "Precedence with <textref>: <textref> bodies are opaque. Mailbox scanning never runs inside a <textref> body in #convo hydration... textref extraction runs first." — bearing: constrains
- 261107-feat-ws-dashboard-composer-image-attach (2026-11-07, commit 0801c68d): "referencedAttachments reads held, drained, held again... Deletes compare lexical parent dir equality and the name grammar, so trim and sweep never delete outside." — bearing: constrains
- ed6510b9 (2026-11-14, commit): "Body limit raised: a message with picks or console blocks may add webBodyAllowance (2 MiB) to the 256 KiB text-only limit... A message with neither..." — bearing: constrains
- 07f1d093 (2026-11-25, commit): "Unified Ctrl/Cmd+Shift+V raw-paste bypass in capsules.js onto one module-level rawPasteArmed/rawPasteActive state ... updated dashboard-composer-textrefs.js to check rawPasteBypass() first." — bearing: constrains
- 261126-feat-ws-unified-composer-input-component (2026-11-26, Decisions): "Typing or clearing one input must never mutate #ctext's imgs, textRefs, mentions, or bselections unless explicitly wired by that surface's adapter." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsinbox (textref.go, inbox.go, selections.go, attachments_cleanup.go), wsdashboard (inbox_routes.go, attachment_route.go, pageview_inbox.go), dashboard composer, drafts, delivery, capsules JS fragments, 11 wsi18n tables, frontend/src TypeScript |
| scope.surface | cross-module | messageRequest textFiles and textFileRefs wire fields, the textfile tag grammar shared by Go and JS parsers, the attachment route content type, wsi18n keys |
| scope.new_public_symbol | yes | exported wsinbox symbols for the textfile block and text attachment name validator (ticket suggests ValidTextAttachmentName); none exist today |
| scope.new_type_contract | yes | messageRequest gains textFiles and textFileRefs, the 200 response echoes a stored text file count, and the length-framed textfile tag is a new wire grammar |
| scope.test_surface | new-files | existing wsinbox/textref_test.go, attachments_test.go, wsdashboard/inbox_routes_test.go, pageview_inbox_test.go are extended; the ticket also requires new node --test files and TypeScript unit tests (pattern: frontend/src/format-bytes.test.ts) |
| complexity.reuse_points | confirmed | read: wsinbox/textref.go parser, writeAttachments and decodeImage in inbox_routes.go, referencedAttachments and SweepAttachments, handleAttachment, savedImage and draftDatabase in dashboard-drafts.js |
| complexity.side_effect_risk | high | changes the send path, the cleanup deletion rules (a mis-scoped sweep deletes a referenced file), the draft store, cancel round-trip, and three parser twins in Go, SSR, and client JS |
| risk.correctness | high | UTF-8 byte-length framing in Go, SSR and client twins, 64 KiB boundary at multibyte characters, cleanup of referenced text files, cancel and outbox round-trips |
| risk.fit | moderate | send-time overflow promotion 1966=a narrows 1614=a, and the attach button 1967=a is a new composer control where none existed (dashboard-composer-images.js addFiles reached by paste and drop only) |
| risk.test | moderate | IndexedDB, Blob, Range fetch, and drop behavior need vm or node harness work; go test is run by the caller, not the worker |
| risk.security_or_contract | high | page-supplied paths and names must never forge a textfile tag, served user text needs nosniff and sandbox CSP, T0 skew with older daemons and pages |

## Phases

### Phase 1: Daemon Storage, `<textfile>` Grammar, Delivery, and Cleanup

- `wsinbox`: add the length-framed `<textfile>` grammar (serialize, parse,
  strip) beside `textref.go`; make `Normalize` / `walkSelections`,
  `ParseSelections`, and `Excerpt` treat its preview as opaque; add the text
  attachment name validator; extend `referencedAttachments`, `trimDrained`,
  and `SweepAttachments` to text names referenced from `Parts`.
- `wsdashboard` message route: accept `textFiles` and `textFileRefs`
  (base64, 10 MiB, `utf8.Valid`, shared count of 8, marker pairing), write
  files with the request's upload id, compute size, line count, and preview,
  serialize `<textfile>` blocks (each at most 4096 bytes, preview shrunk to
  fit) into the held text, return `"textFiles": <count>` in the 200
  response, and remove written files on any refusal.
- Attachment route: serve valid text attachments as `text/plain` with the
  headers and Range support above; images unchanged.
- Verify with Go tests: grammar round-trip and UTF-8 framing (multibyte
  preview), malformed / mismatched / truncated literal fallback, a preview
  holding `<wb:selection`, `<textref`, `[Image #N]`, and `</textfile` staying
  opaque in `Normalize` and `ParseSelections`, route acceptance and refusals
  (over 10 MiB, invalid base64, invalid UTF-8, count over 8 with images,
  unpaired `n`, missing ref), a block staying at most 4096 bytes with a
  long path and a 120-byte name (preview shrunk), a send of prose plus
  `n × 4096` bytes exactly at and just under the cap accepted and just
  over refused by `Normalize` (separators included in the reserve), line counts for trailing-newline, no-trailing-newline, CRLF,
  and empty files, the omission line, the `textFiles` response count, a
  `.txt` refused as an image ref, sweep and
  drained-trim keeping referenced and deleting unreferenced text files,
  steer preserving the tag, `heldAnswer` returning it, and the attachment
  route's content type, headers, Range response, and 404 for an invalid name.

### Result (4caabd41) - 2026-12-01

- **Landed:**
  - `agents-plugin-tool/internal/wsinbox/textfile.go` (+ `textfile_test.go`), `textref.go`, `selections.go`, `user_command.go`, `attachments_cleanup.go`: added length-framed `<textfile>` serialization (`TextFileBlockReserve = 4096`, `textFileMaxBlockBytes = 4094` so adding `\n\n` stays within 4096 bytes), single-pass combined `ParseTextBlocks` / `StripTextBlocks` / `StripTextBlocksWhere`, `ValidTextAttachmentName` / `TextAttachmentName` strictly separated from image extensions, `CleanTextFileName`, `CountTextFileLines`, head/tail `TextFilePreview` with `[... <k> lines omitted ...]` and tail-then-head shrinking, opaque handling across `Normalize` / `walkSelections` / `ParseSelections` / `Excerpt` / `ParseUserCommands`, and cleanup across `referencedAttachments`, `trimDrained`, and `SweepAttachments`.
  - `agents-plugin-tool/internal/wsdashboard/inbox_routes.go`, `attachment_route.go`, `textfile_routes_test.go`: added `textFiles` and `textFileRefs` handling on `POST /message` (base64 decode, 10 MiB cap -> 413, `utf8.Valid` -> 415, shared attachment cap of 8 with images, `[Text #n]` marker pairing outside opaque blocks, cleanup of written files on refusal, `"textFiles": <count>` echo in 200 JSON) and `text/plain; charset=utf-8` serving with `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'; sandbox`, `Referrer-Policy: no-referrer`, `Cache-Control: no-cache`, and `http.ServeContent` Range support.
  - Review follow-up (`3f28fcdd`): fixed `StripTextBlocksWhere` to insert separator blank lines only across actually stripped blocks so rejected forged tags stay verbatim inline without extra newlines.
- **Verification:**
  - Remote `w5090`: `WS_REQUIRE_FRONTEND_BUILD=1 go test ./internal/wsinbox/...` PASS (`0.469s`).
  - Remote `w5090`: `WS_REQUIRE_FRONTEND_BUILD=1 go test -v ./internal/wsdashboard -run "TestMessageRouteTextFile|TestMessageRouteReserveBudget|TestAttachmentRoute"` PASS.
- **Decisions:** Kept T0 compatibility by transporting `<textfile>` blocks inside `Entry.Parts` without adding `Entry` or `RingEntry` fields; allowed `&` in absolute `path` attributes (valid in OS directory names such as `D:\R&D\...`) while rejecting `"`, `<`, `>`, NUL, CR, LF.

### Phase 2: Composer Input, Drafts, Rendering, and Lazy Preview

Depends on Phase 1's wire and grammar.

- Composer: route a paste over 64 KiB (UTF-8 bytes) and any dropped or picked
  text file to the file-backed path (files at most 64 KiB to inline
  `<textref>`), widen drop handling beyond the image types (`addFiles` admits
  only `IMG_TYPES` at
  `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-images.js#L183-L204`,
  and the drop handler at `#L370-L376` passes files to it), add the shared
  attach button and hidden multi-file input of `(1967)=a` routed through the
  same path, check text files with a fatal `TextDecoder`, refuse over 10 MiB or
  non-UTF-8 with an inline error, and render the shared `[Text #N]` tile with
  label, size, and line count; Ctrl+Shift+V raw paste stays inline.
- Drafts and outbox: IndexedDB blobs plus metadata-only projection, restore
  and lost reporting, undo trash, outbox persistence, and the cancel
  round-trip to ref tiles.
- Send: build `textFiles` / `textFileRefs`, apply the skew guard and the echo
  check, and apply the `(1966)=a` overflow promotion (largest inline body
  first; refuse only when prose plus the fixed 4096-byte reserves exceeds
  the cap).
- Rendering: server hydration and the client twin turn a valid `<textfile>`
  into a metadata tile in held and delivered bubbles; click fetches the
  64 KiB Range slice lazily; pending tiles preview from the Blob. New
  strings in all 11 locales.
- Verify with `node --test` (64 KiB split at multibyte boundaries, file drop
  and pick routing including the small-file inline case, 10 MiB and
  non-UTF-8 refusal, draft round-trip with blob in IndexedDB and metadata
  in `localStorage`, missing-blob reporting, outbox restore, cancel
  round-trip to refs, skew-guard refusal and missing-echo cancel, the
  `(1966)=a` promotion against the reserve budget (two 40 KiB pastes send
  with the larger one file-backed; near-cap prose plus a file-backed
  attachment, and prose alone over the cap, are refused with the draft
  kept; a promotion needing more than the free slots of 8 is refused
  before posting), the ninth-attachment refusal, pending-tile line count
  matching the daemon rule, a 64 KiB slice ending mid-character decoding
  without a stray replacement character,
  attach-button picking of an image, a small text file, and a large text
  file through the drop routing, lazy fetch issuing one Range request on click and none on
  render, no `:has()`), TypeScript unit tests for the parser and name
  cleaning, and Go SSR parity tests for held and delivered bubbles
  (valid tag tile, forged path outside the attachments directory staying
  literal, opaque preview).

### Result (a10f9dfc) - 2026-12-01

- **Landed:**
  - TypeScript pure module (`agents-plugin-tool/frontend/src/textfile.ts` + `textfile.test.ts`, registered in `generated_assets_test.go`): strict TS `<textfile>` parser/stripper/skipper, `cleanTextFileName`, `countTextFileLines`, `decodeUtf8PrefixTrimmed`, `decodeUtf8Fatal`, `isValidTextAttachmentName`, `textAttachmentBaseName`, and `(1966)=a` `planSendTextBudget`.
  - Classic composer & draft fragments: new `dashboard-composer-textfiles.js` (registered in `pages.go`); extended `dashboard-composer-textrefs.js` (>64 KiB UTF-8 paste split, shared `txtSeq`/trash), `dashboard-composer-images.js` (drop routing for non-images, shared 8-file cap, sorted text tiles), `dashboard-composer-delivery.js` (`(1966)=a` largest-first overflow promotion against 4096 reserve and 8-slot cap, `assetsSkewed` refusal, missing-echo cancel-and-restore, optimistic outbox `<textfile>` tiles), `dashboard-composer-restore.js` (cancel round-trip to `textFileRefs` tiles and local Blob restore), `dashboard-drafts.js` (IndexedDB `textFiles` Blobs, metadata-only `localStorage` projection, missing-blob `lostTextFiles` warning, outbox base64 stripping), `dashboard-icapsule-pop.js` (lazy 64 KiB Range preview + pending Blob slice preview), `dashboard-stream.js` (`assetsSkewed`), `dashboard-session-reset.js`, `dashboard-session-swap.js`, `capsules.js` (`skipTextfile`), and `rail.js` (`emptyDraft`).
  - Template, CSS, Go SSR, and i18n: added `<div class="cacts">` beside `#csend-wrap` in `dashboard.tmpl` containing `#cattach` (`#l-paperclip`) and hidden multi-file `#cfile`, borderless tonal styles in `dashboard-composer-input.css` and `dashboard-conv-trace.css` (zero new `:has()` selectors, zero CSS class collisions), Go SSR held/delivered `<textfile>` hydration and `skipTextfile` in `pageview_inbox.go`, `pageview_session.go`, `mailbox_badge.go`, and 18 new UI keys across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`.
  - Review follow-up (`3f28fcdd`): aligned `<textfile>` `path` and `name` attribute grammars across `wsinbox/textfile.go`, `mailbox_badge.go`, `frontend/src/textfile.ts`, `dashboard-composer-textfiles.js`, and `capsules.js` (accepting `&` in valid absolute paths and rejecting empty/slash/>120B `name` values) with cross-language regression tests.
- **Verification:**
  - Remote `w5090`: `cd agents-plugin-tool/frontend && node build.mjs && npm run verify && node build.mjs --check` PASS (`tsc` strict browser+test configs, 157/157 TS tests, 4 generated modules checked incl. `textfile.mjs`).
  - Remote `w5090`: `WS_REQUIRE_FRONTEND_BUILD=1 go test ./internal/wsi18n/...` PASS; `WS_REQUIRE_FRONTEND_BUILD=1 go test -v ./internal/wsdashboard -run "TestTextFile|TestTextRef|TestMessageRouteTextFile|TestMessageRouteReserveBudget|TestAttachmentRoute|TestGeneratedAsset|TestMailbox"` PASS (`TestGeneratedAssetEmbedSmoke/textfile.mjs`, `TestTextFileSSRHeldAndDeliveredParityAndSecurity`, `TestTextFileComposerClientSuite` 9/9).
  - Local `node --test`: `textfile.test.ts` + `textfiles.test.cjs` + `textrefs.test.cjs` + `composer-multiline.test.cjs` + `draft-merge.test.cjs` = 40/40 PASS.
  - `TestCSSClassesDoNotCollideAcrossModules` (remote `w5090`): zero new CSS collisions (only pre-existing unrelated `memo` collisions).
- **Decisions:** Placed `#cattach` + hidden `#cfile` inside `<div class="cacts">` as a sibling of `#csend-wrap` (preserving `composer-multiline.test.cjs` regex assertions on `#csend-wrap`); kept `restoreDraft(saved, recoveredImages, mine)` 3-arg signature with optional 4th arg read via `arguments[3]` (preserving `textrefs.test.cjs` function-slice compatibility).


## Resolution (2026-12-01)

Implemented Phase 1 (4caabd41) and Phase 2 (a10f9dfc) plus code-review-lite grammar alignment fixes (3f28fcdd) on impl/develop/jawed-nappy-ninth. All Go, TypeScript, and Node client test suites pass.
