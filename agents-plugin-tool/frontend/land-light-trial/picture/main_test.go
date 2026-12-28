package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// opaque returns a picture of one gray level.
func opaque(width, height int, level uint8) *image.NRGBA {
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := range picture.Pix {
		picture.Pix[i] = level
		if i%4 == 3 {
			picture.Pix[i] = 255
		}
	}
	return picture
}

func writePNG(t *testing.T, path string, picture image.Image) string {
	t.Helper()
	var buffer bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&buffer, picture); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, buffer.Bytes())
	return path
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func runCLI(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestCompareShareBoundary(t *testing.T) {
	reference := opaque(2000, 1, 100)
	candidate := opaque(2000, 1, 100)
	candidate.SetNRGBA(3, 0, color.NRGBA{R: 109, G: 100, B: 100, A: 255})
	candidate.SetNRGBA(4, 0, color.NRGBA{R: 108, G: 100, B: 100, A: 255})

	res, _ := compare(reference, candidate)
	if res != (result{differing: 1, pixels: 2000, max: 9}) || !res.pass() {
		t.Fatalf("delta 9 and 8: %+v pass=%v", res, res.pass())
	}

	candidate.SetNRGBA(4, 0, color.NRGBA{R: 109, G: 100, B: 100, A: 255})
	res, _ = compare(reference, candidate)
	if res != (result{differing: 2, pixels: 2000, max: 9}) || res.pass() {
		t.Fatalf("delta 9 and 9: %+v pass=%v", res, res.pass())
	}
}

func TestCompareCountsPixelOnceAndScalesDifference(t *testing.T) {
	reference := opaque(3, 1, 100)
	candidate := opaque(3, 1, 100)
	candidate.SetNRGBA(0, 0, color.NRGBA{R: 109, G: 80, B: 140, A: 255})
	candidate.SetNRGBA(1, 0, color.NRGBA{R: 101, G: 69, B: 132, A: 255})

	res, difference := compare(reference, candidate)
	if res != (result{differing: 2, pixels: 3, max: 40}) {
		t.Fatalf("result: %+v", res)
	}
	for x, want := range []color.NRGBA{
		{R: 72, G: 160, B: 255, A: 255},
		{R: 8, G: 248, B: 255, A: 255},
		{A: 255},
	} {
		if got := difference.NRGBAAt(x, 0); got != want {
			t.Errorf("difference at %d: got %v, want %v", x, got, want)
		}
	}
}

func TestCompareIgnoresAlpha(t *testing.T) {
	reference := opaque(1, 1, 100)
	candidate := opaque(1, 1, 100)
	candidate.SetNRGBA(0, 0, color.NRGBA{R: 100, G: 100, B: 100, A: 1})

	res, _ := compare(reference, candidate)
	if res != (result{pixels: 1}) {
		t.Fatalf("result: %+v", res)
	}
}

func TestRunFullSizePictures(t *testing.T) {
	// 792 is the largest count that passes at 1652x960.
	for _, tc := range []struct {
		name      string
		differing int
		code      int
		lines     []string
	}{
		{"pass", 792, exitPass, []string{"pixels over 8/255: 792 / 1585920\n", "max channel difference: 40\n", "PASS\n"}},
		{"fail", 793, exitFail, []string{"pixels over 8/255: 793 / 1585920\n", "max channel difference: 40\n", "FAIL\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			candidate := opaque(pictureWidth, pictureHeight, 100)
			for x := 0; x < tc.differing; x++ {
				candidate.SetNRGBA(x, 0, color.NRGBA{R: 140, G: 100, B: 100, A: 255})
			}
			referencePath := writePNG(t, filepath.Join(dir, "reference.png"), opaque(pictureWidth, pictureHeight, 100))
			candidatePath := writePNG(t, filepath.Join(dir, "candidate.png"), candidate)
			differencePath := filepath.Join(dir, "difference.png")

			code, stdout, stderr := runCLI(referencePath, candidatePath, differencePath)
			if code != tc.code || stderr != "" {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			for _, line := range tc.lines {
				if !strings.Contains(stdout, line) {
					t.Errorf("stdout %q lacks %q", stdout, line)
				}
			}

			data := readFile(t, differencePath)
			// Byte 25 is the color type in the PNG header; 2 is RGB.
			if len(data) < 26 || data[25] != 2 {
				t.Fatalf("difference picture is not an RGB PNG")
			}
			difference, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if size := difference.Bounds().Size(); size != image.Pt(pictureWidth, pictureHeight) {
				t.Fatalf("difference size: %v", size)
			}
			if got := rgb(difference.At(0, 0)); got != [3]uint8{255, 0, 0} {
				t.Errorf("differing pixel: %v", got)
			}
			if got := rgb(difference.At(0, 1)); got != [3]uint8{} {
				t.Errorf("equal pixel: %v", got)
			}
		})
	}
}

func TestRunRejectsBadInputOnEitherSide(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(t *testing.T, path string)
		want string
	}{
		{"missing", func(*testing.T, string) {}, "missing file"},
		{"unreadable", func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, "unreadable file"},
		{"not a png", func(t *testing.T, path string) {
			writeFile(t, path, []byte("not a picture"))
		}, "damaged PNG"},
		{"truncated", func(t *testing.T, path string) {
			writePNG(t, path, opaque(pictureWidth, pictureHeight, 100))
			data := readFile(t, path)
			writeFile(t, path, data[:len(data)/2])
		}, "damaged PNG"},
		{"wrong width", func(t *testing.T, path string) {
			writePNG(t, path, opaque(pictureWidth-1, pictureHeight, 100))
		}, "wrong dimensions"},
		{"wrong height", func(t *testing.T, path string) {
			writePNG(t, path, opaque(pictureWidth, pictureHeight+1, 100))
		}, "wrong dimensions"},
	} {
		for _, side := range []string{"reference", "candidate"} {
			t.Run(tc.name+" "+side, func(t *testing.T) {
				dir := t.TempDir()
				paths := map[string]string{
					"reference": filepath.Join(dir, "reference.png"),
					"candidate": filepath.Join(dir, "candidate.png"),
				}
				for name, path := range paths {
					if name == side {
						tc.make(t, path)
					} else {
						writePNG(t, path, opaque(pictureWidth, pictureHeight, 100))
					}
				}
				differencePath := filepath.Join(dir, "difference.png")

				code, stdout, stderr := runCLI(paths["reference"], paths["candidate"], differencePath)
				if code != exitError || stdout != "" || !strings.HasPrefix(stderr, side+": "+tc.want) {
					t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
				}
				if _, err := os.Stat(differencePath); !os.IsNotExist(err) {
					t.Errorf("difference picture after an input error: %v", err)
				}
			})
		}
	}
}

func TestRunNeverOverwrites(t *testing.T) {
	for _, target := range []string{"reference.png", "candidate.png", "earlier.png"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			referencePath := writePNG(t, filepath.Join(dir, "reference.png"), opaque(pictureWidth, pictureHeight, 100))
			candidatePath := writePNG(t, filepath.Join(dir, "candidate.png"), opaque(pictureWidth, pictureHeight, 101))
			writeFile(t, filepath.Join(dir, "earlier.png"), []byte("earlier result"))
			targetPath := filepath.Join(dir, target)
			before := readFile(t, targetPath)

			code, _, stderr := runCLI(referencePath, candidatePath, targetPath)
			if code != exitError || !strings.HasPrefix(stderr, "difference picture: ") {
				t.Fatalf("code=%d stderr=%q", code, stderr)
			}
			if !bytes.Equal(before, readFile(t, targetPath)) {
				t.Errorf("%s was changed", target)
			}
		})
	}
}

func TestRunUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"a.png"}, {"a.png", "b.png", "c.png", "d.png"}} {
		code, stdout, stderr := runCLI(args...)
		if code != exitError || stdout != "" || !strings.HasPrefix(stderr, "usage: ") {
			t.Errorf("args=%q code=%d stdout=%q stderr=%q", args, code, stdout, stderr)
		}
	}
}
