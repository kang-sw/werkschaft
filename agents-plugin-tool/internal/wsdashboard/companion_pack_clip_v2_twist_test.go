package wsdashboard

import (
	"strings"
	"testing"
)

func TestCompanionClipV2TwistReferenceRoundTrip(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	raw := `{"schema":"ws-companion-clip/v2","key":"twist","dur":2,"steps":[["ik","hand_l",["rel","hips",0.6,0.3,0.1],{"solver":"two_bone","rot":[20,30,40],"twist_ref":[10,20,30]}]]}`
	result := companionTestClipV2Put(t, f, "twist", raw)
	if len(result.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %q", result.Warnings)
	}
	companionAssertRelaxedBytes(t, f, "twist", raw)
	// A repeated save must retain the reference's original raw bytes too.
	again := companionTestClipV2Put(t, f, "twist", raw)
	if len(again.Warnings) != 0 {
		t.Fatalf("repeat write warnings: %q", again.Warnings)
	}
	companionAssertRelaxedBytes(t, f, "twist", raw)
}

func TestCompanionClipV2TwistReferenceValidation(t *testing.T) {
	for _, value := range []string{`[0,20,30]`, `["add",[0,20,30],[0,0,1]]`} {
		raw := `{"schema":"ws-companion-clip/v2","key":"twist","steps":[["ik","hand_l",["rel","hips",0.6,0.3,0.1],{"rot":[0,0,0],"twist_ref":` + value + `}]]}`
		if _, err := validateCompanionClipV2([]byte(raw), "twist"); err != nil {
			t.Fatalf("valid reference %s: %v", value, err)
		}
	}
	raw := `{"schema":"ws-companion-clip/v2","key":"twist","steps":[["ik","hand_l",["rel","hips",0.6,0.3,0.1],{"twist_ref":[0,1]}]]}`
	if _, err := validateCompanionClipV2([]byte(raw), "twist"); err == nil || !strings.Contains(err.Error(), "twist_ref") {
		t.Fatalf("invalid reference error = %v", err)
	}
}
