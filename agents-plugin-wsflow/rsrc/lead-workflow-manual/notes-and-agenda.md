### Notes and agenda

- **Agenda (`agenda.set`):** live working-memory channel always shown at the top of session state and after compaction—record active tasks, open pointers, settled context, and next steps with enough detail to resume cleanly, and clear with `agenda.clear` when work ends.
- **Notes (`note.write`):** non-obvious facts future sessions would re-derive, in the narrowest layer (`worktree` < `clone` < `machine`); keep code, rationale, and ticket state in their own files. Set `expose_to_workers: true` for binding rules (omission resets `false` on overwrite); workers report facts instead of writing notes.
