---
title: "ws-interact: 로컬 인터랙티브 리뷰 앱 마운트 및 피드백 회수 아이디어"
---

# ws-interact: Local Interactive Review App Mount and Feedback Handoff

## Background

Agents sometimes produce or operate over large local artifact sets (for example, hundreds of generated images, parameter grids, or side-by-side variants) where a static `<wb:panel>` or `<ws:view>` summary is awkward for fast human triage, tagging, or parameter selection.

The root idea is a lightweight way for Werkschaft to launch a local interactive review surface for an existing local directory or bundle and deliver the user's structured review feedback back to the bound agent session.

## Decisions

- **2026-12-22 (`(6639)=a`, Owner decision):** Park this concept as a single root `idea/` ticket and drop the unmerged 2-ticket Local-First pivot (`261221-feat-ws-interact-local-mount-delta-handoff`, `261221-feat-ws-interact-thin-uikit-and-authoring`, and its Korean launcher/overlay mockup) before implementation.
  - **Rejected:** Shipping the full 2-ticket v1 architecture (new `ws/interact.mount` MCP tool + role/authority inventory gates, direct-src capability HTTP server with entry-HTML `<head>` stream rewriting and authenticated `MessagePort` handshake, mount-only 24h capability TTL + guarded reopen, persistent `Entry.Interact` JSONL delta/shallow-patch/tombstone store with `since_last_handoff`/`throughRev` tracking, protected daemon-state feedback files with a new `fs_cache_guard.go` exception, `.interact.json` inbox claim/steer + rotated-session recovery, authenticated `Esc` bridge forwarding, Remote Chat compact timeline projection, plus a separate Thin UI Kit ticket).
  - **Rationale:** The 8 permanent cross-subsystem protocol surfaces created ongoing maintenance and security-review tax across Whiteboard, Inbox, `fs_cache_guard`, Remote Chat, and MCP inventory that outweighed current real-world usage frequency, where static `<wb:panel src>`, `<ws:view>`, or ad-hoc local HTML tools already cover most cases.

## Constraints

- **Re-entry bar:** Do not promote to `todo/` or `ready/` until repeated real-world workflows demonstrate clear recurring demand that existing `<wb:panel>`, `<ws:view>`, and local scripts cannot reasonably satisfy.
- **Scope discipline on re-entry:** When revisiting, start from the smallest possible one-shot design (for example, launching a local review view and returning a single structured feedback payload) rather than reintroducing persistent incremental delta stores, custom capability TTL tiers, `fs_cache_guard` exceptions, or Remote Chat projections upfront.

## Phases

### Phase 1: Re-scope minimal one-shot interactive review handoff (unscheduled)

Deferred pending real-world demand meeting the re-entry bar above. If revived, define the minimal caller surface, security boundary, and one-shot feedback delivery contract through fresh discussion before drafting implementation phases.
