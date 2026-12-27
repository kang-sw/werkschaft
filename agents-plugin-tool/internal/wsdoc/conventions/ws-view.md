# Interactive views

Start `<ws:view>` at column 0 (indented/fenced stays literal); in `<wb:panel>`, wrap in `<wb:raw>` with `<ws:view>` on its own line. Chat/whiteboard/Messenger render server-sanitized sandboxed auto-resizing frames: no `<script>`/`<iframe>`; keep Messenger ~300px compact.

Whiteboard ask cards: `<wb:why>` renders `<ws:view>` on all four classes (`policy`, `technical`, `announced`, `check`); prefer compact `<v:deep>`/`<v:kv>`/`<v:callout>`. The column-0 rule applies after block-form dedent; an indented view stays literal and an unclosed one runs to the field's end. Lint warns on both but the write still succeeds. `<ws:act>` is disabled there (keep view actions in conversation replies). On `technical`/`announced`/`check` rows, all prose renders first in the row label and all views below, outside it (not interleaved), so clicking a view never toggles the checkbox.

`?` = optional (drop `?` in XML); attrs take `="..."` except presence flags `dot`/`mono`/`open` (omit to disable; even `="false"` enables).

```xml
<ws:view state?="k=v;...">
  <!-- Article -->
  <v:article eyebrow? title? subtitle?>
    <v:beat? num? title? id?>
      <v:lead?></v:lead> <v:em? tone?></v:em> <v:term? label tone? title? tag? formula?>popover</v:term>
      <v:deep? summary? badge? tone? open?></v:deep>
      <v:steps?><v:step num? title? tone?>auto 01..</v:step></v:steps> <v:compare? cols?="1:1"></v:compare>
    </v:beat>
  </v:article>
  <!-- Layout/Tabs -->
  <v:split cols?="1:2"><v:stack></v:stack><v:row align?="between|end"></v:row></v:split>
  <v:grid cols?="2"><v:metric label? value unit? delta? tone?/></v:grid>
  <v:tabs state?="tab"><v:tab value label?></v:tab></v:tabs>
  <!-- Content -->
  <v:card title? subtitle? badge? badge-tone? tone?></v:card>
  <v:callout title? tone?></v:callout> <v:figure title? caption? tone?></v:figure>
  <v:badge tone? dot?></v:badge> <v:kv k v? mono? tone?>body?</v:kv>
  <!-- State/Detail -->
  <v:trigger variant?="primary|pill" ws-set?="k=v" ws-toggle?="k=v" active-when?="expr"></v:trigger>
  <v:popover when title? align?="left|right">after trigger</v:popover>
  <v:when expr></v:when> <v:drawer when title?>in flow</v:drawer>
</ws:view>
```

## Diagrams

```xml
<v:mermaid height?="auto|480" title? active?="A">
  flowchart TD
    A[API] --> B[Store]
  <v:node? for="A" title? summary? tone? badge? w? h?>detail</v:node>
  <v:scene? label focus="A,B"/>
  <v:beat? title focus="A" tone? badge?>beat</v:beat>
</v:mermaid>
```

- Default `flowchart TD` (auto-sized 3-tier inline cards; omit `w`/`h`, no popover); `LR` for 2-3 nodes. Native SVG (`stateDiagram-v2|classDiagram|erDiagram|sequenceDiagram|gantt`): popovers/side-sheets; others: overview + beats.
- `height`: omit/`height="auto"` (`360–720px`; `440–720px` with beats) or numeric px. Declare IDs before referencing (`active`: initial node, no beats). `v:beat`: diagram beat in `v:mermaid`, editorial (`num` `title`) outside.
- **Charts** `<v:chart title? height?="auto|360">{Vega-Lite JSON}</v:chart>` uses inline `data.values` only (no `data.url`, `datasets.*.url`, or `image` marks). `height` is `"auto"` or `120..1200`px, with literal body like `v:mermaid` and no `<ws:wref>`.
- **Chart snapshots** In `whiteboard.update`, `<v:chart src="path/spec.json"/>` (empty body) loads a spec and `<v:chart data-src="path/rows.json">{spec}</v:chart>` injects JSON array/object into `data.values`. Workspace paths may be relative or absolute. Use absolute paths for leased worktrees or session scratchpad (`.json`, no symlinks). Write-time snapshotting inlines JSON with only the source attribute stripped, capped at `256 KiB` (raw/final) and `10,000` rows. `src` and `data-src` are mutually exclusive. `data-src` rejects `data.values|url|sequence|graticule|sphere`, `data.name` matching `datasets`/`source_<n>`, or unnamed `data` with `datasets.source_<n>`.

## Gotchas

- **Composition:** Never invent `<v:section>`/`<v:p>` (use `v:beat`/`v:lead`/prose). `v:kv`: scalar `v` = single-line; body stacks below key (prose: `v:card|callout`). `v:compare` expects block `v:card|callout|figure`, not `v:row` (flex; no `label|left|right`). `v:em`: 1-3 punch words, no `<code>`; `v:term`: only `label` inline.
- **Tones:** `default|blue|amber|green|purple|red|muted` (unknown->`default`); `v:em` aliases `danger=red, accent=blue, ok=green, warn=amber`. Defaults: card `badge-tone`=card tone, `v:callout|step`=`blue`, `v:metric`=`muted` (`delta` literal, colored by `tone`).
- **Markdown/KaTeX:** Outside `v:article`: HTML fragments only (except `v:term formula`); inside: Markdown + `$...$`/`$$...$$` KaTeX (indented code off). In code/math, raw `<...>` is safe; single-escaped entities decode once (`&amp;lt;` for literal `&lt;`). Leave a blank line after raw HTML before Markdown (block `v:*` ends runs). `v:mermaid` source & `code/pre/script/style/textarea` stay literal; no `<ws:wref>` in those or math.
- **State (no JS):** `state="k=v;..."`; `v:trigger` `variant` styles it (`primary` filled, `pill` rounded; other values unstyled); `v:trigger|card|badge` use `ws-set`, `ws-toggle` (to/from empty), `active-when`. Ops: keys, `! == != in empty not-empty && ||` (`in` CSV; `not-empty`=`!empty`).
