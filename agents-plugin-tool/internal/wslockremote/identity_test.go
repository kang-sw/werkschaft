package wslockremote

import (
	"encoding/hex"
	"reflect"
	"testing"
)

func TestProfileIdentityFingerprint(t *testing.T) {
	base := Profile{Host: "builder", User: "runner", Port: 2222, RemoteRoot: "/work", RemoteBinPath: "/bin/worker", IdentityFile: "/keys/build"}
	fingerprint := base.IdentityFingerprint()
	if digest, err := hex.DecodeString(fingerprint); err != nil || len(digest) != 32 {
		t.Fatalf("fingerprint=%q err=%v", fingerprint, err)
	}
	if base.IdentityFingerprint() != fingerprint {
		t.Fatal("fingerprint not deterministic")
	}
	identity := map[string]bool{"Host": true, "User": true, "Port": true, "RemoteRoot": true, "RemoteBinPath": true, "IdentityFile": true}
	// Enumerate every field, so new tuning fields must also preserve identity.
	typ := reflect.TypeOf(base)
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		t.Run(name, func(t *testing.T) {
			changed := base
			field := reflect.ValueOf(&changed).Elem().Field(i)
			switch field.Kind() {
			case reflect.String:
				field.SetString(field.String() + "-changed")
			case reflect.Int, reflect.Int64:
				field.SetInt(field.Int() + 1)
			case reflect.Slice:
				field.Set(reflect.ValueOf([]string{"changed"}))
			case reflect.Map:
				field.Set(reflect.ValueOf(map[string]string{"changed": "value"}))
			default:
				t.Fatalf("add fixture for field %s", name)
			}
			if got := changed.IdentityFingerprint(); (got != fingerprint) != identity[name] {
				t.Fatalf("%s identity-relevant=%v changed fingerprint=%v", name, identity[name], got != fingerprint)
			}
		})
	}
}
