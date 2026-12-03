package wsdashboard

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// ExtensionSourcesKey is the global wsconfig key holding the user's
	// whitespace-separated extension marketplace source URLs.
	ExtensionSourcesKey = "dashboard.extension_sources"
	extensionSourcesMax = companionSourcesMax
)

// extensionSource is a parsed entry of dashboard.extension_sources.
type extensionSource struct {
	raw    string // trimmed source string as given
	kind   string // git | zip
	scheme string // https | ssh
	url    string // zip: download URL; git: repository URL without fragment or trailing slash
	site   string // git: scheme://host (for https) or ssh://[user@]host (for ssh)
	path   string // git: escaped repository path without trailing slash
	ref    string // git: ref to resolve/clone, HEAD when omitted
}

// ParseExtensionSources splits the whitespace-separated extension source list.
// Each entry is judged alone by parseExtensionSource, listed once, and capped
// at extensionSourcesMax valid entries; invalid entries carry Error and are
// skipped rather than failing the key.
func ParseExtensionSources(raw string) []companionSourceEntry {
	return parseExtensionSources(raw)
}

func parseExtensionSources(raw string) []companionSourceEntry {
	entries := []companionSourceEntry{}
	seen := map[string]bool{}
	valid := 0
	for _, item := range strings.Fields(raw) {
		entry := companionSourceEntry{URL: item}
		switch {
		case seen[item]:
			entry.Error = "this source is listed twice"
		case valid >= extensionSourcesMax:
			entry.Error = fmt.Sprintf("at most %d sources are used", extensionSourcesMax)
		default:
			if _, err := parseExtensionSource(item); err != nil {
				entry.Error = err.Error()
			}
		}
		seen[item] = true
		if entry.Error == "" {
			valid++
		}
		entries = append(entries, entry)
	}
	return entries
}

// extensionSourceProblem reports whether source is a valid entry of the
// configured dashboard.extension_sources list.
func extensionSourceProblem(raw, source string) (problem string, listed bool) {
	for _, entry := range parseExtensionSources(raw) {
		if entry.URL != source {
			continue
		}
		if entry.Error == "" {
			return "", true
		}
		if problem == "" {
			problem = entry.Error
		}
	}
	return problem, false
}

// parseExtensionSource classifies one extension marketplace source URL.
// Accepts https:// (git repository with optional #ref, or .zip archive with
// optional query and no #fragment) and ssh:// (git repository with optional
// #ref, no query, no password, no .zip). Refuses http://, file://, and every
// other scheme.
func parseExtensionSource(raw string) (extensionSource, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return extensionSource{}, errors.New("extension source URL must use https:// or ssh://")
	}
	if len(raw) > companionURLMax {
		return extensionSource{}, fmt.Errorf("URL exceeds %d characters", companionURLMax)
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return extensionSource{}, errors.New("URL must not contain spaces or control characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return extensionSource{}, errors.New("extension source URL must use https:// or ssh://")
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
		if u.User != nil {
			return extensionSource{}, errors.New("URL must not carry credentials")
		}
		hasFragment := strings.Contains(raw, "#")
		if strings.HasSuffix(strings.ToLower(u.Path), ".zip") {
			if hasFragment {
				return extensionSource{}, errors.New("a zip URL must not carry a #fragment")
			}
			return extensionSource{raw: raw, kind: "zip", scheme: "https", url: raw}, nil
		}
		if u.RawQuery != "" || u.ForceQuery {
			return extensionSource{}, errors.New("a git repository URL must not carry a query; name a branch or tag after # instead")
		}
		ref, err := validateExtensionGitRef(u.Fragment)
		if err != nil {
			return extensionSource{}, err
		}
		site := "https://" + u.Host
		repoPath := strings.TrimRight(u.EscapedPath(), "/")
		return extensionSource{
			raw:    raw,
			kind:   "git",
			scheme: "https",
			url:    site + repoPath,
			site:   site,
			path:   repoPath,
			ref:    ref,
		}, nil

	case "ssh":
		if u.User != nil {
			if _, hasPass := u.User.Password(); hasPass {
				return extensionSource{}, errors.New("URL must not carry a password")
			}
			if strings.HasPrefix(u.User.Username(), "-") {
				return extensionSource{}, errors.New("ssh username must not start with -")
			}
		}
		if strings.HasSuffix(strings.ToLower(u.Path), ".zip") {
			return extensionSource{}, errors.New("a zip URL must use https://")
		}
		if u.RawQuery != "" || u.ForceQuery {
			return extensionSource{}, errors.New("a git repository URL must not carry a query; name a branch or tag after # instead")
		}
		ref, err := validateExtensionGitRef(u.Fragment)
		if err != nil {
			return extensionSource{}, err
		}
		site := "ssh://"
		if u.User != nil && u.User.Username() != "" {
			site += u.User.Username() + "@"
		}
		site += u.Host
		repoPath := strings.TrimRight(u.EscapedPath(), "/")
		return extensionSource{
			raw:    raw,
			kind:   "git",
			scheme: "ssh",
			url:    site + repoPath,
			site:   site,
			path:   repoPath,
			ref:    ref,
		}, nil

	default:
		return extensionSource{}, errors.New("extension source URL must use https:// or ssh://")
	}
}

func validateExtensionGitRef(ref string) (string, error) {
	switch {
	case ref == "":
		return "HEAD", nil
	case len(ref) > companionRefMax:
		return "", fmt.Errorf("the ref after # exceeds %d characters", companionRefMax)
	case !utf8.ValidString(ref):
		return "", errors.New("the ref after # must be UTF-8")
	case strings.HasPrefix(ref, "-"):
		return "", errors.New("the ref after # must not start with -")
	}
	for _, r := range ref {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", errors.New("the ref after # must not contain spaces or control characters")
		}
	}
	return ref, nil
}
