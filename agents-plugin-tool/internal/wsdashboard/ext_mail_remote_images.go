package wsdashboard

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wsnetguard"
)

// Host-side proxy for mail-blocked remote images (Decision 1, (6836)=a).
//
// The route never accepts a caller-supplied URL: it resolves the target
// exclusively from the owned archived message's blocked_images_json entry
// for the path image_id, then fetches it with an isolated client (no proxy
// environment, no cookies, no ambient or forwarded headers) under dial-time
// IP pinning, a redirect cap, a 20s deadline, and a 5 MiB body cap. Only
// bytes whose declared Content-Type and sniffed magic agree on one raster
// type are returned. Every upstream failure is answered with the same
// generic 502 so upstream URLs, addresses, and statuses never leak.

// Bounds of one remote-image fetch. The byte cap is enforced on the
// (possibly transport-decompressed) body actually returned, and the timeout
// covers the whole exchange including redirects and the body read.
const (
	extMailRemoteImageMaxBytes     = 5 << 20
	extMailRemoteImageTimeout      = 20 * time.Second
	extMailRemoteImageMaxRedirects = 5
)

// Failure categories for the fetcher. They classify the local log line only;
// the client always receives the one generic 502 body.
var (
	errExtMailRemoteImageInvalidURL   = errors.New("ext mail remote image: invalid upstream URL")
	errExtMailRemoteImageRefused      = errors.New("ext mail remote image: refused upstream address")
	errExtMailRemoteImageRedirect     = errors.New("ext mail remote image: refused upstream redirect")
	errExtMailRemoteImageStatus       = errors.New("ext mail remote image: upstream status not acceptable")
	errExtMailRemoteImageTooLarge     = errors.New("ext mail remote image: upstream body too large")
	errExtMailRemoteImageInvalidImage = errors.New("ext mail remote image: upstream body is not an accepted raster image")
	errExtMailRemoteImageUpstream     = errors.New("ext mail remote image: upstream fetch failed")
)

// validExtMailRemoteImageID reports whether id is a canonical img-N id as
// minted by the mail HTML sanitizer (mail_html.go recordBlocked): "img-"
// plus a positive decimal with no leading zeros. Anything else is malformed
// (400); a well-formed id with no stored entry is an indistinguishable 404.
func validExtMailRemoteImageID(id string) bool {
	if !strings.HasPrefix(id, "img-") {
		return false
	}
	rest := id[len("img-"):]
	if rest == "" || (len(rest) > 1 && rest[0] == '0') {
		return false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(rest, 10, 64)
	return err == nil && n > 0
}

// safeMailInlineBlobImageMIME is the mail-blob inline raster allowlist. It
// mirrors safeInlineBlobImageMIME (the shared chat-blob helper, which stays
// unchanged) and additionally permits image/avif so archived inline CID
// images can render inline. Callers keep the nosniff header and the forced
// download disposition for non-inline types.
func safeMailInlineBlobImageMIME(mime string) string {
	return declaredMailRemoteImageMIME(mime)
}

// declaredMailRemoteImageMIME returns the declared Content-Type essence when
// it is an accepted raster type, else "". Parameters (for example a charset
// a server appends) do not affect the essence.
func declaredMailRemoteImageMIME(contentType string) string {
	essence := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	switch essence {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif":
		return essence
	default:
		return ""
	}
}

// extMailRemoteImageFetchAdmitted reports whether an inbound remote-image
// request may trigger an outbound fetch. The dashboard page fetches this
// route same-origin, so a browser request that is present must look like
// that fetch: Sec-Fetch-Site same-origin when present, Sec-Fetch-Dest empty
// (fetch/XHR) when present, and Origin the daemon's own when present.
// Foreign fetch metadata, a non-fetch destination (an implicit <img>,
// navigation, or subresource load from another site), or a foreign Origin
// is refused before any store read or network traffic. Requests with none
// of these headers (non-browser clients and tests) pass.
func extMailRemoteImageFetchAdmitted(r *http.Request) bool {
	if v := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); v != "" && !strings.EqualFold(v, "same-origin") {
		return false
	}
	if v := strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")); v != "" && !strings.EqualFold(v, "empty") {
		return false
	}
	for _, origin := range r.Header.Values("Origin") {
		if strings.TrimSpace(origin) == "" {
			continue
		}
		if !extMailRemoteImageOwnOrigin(origin, r.Host) {
			return false
		}
	}
	return true
}

// extMailRemoteImageOwnOrigin mirrors sameOrigin for one Origin value: an
// http origin naming exactly the host the request addressed.
func extMailRemoteImageOwnOrigin(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return strings.EqualFold(u.Host, host)
}

// handleExtMailArchiveRemoteImage serves one blocked remote image of an
// owned archived message. Owner IDs are opaque byte-exact identities (blank
// after trimming is malformed; values are never rewritten) and drafts are
// not accepted: exactly plugin_id, workspace_ext_id, and ext_msg_id.
func (d *Daemon) handleExtMailArchiveRemoteImage(w http.ResponseWriter, r *http.Request) {
	if d.extMailArchive == nil {
		d.extMailArchiveUnavailable(w)
		return
	}
	if !extMailRemoteImageFetchAdmitted(r) {
		extMailArchiveWriteError(w, http.StatusForbidden, "forbidden", "same-origin fetch required")
		return
	}
	q := r.URL.Query()
	owner := wsmailarchive.Owner{
		PluginID:       q.Get("plugin_id"),
		WorkspaceExtID: q.Get("workspace_ext_id"),
		ExtMsgID:       q.Get("ext_msg_id"),
		DraftID:        q.Get("draft_id"),
	}
	imageID := r.PathValue("image_id")
	if owner.DraftID != "" || !owner.Valid() || !validExtMailRemoteImageID(imageID) {
		extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", "plugin_id, workspace_ext_id, ext_msg_id and a well-formed image_id are required")
		return
	}
	// Minimal indexed read of blocked_images_json only; the store lock is
	// released before any network I/O below.
	rawURL, found, err := d.extMailArchive.BlockedImageURL(r.Context(), owner, imageID)
	if err != nil {
		if errors.Is(err, wsmailarchive.ErrInvalidOwner) {
			extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", "invalid remote image owner")
			return
		}
		fmt.Fprintf(d.log, "dashboard: mail archive remote image lookup failed\n")
		extMailArchiveWriteError(w, http.StatusServiceUnavailable, "unavailable", "mail archive unavailable")
		return
	}
	if !found {
		// Missing message, cross-owner message, and unknown image_id are
		// indistinguishable.
		extMailArchiveWriteError(w, http.StatusNotFound, "not_found", "remote image not found")
		return
	}
	contentType, body, err := d.extMailRemoteImageFetcherInstance().fetch(r.Context(), rawURL)
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: mail archive remote image fetch failed (%s)\n", extMailRemoteImageFailureKind(err))
		extMailArchiveWriteError(w, http.StatusBadGateway, "bad_gateway", "remote image unavailable")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// extMailRemoteImageFailureKind names the internal failure category for the
// local log. It deliberately carries no URL, address, or upstream detail.
func extMailRemoteImageFailureKind(err error) string {
	switch {
	case errors.Is(err, errExtMailRemoteImageInvalidURL):
		return "invalid-url"
	case errors.Is(err, errExtMailRemoteImageRefused):
		return "refused-address"
	case errors.Is(err, errExtMailRemoteImageRedirect):
		return "refused-redirect"
	case errors.Is(err, errExtMailRemoteImageStatus):
		return "upstream-status"
	case errors.Is(err, errExtMailRemoteImageTooLarge):
		return "too-large"
	case errors.Is(err, errExtMailRemoteImageInvalidImage):
		return "invalid-image"
	default:
		return "upstream"
	}
}

// extMailRemoteImageFetcher fetches one recorded remote-image URL under the
// hardened policy above. The zero ready form is built by
// newExtMailRemoteImageFetcher; lookupIP and dial are the resolver/dial
// seam (nil selects production). dial receives only the guard-validated
// numeric IP:port for the hop, so a test dial may rewrite that numeric
// address to a local server after the guard judged the resolved address.
type extMailRemoteImageFetcher struct {
	lookupIP func(ctx context.Context, host string) ([]net.IP, error)
	dial     func(ctx context.Context, network, address string) (net.Conn, error)

	once   sync.Once
	client *http.Client
}

func newExtMailRemoteImageFetcher(lookupIP func(ctx context.Context, host string) ([]net.IP, error), dial func(ctx context.Context, network, address string) (net.Conn, error)) *extMailRemoteImageFetcher {
	return &extMailRemoteImageFetcher{lookupIP: lookupIP, dial: dial}
}

// extMailRemoteImageFetcherInstance returns this daemon's fetcher, building
// it once from the daemon's resolver/dial seam fields. A fetcher assigned
// directly to the daemon field (tests) is kept as is.
func (d *Daemon) extMailRemoteImageFetcherInstance() *extMailRemoteImageFetcher {
	d.extMailRemoteImageOnce.Do(func() {
		if d.extMailRemoteImageFetcher == nil {
			d.extMailRemoteImageFetcher = newExtMailRemoteImageFetcher(d.extMailRemoteImageLookupIP, d.extMailRemoteImageDial)
		}
	})
	return d.extMailRemoteImageFetcher
}

// httpClient builds the isolated transport on first use: no environment
// proxy, no cookie jar, TLS 1.2 or newer, and the fetcher's pinned dialer.
// Written out rather than cloned from http.DefaultTransport so a hook set on
// the shared default by another package cannot bypass the dial guard.
func (f *extMailRemoteImageFetcher) httpClient() *http.Client {
	f.once.Do(func() {
		f.client = &http.Client{
			Transport: &http.Transport{
				Proxy:                  nil,
				DialContext:            f.dialContext,
				TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
				ForceAttemptHTTP2:      true,
				MaxIdleConns:           100,
				MaxIdleConnsPerHost:    8,
				IdleConnTimeout:        90 * time.Second,
				TLSHandshakeTimeout:    10 * time.Second,
				ExpectContinueTimeout:  1 * time.Second,
				MaxResponseHeaderBytes: 1 << 20,
			},
			Timeout:       extMailRemoteImageTimeout,
			CheckRedirect: extMailRemoteImageCheckRedirect,
		}
	})
	return f.client
}

// fetch retrieves rawURL (a stored blocked-image URL, never caller input)
// and returns its validated raster MIME and bytes. The context carries the
// caller's cancellation plus the hard 20s deadline; nothing touches disk.
func (f *extMailRemoteImageFetcher) fetch(ctx context.Context, rawURL string) (string, []byte, error) {
	target, err := normalizeExtMailRemoteImageURL(rawURL)
	if err != nil {
		return "", nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, extMailRemoteImageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", errExtMailRemoteImageInvalidURL, err)
	}
	// A fresh request carries no ambient or forwarded headers: no Cookie,
	// Authorization, Referer, Origin, or dashboard/User-Agent values. The
	// only header set is the explicit raster Accept list.
	req.Header.Set("Accept", "image/png, image/jpeg, image/gif, image/webp, image/avif")
	resp, err := f.httpClient().Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("%w: status %d", errExtMailRemoteImageStatus, resp.StatusCode)
	}
	declared := declaredMailRemoteImageMIME(resp.Header.Get("Content-Type"))
	if declared == "" {
		return "", nil, errExtMailRemoteImageInvalidImage
	}
	if resp.ContentLength > extMailRemoteImageMaxBytes {
		return "", nil, errExtMailRemoteImageTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, extMailRemoteImageMaxBytes+1))
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", errExtMailRemoteImageUpstream, err)
	}
	if len(body) > extMailRemoteImageMaxBytes {
		return "", nil, errExtMailRemoteImageTooLarge
	}
	// Declared type and sniffed magic must agree on the same raster type.
	if sniffed := sniffExtMailRemoteImageMIME(body); sniffed == "" || sniffed != declared {
		return "", nil, errExtMailRemoteImageInvalidImage
	}
	return declared, body, nil
}

// normalizeExtMailRemoteImageURL validates one stored blocked-image URL for
// fetching. Protocol-relative entries are normalized to https (the mail
// sanitizer records them verbatim); backslashes are normalized to slashes
// the way browsers read special-scheme URLs, so the host that is judged is
// the host that would be fetched. Controls and embedded spaces are refused.
func normalizeExtMailRemoteImageURL(raw string) (*url.URL, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return nil, errExtMailRemoteImageInvalidURL
	}
	for _, r := range cleaned {
		if r < 0x20 || r == 0x7f || r == ' ' {
			return nil, errExtMailRemoteImageInvalidURL
		}
	}
	if strings.Contains(cleaned, "\\") {
		cleaned = strings.ReplaceAll(cleaned, `\`, "/")
	}
	if strings.HasPrefix(cleaned, "//") {
		cleaned = "https:" + cleaned
	}
	u, err := url.Parse(cleaned)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errExtMailRemoteImageInvalidURL, err)
	}
	if err := validateExtMailRemoteImageURL(u); err != nil {
		return nil, err
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Fragment = ""
	return u, nil
}

// validateExtMailRemoteImageURL judges one parsed hop URL: http/https only,
// a real host with a usable port and no zone, no opaque form, and never
// embedded credentials.
func validateExtMailRemoteImageURL(u *url.URL) error {
	if u == nil || u.Opaque != "" || u.User != nil {
		return errExtMailRemoteImageInvalidURL
	}
	if scheme := strings.ToLower(u.Scheme); scheme != "http" && scheme != "https" {
		return errExtMailRemoteImageInvalidURL
	}
	host := u.Hostname()
	if host == "" || strings.Contains(host, "%") {
		return errExtMailRemoteImageInvalidURL
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return errExtMailRemoteImageInvalidURL
		}
	}
	return nil
}

// extMailRemoteImageCheckRedirect allows at most 5 redirects, each judged by
// validateExtMailRemoteImageURL (scheme, host, and no URL.User). The client
// sets Referer before this hook, so it is dropped along with any credential
// headers; the initial request carried none. Dial-time IP pinning in
// dialContext re-judges every hop's resolved address.
func extMailRemoteImageCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > extMailRemoteImageMaxRedirects {
		return fmt.Errorf("%w: too many redirects", errExtMailRemoteImageRedirect)
	}
	if err := validateExtMailRemoteImageURL(req.URL); err != nil {
		return fmt.Errorf("%w: %v", errExtMailRemoteImageRedirect, err)
	}
	req.Header.Del("Referer")
	req.Header.Del("Authorization")
	req.Header.Del("Proxy-Authorization")
	req.Header.Del("Cookie")
	req.Header.Del("Origin")
	return nil
}

// extMailRemoteImageRefuseAddr is the dial-time address policy: loopback,
// unspecified (including 0.0.0.0/8), link-local (including the cloud
// metadata address), and multicast/broadcast addresses are refused, judged
// after unmapping IPv4-in-IPv6 forms. Public and RFC1918 LAN addresses are
// allowed so corporate intranet mail images load.
func extMailRemoteImageRefuseAddr(addr netip.Addr) bool {
	a := addr.WithZone("").Unmap()
	if wsnetguard.RefuseLocal(a) {
		return true
	}
	if a.Is4() {
		b := a.As4()
		if b[0] == 0 { // 0.0.0.0/8 "this host on this network"
			return true
		}
		if b == [4]byte{255, 255, 255, 255} { // limited broadcast
			return true
		}
	}
	return false
}

// dialContext is the transport dialer. It resolves the hop host exactly
// once, refuses any candidate the policy rejects, and dials only the
// validated numeric IP:port — the hostname is never re-resolved at connect
// time, so a DNS answer cannot change between judgment and dial (rebinding).
// The production dial additionally carries the same policy as the dialer's
// Control hook over the numeric address actually dialed.
func (f *extMailRemoteImageFetcher) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return nil, fmt.Errorf("%w: invalid port", errExtMailRemoteImageInvalidURL)
	}
	candidates, err := f.resolveExtMailRemoteImageAddrs(ctx, host)
	if err != nil {
		return nil, err
	}
	dial := f.dial
	if dial == nil {
		d := &net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
			Control:   wsnetguard.Control(extMailRemoteImageRefuseAddr),
		}
		dial = d.DialContext
	}
	var lastErr error
	allowed := 0
	for _, addr := range candidates {
		if extMailRemoteImageRefuseAddr(addr) {
			continue
		}
		allowed++
		conn, err := dial(ctx, network, netip.AddrPortFrom(addr, mustPort(port)).String())
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if allowed == 0 {
		return nil, fmt.Errorf("%w: %s", errExtMailRemoteImageRefused, host)
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("%w: %s", errExtMailRemoteImageRefused, host)
}

// resolveExtMailRemoteImageAddrs returns the hop's candidate addresses
// unmapped and zone-free. An IP-literal host is used verbatim (no resolver
// call); a name goes through the seam resolver exactly once.
func (f *extMailRemoteImageFetcher) resolveExtMailRemoteImageAddrs(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{addr.WithZone("").Unmap()}, nil
	}
	lookup := f.lookupIP
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	}
	ips, err := lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		addr, ok := netip.AddrFromSlice(ip)
		if !ok {
			continue
		}
		out = append(out, addr.WithZone("").Unmap())
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: %s resolved to no usable address", errExtMailRemoteImageRefused, host)
	}
	return out, nil
}

func mustPort(port string) uint16 {
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return 0
	}
	return uint16(n)
}

// sniffExtMailRemoteImageMIME identifies a raster body by magic bytes, or
// "" when no accepted type matches.
func sniffExtMailRemoteImageMIME(body []byte) string {
	switch {
	case len(body) >= 8 && bytes.Equal(body[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png"
	case len(body) >= 3 && body[0] == 0xff && body[1] == 0xd8 && body[2] == 0xff:
		return "image/jpeg"
	case len(body) >= 6 && (string(body[:6]) == "GIF87a" || string(body[:6]) == "GIF89a"):
		return "image/gif"
	case len(body) >= 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WEBP":
		return "image/webp"
	case extMailRemoteImageIsAVIF(body):
		return "image/avif"
	default:
		return ""
	}
}

// extMailRemoteImageIsAVIF reports whether body opens with an ISOBMFF ftyp
// box whose major brand is avif or whose compatible brands list avif. The
// animated avis brand alone is not accepted, mirroring the frontend raster
// check; dimensions and decode remain the frontend's job.
func extMailRemoteImageIsAVIF(body []byte) bool {
	if len(body) < 12 {
		return false
	}
	header := 8
	boxEnd := len(body)
	switch size32 := binary.BigEndian.Uint32(body[:4]); {
	case size32 == 1: // 64-bit large size
		if len(body) < 24 {
			return false
		}
		size64 := binary.BigEndian.Uint64(body[8:16])
		if size64 < 24 {
			return false
		}
		header = 16
		if size64 < uint64(len(body)) {
			boxEnd = int(size64)
		}
	case size32 == 0: // box extends to the end of the file
	case size32 < 8:
		return false
	default:
		if int(size32) < boxEnd {
			boxEnd = int(size32)
		}
	}
	if string(body[4:8]) != "ftyp" {
		return false
	}
	majorAt := header
	if majorAt+4 > boxEnd {
		return false
	}
	if string(body[majorAt:majorAt+4]) == "avif" {
		return true
	}
	// Compatible brands follow the 4-byte minor version after the major.
	for at := majorAt + 8; at+4 <= boxEnd; at += 4 {
		if string(body[at:at+4]) == "avif" {
			return true
		}
	}
	return false
}
