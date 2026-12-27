package wsdashboard

import "testing"

func TestCurlTargetValidation(t *testing.T) {
	for _, raw := range []string{
		"file:///tmp/a", "ftp://example.test/a", "https:opaque", "https://user:password@example.test/a",
		"https://example.test/#frag", "https://example.test/#", "https://example.test./a", "https://example..test/a",
		"https://-bad.test/a", "https://bad_.test/a", "https://[example.test]/a", "http://host:/", "http://host:0/",
		"http://host:65536/", "http://host:bad/", "http://host%2fexample/", "http://host\\evil/a", "https:///a",
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := curlTarget(CurlRequest{URL: raw}); err == nil {
				t.Fatalf("accepted invalid target %q", raw)
			}
		})
	}
	for _, req := range []CurlRequest{
		{URL: "https://example.test", Domain: "example.test", Path: "/a"},
		{Domain: "example.test", Path: "//other.test"},
		{Domain: "https://example.test", Path: "/"},
		{Domain: "example.test@evil.test", Path: "/"},
		{Domain: "example.test", Path: "https://evil.test"},
		{Domain: "example.test"},
	} {
		if _, err := curlTarget(req); err == nil {
			t.Fatalf("accepted invalid forms %+v", req)
		}
	}
	// The domain+path form builds https; aliases and managed hosts are left
	// for the HTTP auth service (TestCurlManaged*).
	for _, tc := range []struct {
		req  CurlRequest
		want string
	}{
		{CurlRequest{Domain: "openrouter", Path: "/api/v1/models?x=1"}, "https://openrouter/api/v1/models?x=1"},
		{CurlRequest{Domain: "OPENROUTER.AI", Path: "/api/v1/credits"}, "https://OPENROUTER.AI/api/v1/credits"},
		{CurlRequest{URL: "https://OPENROUTER.AI:443/api/v1/models"}, "https://OPENROUTER.AI:443/api/v1/models"},
		{CurlRequest{Domain: "jira", Path: "/rest/api/2/issue"}, "https://jira/rest/api/2/issue"},
		{CurlRequest{URL: "http://127.0.0.1:8080/a"}, "http://127.0.0.1:8080/a"},
		{CurlRequest{URL: "http://[::1]:8080/a"}, "http://[::1]:8080/a"},
		{CurlRequest{URL: "http://[::ffff:127.0.0.1]:8080/a"}, "http://[::ffff:127.0.0.1]:8080/a"},
		{CurlRequest{URL: "http://[fe80::1%25en0]:8080/a"}, "http://[fe80::1%25en0]:8080/a"},
		{CurlRequest{URL: "http://192.168.0.1/a"}, "http://192.168.0.1/a"},
		{CurlRequest{URL: "https://openrouter.ai.evil.test/a"}, "https://openrouter.ai.evil.test/a"},
		{CurlRequest{URL: "https://example.test/path?x=y"}, "https://example.test/path?x=y"},
		{CurlRequest{URL: "https://openrouter.ai:444/a"}, "https://openrouter.ai:444/a"},
		{CurlRequest{URL: "http://openrouter.ai/a"}, "http://openrouter.ai/a"},
		{CurlRequest{URL: "https://openrouter:8443/a"}, "https://openrouter:8443/a"},
	} {
		u, err := curlTarget(tc.req)
		if err != nil || u.String() != tc.want {
			t.Fatalf("target %+v = %v, %v; want %s", tc.req, u, err, tc.want)
		}
	}
}
