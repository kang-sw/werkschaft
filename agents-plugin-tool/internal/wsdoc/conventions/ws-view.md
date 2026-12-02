# Interactive views

Author `<ws:view>` for structured or interactive panels. Start the opening tag at physical line start (column 0); indented or fenced blocks stay literal. In `<wb:panel>`, wrap the view in `<wb:raw>...</wb:raw>` with the view opening on its own line.

Views also render directly in finished chat and Companion Messenger replies: server-sanitized, in sandboxed auto-resizing frames. Use no `<script>` or `<iframe>`; keep Messenger layouts compact for ~300px bubbles.

| Family | Tags and useful attributes |
|---|---|
| Diagram | `v:mermaid height/title/active`; nested `v:node for/title/summary/tone/badge/w/h`, `v:scene label/focus`, `v:beat title/focus/tone/badge` |
| Layout | `v:split cols="1:2"`, `v:grid cols="2"`, `v:stack`, `v:row align` |
| Tabs | `v:tabs state="tab"`; `v:tab value/label` with body |
| Content | `v:card title/subtitle/badge/badge-tone/tone`, `v:callout title/tone`, `v:badge tone/dot`, `v:kv k/v/mono/tone` |
| State | `v:trigger`, `v:card`, `v:badge`: `ws-set/ws-toggle/active-when`; `v:when expr` |
| Detail | `v:popover when/title/align` after its trigger; `v:drawer when/title` in flow |

Tones: `default`, `blue`, `amber`, `green`, `purple`, `red`, `muted` (unknown → `default`). Card `badge-tone` defaults to its card tone; callouts default to `blue`. `dot` (badge) and `mono` (kv) are presence flags: omit to disable, even `="false"` enables them. Row `align` accepts `between` or `end`; omitted uses start alignment. Mermaid `title` labels the diagram region; `active` is the initially selected node ID (without beats).

```xml
<ws:view state="tab=overview">
  <v:mermaid height="430">
    flowchart LR
      A[API] --> B[Store]
    <v:node for="A" title="API" summary="Request boundary">
      <p>Inspect the request.</p>
    </v:node>
    <v:scene label="Boundary" focus="A,B"/>
    <v:beat title="Receive" focus="A">Validate input.</v:beat>
  </v:mermaid>
</ws:view>
```

Declare Mermaid IDs before referencing them. Flowchart/graph nodes become tiles; stateDiagram-v2, classDiagram, erDiagram, sequenceDiagram, and gantt retain native SVG targets with highlighting, panning, and details. Other types (timeline, gitGraph, pie, mindmap) provide full-diagram overview with beat narratives. Scene/beat `focus` accepts comma-separated IDs.

`<ws:wref>` works in node, card, and beat bodies; use the shared reference syntax. Keep diagram source literal and body formatting simple HTML.

Root `state="key=value;other=value"` initializes string state. On triggers, cards, and badges, `ws-set="key=value"` assigns state; `ws-toggle="key=value"` toggles that value to/from empty. `active-when="expr"` controls active styling. Pure expressions support keys, `!`, `==`, `!=`, `in` (comma-separated values), `empty`, `not-empty` (`!empty` alias), `&&`, and `||`; use no JavaScript.

Keep narrow-pane titles/summaries short and detail on demand; wide panes unfold side sheets/beat rails. Start at readable 100%; use Fit for overview and focused arrow keys to step.
