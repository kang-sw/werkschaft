### Tracker

Personal and team tasks and topics. Helpers report progress to the lead. Read `{{.McpNamespace}}/playbook.read(name: "tracker")` for full rules (`tracker-assign`, `tracker-admin`, `tracker-hooks` for rarer work).

- **Recording.** Unasked, only update or close the user's assigned item via `tk:item.status` or `tk:item.close` with `origin="agent-auto"`. Write anything else when asked, in `workflow.lang` or the user's language.
- **Query.** Call `{{.McpNamespace}}/tracker.query`. Omit `store` to list stores and profiles. Filter by `scope` (`mine`, `received`, `assigned`, `team`, `related`, `all`), `item`, `kind`, `status`, `project`, `text`, or `q`. Follow `wiki:<name>/<path>` via `{{.McpNamespace}}/wiki.query` or `wiki.update`.
- **Commands.** Batch one store in `<tk:store name="...">` using `tk:item.create`, `tk:item.edit`, `tk:item.status`, `tk:item.close`, `tk:item.move`, `tk:item.hide`, `tk:comment.add`, `tk:comment.edit`, or `tk:comment.hide`. Send standalone `<tk:sync/>` to sync now.
