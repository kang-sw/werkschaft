package wsdashboard

import "net/http"

// The network document has its own policy container. A srcdoc mounted directly
// in a nonced host would inherit that host's script/style and base-uri policy.
// No content is stored or read here; the verified parent fills this opaque frame.
func (d *Daemon) handleOverlaySandbox(w http.ResponseWriter, r *http.Request) {
	if !readMethod(w, r) {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "frame-src 'self'; frame-ancestors 'self'; sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox")
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><script>
addEventListener("message", function receive(e) {
  if (e.source !== parent || e.origin !== location.origin || e.data?.wsOverlayBoot !== "document" || typeof e.data.srcdoc !== "string" || e.data.srcdoc.length > 30000000) return;
  removeEventListener("message", receive);
  document.open(); document.write(e.data.srcdoc); document.close();
});
parent.postMessage({wsOverlayBoot:"ready"}, "*");
</script>`))
}
