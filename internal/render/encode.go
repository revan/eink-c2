package render

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
)

// MaxBytes is the largest image file a TRMNL OG accepts.
const MaxBytes = 90_000

var encoder = png.Encoder{CompressionLevel: png.BestCompression}

// Encoded is a PNG ready to serve.
type Encoded struct {
	PNG []byte
	// OneBit reports that the 2-bit encoding was over MaxBytes, so the image
	// was converted to 1-bit.
	OneBit bool
}

// Encode encodes img, a Gray4 image, as a 2-bit PNG. If that is over
// MaxBytes, it converts img with To1Bit and encodes that instead; a 1-bit
// 800x480 image is 48,000 bytes before compression, so it always fits.
func Encode(img *image.Paletted) (Encoded, error) {
	b, err := encodePNG(img)
	if err != nil {
		return Encoded{}, err
	}
	if len(b) <= MaxBytes {
		return Encoded{PNG: b}, nil
	}
	b, err = encodePNG(To1Bit(img))
	if err != nil {
		return Encoded{}, err
	}
	if len(b) > MaxBytes {
		return Encoded{}, fmt.Errorf("1-bit image is %d bytes, over the %d-byte limit", len(b), MaxBytes)
	}
	return Encoded{PNG: b, OneBit: true}, nil
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := encoder.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// bayer4 is a 4x4 ordered-dither threshold matrix with values 0-15.
var bayer4 = [4][4]uint8{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

// To1Bit converts a Gray4 image to Gray1. Black and white stay as they are;
// the grays become ordered-dither patterns (6/16 and 11/16 white), which
// compress far better than re-running error diffusion.
func To1Bit(img *image.Paletted) *image.Paletted {
	out := image.NewPaletted(img.Rect, Gray1)
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			level := img.Pix[img.PixOffset(x, y)]
			// White when the threshold is below level/3 of the matrix.
			if int(bayer4[y&3][x&3])*3 < int(level)*16 {
				out.Pix[out.PixOffset(x, y)] = 1
			}
		}
	}
	return out
}
