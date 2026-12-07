package wsattach

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsblob"
)

func validDescriptor() Descriptor {
	k := wsblob.Key{}
	return Descriptor{AttachID: "0123456789abcdef", BlobID: strings.Repeat("a", 32), CEK: wsblob.EncodeCEK(k.CEK), Nonce: wsblob.EncodeNonce(k.Nonce), SHA256: strings.Repeat("b", 64), Mime: "text/plain", Name: "a.txt", Size: 0, Kind: "file"}
}
func TestDescriptorValidation(t *testing.T) {
	if err := validDescriptor().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Descriptor){
		"attach id": func(d *Descriptor) { d.AttachID = "ABCDEF0123456789" }, "blob id": func(d *Descriptor) { d.BlobID = "a" },
		"hash": func(d *Descriptor) { d.SHA256 = strings.Repeat("B", 64) }, "negative": func(d *Descriptor) { d.Size = -1 }, "size": func(d *Descriptor) { d.Size = MaxPlaintext + 1 },
		"cek padding": func(d *Descriptor) { d.CEK += "=" }, "cek newline": func(d *Descriptor) { d.CEK = "\n" + d.CEK },
		"cek tail bits": func(d *Descriptor) { d.CEK = d.CEK[:42] + "B" }, "nonce": func(d *Descriptor) { d.Nonce = "a" },
		"mime params": func(d *Descriptor) { d.Mime = "text/plain; charset=utf-8" }, "mime case": func(d *Descriptor) { d.Mime = "Text/plain" },
		"mime length": func(d *Descriptor) { d.Mime = "text/" + strings.Repeat("x", 65) }, "mime punctuation": func(d *Descriptor) { d.Mime = "text/_foo" },
		"kind": func(d *Descriptor) { d.Kind = "image" }, "image kind": func(d *Descriptor) { d.Mime = "image/png" }, "svg": func(d *Descriptor) { d.Mime = "image/svg+xml"; d.Kind = "image" },
		"path": func(d *Descriptor) { d.Name = "../secret" }, "empty name": func(d *Descriptor) { d.Name = "" }, "invalid utf8": func(d *Descriptor) { d.Name = string([]byte{255}) },
		"long name": func(d *Descriptor) { d.Name = strings.Repeat("a", 256) }, "file thumb": func(d *Descriptor) { d.ThumbB64 = "YQ==" },
		"large thumb": func(d *Descriptor) {
			d.Mime = "image/png"
			d.Kind = "image"
			d.ThumbB64 = base64.StdEncoding.EncodeToString(make([]byte, 3073))
		},
		"non jpeg": func(d *Descriptor) { d.Mime = "image/png"; d.Kind = "image"; d.ThumbB64 = "YQ==" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			d := validDescriptor()
			mutate(&d)
			if d.Validate() == nil {
				t.Fatal("accepted invalid descriptor")
			}
		})
	}
	d := validDescriptor()
	d.Size = MaxPlaintext
	d.Mime = "application/vnd.example+zip"
	if d.Validate() != nil {
		t.Fatal("valid boundary")
	}
	d = validDescriptor()
	d.Mime = "image/svg+xml"
	if d.Validate() != nil {
		t.Fatal("SVG file")
	}
	b, err := json.Marshal(validDescriptor())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	_ = json.Unmarshal(b, &fields)
	if len(fields) != 9 || fields["attach_id"] == nil || fields["thumb_b64"] != nil {
		t.Fatalf("JSON members: %s", b)
	}
	seen := map[string]bool{}
	for range 32 {
		id, err := NewAttachID()
		if err != nil || !lowerHex(id, 16) || seen[id] {
			t.Fatalf("attach id %q %v", id, err)
		}
		seen[id] = true
	}
}
func TestDescriptorLists(t *testing.T) {
	if ValidateList(nil) == nil || ValidateList([]Descriptor{validDescriptor(), validDescriptor()}) == nil {
		t.Fatal("list validation")
	}
	list := make([]Descriptor, MaxAttachments)
	for i := range list {
		list[i] = validDescriptor()
		list[i].AttachID = strings.Repeat(string(rune('0'+i)), 16)
		list[i].BlobID = strings.Repeat(string(rune('0'+i)), 32)
	}
	if err := ValidateList(list); err != nil {
		t.Fatal(err)
	}
	list[1].BlobID = list[0].BlobID
	if ValidateList(list) == nil {
		t.Fatal("duplicate blob")
	}
	if err := ValidateList(append(list, validDescriptor())); err == nil {
		t.Fatal("too many")
	}
}
