package wshttpauth

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscred"
)

// Policy errors never quote a secret; field names and fixed reasons only.
var (
	// ErrInvalid is a slot or material that fails validation.
	ErrInvalid = errors.New("wshttpauth: invalid slot")
	// ErrConflict is a slot name or alias already taken.
	ErrConflict = errors.New("wshttpauth: slot conflict")
)

func invalid(field, reason string) error {
	return fmt.Errorf("%w: %s %s", ErrInvalid, field, reason)
}

// Forge kinds for ForgeTarget.
const (
	ForgeGitHub = "github"
	ForgeGitLab = "gitlab"
)

const (
	maxURLBytes   = 2048
	maxHostBytes  = 253
	maxNameBytes  = 64
	maxFieldBytes = 64
	maxIDBytes    = 256
	maxScopes     = 32
	maxScopeBytes = 128
)

// scope is a canonical target: lowercase scheme and host (an IP literal in
// netip form, unmapped), effective port, and an escaped path prefix that is
// "/" or has no trailing slash.
type scope struct {
	scheme string
	host   string
	ip     netip.Addr // valid when host is an IP literal
	port   int
	path   string
}

// authority is host[:port] with the default port omitted and IPv6 bracketed.
func (s scope) authority() string {
	h := s.host
	if s.ip.Is6() {
		h = "[" + h + "]"
	}
	if s.port != defaultPort(s.scheme) {
		h += ":" + strconv.Itoa(s.port)
	}
	return h
}

func (s scope) String() string {
	return s.scheme + "://" + s.authority() + s.path
}

// domain keys name uniqueness: host plus effective port, scheme-agnostic.
func (s scope) domain() string { return s.host + ":" + strconv.Itoa(s.port) }

func defaultPort(scheme string) int {
	if scheme == "http" {
		return 80
	}
	return 443
}

// CanonicalTarget validates raw as a slot target and returns its canonical
// form. It does not apply the plaintext or self-port rules; Save does.
func CanonicalTarget(raw string) (string, error) {
	s, err := parseScope("target_url", raw)
	if err != nil {
		return "", err
	}
	return s.String(), nil
}

// parseScope parses a target or token endpoint. It refuses userinfo, query,
// fragment, opaque forms, unsafe hosts, and traversal in the path.
func parseScope(field, raw string) (scope, error) { return parseScopeKeep(field, raw, false) }

// parseScopeKeep is parseScope; keepSlash preserves a trailing slash of the
// path, for an exact destination such as a token endpoint where "/token" and
// "/token/" are different resources.
func parseScopeKeep(field, raw string, keepSlash bool) (scope, error) {
	if raw == "" {
		return scope{}, invalid(field, "is required")
	}
	if len(raw) > maxURLBytes || strings.ContainsAny(raw, "\\#?\r\n\t ") || hasControl(raw) {
		return scope{}, invalid(field, "must be an http or https URL without query, fragment, or whitespace")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return scope{}, invalid(field, "must be an http or https URL without userinfo, query, or fragment")
	}
	s := scope{scheme: strings.ToLower(u.Scheme)}
	if s.scheme != "http" && s.scheme != "https" {
		return scope{}, invalid(field, "must use http or https")
	}
	if s.host, s.ip, err = canonicalHost(u.Hostname()); err != nil {
		return scope{}, invalid(field, err.Error())
	}
	if !authorityMatches(u) {
		return scope{}, invalid(field, "has a malformed host or port")
	}
	if s.port, err = effectivePort(u.Port(), s.scheme); err != nil {
		return scope{}, invalid(field, err.Error())
	}
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	if !safePath(p) {
		return scope{}, invalid(field, "path must be absolute without dot segments, empty segments, or encoded separators")
	}
	if len(p) > 1 && !keepSlash {
		p = strings.TrimSuffix(p, "/")
	}
	s.path = p
	return s, nil
}

// authorityMatches refuses hosts url.Parse accepted loosely (an empty port,
// a stray colon).
func authorityMatches(u *url.URL) bool {
	host := u.Hostname()
	want := host
	if strings.Contains(host, ":") {
		want = "[" + host + "]"
	}
	if u.Port() != "" {
		want += ":" + u.Port()
	}
	return u.Host == want && !strings.HasSuffix(u.Host, ":")
}

func effectivePort(port, scheme string) (int, error) {
	if port == "" {
		return defaultPort(scheme), nil
	}
	for _, r := range port {
		if r < '0' || r > '9' {
			return 0, errors.New("has an invalid port")
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return 0, errors.New("has an invalid port")
	}
	return n, nil
}

// canonicalHost lowercases a DNS name or normalizes an IP literal. Zones,
// unspecified addresses, trailing dots, and non-LDH labels are refused.
func canonicalHost(host string) (string, netip.Addr, error) {
	if host == "" {
		return "", netip.Addr{}, errors.New("has no host")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return "", netip.Addr{}, errors.New("must not carry an IPv6 zone")
		}
		ip = ip.Unmap()
		if ip.IsUnspecified() {
			return "", netip.Addr{}, errors.New("must not be an unspecified address")
		}
		return ip.String(), ip, nil
	}
	host = strings.ToLower(host)
	if len(host) > maxHostBytes || strings.ContainsAny(host, ":%[]") {
		return "", netip.Addr{}, errors.New("has an invalid host")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", netip.Addr{}, errors.New("has an invalid host")
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", netip.Addr{}, errors.New("has an invalid host")
			}
		}
	}
	return host, netip.Addr{}, nil
}

// maxPathDecodeDepth bounds the percent-decoding layers safePath peels; a
// path still changing after that many decodes is refused.
const maxPathDecodeDepth = 8

// safePath reports whether an escaped path is absolute, with no empty, "."
// or ".." segment and no escaped '.', '/', '\', NUL, or control byte at any
// decoding depth. Prefix matching on such a path cannot be steered outside
// the prefix by server-side normalization.
func safePath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || hasControl(p) {
		return false
	}
	// Peel one lenient decoding layer at a time, as a server that decodes
	// valid escapes and keeps stray '%' would. That catches mixed nesting
	// ("%25%32%65" and "%%32%65" both become "%2e"), not only "%252e". Each
	// layer is linear and the depth is bounded, so a long caller path costs
	// O(len) work. A literal escaped percent ("%25") reaches a fixed point.
	cur := p
	for depth := 0; ; depth++ {
		if encodesForbidden(cur) {
			return false
		}
		next, changed := unescapeLenient(cur)
		if !changed {
			break
		}
		if depth == maxPathDecodeDepth || hasControl(next) {
			return false
		}
		cur = next
	}
	segs := strings.Split(p[1:], "/")
	for i, seg := range segs {
		if seg == "." || seg == ".." || (seg == "" && i != len(segs)-1) {
			return false
		}
	}
	return true
}

// encodesForbidden reports an escaped '.', '/', '\', or NUL (any hex case).
func encodesForbidden(s string) bool {
	for i := 0; i+2 < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		hi, lo := unhex(s[i+1]), unhex(s[i+2])
		if hi < 0 || lo < 0 {
			continue
		}
		switch byte(hi<<4 | lo) {
		case '.', '/', '\\', 0:
			return true
		}
	}
	return false
}

// unescapeLenient decodes every valid %XX escape once and keeps any other
// '%' literally. It reports whether anything was decoded.
func unescapeLenient(s string) (string, bool) {
	if !strings.Contains(s, "%") {
		return s, false
	}
	var b strings.Builder
	b.Grow(len(s))
	changed := false
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if hi, lo := unhex(s[i+1]), unhex(s[i+2]); hi >= 0 && lo >= 0 {
				b.WriteByte(byte(hi<<4 | lo))
				i += 2
				changed = true
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String(), changed
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// validUTF8 is false for text encoding/json would silently rewrite with
// U+FFFD, which would change stored credential or metadata bytes.
func validUTF8(s string) bool { return utf8.ValidString(s) }

func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// plaintextHostAllowed is the (7590)=a set: localhost and loopback,
// RFC1918, or ULA IP literals. Hostnames other than localhost never qualify.
func plaintextHostAllowed(s scope) bool {
	if s.host == "localhost" {
		return true
	}
	if !s.ip.IsValid() {
		return false
	}
	return s.ip.IsLoopback() || s.ip.IsPrivate()
}

// selfLocal reports whether s names this machine as the daemon would see
// it: localhost (or a *.localhost name) or a loopback literal.
func selfLocal(s scope) bool {
	if s.host == "localhost" || strings.HasSuffix(s.host, ".localhost") {
		return true
	}
	return s.ip.IsValid() && s.ip.IsLoopback()
}

// checkDestination applies the scheme, plaintext opt-in, and daemon
// self-port rules to a parsed secret destination.
func checkDestination(field string, s scope, allowHTTP bool, selfPort int) error {
	if s.scheme == "http" {
		if !allowHTTP {
			return invalid(field, "requires https unless allow_http_plaintext is set")
		}
		if !plaintextHostAllowed(s) {
			return invalid(field, "may use http only for localhost or a loopback, RFC1918, or ULA IP literal")
		}
	}
	if selfPort > 0 && selfLocal(s) && s.port == selfPort {
		return invalid(field, "must not target the daemon's own port")
	}
	return nil
}

// Matches reports whether request URL u falls inside slot's target scope:
// same scheme, host, and effective port, and a path inside the prefix on a
// segment boundary. Plain http matches only an opted-in slot. A URL with
// userinfo, an unsafe path, or an unparseable slot target never matches.
func Matches(slot Slot, u *url.URL) bool {
	if u == nil || u.User != nil || u.Opaque != "" {
		return false
	}
	target, err := parseScope("target_url", slot.TargetURL)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, target.scheme) || (target.scheme == "http" && !slot.AllowHTTPPlaintext) {
		return false
	}
	host, _, err := canonicalHost(u.Hostname())
	if err != nil || host != target.host || !authorityMatches(u) {
		return false
	}
	port, err := effectivePort(u.Port(), target.scheme)
	if err != nil || port != target.port {
		return false
	}
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	if !safePath(p) {
		return false
	}
	return target.path == "/" || p == target.path || strings.HasPrefix(p, target.path+"/")
}

// SameHost reports whether request URL u names slot's target host, whatever
// its scheme, port, or path. A resolver uses it to refuse, rather than send
// unauthenticated, a request on a managed host that Matches cannot judge
// (an unsafe path or a plaintext downgrade).
func SameHost(slot Slot, u *url.URL) bool {
	if u == nil {
		return false
	}
	target, err := parseScope("target_url", slot.TargetURL)
	if err != nil {
		return false
	}
	host, _, err := canonicalHost(u.Hostname())
	return err == nil && host == target.host
}

// SafeRequestPath reports whether u's escaped path is one Matches can judge:
// absolute, without dot or empty segments, and without an encoded dot,
// separator, NUL, or control byte at any bounded decoding depth.
func SafeRequestPath(u *url.URL) bool {
	if u == nil {
		return false
	}
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	return safePath(p)
}

// InjectionPoint returns where slot's credential is written: a header name
// (canonical case is the caller's concern) or a query parameter name. A
// caller-supplied header or query parameter with that name must be refused.
func InjectionPoint(slot Slot) (header, query string) {
	switch slot.Method {
	case Header:
		return slot.Field, ""
	case Query:
		return "", slot.Field
	default:
		return "Authorization", ""
	}
}

// ForgeTarget maps a forge git host to its API target and api_host: GitHub
// github.com → https://api.github.com, a GitHub Enterprise host →
// https://<host>/api/v3, and a GitLab host → https://<host>/api/v4. gitHost
// is a bare host with an optional port.
func ForgeTarget(forge, gitHost string) (target, apiHost string, err error) {
	git, err := parseScope("git_host", "https://"+gitHost)
	if err != nil || git.path != "/" || strings.ContainsAny(gitHost, "/@") {
		return "", "", invalid("git_host", "must be a bare host with an optional port")
	}
	gitAuthority := git.authority()
	if gitAuthority != gitHost {
		return "", "", invalid("git_host", "must be in canonical lowercase form")
	}
	api := git
	switch forge {
	case ForgeGitHub:
		if gitAuthority == "github.com" {
			api.host = "api.github.com"
		} else {
			api.path = "/api/v3"
		}
	case ForgeGitLab:
		api.path = "/api/v4"
	default:
		return "", "", invalid("forge", "must be github or gitlab")
	}
	return api.String(), api.authority(), nil
}

// checkForgeBinding requires git_host and api_host together, both bound to
// the slot's https target exactly as ForgeTarget maps one of the forges.
func checkForgeBinding(slot Slot) error {
	if slot.GitHost == "" && slot.APIHost == "" {
		return nil
	}
	if slot.GitHost == "" || slot.APIHost == "" {
		return invalid("git_host", "and api_host must be set together")
	}
	for _, forge := range []string{ForgeGitHub, ForgeGitLab} {
		target, apiHost, err := ForgeTarget(forge, slot.GitHost)
		if err != nil {
			return err
		}
		if target == slot.TargetURL && apiHost == slot.APIHost {
			return nil
		}
	}
	return invalid("api_host", "does not match the forge mapping of git_host and the target")
}

// validName is a slot name: lowercase alphanumerics with '.', '_', '-',
// starting alphanumeric.
func validName(name string, max int, extra string) bool {
	if name == "" || len(name) > max {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		alnum := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !alnum && (i == 0 || !strings.ContainsRune(extra, rune(c))) {
			return false
		}
	}
	return true
}

// validToken is an RFC 9110 token (header names).
func validToken(s string) bool {
	if s == "" || len(s) > maxFieldBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0) {
			return false
		}
	}
	return true
}

// validQueryName is an unreserved-character query parameter name.
func validQueryName(s string) bool {
	if s == "" || len(s) > maxFieldBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0) {
			return false
		}
	}
	return true
}

// forbiddenHeaders frame or route the request; a credential never replaces
// them.
var forbiddenHeaders = map[string]bool{
	"host": true, "content-length": true, "transfer-encoding": true, "connection": true,
	"keep-alive": true, "upgrade": true, "te": true, "trailer": true,
	"proxy-authorization": true, "proxy-connection": true, "expect": true,
}

// printable reports whether s is non-control ASCII-or-UTF-8 text without
// CR, LF, or NUL, so it cannot split a header.
func printable(s string, max int) bool {
	return len(s) <= max && !hasControl(s) && validUTF8(s)
}

// ValidateProposal checks the agent-proposable metadata of a slot and returns
// it canonicalized: name, alias, target, method, injection, visibility, the
// client-credentials token endpoint, and ID as the optional existing slot the
// proposal names for mutation. The owner alone supplies the client ID,
// scopes, forge mapping, expiry, and plaintext consent, so a proposal
// carrying any of them is refused, as is one asking for a linked slot. An
// http target is accepted only where the owner could opt in. Interactive
// OAuth methods are refused. It consults no stored slot, so its verdict never
// reveals whether a slot exists.
func ValidateProposal(slot Slot, selfPort int) (Slot, error) {
	c := slot.clone()
	if c.Linked {
		return Slot{}, invalid("linked_provider", "cannot be proposed; only the owner links a slot")
	}
	if c.ID != "" && !validSlotID(c.ID) {
		return Slot{}, invalid("target_slot_id", "must be a stored slot ID (slt_ followed by 32 lowercase hex digits)")
	}
	if c.ClientID != "" || len(c.Scopes) > 0 || !c.ExpiresAt.IsZero() || c.AllowHTTPPlaintext || c.GitHost != "" || c.APIHost != "" {
		return Slot{}, invalid("proposal", "must not set client_id, scopes, expires_at, allow_http_plaintext, git_host, or api_host; the owner supplies them")
	}
	if c.Method == Device || c.Method == PKCE {
		return Slot{}, invalid("auth_method", "interactive sign-in starts from Settings and cannot be proposed")
	}
	target, err := parseScope("target_url", c.TargetURL)
	if err != nil {
		return Slot{}, err
	}
	// Judge an http target as though the owner opted in; only the owner can.
	c.AllowHTTPPlaintext = target.scheme == "http"
	if err := validateSlotMeta(&c, selfPort, false); err != nil {
		return Slot{}, err
	}
	c.AllowHTTPPlaintext = false
	return c, nil
}

// ValidateGenericPKCE is the preflight of a generic interactive PKCE
// sign-in, run before any token exists. It returns the canonical target, the
// canonical token endpoint (its trailing slash kept), the PKCE method, the
// client ID, and a copy of scopes. The optional client secret is checked and
// not returned; the slot name is checked only by Save. Both URLs must be
// https, without the plaintext opt-in Save allows.
func ValidateGenericPKCE(targetURL, tokenEndpoint, clientID string, scopes []string, clientSecret wscred.Secret, selfPort int) (Slot, error) {
	target, err := parseScope("target_url", targetURL)
	if err != nil {
		return Slot{}, err
	}
	if err := checkDestination("target_url", target, false, selfPort); err != nil {
		return Slot{}, err
	}
	slot := Slot{
		TargetURL:     target.String(),
		Method:        PKCE,
		TokenEndpoint: tokenEndpoint,
		ClientID:      clientID,
		Scopes:        append([]string(nil), scopes...),
	}
	if err := validateOAuthFields(&slot, selfPort, true); err != nil {
		return Slot{}, err
	}
	// Escaping can lengthen a URL, and the stored form must pass again.
	if _, err := parseScope("target_url", slot.TargetURL); err != nil {
		return Slot{}, err
	}
	if _, err := parseScopeKeep("token_endpoint", slot.TokenEndpoint, true); err != nil {
		return Slot{}, err
	}
	if !secretText(clientSecret.Reveal()) {
		return Slot{}, invalid("client_secret", "must be at most 16 KiB of valid UTF-8 without control characters")
	}
	return slot, nil
}

// validSlotID reports whether id has the shape newID assigns.
func validSlotID(id string) bool {
	if len(id) != len(idPrefix)+32 || !strings.HasPrefix(id, idPrefix) {
		return false
	}
	for i := len(idPrefix); i < len(id); i++ {
		if c := id[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// validateSlot checks a writable slot's metadata, canonicalizing its target
// and injection fields in place. Material is checked by validateMaterial.
func validateSlot(slot *Slot, selfPort int) error { return validateSlotMeta(slot, selfPort, true) }

// validateSlotMeta is validateSlot; ownerFields requires the fields only
// the owner supplies (an OAuth client ID).
func validateSlotMeta(slot *Slot, selfPort int, ownerFields bool) error {
	if !validName(slot.Name, maxNameBytes, "._-") {
		return invalid("slot", "must be 1-64 lowercase letters, digits, '.', '_', or '-', starting with a letter or digit")
	}
	if slot.Alias != "" && (!validName(slot.Alias, 63, "-") || slot.Alias == "localhost") {
		return invalid("alias", "must be one lowercase DNS label other than localhost")
	}
	target, err := parseScope("target_url", slot.TargetURL)
	if err != nil {
		return err
	}
	if slot.AllowHTTPPlaintext && target.scheme != "http" {
		return invalid("allow_http_plaintext", "applies only to an http target")
	}
	if err := checkDestination("target_url", target, slot.AllowHTTPPlaintext, selfPort); err != nil {
		return err
	}
	slot.TargetURL = target.String()
	if err := checkForgeBinding(*slot); err != nil {
		return err
	}
	switch slot.Visibility {
	case "":
		slot.Visibility = ExplicitGrant
	case DefaultShared, ExplicitGrant:
	default:
		return invalid("visibility", "must be default-shared or explicit-grant")
	}
	if err := validateInjection(slot); err != nil {
		return err
	}
	return validateOAuthFields(slot, selfPort, ownerFields)
}

func validateInjection(slot *Slot) error {
	switch slot.Method {
	case Header:
		if !validToken(slot.Field) || forbiddenHeaders[strings.ToLower(slot.Field)] {
			return invalid("field", "must be a header token other than a framing or routing header")
		}
		if !printable(slot.Prefix, maxFieldBytes) {
			return invalid("prefix", "must be at most 64 printable valid-UTF-8 characters")
		}
	case Query:
		if !validQueryName(slot.Field) {
			return invalid("field", "must be a query parameter name of unreserved characters")
		}
		if slot.Prefix != "" {
			return invalid("prefix", "applies only to header injection")
		}
	case Bearer, Basic, ClientCredentials, Device, PKCE:
		// Authorization is implied; accept the displayed defaults.
		if slot.Field != "" && !strings.EqualFold(slot.Field, "Authorization") {
			return invalid("field", "is fixed to Authorization for this method")
		}
		if slot.Prefix != "" && !(slot.Method != Basic && slot.Prefix == "Bearer ") {
			return invalid("prefix", "is fixed for this method")
		}
		slot.Field, slot.Prefix = "", ""
	default:
		return invalid("auth_method", "is not a supported method")
	}
	return nil
}

func oauthMethod(m string) bool { return m == ClientCredentials || m == Device || m == PKCE }

func validateOAuthFields(slot *Slot, selfPort int, ownerFields bool) error {
	if !oauthMethod(slot.Method) {
		if slot.TokenEndpoint != "" || slot.ClientID != "" || len(slot.Scopes) > 0 || !slot.ExpiresAt.IsZero() {
			return invalid("oauth fields", "(token_endpoint, client_id, scopes, expires_at) apply only to OAuth methods")
		}
		return nil
	}
	if slot.TokenEndpoint != "" {
		ep, err := parseScopeKeep("token_endpoint", slot.TokenEndpoint, true)
		if err != nil {
			return err
		}
		if err := checkDestination("token_endpoint", ep, slot.AllowHTTPPlaintext, selfPort); err != nil {
			return err
		}
		slot.TokenEndpoint = ep.String()
	} else if slot.Method != Device {
		return invalid("token_endpoint", "is required for this method")
	}
	if ownerFields && slot.ClientID == "" && slot.Method != Device {
		return invalid("client_id", "is required for this method")
	}
	if !printable(slot.ClientID, maxIDBytes) || strings.ContainsAny(slot.ClientID, " :") {
		return invalid("client_id", "must be at most 256 printable characters without spaces or colons")
	}
	if len(slot.Scopes) > maxScopes {
		return invalid("scopes", "allows at most 32 entries")
	}
	for _, sc := range slot.Scopes {
		if sc == "" || !printable(sc, maxScopeBytes) || strings.ContainsAny(sc, " \"\\") {
			return invalid("scopes", "entries must be 1-128 printable characters without spaces, quotes, or backslashes")
		}
	}
	if slot.Method == ClientCredentials && !slot.ExpiresAt.IsZero() {
		return invalid("expires_at", "does not apply to client_credentials (tokens stay in memory)")
	}
	return nil
}

// linkedShape reports whether slot with material m is a linked slot: a Bearer
// slot on the linked origin, at any path, carrying no secret at all. Save
// never stores another slot in this shape.
func linkedShape(slot Slot, m Material) bool {
	if slot.Method != Bearer || !m.IsZero() {
		return false
	}
	s, err := parseScope("target_url", slot.TargetURL)
	return err == nil && s.scheme == linkedScheme && s.host == linkedHost && s.port == linkedPort
}

// validateMaterial checks that material carries exactly the secrets slot's
// method uses, each bounded and unable to split a header.
func validateMaterial(slot Slot, m Material) error {
	set := map[string]bool{
		"value": !m.Value.IsZero(), "username": !m.Username.IsZero(), "password": !m.Password.IsZero(),
		"client_secret": !m.ClientSecret.IsZero(), "access_token": !m.AccessToken.IsZero(), "refresh_token": !m.RefreshToken.IsZero(),
	}
	var required, optional []string
	switch slot.Method {
	case Bearer, Header, Query:
		required = []string{"value"}
	case Basic:
		required, optional = []string{"username"}, []string{"password"}
	case ClientCredentials:
		required = []string{"client_secret"}
	case Device:
		required, optional = []string{"access_token"}, []string{"refresh_token", "client_secret"}
	case PKCE:
		required, optional = []string{"access_token"}, []string{"refresh_token", "client_secret"}
	}
	allowed := map[string]bool{}
	for _, f := range required {
		if !set[f] {
			return invalid(f, "is required for this method")
		}
		allowed[f] = true
	}
	for _, f := range optional {
		allowed[f] = true
	}
	for f, present := range set {
		if present && !allowed[f] {
			return invalid(f, "does not apply to this method")
		}
	}
	if set["refresh_token"] && (slot.TokenEndpoint == "" || slot.ClientID == "") {
		return invalid("refresh_token", "requires token_endpoint and client_id")
	}
	for f, s := range map[string]string{
		"value": m.Value.Reveal(), "username": m.Username.Reveal(), "password": m.Password.Reveal(),
		"client_secret": m.ClientSecret.Reveal(), "access_token": m.AccessToken.Reveal(), "refresh_token": m.RefreshToken.Reveal(),
	} {
		if !secretText(s) {
			return invalid(f, "must be at most 16 KiB of valid UTF-8 without control characters")
		}
	}
	if strings.Contains(m.Username.Reveal(), ":") {
		return invalid("username", "must not contain ':'")
	}
	return nil
}

func secretText(s string) bool { return len(s) <= maxSecretBytes && !hasControl(s) && validUTF8(s) }

// conflict reports a name or alias collision between a candidate slot and
// the existing slots (the candidate's own ID excluded). Names are unique per
// domain (host and effective port); aliases are unique overall.
func conflict(cand Slot, existing []Slot) error {
	cs, err := parseScope("target_url", cand.TargetURL)
	if err != nil {
		return err
	}
	for _, other := range existing {
		if other.ID == cand.ID {
			continue
		}
		if cand.Alias != "" && cand.Alias == other.Alias {
			return fmt.Errorf("%w: alias is already used by another slot", ErrConflict)
		}
		os2, err := parseScope("target_url", other.TargetURL)
		if err != nil {
			continue
		}
		if os2.domain() == cs.domain() && other.Name == cand.Name {
			return fmt.Errorf("%w: slot name is already used on this domain", ErrConflict)
		}
		// An alias is a bare hostname; it must not shadow a managed target
		// host, nor a target host be shadowed by an existing alias.
		if cand.Alias != "" && cand.Alias == os2.host {
			return fmt.Errorf("%w: alias shadows another slot's target host", ErrConflict)
		}
		if other.Alias != "" && other.Alias == cs.host {
			return fmt.Errorf("%w: target host is shadowed by another slot's alias", ErrConflict)
		}
	}
	return nil
}
