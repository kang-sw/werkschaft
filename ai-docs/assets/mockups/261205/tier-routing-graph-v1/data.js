// Tier routing graph mockup — fixture data.
// Mirrors the shape the real editor reads (WsTierModel view): terminals in the
// depth-0 palette and nodes with a default "*" pointer plus optional size
// exceptions. Edge targets use the real graph's data-id vocabulary:
//   "n:<node>"  another group / user group
//   "caller"    implicit fallthrough to the caller harness
//   "@caller"   explicit caller harness, "@lead" root lead harness
//   "h:<harness>" (optional pin = size), "b:<bundle>"
(function () {
  "use strict";

  // Destination families. Every terminal resolves to exactly one family; the
  // family hue colours wires, node accents, legend swatches and micro chips.
  const dests = [
    { key: "caller", label: "호출자", chip: "@C", dynamic: true, desc: "호출자 하네스로 넘김" },
    { key: "lead", label: "@lead", chip: "@L", dynamic: true, desc: "루트 리드 하네스" },
    { key: "codex", label: "Codex", chip: "Cx", dynamic: false, desc: "codex 하네스" },
    { key: "claude", label: "Claude", chip: "Cl", dynamic: false, desc: "claude 하네스" },
    { key: "agy", label: "AGY", chip: "Ag", dynamic: false, desc: "Antigravity 하네스" },
    { key: "bundle", label: "번들", chip: "Bn", dynamic: false, desc: "번들 (혼합 슬롯)" },
  ];

  const terminals = [
    { id: "caller", type: "caller", title: "호출자 · agy.*", short: "호출자", dest: "caller", harness: "agy" },
    { id: "@caller", type: "dyn", kind: "caller", title: "호출자 하네스", code: "@caller", sub: "agy.*", short: "@caller", dest: "caller", harness: "agy" },
    { id: "@lead", type: "dyn", kind: "lead", title: "루트 리드 하네스", code: "@lead", sub: "agy.*", short: "@lead", dest: "lead", harness: "agy" },
    { id: "h:claude", type: "harness", title: "claude", short: "claude", dest: "claude", harness: "claude" },
    { id: "h:codex", type: "harness", title: "codex", short: "codex", dest: "codex", harness: "codex" },
    { id: "h:agy", type: "harness", title: "agy", short: "agy", dest: "agy", harness: "agy" },
    { id: "b:deep-review", type: "bundle", title: "deep-review", short: "deep-review", dest: "bundle", harness: "codex",
      slots: { S: "codex", M: "codex", L: "claude", XL: "claude" } },
    { id: "b:fast-local", type: "bundle", title: "fast-local", short: "fast-local", dest: "bundle", harness: "agy",
      sub: "agy · gemini-flash · low" },
  ];

  // Standard: 3 depth columns, 18 nodes — mirrors the owner's screenshot.
  const standard = [
    { name: "triage", kind: "group", to: "caller" },
    { name: "compaction-summary", label: "압축 요약기", kind: "role", size: "M", to: "caller" },
    { name: "orchestrate", kind: "group", to: "@lead", exc: [{ size: "XL", to: "b:deep-review" }] },
    { name: "2단계-코드리뷰", kind: "role", size: "M", to: "@lead" },
    { name: "humanic", kind: "user", to: "h:claude" },
    { name: "implement", kind: "group", to: "h:codex" },
    { name: "explore", kind: "group", to: "b:fast-local" },

    { name: "ticket-classifier", kind: "role", size: "M", to: "n:triage" },
    { name: "ticket-selector", kind: "role", size: "S", to: "n:triage" },
    { name: "ship-gate", kind: "role", size: "S", to: "n:orchestrate" },
    { name: "ticket-worker", kind: "role", size: "L", to: "n:orchestrate" },
    { name: "ticket-reviewer", kind: "role", size: "L", to: "n:orchestrate" },
    { name: "delegate-implementer", kind: "role", size: "L", to: "n:implement", exc: [{ size: "XL", to: "h:claude", pin: "XL" }] },
    { name: "critique", kind: "group", to: "n:humanic" },
    { name: "빠른-문서탐색", kind: "user", to: "n:explore" },

    { name: "code-review-fit", kind: "role", size: "M", to: "n:critique" },
    { name: "fresh-reader-audit", kind: "role", size: "L", to: "n:critique" },
    { name: "mockup-writer", kind: "role", size: "M", to: "n:빠른-문서탐색" },
  ];

  // Expanded: 4 depth columns, 22 nodes — several stacked user groups.
  const expanded = [
    { name: "triage", kind: "group", to: "caller" },
    { name: "compaction-summary", label: "압축 요약기", kind: "role", size: "M", to: "caller" },
    { name: "orchestrate", kind: "group", to: "@lead", exc: [{ size: "XL", to: "b:deep-review" }] },
    { name: "humanic", kind: "user", to: "h:claude" },
    { name: "implement", kind: "group", to: "h:codex" },
    { name: "explore", kind: "group", to: "b:fast-local" },
    { name: "design", kind: "group", to: "b:deep-review" },

    { name: "ticket-classifier", kind: "role", size: "M", to: "n:triage" },
    { name: "ticket-selector", kind: "role", size: "S", to: "n:triage" },
    { name: "ship-gate", kind: "role", size: "S", to: "n:orchestrate" },
    { name: "ticket-worker", kind: "role", size: "L", to: "n:orchestrate" },
    { name: "리뷰-파이프라인", kind: "user", to: "n:orchestrate" },
    { name: "delegate-implementer", kind: "role", size: "L", to: "n:implement", exc: [{ size: "XL", to: "h:claude", pin: "XL" }] },
    { name: "critique", kind: "group", to: "n:humanic" },
    { name: "빠른-문서탐색", kind: "user", to: "n:explore" },
    { name: "sage-reviewer", kind: "role", size: "L", to: "n:design" },

    { name: "2단계-코드리뷰", kind: "user", to: "n:리뷰-파이프라인" },
    { name: "review", kind: "group", to: "n:critique" },
    { name: "code-review-fit", kind: "role", size: "M", to: "n:critique" },
    { name: "mockup-writer", kind: "role", size: "M", to: "n:빠른-문서탐색" },

    { name: "ticket-reviewer", kind: "role", size: "L", to: "n:2단계-코드리뷰" },
    { name: "fresh-reader-audit", kind: "role", size: "L", to: "n:review" },
  ];

  window.TierMockData = {
    callerHarness: "agy",
    leadHarness: "agy",
    sizes: ["S", "M", "L", "XL"],
    dests: dests,
    terminals: terminals,
    scenarios: { standard: standard, expanded: expanded },
  };
})();
