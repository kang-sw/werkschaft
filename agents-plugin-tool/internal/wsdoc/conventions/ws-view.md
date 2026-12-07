# Interactive views

Author `<ws:view>` for structured, readable, or interactive panels. Start the opening tag at physical line start (column 0); indented or fenced blocks stay literal. In `<wb:panel>`, wrap the view in `<wb:raw>...</wb:raw>` with the view opening on its own line.

Views also render directly in finished chat and Companion Messenger replies: server-sanitized, in sandboxed auto-resizing frames. Use no `<script>` or `<iframe>`; keep Messenger layouts compact for ~300px bubbles.

| Family | Tags and useful attributes |
|---|---|
| Diagram | `v:mermaid height/title/active`; nested `v:node for/title/summary/tone/badge/w/h`, `v:scene label/focus`, `v:beat title/focus/tone/badge` |
| Article | `v:article title/subtitle/eyebrow`, `v:lead`, `v:beat num/title/id` (outside `v:mermaid`), `v:steps`, `v:step num/title/tone`, `v:compare cols="1:1"`, `v:em tone`, `v:term label/tone/title/tag/formula`, `v:deep summary/badge/tone/open` |
| Layout | `v:split cols="1:2"`, `v:grid cols="2"`, `v:stack`, `v:row align` |
| Tabs | `v:tabs state="tab"`; `v:tab value/label` with body |
| Content | `v:card title/subtitle/badge/badge-tone/tone`, `v:callout title/tone`, `v:figure title/caption/tone`, `v:metric label/value/unit/delta/tone`, `v:badge tone/dot`, `v:kv k/v/mono/tone` |
| State | `v:trigger`, `v:card`, `v:badge`: `ws-set/ws-toggle/active-when`; `v:when expr` |
| Detail | `v:popover when/title/align` after its trigger; `v:drawer when/title` in flow |

Composition:
- Use `<v:beat num="01" title="...">` for article sections; use `<v:lead>` and Markdown paragraphs for prose—never invent `<v:section>` or `<v:p>`.
- Use `<v:kv k="..." v="..." mono/>` for compact single-line scalar values. Body-form `<v:kv k="...">...</v:kv>` stacks longer values left-aligned below the key; use `<v:card>` or `<v:callout>` for full prose paragraphs.
- `<v:compare cols="1:1">` expects block card/callout/figure children. `<v:row align>` is a flex container for body children; it accepts no `label`/`left`/`right` attributes and is unsuitable as a compare cell.
- Use `<v:grid>` + `<v:metric>` for headline stats, Markdown tables or `<v:card>` bullets for comparisons/explanations, and `<v:deep>` for detail.
- Keep `<v:em>` to 1–3 punch words: it is a filled inline chip, so avoid multi-line clauses and inline `<code>`.

Tones: `default`, `blue`, `amber`, `green`, `purple`, `red`, `muted` (unknown → `default`). `v:em` also accepts tone aliases `danger`→`red`, `accent`→`blue`, `ok`→`green`, `warn`→`amber`. Card `badge-tone` defaults to its card tone; callouts and `v:step` default to `blue`; `v:metric` defaults to `muted` (`delta` is literal text colored by `tone`). `dot` (badge), `mono` (kv), and `open` (deep) are presence flags: omit to disable, even `="false"` enables them. `v:step` auto-numbers (`01`, `02`, ...) when `num` is omitted. `v:term` renders only `label` inline; `tag`, `formula`, and body stay inside the hover/pin popover (or inline card on narrow panes). Row `align` accepts `between` or `end`; omitted uses start alignment. Mermaid `title` labels the diagram region; `active` is the initially selected node ID (without beats).

Body formatting and math are scoped by `<v:article>`:
- Outside `<v:article>`, write bodies as HTML fragments; Markdown syntax and `$...$`/`$$...$$` stay literal text (only `<v:term formula="...">` renders TeX in its popover).
- Inside `<v:article>` and its descendants, bodies parse Markdown (headings, lists, emphasis, fenced code, tables) and LaTeX math (`$...$` inline, `$$...$$` display, rendered via on-demand KaTeX MathML). Indented code blocks are disabled so pretty-printed indentation stays prose or HTML.
- Inside `<v:article>` code spans, fenced code blocks, and `$...$`/`$$...$$` math spans, write raw `<...>` directly (it is not stripped as markup); single-escaped `&lt;`, `&gt;`, `&quot;`, and `&amp;` decode once, so use `&amp;lt;` when literal `&lt;` is needed.
- Keep `<v:mermaid>` diagram source and `<code>`/`<pre>`/`<script>`/`<style>`/`<textarea>` literal everywhere; `<ws:wref>` works in bodies (not inside diagram source, literal tags, or math spans).
- Within a single Markdown run inside `<v:article>`, leave a blank line after a raw HTML block (such as `<div>...</div>`) before following Markdown (`- item`); block `<v:*>` tags end a run automatically.

```xml
<ws:view state="tab=overview">
  <v:mermaid>
    flowchart TD
      A[API] --> B[Store]
    <v:node for="A" title="API" summary="Request boundary">
      <p>Inspect the request.</p>
    </v:node>
    <v:scene label="Boundary" focus="A,B"/>
    <v:beat title="Receive" focus="A">Validate input.</v:beat>
  </v:mermaid>
</ws:view>
```

```xml
<ws:view>
  <v:article eyebrow="Mechanism" title="Orbital Free Fall" subtitle="Why satellites stay aloft">
    <v:beat num="01" title="Curvature balance">
      <v:lead>A satellite falls continuously, matching Earth's curvature.</v:lead>
      - Horizontal speed <v:em tone="accent">outpaces</v:em> the drop below it.
      - Hover <v:term label="Centripetal" tag="Physics" formula="a_c = v^2 / r">Inward acceleration toward the center.</v:term> for the relation.
      <v:deep summary="Circular orbit speed" badge="Math">
        $$v = \sqrt{\frac{GM}{r}}$$
        <v:kv k="LEO" v="7.8 km/s" mono/>
      </v:deep>
    </v:beat>
  </v:article>
</ws:view>
```

Prefer vertical `flowchart TD` by default so diagrams stay readable at `100%` zoom in narrow and medium panes; reserve `LR` for compact 2–3 node horizontal flows. Omit `height` (or use `height="auto"`) for automatic natural sizing clamped to `360–720px` (`440–720px` with `<v:beat>`). Set a positive numeric pixel height, such as `height="480"` or `height="480px"`, for an explicit override.

Declare Mermaid IDs before referencing them. Flowchart/graph `<v:node>` elements render as embedded 3-tier cards: title/badge, summary, and a recessed detail body rendered inline inside the card; cards are auto-sized for Dagre, so omit `w`/`h` unless overriding the default width or minimum height floor. Cards support click focus/selection and have no detail popover or side-sheet. `stateDiagram-v2`, `classDiagram`, `erDiagram`, `sequenceDiagram`, and `gantt` retain native SVG targets with highlighting, panning, and click-triggered detail popovers/side-sheets. Other types (timeline, gitGraph, pie, mindmap) provide full-diagram overview with beat narratives. Scene/beat `focus` accepts comma-separated IDs. Inside `<v:mermaid>`, `<v:beat focus="...">` stays a diagram scrollytelling beat; outside `<v:mermaid>`, `<v:beat num="..." title="...">` is an editorial section.

Root `state="key=value;other=value"` initializes string state. On triggers, cards, and badges, `ws-set="key=value"` assigns state; `ws-toggle="key=value"` toggles that value to/from empty. `active-when="expr"` controls active styling. Pure expressions support keys, `!`, `==`, `!=`, `in` (comma-separated values), `empty`, `not-empty` (`!empty` alias), `&&`, and `||`; use no JavaScript.

Flowchart cards render their full 3-tier content directly at readable `100%`; use `Fit` for overview. Non-flowchart native SVG targets show details on demand (popovers on narrow panes, side sheets on wide panes), and `<v:beat>` diagrams unfold beat rails. Use focused arrow keys to step.
