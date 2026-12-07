package wsattach

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestSniffAndKind(t *testing.T) {
	for _, tc := range []struct {
		data       []byte
		mime, kind string
	}{{[]byte("hello"), "text/plain", "file"}, {[]byte("<svg xmlns=\"http://www.w3.org/2000/svg\"/>"), "text/plain", "file"}, {[]byte{0, 1, 2}, "application/octet-stream", "file"}} {
		if got := Sniff(tc.data); got != tc.mime || Kind(got) != tc.kind {
			t.Fatalf("sniff %q %s", got, Kind(got))
		}
	}
	for _, mime := range []string{"image/png", "image/jpeg", "image/gif", "image/webp"} {
		if Kind(mime) != "image" {
			t.Fatal(mime)
		}
	}
	if Kind("image/svg+xml") != "file" {
		t.Fatal("SVG inline")
	}
}
func TestThumbnailBoundAndDescriptor(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 320, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 320; x++ {
			src.Set(x, y, color.RGBA{R: byte(x), G: byte(y), B: 100, A: 255})
		}
	}
	for _, format := range []string{"png", "jpeg", "gif"} {
		var b bytes.Buffer
		switch format {
		case "png":
			_ = png.Encode(&b, src)
		case "jpeg":
			_ = jpeg.Encode(&b, src, nil)
		case "gif":
			_ = gif.Encode(&b, src, nil)
		}
		mime := Sniff(b.Bytes())
		thumb := Thumbnail(bytes.NewReader(b.Bytes()), mime)
		if len(thumb) == 0 || len(thumb) > 3072 {
			t.Fatalf("%s thumb length %d", format, len(thumb))
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(thumb))
		if err != nil || cfg.Width > 160 || cfg.Height > 160 {
			t.Fatal(cfg, err)
		}
		d := validDescriptor()
		d.Mime = mime
		d.Kind = "image"
		d.ThumbB64 = base64.StdEncoding.EncodeToString(thumb)
		if err := d.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	if Thumbnail(bytes.NewReader([]byte("bad")), "image/png") != nil {
		t.Fatal("malformed image thumb")
	}
	if Thumbnail(bytes.NewReader(nil), "text/plain") != nil {
		t.Fatal("file thumb")
	}
}

type headerReader struct {
	data  []byte
	reads int
	t     *testing.T
}

func (r *headerReader) ReadAt(p []byte, off int64) (int, error) {
	r.reads++
	return bytes.NewReader(r.data).ReadAt(p, off)
}
func TestThumbnailSkipsOver40MPBeforeDecode(t *testing.T) {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	data := b.Bytes()
	binary.BigEndian.PutUint32(data[16:20], 8000)
	binary.BigEndian.PutUint32(data[20:24], 5001)
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	r := &headerReader{data: data, t: t}
	if Thumbnail(r, "image/png") != nil || r.reads != 1 {
		t.Fatalf("decoded oversized image, reads=%d", r.reads)
	}
	// Valid JPEG header, but dimensions exceed the descriptor thumbnail limit.
	var large bytes.Buffer
	_ = jpeg.Encode(&large, image.NewGray(image.Rect(0, 0, 161, 1)), nil)
	d := validDescriptor()
	d.Mime = "image/jpeg"
	d.Kind = "image"
	d.ThumbB64 = base64.StdEncoding.EncodeToString(large.Bytes())
	if d.Validate() == nil {
		t.Fatal("accepted long thumbnail")
	}
}
