---
title: "좌측 레일 하단 글자가 이탈리아어와 포르투갈어에서 잘림"
---

# Rail footer label is cut off in Italian and Brazilian Portuguese

## Background

With the session rail at its narrow width of 220px, the footer label (`.rfoot`) has 196px of room. The Italian text needs 201px and the Brazilian Portuguese text 215px, so both are cut off. All other languages fit. It was measured on develop `86d74e5a4d` during the footer overlap work, and that work does not change it.

Paths are under `agents-plugin-tool/`.

## Open Decision Queue

Last ID: (8607)

- (8607) [open] [technical] Shorten the two translations over a smaller font or tighter padding - only two of the languages are affected, and the layout is right for the others.

## Phases

### Phase 1: Make both labels fit

Acceptance:

- At a rail width of 220px the footer label fits in every shipped language, and a browser test checks this for all of them.
- The shortened texts keep their meaning.
