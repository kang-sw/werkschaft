package wsdashboard

import (
	"html/template"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wssplash"
)

// A page or frame navigated while the daemon starts (or after a startup
// abort) gets the boot page instead of the JSON snapshot. It loads nothing
// but itself: no asset route is served yet. Its script polls /health with no
// give-up, so it outlives a listener restart and a slow cutover, and reloads
// once /health has answered 200 for the reload delay. The delay doubles with
// each reload that lands back on the boot page (the record is per tab, under
// startupBootReloadKey), so a daemon that turns healthy and restarts again
// and again is not reloaded in a tight loop.
const (
	startupBootPollMs        = 750
	startupBootStallMs       = 10000 // abandons a poll the daemon accepted but never answers
	startupBootReloadMinMs   = 500
	startupBootReloadMaxMs   = 30000
	startupBootReloadBlindMs = 4000  // no usable sessionStorage, so no reload count
	startupBootReloadResetMs = 60000 // a reload older than this no longer counts

	// startupBootReloadKey is the sessionStorage key of the reload record,
	// "<count>:<epoch ms>".
	startupBootReloadKey = "ws-startup-boot-reload"

	// startupBootCSP admits the page's own inline style and script, polls of
	// this origin, and framing by the dashboard shell only.
	startupBootCSP = "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'; " + frameAncestorsSelf
)

// startupBootConfig is the page script's data.
type startupBootConfig struct {
	Labels  map[string]string `json:"labels"`
	Waiting string            `json:"waiting"`
	Total   int               `json:"total"`

	PollMs   int    `json:"pollMs"`
	StallMs  int    `json:"stallMs"`
	MinMs    int    `json:"minMs"`
	MaxMs    int    `json:"maxMs"`
	BlindMs  int    `json:"blindMs"`
	ResetMs  int    `json:"resetMs"`
	StoreKey string `json:"storeKey"`
}

var startupBootTmpl = template.Must(template.New("startup-boot").Parse(`<!DOCTYPE html>
<html lang="{{.Lang}}" data-theme="{{.Theme}}" data-lang="{{.Lang}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>
:root{color-scheme:dark;--bg:` + themeColorDark + `;--card:#1e2024;--track:#2b2d32;--fg:#e7e7e4;--dim:#a2a6ad;--primary:#7aa2ff;--shadow:0 2px 4px rgb(0 0 0 / .55),0 8px 22px rgb(0 0 0 / .4)}
:root[data-theme=light]{color-scheme:light;--bg:` + themeColorLight + `;--card:#ffffff;--track:#e9e8e3;--fg:#1b1d21;--dim:#5f646b;--primary:#2b62d9;--shadow:0 2px 4px rgb(0 0 0 / .16),0 6px 18px rgb(0 0 0 / .10)}
*{box-sizing:border-box}
html,body{margin:0;background:var(--bg)}
body{min-height:100vh;display:grid;place-items:center;padding:16px;color:var(--fg);font:14px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,"Noto Sans KR",sans-serif}
:lang(ko){word-break:keep-all}
#startup-boot{width:100%;max-width:440px;min-width:0;padding:22px;border-radius:12px;background:var(--card);box-shadow:var(--shadow);overflow-wrap:anywhere}
h1{margin:0 0 14px;font-size:18px;line-height:1.3;text-wrap:balance}
.row{display:flex;justify-content:space-between;gap:12px;margin-bottom:8px;font-size:13px}
#startup-step{flex:none;color:var(--dim);font-variant-numeric:tabular-nums}
#startup-progress{height:6px;border-radius:999px;background:var(--track);overflow:hidden}
#startup-progress-fill{height:100%;border-radius:999px;background:var(--primary)}
[data-mode=indeterminate] #startup-progress-fill{width:35%;animation:sweep 1.4s ease-in-out infinite}
@keyframes sweep{from{transform:translateX(-100%)}to{transform:translateX(286%)}}
@media(prefers-reduced-motion:reduce){[data-mode=indeterminate] #startup-progress-fill{width:100%;opacity:.45;animation:none}}
#startup-hint{margin:14px 0 0;color:var(--dim);font-size:13px;text-wrap:pretty}
</style>
</head>
<body>
<main id="startup-boot">
<h1>{{.Title}}</h1>
<div class="row"><span id="startup-stage" role="status" data-stage="{{.Stage}}">{{.Label}}</span><span id="startup-step">{{if .Measured}}{{.Seq}} / {{.Total}}{{end}}</span></div>
<div id="startup-progress" role="progressbar" aria-labelledby="startup-stage" aria-valuemin="0"{{if .Measured}} aria-valuemax="{{.Total}}" aria-valuenow="{{.Seq}}" data-mode="determinate"{{else}} data-mode="indeterminate"{{end}}><div id="startup-progress-fill"{{if .Measured}} style="width:{{.Percent}}%"{{end}}></div></div>
<p id="startup-hint" hidden>{{.Hint}}</p>
</main>
<script>
(function () {
  "use strict";
  var cfg = {{.Config}};
  function el(id) { return document.getElementById(id); }
  var stageEl = el("startup-stage"), stepEl = el("startup-step"), bar = el("startup-progress"), fill = el("startup-progress-fill");
  var readySince = -1, delay = -1;

  // A sandboxed frame without allow-same-origin can neither read /health nor
  // open sessionStorage: it keeps the page it was served.
  if (window.origin === "null") return;
  el("startup-hint").hidden = false;

  function text(node, value) { if (node.textContent !== value) node.textContent = value; }

  // An unlisted stage (a cutover) and an unreachable daemon show the generic
  // copy with indeterminate progress.
  function show(stage, seq, total) {
    var known = typeof stage === "string" && Object.prototype.hasOwnProperty.call(cfg.labels, stage);
    var measured = known && seq > 0 && total > 0;
    stageEl.setAttribute("data-stage", typeof stage === "string" ? stage : "");
    text(stageEl, known ? cfg.labels[stage] : cfg.waiting);
    text(stepEl, measured ? seq + " / " + total : "");
    bar.setAttribute("data-mode", measured ? "determinate" : "indeterminate");
    if (measured) {
      bar.setAttribute("aria-valuemax", total);
      bar.setAttribute("aria-valuenow", seq);
    } else {
      bar.removeAttribute("aria-valuemax");
      bar.removeAttribute("aria-valuenow");
    }
    fill.style.width = measured ? Math.round(Math.min(seq / total, 1) * 100) + "%" : "";
  }

  // Reading window.sessionStorage itself throws where storage is blocked.
  function reloadDelay() {
    try {
      var store = window.sessionStorage, now = Date.now();
      var last = (store.getItem(cfg.storeKey) || "").split(":"), age = now - last[1];
      var count = age >= 0 && age < cfg.resetMs && last[0] > 0 ? Math.min(+last[0], 16) : 0;
      store.setItem(cfg.storeKey, (count + 1) + ":" + now);
      return Math.min(cfg.minMs * Math.pow(2, count), cfg.maxMs);
    } catch (_) {
      return cfg.blindMs;
    }
  }

  function waiting(status) {
    readySince = -1;
    show(status && status.stage, status && status.seq, status && status.total);
    setTimeout(poll, cfg.pollMs);
  }

  function ready() {
    var now = performance.now();
    show("ready", cfg.total, cfg.total);
    if (readySince < 0) readySince = now;
    if (delay < 0) delay = reloadDelay();
    var left = readySince + delay - now;
    if (left <= 0) { location.reload(); return; }
    setTimeout(poll, Math.min(Math.ceil(left), cfg.pollMs));
  }

  function poll() {
    var stalled = new AbortController();
    var stall = setTimeout(function () { stalled.abort(); }, cfg.stallMs);
    fetch("/health", { cache: "no-store", credentials: "same-origin", signal: stalled.signal }).then(function (res) {
      return res.status === 200 ? true : res.json();
    }).catch(function () { return null; }).then(function (answer) {
      clearTimeout(stall);
      if (answer === true) ready(); else waiting(answer);
    });
  }
  poll();
})();
</script>
</body>
</html>
`))

// documentNavigation reports whether r loads a page or a frame, which shows
// its answer to a person, rather than being a script's or a client's request.
// Accept decides only for a browser that sends neither Sec-Fetch header.
func documentNavigation(r *http.Request) bool {
	mode, dest := r.Header.Values("Sec-Fetch-Mode"), r.Header.Values("Sec-Fetch-Dest")
	if len(mode) == 0 && len(dest) == 0 {
		return strings.Contains(strings.ToLower(strings.Join(r.Header.Values("Accept"), ",")), "text/html")
	}
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "document", "iframe":
		return true
	}
	return r.Header.Get("Sec-Fetch-Mode") == "navigate"
}

// wantsStartupBootPage reports whether r gets the boot page before the full
// handler serves. The machine-read routes answer JSON to every caller.
func wantsStartupBootPage(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	switch path := r.URL.Path; {
	case path == "/health", path == StartupStatusPath, path == ProxyHTTPPath, strings.HasPrefix(path, "/api/"):
		return false
	}
	return documentNavigation(r)
}

// startupStageLabels is the localized label of every numbered startup stage.
func startupStageLabels(lang string) map[string]string {
	return map[string]string{
		wssplash.StageLock:       wsi18n.T(lang, "startup.stage.lock"),
		wssplash.StageMetadata:   wsi18n.T(lang, "startup.stage.metadata"),
		wssplash.StageSubsystems: wsi18n.T(lang, "startup.stage.subsystems"),
		wssplash.StageAgents:     wsi18n.T(lang, "startup.stage.agents"),
		wssplash.StageServer:     wsi18n.T(lang, "startup.stage.server"),
		wssplash.StageIndex:      wsi18n.T(lang, "startup.stage.index"),
		wssplash.StageReady:      wsi18n.T(lang, "startup.stage.ready"),
	}
}

// writeUnready answers a request the daemon cannot serve yet with 503: the
// boot page for a document navigation, else the JSON status snapshot.
func (s *daemonHandlerSwitcher) writeUnready(w http.ResponseWriter, r *http.Request) {
	st := s.status.snapshot(false)
	if !wantsStartupBootPage(r) {
		writeJSON(w, http.StatusServiceUnavailable, st)
		return
	}
	lang, _ := requestLang(r)
	labels := startupStageLabels(lang)
	waiting := wsi18n.T(lang, "startup.boot.waiting")
	label, known := labels[st.Stage]
	if !known {
		label = waiting
	}
	measured := known && st.Seq > 0 && st.Total > 0
	percent := 0
	if measured {
		percent = (st.Seq*100 + st.Total/2) / st.Total
	}
	var b strings.Builder
	_ = startupBootTmpl.Execute(&b, map[string]any{
		"Lang":     lang,
		"Theme":    requestTheme(r),
		"Title":    wsi18n.T(lang, "startup.boot.title"),
		"Hint":     wsi18n.T(lang, "startup.boot.hint"),
		"Stage":    st.Stage,
		"Label":    label,
		"Measured": measured,
		"Seq":      st.Seq,
		"Total":    st.Total,
		"Percent":  percent,
		"Config": startupBootConfig{
			Labels: labels, Waiting: waiting, Total: wssplash.TotalStages,
			PollMs: startupBootPollMs, StallMs: startupBootStallMs,
			MinMs: startupBootReloadMinMs, MaxMs: startupBootReloadMaxMs,
			BlindMs: startupBootReloadBlindMs, ResetMs: startupBootReloadResetMs,
			StoreKey: startupBootReloadKey,
		},
	})
	admitShellFrame(w, startupBootCSP)
	writeHTMLStatus(w, http.StatusServiceUnavailable, b.String())
}
