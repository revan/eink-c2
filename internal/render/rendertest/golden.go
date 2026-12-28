// Package rendertest compares rendered images against golden files.
package rendertest

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/revan/eink-c2/internal/render"
)

// UpdateEnv is the environment variable that makes Golden rewrite golden
// files instead of comparing against them (`make golden` sets it).
const UpdateEnv = "UPDATE_GOLDEN"

// Golden compares img with testdata/golden/<name>.png, by decoded pixel
// colors rather than PNG bytes. On a mismatch it writes the actual image and
// a diff (differing pixels red over a faded copy of the golden image) to a
// temporary directory and reports their paths. It also fails if img does not
// fit in render.MaxBytes as a 2-bit PNG.
func Golden(t testing.TB, name string, img *image.Paletted) {
	t.Helper()
	enc, err := render.Encode(img)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if enc.OneBit {
		t.Errorf("%s: 2-bit PNG is over %d bytes", name, render.MaxBytes)
	}

	path := filepath.Join("testdata", "golden", name+".png")
	if os.Getenv(UpdateEnv) != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, enc.PNG, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run `make golden` to create it)", err)
	}
	want, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	diff, n := compare(want, img)
	if n == 0 {
		return
	}
	dir, err := os.MkdirTemp("", "golden-"+name+"-")
	if err != nil {
		t.Fatal(err)
	}
	actual := filepath.Join(dir, "actual.png")
	diffPath := filepath.Join(dir, "diff.png")
	if err := os.WriteFile(actual, enc.PNG, 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, diff); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(diffPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Errorf("%s: %d pixels differ from %s\n  actual: %s\n  diff:   %s\n(run `make golden` if the change is intended)",
		name, n, path, actual, diffPath)
}

// compare returns a diff image and the number of differing pixels. A size
// mismatch counts every pixel of the larger image.
func compare(want, got image.Image) (*image.RGBA, int) {
	b := want.Bounds().Union(got.Bounds())
	diff := image.NewRGBA(b)
	n := 0
	red := color.RGBA{R: 0xFF, A: 0xFF}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p := image.Pt(x, y)
			inWant, inGot := p.In(want.Bounds()), p.In(got.Bounds())
			if inWant && inGot && sameColor(want.At(x, y), got.At(x, y)) {
				g := color.GrayModel.Convert(want.At(x, y)).(color.Gray).Y
				f := 0xC0 + g/4 // fade toward white
				diff.Set(x, y, color.RGBA{R: f, G: f, B: f, A: 0xFF})
				continue
			}
			diff.Set(x, y, red)
			n++
		}
	}
	return diff, n
}

func sameColor(a, b color.Color) bool {
	r1, g1, b1, a1 := a.RGBA()
	r2, g2, b2, a2 := b.RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2
}
