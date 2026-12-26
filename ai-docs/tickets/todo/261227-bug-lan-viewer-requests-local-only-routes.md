---
title: "LAN에서 읽기 전용으로 열면 로컬 전용 주소를 불러 오류가 쌓임"
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: found this while repairing the fixture of TestGalleryGlobalPanelsBrowser and leaves that test red for this ticket
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list needs this stem until the fix lands
---

# A read-only LAN page calls routes that only a local page may use

## Background

A dashboard page opened from another machine on the LAN is read-only: the server
leaves out the local marker (`data-sysopen`) and refuses the local-only routes.
The page's scripts call three of those routes anyway, on load or on an event, so
every LAN page collects failed requests in its console.

Seen in scenario 4b of `TestGalleryGlobalPanelsBrowser`
(`gallery-global-panels.browser.cjs:268`, "4b zero errors"), also when the test
runs alone. Reported by the worker of
`261227-chore-browser-test-stale-expectations-and-fixtures` at `4e2f3cc4f8`:

- `403 /api/config/snapshot?scope=global`, twice. `handleConfigSnapshot` refuses a
  viewer that is not local. `wsBootstrapDisabledHarnessBadges` in
  `dashboard-stream-patches.js` asks for it without a check; the second caller is
  probably onboarding (not confirmed).
- `404 /api/http-auth/requests`. `dashboard-http-auth-requests.js` asks on load.
- `404 /api/frontend-errors`. `handleFrontendError` answers 404 to a page that is
  not local; `frontend/src/frontend-recovery/http.ts` posted a
  `ResizeObserver loop completed with undelivered notifications.` report.

The server side is right: these routes are meant for local pages only.

## Decisions

Technical item settled by the lead under the Owner's standing low-risk autonomy.

- (8652) The page stops asking: each of the three callers checks the page's
  existing local-viewer marker first and sends nothing when the page is not local.
  Rejected: opening the routes to LAN viewers, because that widens access to
  settings, HTTP-auth requests and error reports; and ignoring these errors in the
  browser test, because the failed requests are real.

## Constraints

- No route, status code or access rule changes on the server (T0).
- A local page keeps all three requests exactly as they are.
- Use one shared check for "this page is local", not three copies of the attribute
  name. If a check already exists, use it.
- A LAN page must stay usable without the answers: no disabled-harness badge from
  this source, no HTTP-auth list, no error report.

## Phases

### Phase 1: Skip local-only requests on a LAN page

- Find the second caller of `/api/config/snapshot?scope=global`.
- Look for further callers of local-only routes on a LAN page load and handle them
  the same way, or list them in the Result.
- Say in the Result where the `ResizeObserver` report comes from, if the reason is
  easy to see. Fixing it is not part of this ticket.

Verification:

- `TestGalleryGlobalPanelsBrowser` passes, with the "4b zero errors" assertion
  unchanged. If the allow-list names this test, remove its entry.
- A test shows that a LAN page sends none of the three requests and a local page
  still sends them.
