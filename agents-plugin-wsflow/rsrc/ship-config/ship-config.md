---
kind: print
---

# Ship Config

Write a ship config for a project that has none.

1. Ask the user, in one response: sub-project, public or private target,
   version strategy (manual semver, auto-increment patch, date-based,
   `git describe`, or another explicit rule), build and publish commands, tag
   format and whether the tag is pushed, post-ship steps, and whether releases
   ship a cut point through a release branch. Also ask who owns each step
   (lead or release sublead; mark lead-owned steps `**Lead:**`), whether the
   release uses a dedicated checkout, any release prose (notes/changelog,
   files and languages), and which CI must pass on the exact release head
   before the Final Gate, including which non-target staging branch is
   pushed for it.
2. Write the config from the template below to `ai-docs/ship/<proj>.md`
   (public) or `ai-docs/ship/<proj>.local.md` (private), and confirm it with
   the user before continuing.

## Template

`ship-handler` runs every step in the order the config states (default:
Pre-flight → Version → Release Branch Cut/Merge → version bump and release
prose → Build and CI → Final Gate → Promote, Publish, tag push → Post-ship).
Before the Final Gate it pushes only a non-target branch a pre-Final-Gate
step names. Promote, Publish, and tag pushes run only after the user approves
the exact release head; a `**Lead:**` prefix keeps a step with the lead.

```markdown
# Ship: <proj>

## Pre-flight
- <check command>

## Version Strategy
<how the version is derived or bumped - specific enough that no judgment is needed at ship time>

## Release Branch
<!-- optional; makes every gated release a cut-point release -->
- Cut: <create the release branch at the cut point in the current checkout or a dedicated checkout the handler acquires>
- Merge release target: <merge the release target into the release branch>
- Promote: <publish step: fast-forward the release target to the approved release head>
- Merge back: <post-ship step: merge the release branch into the review track>

## Release Notes
<!-- optional; reader-facing prose the handler delegates -->
- File: <release notes or changelog path>
- Languages: <languages to write>

## Build
- <build or package command>
- <optional: push a non-target staging branch before the Final Gate and run CI on the exact release head>

## Tag
Format: `<prefix><version>` (e.g. `v1.2.3` or `proj-2024.04.19`)
Push: yes

## Publish
- <publish command and target>

## Post-ship
- <optional post-ship steps>
```

Omit sections that do not apply.
