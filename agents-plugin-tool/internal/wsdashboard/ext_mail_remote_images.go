package wsdashboard

import (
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
	"time"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wsnetguard"
)

// Host-side proxy for mail-blocked remote images: URL only from the owned
// message's blocked_images_json, via a dedicated no-keepalive transport.
const (
	extMailRemoteImageMaxBytes     = 5 << 20
	extMailRemoteImageTimeout      = 20 * time.Second
	extMailRemoteImageMaxRedirects = 5
)

var errExtMailRemoteImageFetch = errors.New("mail remote image fetch failed")

func validExtMailRemoteImageID(id string) bool {
	rest, ok := strings.CutPrefix(id, "img-")
	// First-char range rejects a sign ParseUint would accept; ParseUint rejects other non-digits.
	if !ok || rest == "" || rest[0] < '0' || rest[0] > '9' || (len(rest) > 1 && rest[0] == '0') {
		return false
	}
	n, err := strconv.ParseUint(rest, 10, 64)
	return err == nil && n > 0
}

func declaredMailRemoteImageMIME(contentType string) string {
	switch essence := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0])); essence {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif":
		return essence
	}
	return ""
}

func extMailRemoteImageFetchAdmitted(r *http.Request) bool {
	if v := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); v != "" && !strings.EqualFold(v, "same-origin") {
		return false
	}
	if v := strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")); v != "" && !strings.EqualFold(v, "empty") {
		return false
	}
	for _, origin := range r.Header.Values("Origin") {
		if strings.TrimSpace(origin) != "" {
			return sameOrigin(r)
		}
	}
	return true
}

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
	owner := wsmailarchive.Owner{PluginID: q.Get("plugin_id"), WorkspaceExtID: q.Get("workspace_ext_id"), ExtMsgID: q.Get("ext_msg_id"), DraftID: q.Get("draft_id")}
	if owner.DraftID != "" || !owner.Valid() || !validExtMailRemoteImageID(r.PathValue("image_id")) {
		extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", "plugin_id, workspace_ext_id, ext_msg_id and a well-formed image_id are required")
		return
	}
	rawURL, found, err := d.extMailArchive.BlockedImageURL(r.Context(), owner, r.PathValue("image_id"))
	if err != nil {
		if errors.Is(err, wsmailarchive.ErrInvalidOwner) {
			extMailArchiveWriteError(w, http.StatusBadRequest, "invalid_params", "invalid remote image owner")
			return
		}
		fmt.Fprintf(d.log, "dashboard: mail archive remote image lookup failed\n")
		extMailArchiveWriteError(w, http.StatusServiceUnavailable, "unavailable", "mail archive unavailable")
		return
	}
	if !found { // missing, cross-owner, and unknown image are indistinguishable
		extMailArchiveWriteError(w, http.StatusNotFound, "not_found", "remote image not found")
		return
	}
	contentType, body, err := d.fetchExtMailRemoteImage(r.Context(), rawURL)
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: mail archive remote image fetch failed\n")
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

func (d *Daemon) fetchExtMailRemoteImage(ctx context.Context, rawURL string) (string, []byte, error) {
	target, err := parseExtMailRemoteImageURL(rawURL)
	if err != nil {
		return "", nil, errExtMailRemoteImageFetch
	}
	ctx, cancel := context.WithTimeout(ctx, extMailRemoteImageTimeout)
	defer cancel()
	transport := &http.Transport{
		Proxy: nil,
		// getConn detaches dials via context.WithoutCancel so pooled dials
		// outlive canceled requests; pin DNS+dials to this fetch instead.
		DialContext: func(_ context.Context, network, address string) (net.Conn, error) {
			return d.dialExtMailRemoteImage(ctx, network, address)
		},
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSNextProto:        map[string]func(string, *tls.Conn) http.RoundTripper{},
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: extMailRemoteImageCheckRedirect}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", nil, errExtMailRemoteImageFetch
	}
	req.Header.Set("Accept", "image/png, image/jpeg, image/gif, image/webp, image/avif")
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, errExtMailRemoteImageFetch
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, errExtMailRemoteImageFetch
	}
	declared := "" // exactly one Content-Type; duplicates are ambiguous
	if contentTypes := resp.Header.Values("Content-Type"); len(contentTypes) == 1 {
		declared = declaredMailRemoteImageMIME(contentTypes[0])
	}
	if declared == "" || resp.ContentLength > extMailRemoteImageMaxBytes {
		return "", nil, errExtMailRemoteImageFetch
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, extMailRemoteImageMaxBytes+1))
	if err != nil || len(body) > extMailRemoteImageMaxBytes || sniffExtMailRemoteImageMIME(body) != declared {
		return "", nil, errExtMailRemoteImageFetch
	}
	return declared, body, nil
}

// Protocol-relative entries become https; backslashes read as slashes.
func parseExtMailRemoteImageURL(raw string) (*url.URL, error) {
	s := strings.TrimSpace(raw)
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' {
			return nil, errExtMailRemoteImageFetch
		}
	}
	if s = strings.ReplaceAll(s, `\`, "/"); strings.HasPrefix(s, "//") {
		s = "https:" + s
	}
	u, err := url.Parse(s)
	if err != nil || !validExtMailRemoteImageURL(u) {
		return nil, errExtMailRemoteImageFetch
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Fragment = ""
	return u, nil
}

func validExtMailRemoteImageURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := u.Hostname()
	if u.Opaque != "" || u.User != nil || (scheme != "http" && scheme != "https") || host == "" || strings.Contains(host, "%") {
		return false
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return true
}

func extMailRemoteImageCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > extMailRemoteImageMaxRedirects || !validExtMailRemoteImageURL(req.URL) {
		return errExtMailRemoteImageFetch
	}
	for _, h := range []string{"Referer", "Authorization", "Proxy-Authorization", "Cookie", "Origin"} {
		req.Header.Del(h)
	}
	return nil
}

// Loopback, unspecified (incl. 0.0.0.0/8), link-local/metadata, multicast,
// and broadcast are refused; public and RFC1918 LAN addresses are allowed.
func extMailRemoteImageRefuseAddr(addr netip.Addr) bool {
	a := addr.WithZone("").Unmap()
	if wsnetguard.RefuseLocal(a) {
		return true
	}
	if a.Is4() {
		b := a.As4()
		return b[0] == 0 || b == [4]byte{255, 255, 255, 255}
	}
	return false
}

// Resolve once, refuse bad candidates, dial only the validated numeric
// IP:port. The production dialer re-checks via its Control hook.
func (d *Daemon) dialExtMailRemoteImage(ctx context.Context, network, address string) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(address)
	port, portErr := strconv.Atoi(portText)
	if err != nil || portErr != nil || port < 1 || port > 65535 {
		return nil, errExtMailRemoteImageFetch
	}
	addrs, err := d.resolveExtMailRemoteImageAddrs(ctx, host)
	if err != nil {
		return nil, errExtMailRemoteImageFetch
	}
	dial := d.extMailRemoteImageDial
	if dial == nil {
		dial = (&net.Dialer{Timeout: 10 * time.Second, Control: wsnetguard.Control(extMailRemoteImageRefuseAddr)}).DialContext
	}
	var lastErr error
	tried := false
	for _, addr := range addrs {
		if extMailRemoteImageRefuseAddr(addr) {
			continue
		}
		tried = true
		conn, err := dial(ctx, network, netip.AddrPortFrom(addr, uint16(port)).String())
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if !tried {
		return nil, errExtMailRemoteImageFetch
	}
	return nil, lastErr
}

func (d *Daemon) resolveExtMailRemoteImageAddrs(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{addr.WithZone("").Unmap()}, nil
	}
	lookup := d.extMailRemoteImageLookupIP
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	}
	ips, _ := lookup(ctx, host) // a lookup failure leaves ips empty, refused below
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if addr, ok := netip.AddrFromSlice(ip); ok {
			out = append(out, addr.WithZone("").Unmap())
		}
	}
	if len(out) == 0 {
		return nil, errExtMailRemoteImageFetch
	}
	return out, nil
}

// DetectContentType covers PNG/JPEG/GIF/WebP signatures. AVIF is checked
// inline: a well-formed ftyp box (complete size, major+minor present,
// 4-byte-aligned compatible brands) naming avif; avis alone is refused.
func sniffExtMailRemoteImageMIME(body []byte) string {
	switch ct := http.DetectContentType(body); ct {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return ct
	}
	if len(body) < 16 || string(body[4:8]) != "ftyp" {
		return ""
	}
	header, boxEnd := 8, len(body)
	switch size := binary.BigEndian.Uint32(body[:4]); {
	case size == 1:
		if len(body) < 24 {
			return ""
		}
		large := binary.BigEndian.Uint64(body[8:16])
		if large < 24 || large > uint64(len(body)) {
			return ""
		}
		header, boxEnd = 16, int(large)
	case size == 0: // extends to end of file
	case size < 8:
		return ""
	default:
		if uint64(size) > uint64(len(body)) {
			return ""
		}
		boxEnd = int(size)
	}
	if boxEnd < header+8 || (boxEnd-header-8)%4 != 0 {
		return ""
	}
	if string(body[header:header+4]) == "avif" {
		return "image/avif"
	}
	for at := header + 8; at+4 <= boxEnd; at += 4 {
		if string(body[at:at+4]) == "avif" {
			return "image/avif"
		}
	}
	return ""
}
