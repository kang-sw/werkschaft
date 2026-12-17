---
title: 외부 웹 격리 샌드박스(web-research) 보고 채널 구조 검토
related:
  261217-feat-unify-explore-web-research-mailbox-reporting: sibling explore unification ticket; (5553)=c and (5576)=a split isolated web-research reporting into this follow-up
---

# 외부 웹 격리 샌드박스(web-research) 보고 채널 구조 검토

## Background

The `web-research` agent runs in a `WebResearchOnly` sandbox where MCP tools are
stripped and `mailbox: false`, isolating untrusted web content from local ws
control surfaces (session keys, local tools) to defend against web prompt
injection.

This isolation leaves open how web-research reports findings back to its parent.
Origin context: sibling ticket 261217-feat-unify-explore-web-research-mailbox-reporting
split the isolated web-research reporting gap into this follow-up ((5553)=c, (5576)=a).

Open design question for a future pass: keep the current stdout / auto-relay
reporting path, or design a narrowly scoped parent-report channel that does not
expose local ws tools or session keys.

## Phases

### Phase 1: Evaluate web-research reporting channel options

Compare keeping stdout/auto-relay reporting against a narrowly scoped
parent-report channel, without exposing local ws tools or session keys.
