package browser

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func encodeGrayPNG(t *testing.T, width, height int, pixel func(x, y int) uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetGray(x, y, color.Gray{Y: pixel(x, y)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSliderGapOffsetFindsProminentVerticalGap(t *testing.T) {
	data := encodeGrayPNG(t, 200, 100, func(x, _ int) uint8 {
		if x >= 130 && x < 134 {
			return 25
		}
		return 205
	})
	fraction, confidence, ok := sliderGapOffset(data, 0.1)
	if !ok {
		t.Fatal("synthetic gap was not detected")
	}
	if x := fraction * 199; x < 125 || x > 136 {
		t.Fatalf("gap column = %.1f, want near 130", x)
	}
	if confidence < 0.7 {
		t.Fatalf("confidence = %.2f, want a prominent peak", confidence)
	}
}

func TestSliderGapOffsetIsDPRIndependentAndRejectsWeakRasters(t *testing.T) {
	oneX := encodeGrayPNG(t, 200, 100, func(x, _ int) uint8 {
		if x >= 130 && x < 134 {
			return 20
		}
		return 200
	})
	twoX := encodeGrayPNG(t, 400, 200, func(x, _ int) uint8 {
		if x >= 260 && x < 268 {
			return 20
		}
		return 200
	})
	a, _, okA := sliderGapOffset(oneX, 0.1)
	b, _, okB := sliderGapOffset(twoX, 0.1)
	if !okA || !okB || absFloat(a-b) > 0.02 {
		t.Fatalf("DPR fractions differ: %.4f %.4f ok=%v/%v", a, b, okA, okB)
	}
	flat := encodeGrayPNG(t, 200, 100, func(int, int) uint8 { return 205 })
	if _, _, ok := sliderGapOffset(flat, 0.1); ok {
		t.Fatal("flat raster reported a gap")
	}
	striped := encodeGrayPNG(t, 200, 100, func(x, _ int) uint8 {
		if x%2 == 0 {
			return 210
		}
		return 20
	})
	if _, _, ok := sliderGapOffset(striped, 0.1); ok {
		t.Fatal("textured raster without a localized gap reported a gap")
	}
}

func absFloat(value float64) float64 {
	if value < 0 {
		return -value
	}
	return value
}
