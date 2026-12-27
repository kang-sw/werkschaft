package wsdashboard

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var errCurlTarget = errors.New("HTTP target must be a valid http or https URL without userinfo or fragment")

// curlTarget builds and validates the caller's request URL. It applies no
// credential policy: aliases (such as openrouter), managed hosts, and slot
// selection are resolved afterwards by the daemon's HTTP auth service
// (HTTPAuth.resolveSession), which owns every managed destination.
func curlTarget(req CurlRequest) (*url.URL, error) {
	raw := req.URL
	if raw != "" {
		if req.Domain != "" || req.Path != "" {
			return nil, errCurlTarget
		}
	} else {
		if req.Domain == "" || !strings.HasPrefix(req.Path, "/") || strings.HasPrefix(req.Path, "//") ||
			strings.ContainsAny(req.Domain, "/\\?#@") {
			return nil, errCurlTarget
		}
		raw = "https://" + req.Domain + req.Path
	}
	if strings.Contains(raw, "#") {
		return nil, errCurlTarget
	}
	u, err := url.Parse(raw)
	if err != nil || curlValidateURL(u) != nil {
		return nil, errCurlTarget
	}
	return u, nil
}

func curlValidateURL(u *url.URL) error {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" ||
		u.User != nil || u.Host == "" || u.Fragment != "" || u.RawFragment != "" ||
		strings.ContainsAny(u.String(), "\\\r\n\t") {
		return errCurlTarget
	}
	host := u.Hostname()
	authority := host
	if strings.Contains(host, ":") {
		authority = "[" + host + "]"
	}
	if u.Port() != "" {
		authority += ":" + u.Port()
	}
	if u.Host != authority {
		return errCurlTarget
	}
	if host == "" || strings.HasSuffix(u.Host, ":") {
		return errCurlTarget
	}
	if _, err := netip.ParseAddr(host); err != nil {
		if strings.ContainsAny(host, ":%[]") || len(host) > 253 {
			return errCurlTarget
		}
		for _, label := range strings.Split(host, ".") {
			if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return errCurlTarget
			}
			for _, r := range label {
				if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
					return errCurlTarget
				}
			}
		}
	}
	if port := u.Port(); port != "" {
		for _, r := range port {
			if r < '0' || r > '9' {
				return errCurlTarget
			}
		}
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return errCurlTarget
		}
	}
	return nil
}

func curlURLPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func curlLocalIP(ip netip.Addr) bool {
	ip = ip.WithZone("").Unmap()
	return ip.IsLoopback() || ip.IsUnspecified()
}
