package wsdashboard

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProxyHelloCurlAccessTrustedOnly(t *testing.T) {
	for _, raw := range []string{`{"curl_access":true}`, `{"CurlAccess":true}`} {
		var hello ProxyHello
		if err := json.Unmarshal([]byte(raw), &hello); err != nil {
			t.Fatal(err)
		}
		if hello.CurlAccess {
			t.Fatal("wire forged trusted opt-in")
		}
	}
	raw, err := json.Marshal(ProxyHello{CurlAccess: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(raw)), "curl") {
		t.Fatalf("trusted flag leaked: %s", raw)
	}
}
