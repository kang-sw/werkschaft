package wsdashboard

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// slotGrantSecretMarker stands in for a value that must never be echoed back.
const slotGrantSecretMarker = "slot-grant-body-marker-7f3a"

// slotGrantRoutes are the session settings and session create routes whose
// body decoder accepts curl_slot_grants, written in every normalization form
// validateDaemonCurlPath and the agent router accept.
var slotGrantRoutes = []string{
	"/agents",
	"/agents/",
	"/agents/sess-1/settings",
	"/agents/sess-1/settings/",
	"/agents//sess-1//settings",
	"/agents/sess-1/./settings",
	"/agents/sess-1/%73ettings",
	"/%61gents/sess-1/settings",
	"/agents/sess-1/settings/permission",
	"/agents/sess-1/settings//permission/",
	"/agents/sess-1/settings/%70ermission",
	"/agents/leads",
	"/agents/leads/",
	"/agents//leads",
	"/agents/%6Ceads",
	"/agents/leads/permission",
	"/agents/leads/permission/",
	"/agents/leads/%70ermission",
	"/AGENTS/LEADS/PERMISSION",
	"/Agents/Sess-1/Settings",
}

var slotGrantWriteMethods = []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS", "post"}

// slotGrantDecodedKeys are body keys Go's JSON decoder maps onto a field tagged
// curl_slot_grants (case-insensitive with Unicode simple folding; JSON escapes
// in keys decode first). TestDaemonCurlSlotGrantKeysMatchDecoder proves each.
var slotGrantDecodedKeys = []string{
	`"curl_slot_grants"`,
	`"CURL_SLOT_GRANTS"`,
	`"Curl_Slot_Grants"`,
	`"cUrL_sLoT_gRaNtS"`,
	`"curl_ſlot_grantſ"`, // U+017F folds to 's'
	`"curl\u005fslot_grants"`,
	`"\u0063url_slot_grants"`,
}

// slotGrantAliasKeys are separator and camelCase aliases refused as well.
var slotGrantAliasKeys = []string{
	`"curlSlotGrants"`,
	`"CurlSlotGrants"`,
	`"curlslotgrants"`,
	`"curl-slot-grants"`,
}

func slotGrantBodies() []string {
	var bodies []string
	for _, key := range append(append([]string{}, slotGrantDecodedKeys...), slotGrantAliasKeys...) {
		bodies = append(bodies,
			`{`+key+`:["`+slotGrantSecretMarker+`"]}`,
			`{"model":"m",`+key+`:[]}`,
			`{`+key+`:null}`,
		)
	}
	// A duplicate key keeps the grant visible to the decoder's last-wins rule.
	bodies = append(bodies, `{"curl_slot_grants":[],"model":"m","curl_slot_grants":["`+slotGrantSecretMarker+`"]}`)
	return bodies
}

func TestDaemonCurlSlotGrantKeysMatchDecoder(t *testing.T) {
	type settings struct {
		CurlSlotGrants *[]string `json:"curl_slot_grants"`
	}
	for _, key := range slotGrantDecodedKeys {
		var got settings
		if err := json.Unmarshal([]byte(`{`+key+`:["x"]}`), &got); err != nil || got.CurlSlotGrants == nil {
			t.Fatalf("decoder did not map %s onto curl_slot_grants (err %v); fixture is stale", key, err)
		}
		if carries, ok := daemonCurlBodyCarriesSlotGrants(`{` + key + `:["x"]}`); !ok || !carries {
			t.Errorf("guard missed decoder key %s", key)
		}
	}
}

func TestDaemonCurlSlotGrantRefusedForEveryRouteMethodAndAlias(t *testing.T) {
	d := &Daemon{}
	for _, route := range slotGrantRoutes {
		for _, method := range slotGrantWriteMethods {
			for _, body := range slotGrantBodies() {
				_, err := d.DaemonCurl(context.Background(), DaemonCurlRequest{
					SessionID: "sess-1",
					Method:    method,
					Path:      route,
					Query:     map[string]string{"view": "1", "curl_slot_grants": "x"},
					Headers:   map[string]string{"Content-Type": "application/json"},
					Body:      body,
				})
				control, ok := IsDaemonControlError(err)
				if !ok || control.Code != daemonCurlOwnerGrantCode {
					t.Errorf("%s %s %s -> %v, want %s", method, route, body, err, daemonCurlOwnerGrantCode)
					continue
				}
				if strings.Contains(err.Error(), slotGrantSecretMarker) || strings.Contains(err.Error(), body) {
					t.Errorf("%s %s refusal echoes the request body: %v", method, route, err)
				}
			}
		}
	}
}

func TestDaemonCurlSlotGrantUndecodableBodyFailsClosed(t *testing.T) {
	d := &Daemon{}
	undecodable := []string{
		`{`,
		`{"curl_slot_grants":["` + slotGrantSecretMarker + `"]`,
		`{"model":"m",}`,
		`[{"curl_slot_grants":[]}]`,
		`"curl_slot_grants"`,
		`42`,
		`true`,
		"\xef\xbb\xbf{\"model\":\"m\"}",
		`{"model":"m"} {"curl_slot_grants":[]}`,
	}
	for _, route := range slotGrantRoutes {
		for _, body := range undecodable {
			_, err := d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: "POST", Path: route, Body: body})
			control, ok := IsDaemonControlError(err)
			if !ok || control.Code != daemonCurlOwnerGrantCode {
				t.Errorf("POST %s %q -> %v, want %s", route, body, err, daemonCurlOwnerGrantCode)
				continue
			}
			if strings.Contains(err.Error(), slotGrantSecretMarker) {
				t.Errorf("POST %s refusal echoes the request body: %v", route, err)
			}
		}
	}
	// Unmatched routes keep their own handlers' body validation.
	for _, route := range []string{"/agents/sess-1/send", "/rail/memos", "/agents/sess-1/settings/dashboard-control"} {
		for _, body := range undecodable {
			if err := daemonCurlSlotGrantRefusal("POST", route, body); err != nil {
				t.Errorf("unmatched POST %s %q -> %v, want nil", route, body, err)
			}
		}
	}
}

// Requests outside the guard reach the confirmation gate, which a zero Daemon
// with no connected tab answers no_active_tab.
func TestDaemonCurlSlotGrantLeavesOtherRequestsUntouched(t *testing.T) {
	d := &Daemon{}
	type tc struct{ method, path, body string }
	var cases []tc
	for _, route := range []string{"/agents/sess-1/settings", "/agents/sess-1/settings/permission", "/agents/leads", "/agents/leads/permission", "/agents"} {
		for _, body := range []string{
			``,
			"  \n\t",
			`null`,
			`{}`,
			`{"model":"m","effort":"high"}`,
			`{"curl_access":true}`,
			`{"permission_level":"read-only"}`,
			`{"curl_slot_grants_note":["x"]}`,
			`{"curl_slot":["x"]}`,
			`{"model":{"curl_slot_grants":["x"]}}`,
		} {
			cases = append(cases, tc{"POST", route, body})
		}
	}
	grantBody := `{"curl_slot_grants":["` + slotGrantSecretMarker + `"]}`
	for _, route := range []string{
		"/agents/sess-1/send",
		"/agents/sess-1/settings/dashboard-control",
		"/agents/sess-1/close",
		"/agents/sess-1/harness",
		"/agents/sess-1/settingsx",
		"/agents/sess-1/settings/permissionx",
		"/agents/leads/settingsx",
		"/agentsx/sess-1/settings",
		"/rail/memos",
		"/nudge",
	} {
		cases = append(cases, tc{"POST", route, grantBody})
	}
	for _, c := range cases {
		if err := daemonCurlSlotGrantRefusal(c.method, c.path, c.body); err != nil {
			t.Errorf("%s %s %q guard -> %v, want nil", c.method, c.path, c.body, err)
			continue
		}
		_, err := d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: c.method, Path: c.path, Body: c.body})
		if control, ok := IsDaemonControlError(err); !ok || control.Code != "no_active_tab" {
			t.Errorf("%s %s %q -> %v, want no_active_tab from the confirmation gate", c.method, c.path, c.body, err)
		}
	}
	// Reads of settings routes stay immediate and never inspect a body.
	for _, method := range []string{"GET", "HEAD"} {
		if err := daemonCurlSlotGrantRefusal(method, "/agents/sess-1/settings", ""); err != nil {
			t.Errorf("%s settings guard -> %v, want nil", method, err)
		}
	}
}

// A prior one-click approval for the exact method and path admits ordinary
// settings writes but never a slot grant.
func TestDaemonCurlSlotGrantRefusedDespitePriorApproval(t *testing.T) {
	f := startPageFixture(t)
	const sess = "sess-grant"
	route := "/agents/" + sess + "/settings"
	f.d.daemonBridge.grants.Grant(sess, "Lead Grant", []DaemonPermissionScope{
		{Scope: "daemon.curl:POST:" + route, Kind: "curl", Label: "POST " + route},
	}, 5*time.Minute, "reactive_5m")
	_ = openWS(t, f.base, "/rail/events?bridge=1&tab_id=tab-slot-grant&display=1", f.base, true)
	waitDaemonTabsReady(t, f.d, "tab-slot-grant visible", func(tabs []DaemonTabInfo) bool { return len(tabs) == 1 })

	for _, p := range []string{route, route + "/", "/agents//" + sess + "/%73ettings"} {
		_, err := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{
			SessionID: sess,
			Method:    "POST",
			Path:      p,
			Headers:   map[string]string{"Content-Type": "application/json"},
			Body:      `{"curlSlotGrants":["` + slotGrantSecretMarker + `"]}`,
		})
		control, ok := IsDaemonControlError(err)
		if !ok || control.Code != daemonCurlOwnerGrantCode {
			t.Fatalf("approved POST %s with slot grants -> %v, want %s", p, err, daemonCurlOwnerGrantCode)
		}
		if strings.Contains(err.Error(), slotGrantSecretMarker) {
			t.Fatalf("refusal echoes the request body: %v", err)
		}
	}

	// The same approval still admits an unrelated settings change in place.
	if _, err := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{
		SessionID: sess,
		Method:    "POST",
		Path:      route,
		Headers:   map[string]string{"Content-Type": "application/json"},
		Body:      `{"model":"m"}`,
	}); err != nil {
		t.Fatalf("approved POST %s without slot grants -> %v, want dispatch", route, err)
	}
}
