package browser

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func encodeNRGBA(t *testing.T, img *image.NRGBA) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMatchImageSliderPieceFindsCutout(t *testing.T) {
	background := image.NewNRGBA(image.Rect(0, 0, 180, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 180; x++ {
			// Deterministic high-frequency texture so the cut-out has a unique peak.
			background.SetNRGBA(x, y, color.NRGBA{R: uint8((x*53 + y*97 + x*y*11) % 251), G: uint8((x*29 + y*61 + x*y*7) % 251), B: uint8((x*17 + y*43 + x*y*13) % 251), A: 255})
		}
	}
	piece := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 48; x++ {
			piece.SetNRGBA(x, y, background.NRGBAAt(x+83, y+14))
		}
	}
	dx, score, imageWidth, err := matchImageSliderPiece(encodeNRGBA(t, background), encodeNRGBA(t, piece), 14)
	if err != nil {
		t.Fatalf("match image slider piece: %v", err)
	}
	if imageWidth != 180 || dx < 82 || dx > 84 || score < 0.75 {
		t.Fatalf("cutout match = dx %.0f score %.3f imageWidth %d, want about 83 and >0.75", dx, score, imageWidth)
	}
}
