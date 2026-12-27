package wsdashboard

import (
	"encoding/json"
	"reflect"
	"testing"
)

// An older proxy may still send the removed toggle; no trusted field reads it.
func TestProxyHelloCurlLegacyFieldIgnored(t *testing.T) {
	for _, raw := range []string{`{"curl_access":true}`, `{"curl_access":false}`, `{"CurlAccess":true}`} {
		var hello ProxyHello
		if err := json.Unmarshal([]byte(raw), &hello); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(hello, ProxyHello{}) {
			t.Fatalf("%s set a hello field: %+v", raw, hello)
		}
	}
}
