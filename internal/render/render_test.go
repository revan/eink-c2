package render_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"testing"

	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/rendertest"
)

func TestContain(t *testing.T) {
	box := image.Rect(10, 20, 110, 220) // 100x200
	cases := []struct {
		size image.Point
		want image.Rectangle
	}{
		{image.Pt(50, 100), image.Rect(10, 20, 110, 220)}, // same ratio
		{image.Pt(200, 100), image.Rect(10, 20, 110, 70)}, // wide: full width, top-aligned
		{image.Pt(50, 400), image.Rect(47, 20, 72, 220)},  // tall: full height, centered
		{image.Pt(0, 10), image.Rectangle{}},
	}
	for _, c := range cases {
		if got := render.Contain(c.size, box); got != c.want {
			t.Errorf("Contain(%v) = %v, want %v", c.size, got, c.want)
		}
	}
}

// gradient is a horizontal black-to-white ramp.
func gradient(w, h int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetGray(x, y, color.Gray{Y: uint8(x * 255 / (w - 1))})
		}
	}
	return img
}

func TestPhoto(t *testing.T) {
	img := render.New(image.Pt(320, 120))
	// A ramp at its own size, then scaled up from a small source, then a
	// clipped draw off the right edge.
	render.Photo(img, image.Rect(0, 0, 320, 40), gradient(320, 40))
	render.Photo(img, image.Rect(0, 40, 320, 80), gradient(16, 4))
	render.Photo(img, image.Rect(160, 80, 480, 120), gradient(320, 40))
	render.Outline(img, img.Rect, 2, render.Black)
	rendertest.Golden(t, "photo", img)
}

func TestPhotoPreservesFlatGrays(t *testing.T) {
	// Each exact palette gray must come through undithered.
	for i, c := range render.Gray4 {
		src := image.NewGray(image.Rect(0, 0, 7, 7))
		for j := range src.Pix {
			src.Pix[j] = c.(color.Gray).Y
		}
		img := render.New(image.Pt(20, 20))
		render.Photo(img, img.Rect, src)
		for j, p := range img.Pix {
			if p != uint8(i) {
				t.Fatalf("gray %d: pixel %d = %d", i, j, p)
			}
		}
	}
}

func TestEncodeTwoBit(t *testing.T) {
	img := render.New(render.OG)
	render.Fill(img, image.Rect(100, 100, 300, 200), render.DarkGray)
	enc, err := render.Encode(img)
	if err != nil {
		t.Fatal(err)
	}
	if enc.OneBit {
		t.Error("simple image fell back to 1-bit")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(enc.PNG))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 800 || cfg.Height != 480 || len(cfg.ColorModel.(color.Palette)) != 4 {
		t.Errorf("config = %+v", cfg)
	}
	// Bit depth is byte 24 of a PNG (in IHDR).
	if enc.PNG[24] != 2 {
		t.Errorf("bit depth = %d, want 2", enc.PNG[24])
	}
}

func TestEncodeFallsBackToOneBit(t *testing.T) {
	// Random grays don't compress, so 2-bit is ~96 KB, over the limit.
	img := render.New(render.OG)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		img.Pix[i] = uint8(rng.IntN(4))
	}
	enc, err := render.Encode(img)
	if err != nil {
		t.Fatal(err)
	}
	if !enc.OneBit || len(enc.PNG) > render.MaxBytes {
		t.Errorf("OneBit = %v, size = %d", enc.OneBit, len(enc.PNG))
	}
	if enc.PNG[24] != 1 {
		t.Errorf("bit depth = %d, want 1", enc.PNG[24])
	}
}

func TestTo1Bit(t *testing.T) {
	// Over a 4x4 tile each gray becomes a fixed share of white pixels.
	want := map[uint8]int{render.Black: 0, render.DarkGray: 6, render.LightGray: 11, render.White: 16}
	for level, wantWhite := range want {
		img := render.New(image.Pt(4, 4))
		render.Fill(img, img.Rect, level)
		white := 0
		for _, p := range render.To1Bit(img).Pix {
			white += int(p)
		}
		if white != wantWhite {
			t.Errorf("level %d: %d white pixels, want %d", level, white, wantWhite)
		}
	}
}
