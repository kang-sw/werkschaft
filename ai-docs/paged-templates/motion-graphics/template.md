# motion-graphics — Swiss SVG Motion-Graphics Template

## Format
- 16:9 landscape slides, `1280x720` px per page. `@page { size: 1280px 720px; margin: 0; }`.
- Page numbers are stamped in markup (`.pgn`); renumber after inserting pages.
- `?s=N` isolates page N at (0, 0) on screen only; `F`/`Enter` presents, arrows navigate, `Esc` exits.

## Look source
Refined editorial Swiss look (Act 1) plus a dark living-UI look (Act 2), distilled from a finished
narrated motion-graphics project. Tokens live in `:root` of `template.html`:
- Light: paper `#F3F2EE`, raised plate `#FFFEFB`, ink `#141B2D`, muted `#8B8476`, hairline `rgba(20,27,45,.13)`, accent cobalt `#2563EB`.
- Dark: night `#111318`, tonal surfaces `#181C26` / `#1E2433` (borderless: inset 1px hairline instead of outlines), ink `#F8FAFC`, accent `#60A5FA`, ok `#34D399`, warn `#F2BB4A`.
- Type: sans 600 with tight tracking (hero 96/.98, h1 56, h2 32); mono 600 10.5–11px, `letter-spacing:.18em`, uppercase for eyebrows/labels; tabular numerals for metrics.
- Layout: 56px outer margin, top rail (eyebrow left/right), page number bottom-right.

## Page kinds
| kind | surface | use |
|---|---|---|
| `cover` | light | Thesis cover: eyebrow rails, big kinetic title (`.mask-line` per line), one-sentence thesis, meta row. |
| `part-divider` | light or `.dark` | Chapter/Act divider with huge number and title. Use the dark variant for Act 1→Act 2 transition. |
| `svg-motion-stage` | light | Plate holding one deterministic inline SVG diagram (nodes, drawn path, axis labels) with a one-sentence caption. |
| `living-ui-stage` | `.dark` | Window-like tonal UI mock built from real HTML/CSS (sidebar, metric cards, chips, log row) for product showcase. |
| `comparison-telemetry` | light | Two plates (before/after) with a hero number, metric rows, and a bar. |
| `closing-lockup` | `.dark` | Closing statement, CTA pill, brand lockup. |

All text is placeholder in `[Brackets]`; replace it, never leave it. Add pages by copying a skeleton and
bumping `.pgn`. Per-kind layout classes are prefixed (`cv-`, `pd-`, `sm-`, `lu-`, `ct-`, `cl-`).

## Bundled assets
None. Fonts are system stacks (Inter if installed, then system-ui, then CJK fallbacks); graphics are inline SVG/CSS.
Base `--sans` keeps a clean generic fallback chain. Locale stacks activate via `:lang(ko|ja|zh)` (set `lang` on
`<html>` or on any mixed-language block); mono/numeric spans keep `"JetBrains Mono", "SF Mono", ui-monospace, monospace`.
Verified on macOS headless Chromium (Pretendard and Noto Sans KR/JP/SC are NOT installed there; the first families below render with zero tofu):
- `:lang(ko)`: `"Apple SD Gothic Neo", AppleGothic, Inter, "SF Pro Display", system-ui, sans-serif`
- `:lang(ja)`: `"Hiragino Sans", "Hiragino Kaku Gothic ProN", Inter, "SF Pro Display", system-ui, sans-serif`
- `:lang(zh)` (Simplified): `"PingFang SC", "Hiragino Sans GB", Inter, "SF Pro Display", system-ui, sans-serif`
The template stacks additionally append Windows/Noto fallbacks (Malgun Gothic, Yu Gothic, Microsoft YaHei, Noto Sans KR/JP/SC) for other hosts; those are unverified here.
Also: avoid negative letter-spacing on CJK runs (set `letter-spacing:0` there), and check line breaks with
`word-break: keep-all` for Korean. Lang rules sit before class rules in the CSS so `.mono`/`.eyebrow` keep the mono stack.

## Authoring workflow (reusable lessons)

### Visual posture
- Refined Swiss SVG motion graphics: flat fills, hairlines, generous margins, one accent colour per scene.
- Deterministic physics (closed-form positions as a function of time, no free-running simulation) and kinetic
  typography (masked line reveals, counters that tween in closed form).
- Act 2 switches to living HTML/CSS UI on dark tonal surfaces, borderless (inset hairlines, no heavy strokes).
- Banned: cartoon clipart, egghead/stick figures, heavy outlines, PPT-style chrome (bullets, template footers),
  and fake crossfades that hide missing choreography. Cut or move; do not dissolve.

### Deterministic step-driven animation engine
When the deck becomes a video, drive it from a step engine instead of wall-clock animation:
- Scene = ordered steps. Elements carry `data-step="N"`; they gain `.is-on` when the current step >= N.
- Expose `window.__gotoStep(i, frac)` (settle to step `i`, `frac` in 0..1 inside the step) and
  `window.__setTime(ms)` (absolute timeline seek). Same input must give byte-identical frames.
- Emit `narration-manifest.json`: per step id, hold duration, narration text, chapter markers.
- Provide an "instant" mode (all durations 0) that renders each step's settled state for stills and checks.
- Capture headlessly with Playwright: `chromium.launch()` (headless), viewport 1280x720, device scale factor 1.5
  → 1920x1080, step the engine frame by frame at 30 fps, pipe PNGs to ffmpeg (1080p30).
- Capture mode `?capture=1` removes HUD, transport, and caption overlays; preview mode may show them.
- Gate every scene with automated checks: no overflow/clipping, deterministic re-seek equality, no console errors.

### Loose-flow voiceover and mastering
- Never time-stretch voice (no `rubberband`, `atempo`, or similar). Generate narration at natural 1.00x speed.
- Sync visual beats to the natural voice timing; absorb drift by adding small, quiet-gap pauses between
  sentences rather than changing the voice.
- Master the mix to EBU R128: integrated `-16.0 LUFS`, true peak `<= -2.0 dBTP`; verify with a loudnorm
  measurement pass before muxing.
- Subtitles: write an SRT per language (English plus any target languages), mux as `mov_text` into the MP4.

### i18n
- One manifest/narration source per language; visuals use the shared font stack above so CJK glyphs never fall
  to tofu. Keep text containers wide enough for the longest language and re-run overflow checks per language.

## Customising
- Swap the accent by editing `--accent` / `--night-accent`.
- Remove unused page kinds from `template.html`; keep the shared CSS and the print/`?s=N`/presentation blocks.
