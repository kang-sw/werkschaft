// Command picture is the offline finished-picture gate of the land light trial.
//
//	picture reference.png candidate.png [difference.png]
//
// It exits 0 when the share of differing pixels is within the limit, 1 when it
// is above the limit, and 2 on a usage, input or output error. difference.png
// must not exist yet.
package main

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"os"
)

const (
	pictureWidth  = 1652
	pictureHeight = 960

	// A pixel differs when its largest RGB channel difference is above this.
	channelLimit = 8
	// At most one differing pixel in shareDivisor, which is 0.05 %.
	shareDivisor = 2000
	// Factor of the written difference picture.
	differenceScale = 8

	exitPass  = 0
	exitFail  = 1
	exitError = 2
)

type result struct {
	differing int
	pixels    int
	max       int
}

func (r result) pass() bool {
	return int64(r.differing)*shareDivisor <= int64(r.pixels)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 && len(args) != 3 {
		fmt.Fprintln(stderr, "usage: picture reference.png candidate.png [difference.png]")
		return exitError
	}
	reference, candidate, err := load(args[0], args[1])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitError
	}
	res, difference := compare(reference, candidate)
	verdict, code := "PASS", exitPass
	if !res.pass() {
		verdict, code = "FAIL", exitFail
	}
	fmt.Fprintf(stdout, "pixels over %d/255: %d / %d\n", channelLimit, res.differing, res.pixels)
	fmt.Fprintf(stdout, "share: %.6f%% (limit %.2f%%)\n",
		100*float64(res.differing)/float64(res.pixels), 100.0/shareDivisor)
	fmt.Fprintf(stdout, "max channel difference: %d\n", res.max)
	fmt.Fprintln(stdout, verdict)
	if len(args) == 3 {
		if err := writeNew(args[2], difference); err != nil {
			fmt.Fprintf(stderr, "difference picture: %v\n", err)
			return exitError
		}
	}
	return code
}

// load decodes both pictures. It checks the header of each before it decodes
// either, so that a wrong size is refused before the pixels are allocated.
func load(referencePath, candidatePath string) (reference, candidate image.Image, err error) {
	referenceFile, err := openChecked("reference", referencePath)
	if err != nil {
		return nil, nil, err
	}
	defer referenceFile.Close()
	candidateFile, err := openChecked("candidate", candidatePath)
	if err != nil {
		return nil, nil, err
	}
	defer candidateFile.Close()
	if reference, err = png.Decode(referenceFile); err != nil {
		return nil, nil, readError("reference", referencePath, err)
	}
	if candidate, err = png.Decode(candidateFile); err != nil {
		return nil, nil, readError("candidate", candidatePath, err)
	}
	return reference, candidate, nil
}

// openChecked opens a PNG of the accepted size and returns it at its start.
func openChecked(side, path string) (*os.File, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: missing file: %w", side, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: unreadable file: %w", side, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: unreadable file: %s is not a regular file", side, path)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: unreadable file: %w", side, err)
	}
	config, err := png.DecodeConfig(file)
	if err != nil {
		file.Close()
		return nil, readError(side, path, err)
	}
	if config.Width != pictureWidth || config.Height != pictureHeight {
		file.Close()
		return nil, fmt.Errorf("%s: wrong dimensions: %s is %dx%d, want %dx%d",
			side, path, config.Width, config.Height, pictureWidth, pictureHeight)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		return nil, fmt.Errorf("%s: unreadable file: %w", side, err)
	}
	return file, nil
}

func readError(side, path string, err error) error {
	var pathError *fs.PathError
	if errors.As(err, &pathError) {
		return fmt.Errorf("%s: unreadable file: %w", side, err)
	}
	return fmt.Errorf("%s: damaged PNG: %s: %w", side, path, err)
}

// compare counts the differing pixels of two pictures of one size and draws
// their absolute RGB difference, scaled and saturated.
func compare(reference, candidate image.Image) (result, *image.NRGBA) {
	a, b := reference.Bounds(), candidate.Bounds()
	width, height := a.Dx(), a.Dy()
	difference := image.NewNRGBA(image.Rect(0, 0, width, height))
	res := result{pixels: width * height}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			want := rgb(reference.At(a.Min.X+x, a.Min.Y+y))
			got := rgb(candidate.At(b.Min.X+x, b.Min.Y+y))
			largest := 0
			var scaled [3]uint8
			for i := range scaled {
				d := int(got[i]) - int(want[i])
				if d < 0 {
					d = -d
				}
				largest = max(largest, d)
				scaled[i] = uint8(min(d*differenceScale, 255))
			}
			if largest > channelLimit {
				res.differing++
			}
			res.max = max(res.max, largest)
			difference.SetNRGBA(x, y, color.NRGBA{R: scaled[0], G: scaled[1], B: scaled[2], A: 255})
		}
	}
	return res, difference
}

// rgb returns the 8-bit color channels as stored, without weighting by alpha.
func rgb(c color.Color) [3]uint8 {
	switch v := c.(type) {
	case color.NRGBA:
		return [3]uint8{v.R, v.G, v.B}
	case color.NRGBA64:
		return [3]uint8{uint8(v.R >> 8), uint8(v.G >> 8), uint8(v.B >> 8)}
	}
	// The PNG decoder yields other color types only for opaque pixels.
	r, g, b, _ := c.RGBA()
	return [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
}

// writeNew writes a PNG to a path that does not exist, so that neither an input
// nor an earlier result is overwritten.
func writeNew(path string, picture image.Image) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	err = errors.Join(png.Encode(file, picture), file.Close())
	if err != nil {
		os.Remove(path)
	}
	return err
}
