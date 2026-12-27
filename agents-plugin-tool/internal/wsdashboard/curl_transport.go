package wsdashboard

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Per-invocation seams keep tests isolated from process DNS and proxy settings.
type curlNetwork struct {
	lookup    func(context.Context, string) ([]netip.Addr, error)
	dial      func(context.Context, string, string) (net.Conn, error)
	proxy     func(*http.Request) (*url.URL, error)
	transport func(*http.Transport) http.RoundTripper
	observe   func(*http.Response)
	// managedDestination reports whether an unmanaged redirect hop names a
	// stored HTTP auth slot's host or alias (HTTPAuth.managedDestination).
	// Nil refuses every unmanaged redirect (fail closed).
	managedDestination func(*url.URL) bool
}

func defaultCurlNetwork() curlNetwork {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	return curlNetwork{
		lookup: curlDefaultLookup,
		dial:   dialer.DialContext,
		proxy:  http.ProxyFromEnvironment,
	}
}

// LookupNetIP has a network argument; the adapter keeps every call explicit.
func curlDefaultLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

func (n curlNetwork) resolve(ctx context.Context, host, port string, selfPort int) ([]netip.Addr, bool, error) {
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		var err error
		ips, err = n.lookup(ctx, host)
		if err != nil || len(ips) == 0 {
			return nil, false, errors.New("HTTP destination cannot be resolved")
		}
	}
	local := strings.EqualFold(host, "localhost")
	for _, ip := range ips {
		if !ip.IsValid() {
			return nil, false, errors.New("HTTP destination cannot be resolved")
		}
		if curlLocalIP(ip) {
			local = true
		}
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return nil, false, errCurlTarget
	}
	if local && p == selfPort {
		return nil, false, errors.New("HTTP access to the daemon port is forbidden")
	}
	return ips, local, nil
}

func (n curlNetwork) client(selfPort int, session CurlSession, managed bool, respBytes *atomic.Int64) (*http.Client, *http.Transport) {
	transport := &http.Transport{
		DisableCompression:    true,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 0,
	}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errCurlTarget
		}
		ips, _, err := n.resolve(ctx, host, port, selfPort)
		if err != nil {
			return nil, err
		}
		var last error
		// Dial the checked numeric address, so a second DNS answer cannot evade validation.
		for _, ip := range ips {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := session.Authorize(); err != nil {
				return nil, errors.New("HTTP access is no longer authorized")
			}
			conn, err := n.dial(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
	transport.Proxy = func(req *http.Request) (*url.URL, error) {
		_, local, err := n.resolve(req.Context(), req.URL.Hostname(), curlURLPort(req.URL), selfPort)
		if err != nil {
			return nil, err
		}
		port, _ := strconv.Atoi(curlURLPort(req.URL))
		// Loopback and all self-port traffic must use our guarded direct dial,
		// including names that resolved externally during an earlier check.
		if local || port == selfPort {
			return nil, nil
		}
		proxy, err := n.proxy(req)
		if err != nil {
			return nil, errors.New("HTTP proxy configuration is invalid")
		}
		if proxy == nil {
			return nil, nil
		}
		checked := *proxy
		checked.User = nil
		if curlValidateURL(&checked) != nil {
			return nil, errors.New("HTTP proxy configuration is invalid")
		}
		if _, _, err = n.resolve(req.Context(), proxy.Hostname(), curlURLPort(proxy), selfPort); err != nil {
			return nil, err
		}
		return proxy, nil
	}
	var rt http.RoundTripper = transport
	if n.transport != nil {
		rt = n.transport(transport)
	}
	client := &http.Client{
		Transport: curlRoundTripper{base: rt, session: session, managed: managed, bytes: respBytes, observe: n.observe},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if managed {
				return http.ErrUseLastResponse
			}
			if len(via) >= 10 {
				return errors.New("HTTP redirect limit exceeded")
			}
			if err := session.Authorize(); err != nil {
				return errors.New("HTTP access is no longer authorized")
			}
			if curlValidateURL(req.URL) != nil {
				return errCurlTarget
			}
			if n.managedDestination == nil || n.managedDestination(req.URL) {
				return errors.New("HTTP redirects to managed providers require a separate authorized request")
			}
			if _, _, err := n.resolve(req.Context(), req.URL.Hostname(), curlURLPort(req.URL), selfPort); err != nil {
				return err
			}
			// Caller credentials never follow a redirect, including to subdomains.
			for key := range req.Header {
				if curlSensitiveName(key) || strings.EqualFold(key, "Referer") {
					req.Header.Del(key)
				}
			}
			return nil
		},
	}
	return client, transport
}

type curlRoundTripper struct {
	base    http.RoundTripper
	session CurlSession
	managed bool
	bytes   *atomic.Int64
	observe func(*http.Response)
}

func (t curlRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.session.Authorize(); err != nil {
		return nil, errors.New("HTTP access is no longer authorized")
	}
	resp, err := t.base.RoundTrip(req)
	if resp != nil {
		if t.observe != nil {
			t.observe(resp)
		}
		if resp.Body != nil {
			resp.Body = &curlCountReader{ReadCloser: resp.Body, count: t.bytes}
		}
		if t.managed && resp.StatusCode >= 300 && resp.StatusCode < 400 {
			// net/http parses Location before CheckRedirect. Preserve valid links
			// for ErrUseLastResponse; suppress invalid ones to keep the original
			// 3xx envelope without a parse error or automatic follow.
			if location := resp.Header.Get("Location"); location != "" {
				u, parseErr := req.URL.Parse(location)
				if parseErr != nil || curlValidateURL(u) != nil {
					resp.Header.Set("Location", curlRedactedSentinel)
				}
			}
		}
	}
	return resp, err
}

type curlCountReader struct {
	io.ReadCloser
	count *atomic.Int64
}

func (r *curlCountReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.count.Add(int64(n))
	return n, err
}
