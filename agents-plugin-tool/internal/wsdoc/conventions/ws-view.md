# Interactive whiteboard views

Author `<ws:view>` inside a `<wb:panel>` body for interactive diagrams or structured panels.

| Family | Tags and useful attributes |
|---|---|
| Diagram | `v:mermaid height`; nested `v:node for/title/summary/tone/w/h`, `v:scene label/focus`, `v:beat title/focus` |
| Layout | `v:split cols="1:2"`, `v:grid cols="2"`, `v:stack`, `v:row align="between"` |
| Tabs | `v:tabs state="tab"`; `v:tab value/label` with body |
| Content | `v:card title/subtitle/badge/tone`, `v:callout title/tone`, `v:badge tone/dot`, `v:kv k/v/mono` |
| State | `v:trigger ws-set/ws-toggle/active-when`, `v:when expr` |
| Detail | `v:popover when/title/align` after its trigger; `v:drawer when/title` in flow |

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

Root `state="key=value;other=value"` initializes string state. Actions use `ws-set="key=value"` or `ws-toggle="key=value"`. Pure expressions support keys, `!`, `==`, `!=`, `in` (comma-separated values), `empty`, `not-empty` (`!empty` alias), `&&`, and `||`; use no JavaScript.

Keep narrow-pane titles/summaries short and detail on demand; wide panes unfold side sheets/beat rails. Start at readable 100%; use Fit for overview and focused arrow keys to step.
