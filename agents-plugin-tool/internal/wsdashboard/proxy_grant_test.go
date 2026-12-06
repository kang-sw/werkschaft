package wsdashboard

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestProxyExternalGrantBindingRequiresOwnerPID(t *testing.T) {
	handler := &echoHandler{}
	d := &Daemon{proxy: handler}
	for _, kind := range []string{"launcher", "external", "durable"} {
		for _, pid := range []int{-1, 0, 123} {
			hello := ProxyHello{
				Protocol: ProxyProtocol, Mode: ProxyModeMCP, Cwd: t.TempDir(),
				Env: map[string]string{}, OwnerPID: pid,
			}
			switch kind {
			case "external":
				hello.Conversation = "worker"
				hello.FileWrites = &wsfs.FileWriteSession{Grants: func() wsfs.CapabilityGrants {
					return wsfs.CapabilityGrants{Programs: []string{"sw_vers"}}
				}}
			case "durable":
				hello.Conversation = "worker"
				hello.FileWrites = &wsfs.FileWriteSession{CurrentAuthority: func() wsfs.Authority {
					return wsfs.AuthorityReadOnly
				}}
			}
			_, err := d.acceptProxy(hello)
			want := pid < 0 || pid == 0 && kind != "durable"
			if (err != nil) != want || want && !strings.Contains(err.Error(), "no owner pid") {
				t.Fatalf("%s pid=%d: %v; want refusal=%v", kind, pid, err, want)
			}
		}
	}
}
