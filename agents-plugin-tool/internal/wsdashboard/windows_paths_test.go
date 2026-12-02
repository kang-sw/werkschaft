package wsdashboard

import (
	"errors"
	"testing"
)

func TestNetworkExtendedDrivePaths(t *testing.T) {
	for _, p := range []string{`\\?\C:\foo`, `\\.\D:\bar`, `//?/C:/baz`, `//./z:/foo`, `\\?\C:`, `C:\foo`, `/tmp/foo`} {
		if networkPath(p) {
			t.Errorf("local %q rejected", p)
		}
	}
	for _, p := range []string{`\\server\share`, `//server/share`, `\\?\UNC\server\share`, `\\.\UNC\server\share`, `//?/UNC/server/share`, `\\?\`, `\\?\Volume{guid}\foo`, `\\.\pipe\foo`, `\\?`, `\\.`, `\\?\1:\x`, `\\?\C:relative`} {
		if !networkPath(p) {
			t.Errorf("network/device %q accepted", p)
		}
	}
}
func TestCredentialExtendedDriveNames(t *testing.T) {
	for _, base := range []string{`C:\Users\me\.aws`, `\\?\C:\Users\me\.aws`} {
		p := &ProviderCredentialProtection{deny: &denySet{loaded: true, bases: []string{base}}}
		for _, name := range []string{`\\?\C:\Users\me\.aws\credentials`, `\\.\C:\Users\me\.aws\credentials`, `//?/C:/Users/me/.aws/credentials`, `c:\users\me\.aws\credentials`} {
			if networkPath(name) {
				t.Errorf("local credential name treated as network: %q", name)
			}
			if !p.DeniesName(name) {
				t.Errorf("%q was not denied by DeniesName", name)
			}
			if err := p.CheckPath(name); !errors.Is(err, errProviderCredentialPath) {
				t.Errorf("%q: %v", name, err)
			}
		}
		if p.DeniesName(`\\?\C:\Users\me\.aws-other\file`) {
			t.Fatal("prefix sibling denied")
		}
		if err := p.CheckPath(`\\?\C:\Users\me\allowed.txt`); err != nil {
			t.Fatal(err)
		}
		p.identityErr = errors.New("identity unavailable")
		if p.CheckPath(`\\?\C:\Users\me\allowed.txt`) == nil {
			t.Fatal("identity error failed open")
		}
	}
	s := &denySet{loaded: true, lower: []string{`c:\users\me\.aws`}}
	if !s.lexical(`\\?\C:\Users\me\.aws\credentials`) {
		t.Fatal("general credential denial bypassed")
	}
}
