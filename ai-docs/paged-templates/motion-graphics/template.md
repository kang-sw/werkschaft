# Motion graphics v3

## Format and look source

This two-file template adapts a finished narrated motion-graphics reference into two acts.
Light Swiss Editorial explains a mechanism on paper. Dark Living UI Cockpit follows an
action through a working layout. The six sample pages use placeholder copy and illustrative
geometry. Replace every bracketed label, accessible description, proportion and counter
with approved material.

Copy `template.html` to the working document as a standalone file. Keep its shared style
and script, copy or remove whole sections and give every copied ID a unique name. Keep
this guide alongside the template. Production manifests, language variants, audio,
subtitles and encodes belong to the document build outside this folder.

**Bundled assets** — None. Shapes, styles, timelines and the engine are inline. Fonts
use installed system families. The sample makes no external requests.

## Page kinds

| `data-kind` | Surface | Use and motion |
|---|---|---|
| `cover` | Light | Reveal a hero line through a mask, draw a connector and land on the thesis. |
| `svg-motion-stage` | Light | Build a node graph, route converging and diverging wires, then read an axis, proportional meter and counter. |
| `comparison-telemetry` | Light | Hold the baseline on the left while the alternative enters on the right. Give the two SVG bars the same scale and units. |
| `closing-lockup` | Light | Settle a short takeaway and a single call to action. Move this page to the end for a final close. |
| `part-divider` | Dark or light | Cut to a new act with a masked title. Remove `.dark` for a light divider. |
| `living-ui-stage` | Dark | Press, type, receive a card and chip, open a detail panel and cut to a new state as the final trace draws. |

## Layout and tokens

- Each `.page` is a fixed 1280 × 720 px landscape slide. Keep `data-safe="48"` on every
  page. Rails sit 64 px in from the sides. Reserve the outer 48 logical pixels on all
  four sides even after camera movement. Page numbers are stamped in DOM order.
- For intentional edge decoration, use a full-page clipping layer as on the divider,
  e.g. `<div class="mg-bg mg-bleed"><div data-bleed>…</div></div>`. Put `data-bleed`
  on the shape or decorative group only. The entire marked subtree is exempt from
  bounds checks. The wrapper clips its excess before it reaches other layers.
  Keep labels and meaningful content outside this group. Unmarked siblings and
  enclosing page geometry still have to pass the gate.
- Light tokens use `--paper` #f3f2ee, `--card` #fffefb, `--ink` #141b2d and `--accent`
  #245ee7. Dark pages remap the same names to `--night` #10131a, #1b2130, #f5f8ff and
  `--night-accent` #84baff. Use `--muted` for supporting copy and `--hair` for fine rules.
- Keep layout classes scoped by kind (`cv-`, `sm-`, `ct-`, `cl-`, `pd-`, `lu-`).
  Layer `.mg-bg`, `.mg-mid`, `.mg-svg`, `.mg-fg`, `.mg-type`, `.mg-fx` in that order
  as needed. Leave stationary headings and rails outside `.mg-camera`. Pan via
  `--cam-x` and `--cam-y` in pixels and zoom via unitless `--cam-z`. For a zoom, use
  the cockpit's clipped viewport to confine the enlarged canvas.
- Use `--sans` for text, `--mono` for labels and tabular numbers for counters. Headings
  and captions balance their lines. Set `lang` on the root and on mixed-language runs.
  The `:lang(ko)`, `:lang(ja)` and `:lang(zh)` rules select regional fonts, reset letter
  spacing to zero and use 1.45 line height. The Chinese rule covers `zh`, `zh-Hans`
  and `zh-CN` with the Simplified Chinese stack. Mono labels fall back to the local
  region's sans fonts, including Hangul for Korean. Korean keeps words intact.
  Give tall glyphs room in masks.

## Presentation and print

Open the base URL for a scrollable overview of all settled pages. Press **F** for
fullscreen presentation or **Enter** to present in the window. Once presenting,
**Enter**, **Space**, **→**, **↓** and **Page Down** advance one beat. **←**, **↑**
and **Page Up** go back. **Home** and **End** select the first and last beats.
Crossing a page boundary cuts immediately. Moving beyond either end holds the
current beat. Outside presentation, scrolling keys retain their browser behavior.

**Esc** returns to the overview, where re-entry starts at the first beat. If opened
in isolation, **Esc** keeps the selected beat isolated and re-entry plays it from
its start. Presentation centers the canvas at `min(innerWidth / 1280, innerHeight / 720)`.

Use `?s=N&step=K&instant=1&capture=1` with any subset of these flags.

| Flag | Screen behavior |
|---|---|
| `s=N` | One-based page, fitted at the top left. By itself shows its last settled step for page review. |
| `step=K` | Zero-based local step on that page (first page if omitted `s`). Clamped to the page. |
| `instant=1` | Force settled frames, zero transition durations and freeze ambient motion. `?instant=1` alone isolates page 1 at its settled final beat. Omit for video. |
| `capture=1` | Suppress HUD, built-in captions and page numbers. No automatic playback. With no page selector start on the first beat. |

Print from the base URL after readiness. Use `@page { size: 1280px 720px; margin: 0; }`,
CSS page size, background graphics and no browser headers or footers. Screen isolation,
fit and presentation rules cannot limit print. Each sheet uses the final camera and
panel geometry. All entries settle, expired `data-until` elements disappear, static
text runs show the complete counter and sentence, and animations stop on their base
end styles. HUD and preview captions stay off. Verify one PDF sheet per page and
inspect the typesetting. Keep the final page break set to auto.

## Authoring the clock

1. Set `data-chapter` and the inclusive `data-max-step` on the page. Number local steps
   from zero with no gaps. Give exactly one entering element per step a unique `id`
   and positive `data-hold-ms`. Other elements may share its `data-step`.
2. `data-step="N"` enters at N. `data-until="N"` exits at N, exclusively, and must
   fall within that page after entry. Omit the start for initially visible content
   or omit the end to persist through print. Active cues get `.is-on`. Only fresh
   entries get `.is-enter` during motion. Keep the settled pose in base CSS.
3. Choose `.mg-pop`, `.mg-drop`, `.mg-rise`, `.mg-wipe`, a `.mask-line` with an inner
   span or `.mg-draw` on a normalized SVG path. Put `.mg-float` on a separate wrapper
   to avoid competing transforms. Use explicit starting keyframes for reflow and
   camera moves. The previous frame must never supply a transition's start value.
4. For a counter set `data-count` on an empty span with its own `data-step`. Put units
   outside. Use plain decimal notation without grouping separators. The clock keeps
   the authored number of decimal places during motion and restores the exact
   target for settlement and print, including trailing zeros such as `2.40`.
   For typing, set `data-timeline` on an empty stepped span to JSON like
   `{"words":[{"text":"[One","atMs":80},{"text":" phrase]","atMs":460}]}`.
   Times are ordered from zero up to, but excluding, the hold. Include spaces in
   the fragments where the language requires them. Each sample rebuilds the full
   visible prefix from the schedule. Keep complete text available for printing.

### Engine API

Await `window.__mg.ready` (font readiness and image decoding) before measuring or
capturing. All indices below are **global zero-based** unless marked local. A
one-based page number is independent of the step index.

| Member | Result |
|---|---|
| `manifest()` | Fresh `{stepCount, totalMs, steps}`. Each step has `id, page, chapter, localStep, holdMs, startMs`. Startup checks cue ranges, contiguous steps, one anchor per step, unique IDs, valid word timelines, matching DOM count, positive finite holds and a finite total with strictly increasing, contiguous time ranges. |
| `goStep(i, {instant: true})` | Return the settled state immediately. With options omitted, start at zero and play this beat once in preview, or park at zero in capture. |
| `seek(i, localMs)` | Stop playback and synchronously sample a beat. Clamp milliseconds to its hold. Invalid indices or nonfinite times throw. |
| `setTime(ms)` | Seek on the nominal deck clock. A boundary belongs to the next step. Clamp outside the deck to the first or last frame. |
| `checkOverflow()` | Array of `{page, element, reason}` for visible scroll, page safe-margin or SVG text viewport failures. Require `[]`. Inspect each page or step in turn. |
| `state()` | Current manifest entry plus `step, localMs, instant, capture`, or `{overview: true, capture}` before isolation. |

```js
const mg = window.__mg;
await mg.ready;
const { steps } = mg.manifest();
for (const [i, step] of steps.entries()) {
  for (const t of [0, step.holdMs / 2, step.holdMs]) {
    mg.seek(i, t);
    const errors = mg.checkOverflow();
    if (errors.length) throw new Error(JSON.stringify({ id: step.id, t, errors }));
  }
}
```

Run the sweep without instant mode. Also inspect settled stills with `goStep` and
`instant: true`. The clock pauses each animation returned by
`page.getAnimations({subtree: true})` and sets `currentTime` to beat-local milliseconds.
The persistent `mg-float` loop uses elapsed milliseconds since page entry so its
phase carries across beats. Give custom reversible CSS animations
`animation-fill-mode: both` (or `forwards` if no backward fill is needed) so completed
animations remain available to `getAnimations()` when seeking backward.
Preview alone uses wall time to choose samples. Recompute any custom text, positions
and styles on every seek, including earlier steps and repeated times. No timers,
randomness, cumulative simulation or document selector patches belong in a scene.

## Video production

### 1. Block the visuals, write the script, then record

Plan dense beats on a continuous canvas. Start with holds of about 0.75–6.8 seconds
and roughly 135 spoken words per minute as a drafting reference. Show a visible action
on every step. Give a connector time to reach its target before introducing its label.
In Act 1, use flat SVG fills, hairlines and one accent per scene. Normalize drawn paths
with `pathLength="1"` and animate `stroke-dashoffset` from 1 to 0. Compute any physical
trajectory from elapsed time. Avoid clipart and heavy strokes. In Act 2, let the cursor
press a control, the words form a request, and the result change the layout. Cut between
unrelated states. Avoid blur and fake crossfades.

Review the motion first. Write narration against stable step IDs, then generate TTS.
Measure `visualSettleMs` at the end of the last meaningful entrance including delays,
typed words and counters. Exclude continuous decorative loops.

### 2. Pin and localize

Hash the approved source HTML with SHA-256. Require that digest as a build input.
Generate each language directly from that source with an exact expected count for
every replacement. Fail on a missing, ambiguous or leftover string. Translate SVG
labels, accessibility text, typed fragments and captions. Keep a separate `spoken`
readings table for acronyms, technical terms and brand names so phonetic spellings
stay out of the picture.

Extract each inline script and run `node --check`. Validate balanced tags and compare
tag, SVG, page and step counts, ordered IDs, chapters and local steps against the
source. Scan for source-language residue, placeholders, private paths, credentials
and unintended names. Verify actual rendered fonts and glyph coverage on the capture
host for **each language**. Inspect mixed mono labels, masks, punctuation and line
breaks. Run the overflow sweep on entry, at intermediate frames and after settlement.
The gate measures `scrollWidth` and `scrollHeight` against client boxes and checks
active element bounds in logical pixels. SVG text, including its spans, must also
fit the owning SVG viewport. Inspect collisions and intentional masks
visually as well. Rewrite or reflow failing copy and rerun the gate.

### 3. Record and align chapter takes

Audition short samples before recording a continuous take per chapter and language.
Use `elevenlabs/eleven-v4` via OpenRouter or an equivalent provider with its API key
read from the environment. Keep credentials out of the HTML, logs and manifests.
Log model, voice, settings, script digest, call count, retries, accepted take and cost.
Listen to every take. Correct readings and regenerate damaged phrases in context.

Map character or word timestamps back to stable step boundaries using the spoken
text. Fall back to manually marked step boundaries if alignment is unavailable.
Clamp trailing timestamps to the decoded audio length, check monotonicity and
audition each cut. Recompute all offsets after trimming or inserting silence.

**Zero time-stretch is mandatory.** Keep `tempo=1.00` throughout. Never use `atempo`,
`rubberband` or another speech speed change. They can introduce metallic artifacts.
Lengthen visual holds for longer narration. On a short beat, raise `motionRate` enough
to finish the motion by the last sampled frame. Insert silence only inside existing
pauses. Rewrite and retake if timing still feels rushed.

### 4. Build the synchronization manifest

Produce a separate `sync-manifest.json` for each language. Store its language, source
SHA-256, frame rate, sample rate, total frames and ordered `steps`. Join by unique ID.
Keep the browser manifest nominal and put delivery timing in the build manifest.

| Per-step fields | Meaning |
|---|---|
| `id`, `chapter`, `localStep` | Stable DOM identity, chapter group and zero-based position on the page. |
| `nominalHoldMs`, `visualSettleMs` | Original `holdMs` and last meaningful motion time on the nominal clock. |
| `speechStartMs`, `speechEndMs` | Absolute boundaries on the aligned language track in decoded milliseconds. |
| `startFrame`, `endFrame` | Inclusive start and exclusive end on the 30 fps delivery clock. |
| `motionRate` | Positive visual multiplier, normally 1. Audio stays at natural speed. |
| `captions` | Localized cue list with absolute `startMs`, `endMs` and plain-text `lines`. |

Quantize cumulative boundaries once. Require positive, contiguous frame ranges from
zero through the total. At 48 kHz, each frame spans exactly **1600 samples per channel**.
Derive sample offsets as `frame * 1600`. For frame `f` in step `i`, submit
`seek(i, (f - startFrame) * 1000 / 30 * motionRate)`. Ensure the last included frame
reaches `visualSettleMs` within the nominal hold. Use `setTime` only for nominal previews.

### 5. Master audio and deliver subtitles

Join equal-format chapter WAVs at sample-exact boundaries. Check each seam and
verify total samples against the frame count. Apply gentle dynamics and a peak guard.
Run two-pass `loudnorm` targeting **−16 LUFS integrated** and **TP ≤ −2 dBTP**. Feed the
first pass measurements and offset into the second. Keep the output at 48 kHz and
recheck duration. Encode AAC-LC at about 192 kbps. Measure the decoded final track
again and leave extra peak headroom if encoding causes overshoot.

Emit SRT and VTT for each language and mux a language-tagged `mov_text` track into
MP4. Use one or two lines per cue. Count Unicode code points per line, for example
with `Array.from(line).length`. Delivery ceilings are **45** for EN and **34** for
KO, JA and zh-Hans. Aim shorter when authoring. Require plain text without markup
or entities, positive durations, zero overlap and `end <= duration` after rounding.
VTT starts with the literal bytes represented by `WEBVTT\n\n`. Use UTF-8 without BOM,
LF only, blank lines between cues and exactly one trailing LF. Validate both formats
and check playback with captions enabled and disabled.

### 6. Capture offline and encode

Use Playwright's default headless Chromium shell (`chrome-headless-shell`), a
1280 × 720 viewport and `deviceScaleFactor: 1.5` for 1920 × 1080 PNGs. Open the local
HTML with `?capture=1`. Block and report external requests and fail on any console
or page error. Await readiness. Step through the delivery manifest at 30 fps and
capture at device scale after each synchronous seek. Keep the browser, fonts, renderer
and scale fixed. Leave animations enabled in the screenshot API so it preserves the
clock's paused positions. Pipe frames to the encoder in order.

Use `libx264` High profile, CRF 18, medium preset, `-threads 2` and `yuv420p`.
Convert full-range RGB to TV-range BT.709 before tagging the stream. For example,
use these video options with a 30 fps PNG input and supply chapter start times
to `-force_key_frames` from the delivery manifest.

```text
-vf scale=out_color_matrix=bt709:out_range=tv,format=yuv420p
-c:v libx264 -profile:v high -crf 18 -preset medium -threads 2
-color_range tv -color_primaries bt709 -color_trc bt709 -colorspace bt709
-c:a aac -profile:a aac_low -ar 48000 -b:a 192k -c:s mov_text -movflags +faststart
```

Pick a clean settled poster with no HUD or captions. For mobile or remote review,
optionally encode a 1280 × 720 proxy at CRF 24 with AAC 112 kbps and `+faststart`.

## Mandatory release gates

- **Automated** — Compare PNG bytes at repeated and out-of-order seeks including
  far jumps, typing, reflow and camera movement. Require zero overflow, page errors,
  console errors and external requests for every language. Validate manifest totals,
  subtitle syntax and timing. Probe codec, profile, dimensions, frame count, color
  range and tags, chapter keyframes, audio format, language tracks and duration.
  Fully decode video and audio with errors fatal. Check integrated loudness and true
  peak on the delivered file.
- **Human** — Inspect frames from every step, including entry, peak motion and the
  settled pose. Check the poster, CJK shapes, cut continuity and subtitle placement.
  Listen to every TTS take, chapter join, technical and brand pronunciation and the
  entire final mix. Confirm that speech, motion and captions agree. Repeat affected
  checks after every correction.
