package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/html"
)

// Every anchor has an isolated home, outside tree and daemon. host0 has no
// registered session or Project, including after restarting the daemon.
type outsideParityFixture struct {
	*outsideFixture
	anchor string
}

func startOutsideParityFixture(t *testing.T, anchor string) *outsideParityFixture {
	t.Helper()
	base := wstestutil.CanonicalTempDir(t)
	o := &outsideFixture{home: filepath.Join(base, "home"), away: filepath.Join(base, "away", "site")}
	for _, dir := range []string{o.home, o.away} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", o.home)
	t.Setenv("USERPROFILE", o.home)
	for _, key := range []string{"GH_CONFIG_DIR", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "KUBECONFIG", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "APPDATA"} {
		t.Setenv(key, "")
	}
	o.pageFixture = &pageFixture{dir: filepath.Join(base, "daemon"), project: filepath.Join(base, "project"), src: newPageFake()}
	if err := os.MkdirAll(o.project, 0o755); err != nil {
		t.Fatal(err)
	}
	if anchor != LocalBrowseAnchor {
		register(t, o.dir, anchor, o.project, time.Now())
	}
	p := &outsideParityFixture{outsideFixture: o, anchor: anchor}
	p.start(t)
	return p
}

func (p *outsideParityFixture) start(t *testing.T) {
	t.Helper()
	p.d = startIndexedDaemon(t, p.dir, p.src, time.Hour, lanMode)
	wstestutil.Wait(t, "outside parity index loaded", func() (bool, string) {
		_, present := p.d.Index().Session(p.anchor)
		ready := p.d.Index().Loaded() && (p.anchor == LocalBrowseAnchor || present)
		return ready, fmt.Sprintf("loaded=%t session=%t", p.d.Index().Loaded(), present)
	})
	if p.anchor == LocalBrowseAnchor {
		if _, present := p.d.Index().Session(LocalBrowseAnchor); present {
			t.Fatal("host0 must work without a session Project")
		}
	}
	p.local, p.lan = fsViewers(t, p.pageFixture)
	p.agent = asAgent(p.local)
}

func (p *outsideParityFixture) request(t *testing.T, v viewer, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.RemoteAddr, r.Host = v.peer, v.host
	if method == http.MethodPost || v.browser {
		r.Header.Set("Origin", "http://"+v.host)
	}
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/json")
	}
	if v.cookie != "" {
		r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: v.cookie})
	}
	if v.localCookie {
		addLocalhostTestCookie(t, p.d, r)
	}
	for key, value := range headers {
		if value == "" {
			r.Header.Del(key)
		} else {
			r.Header.Set(key, value)
		}
	}
	if v.agent {
		r = agentCurl(r)
	}
	w := httptest.NewRecorder()
	p.d.Handler().ServeHTTP(w, r)
	return w
}

func (p *outsideParityFixture) mint(t *testing.T, v viewer, path string) (*httptest.ResponseRecorder, fsOutsideAnswer) {
	t.Helper()
	body, err := json.Marshal(fsOutsideRequest{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	w := p.request(t, v, http.MethodPost, "/s/"+p.anchor+"/fs/outside", string(body), nil)
	var a fsOutsideAnswer
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
			t.Fatalf("decode outside mint: %v", err)
		}
	}
	return w, a
}

func (p *outsideParityFixture) ownerMint(t *testing.T, path, kind string) fsOutsideAnswer {
	t.Helper()
	w, a := p.mint(t, p.local, path)
	if w.Code != http.StatusOK || a.Kind != kind {
		t.Fatalf("owner mint = %d %+v, want 200 %s", w.Code, a, kind)
	}
	return a
}

func outsideParityResponse(t *testing.T, w *httptest.ResponseRecorder, status int, content string) {
	t.Helper()
	if w.Code != status || !strings.Contains(w.Body.String(), content) {
		t.Fatalf("response = %d %q, want %d containing %q", w.Code, w.Body.String(), status, content)
	}
}

// Parse rendered attributes so tests redeem the renderer's URLs, including
// escaped path characters, instead of reconstructing expected links.
func outsideParityURL(t *testing.T, markup, tag, attr, suffix string) string {
	t.Helper()
	z := html.NewTokenizer(strings.NewReader(markup))
	for {
		switch z.Next() {
		case html.ErrorToken:
			t.Fatalf("no %s[%s] ending in %q", tag, attr, suffix)
		case html.StartTagToken, html.SelfClosingTagToken:
			token := z.Token()
			if token.Data != tag {
				continue
			}
			for _, a := range token.Attr {
				if a.Key == attr {
					u, err := url.Parse(a.Val)
					if err == nil && strings.HasSuffix(u.Path, suffix) {
						return a.Val
					}
				}
			}
		}
	}
}

// Extract a rendered attribute value verbatim without URL parsing, for
// attributes that hold native OS paths such as body[data-abs].
func outsideParityAttr(t *testing.T, markup, tag, attr string) string {
	t.Helper()
	z := html.NewTokenizer(strings.NewReader(markup))
	for {
		switch z.Next() {
		case html.ErrorToken:
			t.Fatalf("no %s[%s]", tag, attr)
		case html.StartTagToken, html.SelfClosingTagToken:
			token := z.Token()
			if token.Data != tag {
				continue
			}
			for _, a := range token.Attr {
				if a.Key == attr {
					return a.Val
				}
			}
		}
	}
}

func (p *outsideParityFixture) refusedPath(t *testing.T, target string) {
	t.Helper()
	w := p.request(t, p.local, http.MethodGet, target, "", nil)
	// The router canonicalizes literal dot segments before dispatch (Go 1.23
	// sends 301; newer stdlib sends 307). Follow that response once to verify
	// the resulting URL still cannot read a parent.
	if w.Code == http.StatusMovedPermanently || w.Code == http.StatusTemporaryRedirect {
		target = w.Header().Get("Location")
		if !strings.HasPrefix(target, "/s/"+p.anchor+"/fs/") {
			t.Fatalf("unexpected traversal redirect: %s", target)
		}
		w = p.request(t, p.local, http.MethodGet, target, "", nil)
	}
	outsideParityResponse(t, w, http.StatusNotFound, "")
}

func outsideParityTargets(t *testing.T, markup string) (string, string) {
	t.Helper()
	return outsideParityURL(t, markup, "a", "href", "/next note.md"),
		outsideParityURL(t, markup, "img", "src", "/img/plot.png")
}

func TestOutsideParityMintViewerPolicy(t *testing.T) {
	for _, anchor := range []string{"livesession", LocalBrowseAnchor} {
		t.Run(anchor, func(t *testing.T) {
			p := startOutsideParityFixture(t, anchor)
			path := p.write(t, p.away, "page.html", "<h1>OWNER-PARITY</h1>")
			a := p.ownerMint(t, path, "frame")
			for _, target := range []string{a.Frame, a.View} {
				outsideParityResponse(t, p.request(t, p.local, http.MethodGet, target, "", nil), 200, "OWNER-PARITY")
			}
			pwa := p.lan
			pwa.name, pwa.peer, pwa.browser = "PWA", p.local.peer, true
			for _, v := range []viewer{p.lan, pwa} {
				t.Run(v.name, func(t *testing.T) {
					w, _ := p.mint(t, v, path)
					outsideParityResponse(t, w, 404, "")
					for _, target := range []string{a.Frame, a.View} {
						w := p.request(t, v, http.MethodGet, target, "", nil)
						outsideParityResponse(t, w, 404, "")
						if strings.Contains(w.Body.String(), "OWNER-PARITY") || strings.Contains(w.Body.String(), path) {
							t.Fatal("remote refusal disclosed outside content or path")
						}
					}
				})
			}
			w, agentAnswer := p.mint(t, p.agent, path)
			if anchor == LocalBrowseAnchor {
				outsideParityResponse(t, w, 404, "")
				for _, target := range []string{a.Frame, a.View} {
					outsideParityResponse(t, p.request(t, p.agent, http.MethodGet, target, "", nil), 404, "")
				}
			} else {
				outsideParityResponse(t, w, 200, "")
				outsideParityResponse(t, p.request(t, p.agent, http.MethodGet, agentAnswer.Frame, "", nil), 200, "OWNER-PARITY")
			}
			body, _ := json.Marshal(fsOutsideRequest{Path: path})
			for name, headers := range map[string]map[string]string{
				"foreign origin": {"Origin": "http://elsewhere.invalid"},
				"opaque origin":  {"Origin": "null"},
				"missing origin": {"Origin": ""},
				"cross site":     {"Sec-Fetch-Site": "cross-site"},
			} {
				t.Run(name, func(t *testing.T) {
					outsideParityResponse(t, p.request(t, p.local, http.MethodPost, "/s/"+anchor+"/fs/outside", string(body), headers), 403, "")
				})
			}
			for name, headers := range map[string]map[string]string{
				"foreign origin": {"Origin": "http://elsewhere.invalid"},
				"script fetch":   {"Sec-Fetch-Dest": "empty"},
			} {
				t.Run(name+" serve", func(t *testing.T) {
					for _, target := range []string{a.Frame, a.View} {
						outsideParityResponse(t, p.request(t, p.local, http.MethodGet, target, "", headers), 404, "")
					}
				})
			}
			if anchor == LocalBrowseAnchor {
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				_, err := p.d.DaemonCurl(ctx, DaemonCurlRequest{Method: http.MethodPost, Path: "/s/host0/fs/outside", Body: string(body)})
				var control *DaemonControlError
				if !errors.As(err, &control) || control.Code != "forbidden_path" {
					t.Fatalf("host0 daemon.curl mint = %v, want forbidden_path", err)
				}
			}
		})
	}
}

func TestOutsideParityPDFAndMedia(t *testing.T) {
	for _, anchor := range []string{"livesession", LocalBrowseAnchor} {
		t.Run(anchor, func(t *testing.T) {
			p := startOutsideParityFixture(t, anchor)
			for _, file := range []struct{ name, kind, mime, body string }{
				{"document.PDF", "pdf", "application/pdf", "%PDF-1.7\nPARITY-PDF\n%%EOF"},
				{"clip.MP4", "video", "video/mp4", "PARITY-VIDEO\x00bytes"},
				{"sound.OPUS", "audio", "audio/ogg", "PARITY-AUDIO\x00bytes"},
			} {
				t.Run(file.kind, func(t *testing.T) {
					path := p.write(t, p.away, file.name, file.body)
					a := p.ownerMint(t, path, file.kind)
					index := p.write(t, p.away, "index.md", "[open]("+file.name+")")
					md := p.ownerMint(t, index, "markdown")
					tab := outsideParityURL(t, md.HTML, "a", "href", "/"+file.name)
					for _, target := range []string{a.Src, tab} {
						w := p.request(t, p.local, http.MethodGet, target, "", nil)
						outsideParityResponse(t, w, 200, file.body)
						h := w.Header()
						if h.Get("Content-Type") != file.mime || h.Get("X-Content-Type-Options") != "nosniff" ||
							h.Get("Referrer-Policy") != "no-referrer" || h.Get("Cache-Control") != "no-store" {
							t.Fatalf("media headers = %v", h)
						}
						if file.kind == "pdf" {
							policy := h.Get("Content-Security-Policy")
							for _, directive := range []string{"default-src 'none'", "object-src 'self'", "frame-src 'self'", "base-uri 'none'", "form-action 'none'", "frame-ancestors 'self'"} {
								if !strings.Contains(policy, directive) {
									t.Errorf("PDF policy lacks %s: %s", directive, policy)
								}
							}
							if strings.Contains(policy, "script-src") {
								t.Errorf("PDF unexpectedly allows scripts: %s", policy)
							}
						}
						w = p.request(t, p.local, http.MethodGet, target, "", map[string]string{"Range": "bytes=0-3"})
						if w.Code != http.StatusPartialContent || w.Body.String() != file.body[:4] ||
							w.Header().Get("Content-Range") != fmt.Sprintf("bytes 0-3/%d", len(file.body)) ||
							w.Header().Get("Accept-Ranges") != "bytes" || w.Header().Get("Content-Type") != file.mime {
							t.Fatalf("range = %d %q %v", w.Code, w.Body.String(), w.Header())
						}
						for _, v := range []viewer{p.lan, p.agent} {
							if file.kind == "pdf" || target == tab || anchor == LocalBrowseAnchor || !v.agent {
								outsideParityResponse(t, p.request(t, v, http.MethodGet, target, "", nil), 404, "")
							}
						}
						if file.kind == "pdf" {
							for _, headers := range []map[string]string{
								{"Sec-Fetch-Site": "cross-site"}, {"Origin": "http://elsewhere.invalid"}, {screenshotRenderHeader: "1"},
							} {
								outsideParityResponse(t, p.request(t, p.local, http.MethodGet, target, "", headers), 404, "")
							}
						}
					}
					if file.kind == "pdf" {
						w, _ := p.mint(t, p.agent, path)
						outsideParityResponse(t, w, 404, "")
					}
				})
			}
		})
	}
}

func TestOutsideParityHTMLFileTabAndSVG(t *testing.T) {
	for _, anchor := range []string{"livesession", LocalBrowseAnchor} {
		t.Run(anchor, func(t *testing.T) {
			p := startOutsideParityFixture(t, anchor)
			p.write(t, p.away, "style.css", "/* PARITY-CSS */")
			p.write(t, p.away, "img/plot.png", "PARITY-IMAGE")
			p.write(t, filepath.Dir(p.away), "secret.txt", "PARENT-SECRET")
			source := "<h1>PARITY-HTML</h1><link rel=stylesheet href=style.css><img src=img/plot.png>"
			for _, name := range []string{"page.html", "page.HTM"} {
				t.Run(name, func(t *testing.T) {
					path := p.write(t, p.away, name, source)
					mdPath := p.write(t, p.away, "index.md", "[open]("+name+")")
					md := p.ownerMint(t, mdPath, "markdown")
					targets := []string{outsideParityURL(t, md.HTML, "a", "href", "/"+name)}
					if anchor != LocalBrowseAnchor {
						targets = append(targets, FileSrc(anchor, path))
					}
					for _, target := range targets {
						w := p.request(t, p.local, http.MethodGet, target, "", nil)
						if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "/s/"+anchor+"/fs/oview/") {
							t.Fatalf("outside HTML tab = %d %v", w.Code, w.Header())
						}
						view := w.Header().Get("Location")
						w = p.request(t, p.local, http.MethodGet, view, "", nil)
						outsideParityResponse(t, w, 200, "PARITY-HTML")
						policy := w.Header().Get("Content-Security-Policy")
						for _, directive := range []string{"sandbox allow-scripts;", "connect-src 'none';", "form-action 'none'", "default-src http://" + p.local.host + under(view, "") + ";"} {
							if !strings.Contains(policy, directive) {
								t.Errorf("HTML policy lacks %q: %s", directive, policy)
							}
						}
						if strings.Contains(policy, "allow-same-origin") {
							t.Fatal("outside HTML must retain opaque sandbox origin")
						}
						u, err := url.Parse(view)
						if err != nil {
							t.Fatal(err)
						}
						for _, resource := range []struct{ tag, attr, suffix, body string }{
							{"link", "href", "style.css", "PARITY-CSS"}, {"img", "src", "img/plot.png", "PARITY-IMAGE"},
						} {
							ref, err := url.Parse(outsideParityURL(t, w.Body.String(), resource.tag, resource.attr, resource.suffix))
							if err != nil {
								t.Fatal(err)
							}
							outsideParityResponse(t, p.request(t, p.local, http.MethodGet, u.ResolveReference(ref).String(), "", nil), 200, resource.body)
						}
						for _, rel := range []string{"../secret.txt", "img/../../secret.txt"} {
							p.refusedPath(t, under(view, rel))
						}
						outsideParityResponse(t, p.request(t, p.local, http.MethodGet, target, "", map[string]string{"Sec-Fetch-Site": "cross-site"}), 404, "")
					}
				})
			}
			svg := "<svg xmlns=\"http://www.w3.org/2000/svg\"><script>window.bad=1</script></svg>"
			path := p.write(t, p.away, "art.svg", svg)
			a := p.ownerMint(t, path, "frame")
			if a.View != "" || a.Frame == "" {
				t.Fatalf("SVG mint unexpectedly became an HTML viewer: %+v", a)
			}
			index := p.write(t, p.away, "svg.md", "[art](art.svg)")
			md := p.ownerMint(t, index, "markdown")
			targets := []string{outsideParityURL(t, md.HTML, "a", "href", "/art.svg")}
			if anchor != LocalBrowseAnchor {
				targets = append(targets, FileSrc(anchor, path))
			}
			for _, target := range targets {
				w := p.request(t, p.local, http.MethodGet, target, "", nil)
				outsideParityResponse(t, w, 200, svg)
				if w.Header().Get("Location") != "" || w.Header().Get("Content-Type") != "image/svg+xml" ||
					!strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") ||
					strings.Contains(w.Header().Get("Content-Security-Policy"), "allow-scripts") {
					t.Fatalf("SVG image response = %v", w.Header())
				}
			}
		})
	}
}

func TestOutsideParityMarkdownScopedTargets(t *testing.T) {
	for _, anchor := range []string{"livesession", LocalBrowseAnchor} {
		t.Run(anchor, func(t *testing.T) {
			p := startOutsideParityFixture(t, anchor)
			source := "# PARITY-MARKDOWN\n[next](next%20note.md) ![plot](img/plot.png)\n[escape](../secret.txt) ![escape](../secret.png)"
			path := p.write(t, p.away, "start.md", source)
			p.write(t, p.away, "next note.md", "# PARITY-NEXT\n[child](nested/child.md) ![plot](img/plot.png)\n[parent](../secret.txt)")
			p.write(t, p.away, "nested/child.md", "# PARITY-CHILD")
			p.write(t, p.away, "img/plot.png", "PARITY-PNG")
			p.write(t, filepath.Dir(p.away), "secret.txt", "PARENT-SECRET")
			p.write(t, filepath.Dir(p.away), "secret.png", "PARENT-IMAGE")
			a := p.ownerMint(t, path, "markdown")
			markups := []string{a.HTML}
			if anchor != LocalBrowseAnchor {
				w := p.request(t, p.local, http.MethodGet, FileSrc(anchor, path), "", nil)
				outsideParityResponse(t, w, 200, "PARITY-MARKDOWN")
				markups = append(markups, w.Body.String())
			}
			for _, markup := range markups {
				link, image := outsideParityTargets(t, markup)
				for _, target := range []string{link, image} {
					if !strings.HasPrefix(target, "/s/"+anchor+"/fs/ofile/") {
						t.Fatalf("relative target bypasses scoped ofile: %s", target)
					}
				}
				next := p.request(t, p.local, http.MethodGet, link, "", nil)
				outsideParityResponse(t, next, 200, "PARITY-NEXT")
				child := outsideParityURL(t, next.Body.String(), "a", "href", "/nested/child.md")
				outsideParityResponse(t, p.request(t, p.local, http.MethodGet, child, "", nil), 200, "PARITY-CHILD")
				outsideParityResponse(t, p.request(t, p.local, http.MethodGet, image, "", nil), 200, "PARITY-PNG")
				for _, body := range []string{markup, next.Body.String()} {
					if strings.Contains(body, "href=\"../secret") || strings.Contains(body, "src=\"../secret") ||
						strings.Contains(body, "/secret.txt\"") || strings.Contains(body, "/secret.png\"") {
						t.Fatal("outside parent target became active markup")
					}
				}
				for _, rel := range []string{"../secret.txt", "../secret.png", "nested/../../secret.txt"} {
					p.refusedPath(t, under(link, rel))
				}
				pwa := p.lan
				pwa.peer, pwa.browser = p.local.peer, true
				for _, v := range []viewer{p.lan, pwa, p.agent} {
					for _, target := range []string{link, image} {
						outsideParityResponse(t, p.request(t, v, http.MethodGet, target, "", nil), 404, "")
					}
				}
				for _, headers := range []map[string]string{
					{"Sec-Fetch-Site": "cross-site"}, {"Origin": "http://elsewhere.invalid"}, {screenshotRenderHeader: "1"},
				} {
					for _, target := range []string{link, image} {
						outsideParityResponse(t, p.request(t, p.local, http.MethodGet, target, "", headers), 404, "")
					}
				}
				unauthenticated := p.local
				unauthenticated.localCookie = false
				if w := p.request(t, unauthenticated, http.MethodGet, image, "", nil); w.Code != http.StatusUnauthorized {
					t.Fatalf("ofile must require localhost authentication: %d", w.Code)
				}
				page := p.write(t, p.away, "page.html", "<h1>PARITY-HTML</h1>")
				htmlAnswer := p.ownerMint(t, page, "frame")
				for _, target := range []string{htmlAnswer.Frame, htmlAnswer.View} {
					swapped := strings.Replace(strings.Replace(target, "/ocap/", "/ofile/", 1), "/oview/", "/ofile/", 1)
					outsideParityResponse(t, p.request(t, p.local, http.MethodGet, swapped, "", nil), 404, "")
				}
				other := LocalBrowseAnchor
				if anchor == LocalBrowseAnchor {
					other = "livesession"
				}
				outsideParityResponse(t, p.request(t, p.local, http.MethodGet, strings.Replace(link, "/s/"+anchor+"/", "/s/"+other+"/", 1), "", nil), 404, "")
				clock := &capClock{now: time.Now()}
				p.d.fsNow = clock.read
				clock.advance(fsCapabilityTTL + time.Second)
				outsideParityResponse(t, p.request(t, p.local, http.MethodGet, link, "", nil), 404, "")
				outsideParityResponse(t, p.request(t, p.local, http.MethodGet, image, "", nil), 404, "")
				p.d.fsNow = nil
			}
		})
	}
}

func TestOutsideParityWideFolder(t *testing.T) {
	for _, anchor := range []string{"livesession", LocalBrowseAnchor} {
		t.Run(anchor, func(t *testing.T) {
			p := startOutsideParityFixture(t, anchor)
			for _, folder := range []string{p.home, filepath.Join(p.home, "Downloads")} {
				t.Run(filepath.Base(folder), func(t *testing.T) {
					path := p.write(t, folder, "start.md", "[next](next%20note.md) ![plot](img/plot.png)")
					p.write(t, folder, "next note.md", "SIBLING-TEXT")
					p.write(t, folder, "img/plot.png", "SIBLING-IMAGE")
					a := p.ownerMint(t, path, "markdown")
					markups := []string{a.HTML}
					if anchor != LocalBrowseAnchor {
						w := p.request(t, p.local, http.MethodGet, FileSrc(anchor, path), "", nil)
						outsideParityResponse(t, w, 200, "")
						markups = append(markups, w.Body.String())
					}
					for _, markup := range markups {
						if strings.Contains(markup, "/fs/ofile/") || strings.Contains(markup, "<img") || strings.Contains(markup, "href=\"next") {
							t.Fatal("wideFolder Markdown granted sibling links/images")
						}
					}
					// Wide folders emit no target URL. Pin redemption with a
					// correctly signed file-only ofile grant as well.
					g := outsideGrant{Root: folder, Name: "start.md", Only: true}
					project, _ := p.d.outsideProject(anchor)
					token := p.d.mintOutside(fsOutFileRoutePart, anchor, project, g)
					tab := p.d.capabilityURL(fsOutFileRoutePart, token, anchor, "start.md")
					outsideParityResponse(t, p.request(t, p.local, http.MethodGet, tab, "", nil), 200, "")
					for _, rel := range []string{"next%20note.md", "img/plot.png"} {
						outsideParityResponse(t, p.request(t, p.local, http.MethodGet, under(tab, rel), "", nil), 404, "")
					}
					page := p.write(t, folder, "page.html", "<h1>ONLY-PAGE</h1>")
					htmlAnswer := p.ownerMint(t, page, "frame")
					for _, target := range []string{htmlAnswer.Frame, htmlAnswer.View} {
						outsideParityResponse(t, p.request(t, p.local, http.MethodGet, target, "", nil), 200, "ONLY-PAGE")
						outsideParityResponse(t, p.request(t, p.local, http.MethodGet, under(target, "img/plot.png"), "", nil), 404, "")
					}
				})
			}
			folder := filepath.Join(p.home, "Downloads", "site")
			path := p.write(t, folder, "start.md", "[next](next%20note.md) ![plot](img/plot.png)")
			p.write(t, folder, "next note.md", "NESTED-NEXT")
			p.write(t, folder, "img/plot.png", "NESTED-PLOT")
			a := p.ownerMint(t, path, "markdown")
			link, image := outsideParityTargets(t, a.HTML)
			outsideParityResponse(t, p.request(t, p.local, http.MethodGet, link, "", nil), 200, "NESTED-NEXT")
			outsideParityResponse(t, p.request(t, p.local, http.MethodGet, image, "", nil), 200, "NESTED-PLOT")
		})
	}
}

func TestOutsideParityCredentialPolicy(t *testing.T) {
	for _, anchor := range []string{"livesession", LocalBrowseAnchor} {
		t.Run(anchor, func(t *testing.T) {
			p := startOutsideParityFixture(t, anchor)
			path := p.write(t, p.home, ".ssh/credentials.txt", "FIXTURE-CREDENTIAL")
			a := p.ownerMint(t, path, "text")
			if a.Text != "FIXTURE-CREDENTIAL" {
				t.Fatalf("owner credential policy lost explicit local access: %+v", a)
			}
			w, _ := p.mint(t, p.agent, path)
			want := http.StatusForbidden
			if anchor == LocalBrowseAnchor {
				want = http.StatusNotFound
			}
			outsideParityResponse(t, w, want, "")
			htmlPath := p.write(t, p.home, ".ssh/page.html", "<h1>FIXTURE-CREDENTIAL</h1>")
			frame := p.ownerMint(t, htmlPath, "frame")
			for _, target := range []string{frame.Frame, frame.View} {
				outsideParityResponse(t, p.request(t, p.local, http.MethodGet, target, "", nil), 200, "FIXTURE-CREDENTIAL")
				outsideParityResponse(t, p.request(t, p.agent, http.MethodGet, target, "", nil), 404, "")
			}
			w, _ = p.mint(t, p.lan, path)
			outsideParityResponse(t, w, 404, "")
		})
	}
}

func TestOutsideParityRemintAfterExpiryAndRestart(t *testing.T) {
	for _, anchor := range []string{"livesession", LocalBrowseAnchor} {
		t.Run(anchor, func(t *testing.T) {
			p := startOutsideParityFixture(t, anchor)
			clock := &capClock{now: time.Unix(1_800_000_000, 0)}
			p.d.fsNow = clock.read
			path := p.write(t, p.away, "page.html", "<h1>REMINT-CONTENT</h1>")
			p.write(t, p.away, "style.css", "REMINT-CSS")
			a := p.ownerMint(t, path, "frame")
			for _, reason := range []string{"expiry", "restart"} {
				t.Run(reason, func(t *testing.T) {
					if reason == "expiry" {
						clock.advance(fsCapabilityTTL + time.Second)
					} else {
						p.d.Close()
						p.start(t)
						p.d.fsNow = clock.read
					}
					outsideParityResponse(t, p.request(t, p.local, http.MethodGet, a.Frame, "", nil), 404, "")
					nav := map[string]string{"Sec-Fetch-Dest": "document", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Site": "none"}
					w := p.request(t, p.local, http.MethodGet, a.View, "", nav)
					outsideParityResponse(t, w, 200, "data-mint=\"/s/"+anchor+"/fs/outside\"")
					if strings.Contains(w.Body.String(), "REMINT-CONTENT") || w.Header().Get("Location") != "" {
						t.Fatal("stale document GET served content or minted a redirect")
					}
					mint := outsideParityURL(t, w.Body.String(), "body", "data-mint", "/fs/outside")
					abs := outsideParityAttr(t, w.Body.String(), "body", "data-abs")
					if abs != path && filepath.ToSlash(abs) != filepath.ToSlash(path) {
						t.Fatalf("remint changed source file: %q (want %q)", abs, path)
					}
					body, _ := json.Marshal(fsOutsideRequest{Path: abs})
					freshResponse := p.request(t, p.local, http.MethodPost, mint, string(body), nil)
					outsideParityResponse(t, freshResponse, 200, "")
					var fresh fsOutsideAnswer
					if err := json.Unmarshal(freshResponse.Body.Bytes(), &fresh); err != nil {
						t.Fatal(err)
					}
					if fresh.View == "" || fresh.View == a.View || fresh.Frame == a.Frame {
						t.Fatal("remint did not return fresh URLs")
					}
					outsideParityResponse(t, p.request(t, p.local, http.MethodGet, fresh.View, "", nav), 200, "REMINT-CONTENT")
					outsideParityResponse(t, p.request(t, p.local, http.MethodGet, under(fresh.View, "style.css"), "", nil), 200, "REMINT-CSS")
					for _, v := range []viewer{p.lan, p.agent} {
						outsideParityResponse(t, p.request(t, v, http.MethodGet, a.View, "", nav), 404, "")
					}
					a = fresh
				})
			}
		})
	}
}
