---
title: "프론트엔드를 빌드하는 모든 곳에 Rust 도구 마련하기"
blocked-by: 261227-bug-launcher-hides-failed-frontend-build
related:
  261227-bug-launcher-hides-failed-frontend-build: prerequisite; splits out the launcher frontend-build-failure fix so it lands on develop ahead of the engine
  261225-epic-scenery-world-engine: epic of the scenery world engine, this is its child 11. It comes to develop with the art landing
  261227-refactor-scenery-world-direct-rustc-build: changes how the engine is compiled, on the art branch. Implements the build.mjs cargo/rustc PATH fallback (8542); its compare mode can be revisited for CI later (8544)
dropped: 2026-12-28
---
# Rust toolchain for every place that builds the frontend

## Background

The scenery world engine is a Rust crate, `agents-plugin-tool/scenery-world/`. The dashboard build compiles it to WASM and puts it into a bundle. The crate is **not on develop yet**. It arrives with the art landing. From that commit on, `node frontend/build.mjs` fails on every machine that has no Rust.

The Owner decided that this is right: Rust is mandatory, and a build without it fails. Several places that build the frontend have no Rust today. This ticket prepares them so that the art landing breaks no builder, and lands before or together with the art landing.

The separate fix for the plugin launcher hiding a failed or missing-`node` frontend build was split into prerequisite ticket `261227-bug-launcher-hides-failed-frontend-build` so it lands on `develop` ahead of the engine.

All line numbers were read on `76aefd3609`, except where the art branch is named. They are evidence, not edit targets.

### The pin

On the art branch at `4614da07c5`:

- `agents-plugin-tool/scenery-world/rust-toolchain.toml`: Rust 1.95.0, target `wasm32-unknown-unknown`, minimal profile. This is the version that the speech addon already uses in CI.
- `build.mjs` refuses every other rustc and prints the install command:
  `rustup toolchain install 1.95.0 --profile minimal --target wasm32-unknown-unknown`
- It sets `RUSTUP_AUTO_INSTALL=0`, so nothing is downloaded behind the build's back. Each builder needs an explicit install step.
- `--target=site` still builds without Rust.

### CI jobs that will meet the Rust step

These four install no Rust today:

| Workflow, job | Runner | Where the frontend is built |
|---|---|---|
| `ws-mcp-ci.yml`, `prep` | ubuntu | `:228`, `node frontend/build.mjs --install` |
| `ws-canary.yml`, `build` | ubuntu | `:272`, through `agents-plugin-tool/scripts/build-release-assets.sh:26` |
| `ws-canary.yml`, `windows-smoke` | windows | `:352` |
| `ws-mcp-release.yml`, `build` | ubuntu | `:328`, `:330` or `:332`, through the same script |

Not affected:

- `pages.yml:127` builds with `--target=site`.
- `werkschaft-tauri-build.yml:201-205` installs 1.95.0 for the speech addon and does not build the frontend.
- The test jobs of `ws-mcp-ci.yml` use the files that `prep` made.
- `windows-smoke` in `ws-mcp-release.yml` does not build the frontend.

### Machines and checkouts

| Place | Known | Open |
|---|---|---|
| Home Mac | Rust 1.95.0 with the target is installed, the engine was built there | whether every process that builds finds cargo/rustc once `(8542)` lands |
| Pooled worktrees, profile `full` | the hook after each acquire runs `node agents-plugin-tool/frontend/build.mjs --install` (setting `worktree.profile.full`, read on Home Mac). A worktree whose hook fails is taken out of use | the same setting on Office, and Rust there |
| wsl-build | Rust 1.95.0 with the target was installed on 2026-12-26 in the build data directory. It is switched on per job and is not on the normal `PATH` | nothing more to install, but each job must set the path |
| Office Windows | needs a one-time install, by Office | not installed as far as known here |
| Remote builds of `scripts/dev.py` | the remote command extends `PATH` for node and go only (`scripts/dev_lib/build.py:99-100`) | **not verified** whether cargo is found there once `(8542)` lands |

Two things follow from the table:

- A machine without Rust loses each `full` worktree it acquires from a develop with the engine, because the hook fails.
- A program started by a desktop app often has a short `PATH` without `~/.cargo/bin`. Under `(8542)`, `build.mjs` itself probes `$CARGO_HOME/bin` and `~/.cargo/bin` so callers do not each need to extend `PATH` (`wsl-build` keeps its own path line).

### The engine's own tests

No CI job runs `cargo test` for the crate. The only one in CI is for the speech addon (`ws-mcp-ci.yml:657-662`, macOS and Windows). The pinned hashes of the generated land in that crate are therefore checked only by hand.

## Decisions

By the Owner, 2026-12-25, whiteboard topic `scenery-daily-procedural`. They are recorded in the epic:

- **(93)=a:** Rust is mandatory at every frontend builder: Home Mac, remote development builds, local Windows builds, and the four CI jobs above. A build without Rust fails.
  Rejected: optional Rust with an empty stand-in for local builds, mandatory only in CI, canary and release.
- **(91)=b:** The built `.wasm` is not committed.
  Rejected: a committed `.wasm` with a stamp of the source hash, so that builders without Rust keep working.
- **(95)=ok:** Rust 1.95.0 with the target `wasm32-unknown-unknown` and the minimal profile.
  Rejected: the newer local version 1.100.1, which would put two Rust versions into one repository.

Confirmed by Main:

- No expected hash of the WASM is committed. A comparison between two hosts gets the hash of the first host as input.
  Reason: a hash is valid for one rustc version only and would conflict between parallel branches.
- A failed frontend build stops the launcher's local build, names cause and remedy, and leaves the last working daemon in place (implemented in prerequisite `261227-bug-launcher-hides-failed-frontend-build`).
  Rejected: today's fallback, which builds a daemon with old or missing bundles.
- **(8541):** The launcher fix lands on `develop` now, ahead of the engine, as its own ticket (`261227-bug-launcher-hides-failed-frontend-build`).
  Rejected: landing everything together with the engine.
- **(8542):** `build.mjs` looks for `cargo` and `rustc` on `PATH`, then in `$CARGO_HOME/bin`, then in `.cargo/bin` of the home directory; the art lead implements it in `261227-refactor-scenery-world-direct-rustc-build`. Callers do not extend `PATH`; `wsl-build` jobs set their own path line.
  Rejected: every caller extends `PATH` itself.
- **(8543):** The engine's `cargo test` runs in its own ubuntu job in `ws-mcp-ci.yml` and is added to the `verdict` job (`:830-872`).
  Rejected: a step in `prep` (15-minute limit, all test jobs wait for it).
- **(8544):** No cross-host hash comparison in CI in this ticket; revisit when `261227-refactor-scenery-world-direct-rustc-build` is in and Windows is shown to produce the same file.
- **(8545):** A missing `node` stops the launcher's local build like a failed frontend build does (implemented in `261227-bug-launcher-hides-failed-frontend-build`). A checkout without a frontend still builds.
  Rejected: keeping the silent skip.

Done separately, not part of this ticket: `(94)=a`, the two generated bundles `gallery-scenery.mjs` and `companion-stage-window.mjs` are no longer tracked.

## Constraints

- **Prerequisite and order.** `261227-bug-launcher-hides-failed-frontend-build` is a prerequisite and lands on `develop` first. This ticket lands before or together with the art landing: CI steps and machines must be ready before or in the same commit as the engine. An install step without the crate does no harm. The `cargo test` job needs the crate.
- **Time limits.** `ws-canary.yml` `windows-smoke` has 15 minutes, `prep` 15, the two build jobs 20. The Result gives the time that the install step adds.
- **One version.** The CI steps read the version from `rust-toolchain.toml`, or a test compares the two, so that a later change of the pin cannot leave CI behind.
- **CI contract tests.** `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` checks the content of the jobs: `prep` (`:827-875`) and the commands that run through `ci_retry.py` (`:2592-2629`).
- Nothing is installed at run time. The daemon needs no Rust.
- Compatibility tier: T0. Only CI, developer build tooling, and local-devenv source fingerprinting behave differently.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Route Facts

Read at `76aefd3609`.

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | three workflows, `ws-mcp-launcher.py` fingerprint + test, `ci_contract_test.go`, `scripts/dev_lib/build.py` verification, two manuals |
| scope.surface | cross-module | CI workflows, launcher source fingerprint, and development scripts/manuals |
| scope.new_public_symbol | no | no new command or option |
| scope.new_type_contract | no | no stored format changes |
| scope.test_surface | existing | `agents-plugin-wsflow/tests/test_ws_mcp_launcher_fingerprint.py`, `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`, `scripts/test_dev_frontend.py` |
| complexity.reuse_points | confirmed | the Rust step at `werkschaft-tauri-build.yml:201-205` and `ws-mcp-ci.yml:649-653` |
| complexity.side_effect_risk | moderate | CI job runtime budgets and `full` worktree acquire hooks across Home Mac and Office |
| risk.correctness | moderate | several hosts and CI workflows, two machines not yet verified with the crate |
| risk.fit | low | known CI and fingerprint patterns, no new parts at run time |
| risk.test | moderate | requires green CI/canary/release dry-run plus multi-host verification once the crate arrives |
| risk.security_or_contract | low | T0 CI/dev tooling only; CI contract tests guard workflow drift |

## Phases

### Phase 1: Rust on every builder

Prerequisite: `261227-bug-launcher-hides-failed-frontend-build`. Lands before or together with the art landing.

Goals:

- An install step for the pinned toolchain in the four CI jobs, before the frontend build.
- The engine's `cargo test --locked` in its own ubuntu job in `ws-mcp-ci.yml`, added to `verdict` (`:830-872`), per `(8543)`.
- Home Mac and Office: a `full` worktree acquired from a develop with the engine builds its frontend.
- One-time installs: Office Windows (by Office). `wsl-build` has the toolchain; its jobs set the path.
- Remote builds of `scripts/dev.py`: verify whether `cargo` and `rustc` are found on the remote host once `(8542)` lands in `261227-refactor-scenery-world-direct-rustc-build` (callers do not extend `PATH`).
- The fingerprint of the local sources ignores the Rust output. `local_devenv_source_fingerprint` (`ws-mcp-launcher.py:587-649`) walks all of `agents-plugin-tool/` and does not skip a directory named `target`. After the landing, each Rust build would make the sources look changed, and the launcher would announce a newer source build that does not exist. Found by reading.
- Measure a cold launcher build that includes the Rust engine step and raise `RUNTIME_BUILD_TIMEOUT` (`ws-mcp-launcher.py:24`, currently 120 s) if it does not fit in 120 s (follow-up from `(8547)` in `261227-bug-launcher-hides-failed-frontend-build`).
- `ai-docs/manuals/ws-mcp.md` and `ai-docs/manuals/testing.md` name Rust where they list what a build needs.

Verification:

- One green run of `ws-mcp-ci.yml` and one of the canary, including `windows-smoke`, on a commit that contains the engine. One run of the release workflow that publishes nothing.
- The contract tests require the install step in all four jobs, before the build.
- `cargo test` in CI fails on a changed hash. Shown once on a throwaway commit.
- `worktree.acquire` with the profile `full` succeeds on Home Mac and on Office.
- `python3 scripts/dev.py rerun daemon` with the remote build succeeds, and `--local` as well. The daemon contains the engine.
- A machine without Rust: the build stops with the install command, and the daemon that was running stays usable.
- A Rust build does not change the source fingerprint.
- Cold launcher build with the Rust engine step is measured and recorded in the Result; `RUNTIME_BUILD_TIMEOUT` is raised if the measured cold build does not fit in 120 s.


## Resolution (2026-12-28)

Dropped on 2026-12-28. The Rust toolchain was needed only by the invented-world scenery engine (`261225-epic-scenery-world-engine`, on unmerged branches). The Owner stopped that line together with the real-earth landscape work, (395)=a and (397)=a, so nothing on develop needs Rust to build the frontend. Home Main confirmed the drop.
