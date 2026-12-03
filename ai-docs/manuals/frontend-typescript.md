---
summary: Required before adding or changing dashboard frontend modules under agents-plugin-tool/frontend or the generated asset directory - TypeScript authoring rule, build pipeline, and where compiled output goes
---

# Frontend TypeScript

## Rule

New independent frontend modules and new pure frontend logic are authored in
TypeScript: ESM, `strict: true`, under `agents-plugin-tool/frontend/src/`. They
compile into the git-ignored `agents-plugin-tool/internal/wsdashboard/assets/generated/`
and the daemon embeds that directory.

The existing `.js` assets (the classic-script fragments the dashboard and
whiteboard concatenate, and their `vm` tests) are not migrated by this rule. Do
not convert one as a side effect of another change; a conversion is its own
change.

## Layout

| Path | Role |
| --- | --- |
| `frontend/src/<name>.ts` | One entry per top-level non-test file; becomes `generated/<name>.mjs`. |
| `frontend/src/**/*.test.ts` | `node:test` unit tests, run on the `.ts` directly (Node type stripping). |
| `frontend/build.mjs` | esbuild bundle (ESM, es2022) of every entry. |
| `frontend/tsconfig.json`, `tsconfig.test.json` | `tsc` only; browser modules get no Node globals, tests do. esbuild strips types and reports none. |
| `internal/wsdashboard/assets/generated/` | Build output, git-ignored. Only `PLACEHOLDER` is tracked. |
| `internal/wsdashboard/generated_assets.go` | `generatedAsset(name)`: the dev root when dev assets are on, else the embedded copy. |

Shared code lives in subdirectories of `src/` (for example `src/lib/`) so it is
not mistaken for an entry. Spell relative imports with the `.ts` extension; the
tsconfig enables `erasableSyntaxOnly`, so no enums or parameter properties.

## Commands

Run from `agents-plugin-tool/frontend/`:

| Command | Does |
| --- | --- |
| `npm ci` | Install the pinned toolchain (esbuild, typescript, @types/node). |
| `npm run verify` | `tsc` on `tsconfig.json` (browser modules, no Node types) and `tsconfig.test.json` (tests, Node types), plus the unit tests. CI and release run it. |
| `node build.mjs [--install]` | Build once; `--install` runs `npm ci` first unless a content stamp (package files, OS, CPU) matches. |
| `node build.mjs --watch` | Rebuild on save; with dev assets on, the next request serves it. |
| `node build.mjs --check` | Compile in memory, write nothing, never installs. |
| `node build.mjs --target=site` | Build the standalone remote-chat PWA into git-ignored `site/remote/app.mjs`. |
| `node build.mjs --target=site --check` | Check the standalone PWA compilation in memory without writing output. |

A full build takes tens of milliseconds.

## Where the build runs

Node is a build-time dependency only; the daemon and the shipped binary need
none. `go build` and `go test` never invoke Node, so the build must already
have run when a binary embeds modules:

- `scripts/dev.py` (`rerun daemon`) builds the frontend before either go build.
  With no `node` on PATH it warns, saying whether any generated module is present.
- `build-release-assets.sh` and the Windows smoke jobs build it before go build
  and assert the seed and companion stage modules exist and are non-empty.
- `ws-mcp-CI` builds it, runs `verify`, and sets `WS_REQUIRE_FRONTEND_BUILD=1`
  so the Go smoke test fails, instead of skipping, if a module is missing.
- A clean checkout that skips the build still compiles and passes `go test`:
  `PLACEHOLDER` keeps the embed valid and the build-dependent smoke test skips.
  The launcher builds the frontend before source-build repair when Node is
  available. The companion stage uses its Canvas2D tints when the module is absent.

## Consuming a module

Read it with `generatedAsset("<name>.mjs")`. With dev assets on it reads only
the dev root, so a module missing there is an error, not a fallback to the
embedded copy. Each call returns a fresh copy of the bytes; cache them. Serve
it like the other lazy-loaded ES modules (content-hashed name, behind the
access guard; see `companion_vrm_asset.go`). Add a tracked Go test that reads the module through
`generatedAssetFrom` with a temp dev root, as `generated_assets_test.go` does,
so the test does not depend on a build having run.

## Do not

- Commit anything under `assets/generated/` except `PLACEHOLDER`.
- Add a runtime Node dependency, or load TypeScript in the browser.
- Name a ticket, commit, or this repository's layout in text a module emits to
  an agent; `shipped-surface-boundary.md` governs that.
