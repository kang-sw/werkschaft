package wsdashboard

import (
	"errors"
	"strings"
	"testing"
)

func TestMiniChatResetClearsHistoryAndIsIdempotent(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(map[bool]string{false: "populated", true: "running"}[running], func(t *testing.T) {
			d, m := miniRouteFixture(t)
			base := "/s/" + miniLeadA + "/mini-chat"
			miniStateResponse(t, miniRequest(t, d, "POST", base+"/ensure", ""))
			if running {
				miniStateResponse(t, miniRequest(t, d, "POST", base+"/send", `{"prompt":"question"}`))
			}
			hist := miniRequest(t, d, "GET", base+"/history", "")
			if !strings.Contains(hist.Body.String(), "needle "+miniA) {
				t.Fatal("fixture history missing")
			}
			for i := 0; i < 2; i++ {
				st := miniStateResponse(t, miniRequest(t, d, "POST", base+"/reset", ""))
				if st.MiniReplyID != "" || st.Active || st.Running {
					t.Fatalf("reset retained session: %+v", st)
				}
				hist = miniRequest(t, d, "GET", base+"/history", "")
				if hist.Code != 200 || !strings.Contains(hist.Body.String(), `"messages":[]`) {
					t.Fatalf("history: %s", hist.Body.String())
				}
			}
			if m.creates[miniLeadA] != 1 {
				t.Fatal("reset created a session")
			}
			miniStateResponse(t, miniRequest(t, d, "POST", base+"/ensure", ""))
			if m.creates[miniLeadA] != 2 {
				t.Fatal("next ensure did not create session")
			}
		})
	}
}

func TestMiniChatResetEmptyAndCloseFailure(t *testing.T) {
	d, m := miniRouteFixture(t)
	base := "/s/" + miniLeadA + "/mini-chat"
	for i := 0; i < 2; i++ {
		miniStateResponse(t, miniRequest(t, d, "POST", base+"/reset", ""))
	}
	if m.creates[miniLeadA] != 0 {
		t.Fatal("empty reset created session")
	}
	miniStateResponse(t, miniRequest(t, d, "POST", base+"/ensure", ""))
	m.closeErr = errors.New("process failed to close")
	out := miniRequest(t, d, "POST", base+"/reset", "")
	if out.Code != 400 {
		t.Fatalf("close failure: %d %s", out.Code, out.Body.String())
	}
	st := miniStateResponse(t, miniRequest(t, d, "GET", base, ""))
	if st.MiniReplyID != miniA {
		t.Fatal("failed reset discarded binding")
	}
	if out := miniRequest(t, d, "GET", base+"/reset", ""); out.Code != 405 {
		t.Fatalf("GET reset: %d", out.Code)
	}
}
