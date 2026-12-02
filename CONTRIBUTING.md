# Contributing to Werkschaft

Bug reports, feature requests, documentation improvements, and reproducible
examples help improve Werkschaft. Use the issue forms for public reports.
Report suspected vulnerabilities privately through
[GitHub Security Advisories](https://github.com/kang-sw/werkschaft/security/advisories/new),
as described in [SECURITY.md](SECURITY.md#reporting-a-vulnerability).

## Report a bug or propose a feature

Search [existing issues](https://github.com/kang-sw/werkschaft/issues) first.
For bugs, include your Werkschaft version, OS and architecture, download format,
AI harness when relevant, reproduction steps, expected behavior, and what
actually happened. Small examples and relevant logs are especially useful.
Remove credentials, tokens, private paths, and conversation content you do not
want published.

For features, describe the problem, who encounters it, and the outcome you need.
Include alternatives you have tried and any platform constraints.

## Make a change

Code in this repository is authored by AI agents; human-authored code is not
accepted. Contributions use the ticket workflow in [AGENTS.md](AGENTS.md) and
[the workflow guide](ai-docs/WORKFLOW.md): a lead settles the design, a worker
implements a ticket, and an independent reviewer checks the result. Create the
corresponding ticket before implementation and link it in the pull request.

Read AGENTS.md and the manuals it declares for the paths you change. Follow the
style of those files and keep each pull request focused on one change.
Include the reason for your approach in the commit's `## AI Context` section.

## Check your work

Run checks appropriate to the changed paths and include the command and result
in your pull request. Common entry points, from the repository root:

```sh
# Native runtime and tooling
cd agents-plugin-tool
go test ./...
```

```sh
# Desktop shell (Node 24+; install pinned dependencies first)
cd agents-plugin-tool/desktop
npm ci --no-audit --no-fund
npm test
```

```sh
# Public download generator and site contracts (no extra dependencies)
node --test scripts/test-werkschaft-release-data.mjs
node --check site/download.js
node scripts/build-werkschaft-release-data.mjs --offline
```

See the [desktop development guide](agents-plugin-tool/desktop/README.md) for
native builds and launch smoke checks. For site changes, inspect desktop and
mobile widths in English and Korean, including each OS download choice.
If a check cannot run, state the limitation and what you verified instead.

## Submit a pull request

Use the pull request template to describe the problem, resulting behavior,
ticket, and verification. Include screenshots for visible UI changes and call
out compatibility or signing changes. The project's workflow and approval
rules remain in AGENTS.md.
