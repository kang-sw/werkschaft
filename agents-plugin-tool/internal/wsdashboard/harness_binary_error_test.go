package wsdashboard

import "testing"

func TestAccountHarnessBinaryInterpreterFailureIsUnavailable(t *testing.T) {
	d := authFixture(t)
	d.harnesses = HarnessTraitSet{"fixture": {Binary: &HarnessBinaryTraits{Status: func() HarnessBinaryStatus {
		return HarnessBinaryStatus{BinaryPath: "/installed/cli.cmd", BinarySource: "explicit", BinaryError: "node interpreter not found"}
	}}}}
	out := d.withHarnessBinaryStatus(nil)
	if len(out) != 1 || out[0].Available || out[0].BinaryError == "" {
		t.Fatalf("interpreter failure status=%+v", out)
	}
}
