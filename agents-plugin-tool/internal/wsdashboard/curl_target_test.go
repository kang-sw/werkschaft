package wsdashboard

import "testing"

func TestCurlTargetValidation(t *testing.T) {
	for _, raw := range []string{
		"file:///tmp/a", "ftp://example.test/a", "https:opaque", "https://user:password@example.test/a",
		"https://example.test/#frag", "https://example.test/#", "https://example.test./a", "https://example..test/a",
		"https://-bad.test/a", "https://bad_.test/a", "https://[example.test]/a", "http://host:/", "http://host:0/",
		"http://host:65536/", "http://host:bad/", "http://host%2fexample/", "http://host\\evil/a", "https:///a",
		"http://openrouter.ai/a", "https://openrouter.ai:444/a", "https://openrouter:8443/a",
	} {
		t.Run(raw, func(t *testing.T) {
			if _, _, err := curlTarget(CurlRequest{URL: raw}); err == nil {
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
		if _, _, err := curlTarget(req); err == nil {
			t.Fatalf("accepted invalid forms %+v", req)
		}
	}
	for _, req := range []CurlRequest{
		{Domain: "openrouter", Path: "/api/v1/models?x=1"},
		{Domain: "OPENROUTER.AI", Path: "/api/v1/credits"},
		{URL: "https://OPENROUTER.AI:443/api/v1/models"},
	} {
		u, managed, err := curlTarget(req)
		if err != nil || managed == nil || u.Host != "openrouter.ai" {
			t.Fatalf("managed target = %v, %+v, %v", u, managed, err)
		}
	}
	for _, raw := range []string{
		"http://127.0.0.1:8080/a", "http://[::1]:8080/a", "http://[::ffff:127.0.0.1]:8080/a",
		"http://[fe80::1%25en0]:8080/a", "http://192.168.0.1/a", "https://openrouter.ai.evil.test/a",
		"https://example.test/path?x=y",
	} {
		u, managed, err := curlTarget(CurlRequest{URL: raw})
		if err != nil || managed != nil {
			t.Fatalf("ordinary target = %v, %+v, %v", u, managed, err)
		}
	}
}
