package wsattach

import (
	"bytes"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
)

func Sniff(first []byte) string {
	if len(first) > 512 {
		first = first[:512]
	}
	return strings.ToLower(strings.TrimSpace(strings.SplitN(http.DetectContentType(first), ";", 2)[0]))
}
func Kind(mime string) string {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return "image"
	}
	return "file"
}

// Thumbnail reads only from the immutable copy. WebP remains an image kind,
// but has no thumbnail decoder unless the module already carries one.
func Thumbnail(r io.ReaderAt, mime string) []byte {
	if Kind(mime) != "image" {
		return nil
	}
	reader := func() io.Reader { return io.NewSectionReader(r, 0, MaxPlaintext) }
	cfg, format, err := image.DecodeConfig(reader())
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width) > 40000000/int64(cfg.Height) {
		return nil
	}
	if format != "png" && format != "jpeg" && format != "gif" {
		return nil
	}
	src, _, err := image.Decode(reader())
	if err != nil {
		return nil
	}
	w, h := cfg.Width, cfg.Height
	if w > 160 || h > 160 {
		if w >= h {
			h = max(1, h*160/w)
			w = 160
		} else {
			w = max(1, w*160/h)
			h = 160
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	bounds := src.Bounds()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.Set(x, y, src.At(bounds.Min.X+x*cfg.Width/w, bounds.Min.Y+y*cfg.Height/h))
		}
	}
	for _, quality := range []int{70, 50, 30} {
		var b bytes.Buffer
		if jpeg.Encode(&b, dst, &jpeg.Options{Quality: quality}) == nil && b.Len() <= 3072 {
			return b.Bytes()
		}
	}
	return nil
}
