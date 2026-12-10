---
name: lead-coauthor-paged-document
description: Co-author a human-facing paged document (slide deck or A4 report) with the user, step by step, in standalone HTML with optional PDF baking. Use when the user wants training material, a presentation, or a report that people read, built and reviewed step by step, or a reusable template that gives such documents a shared look. Code, AGENTS.md, manuals, and other working documents an AI rereads route to lead-audit-doc.
---

<ws-preload playbook="lead-coauthor-paged-document">
# Co-author Paged Document

Call `wsflow/playbook.read(name: "lead-coauthor-paged-document", session_key: <your key, omit if fresh>)` and execute the returned procedure
inline against the current user request. If the playbook cannot be loaded, stop
and report that blocker.
</ws-preload>
