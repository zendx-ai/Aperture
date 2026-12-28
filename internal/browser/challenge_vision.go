package browser

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

const (
	sliderGapMinConfidence = 0.35
	sliderGapMaxPixels     = 4_000_000
)

// sliderGapOffset locates the strongest vertical discontinuity in a slider
// raster and returns it as a DPR-independent width fraction. leftFraction
// skips the resting puzzle piece at the leading edge.
func sliderGapOffset(data []byte, leftFraction float64) (fraction float64, confidence float64, ok bool) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, 0, false
	}
	width, height := img.Bounds().Dx(), img.Bounds().Dy()
	if width < 16 || height < 8 || width*height > sliderGapMaxPixels {
		return 0, 0, false
	}
	gray := image.NewGray(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			gray.SetGray(x, y, color.GrayModel.Convert(img.At(img.Bounds().Min.X+x, img.Bounds().Min.Y+y)).(color.Gray))
		}
	}
	leftFraction = math.Min(0.4, math.Max(0.02, leftFraction))
	start := max(1, int(float64(width)*leftFraction))
	if start >= width-1 {
		return 0, 0, false
	}
	energy := make([]float64, width)
	pix := gray.Pix
	for y := 0; y < height; y++ {
		row := pix[y*width : (y+1)*width]
		for x := 1; x < width; x++ {
			delta := int(row[x]) - int(row[x-1])
			if delta < 0 {
				delta = -delta
			}
			energy[x] += float64(delta)
		}
	}
	peak := 0.0
	peakX := start
	total := 0.0
	for x := start; x < width; x++ {
		total += energy[x]
		if energy[x] > peak {
			peak = energy[x]
			peakX = x
		}
	}
	if peak <= 0 {
		return 0, 0, false
	}
	mean := total / float64(width-start)
	ratio := peak / math.Max(mean, 1e-6)
	if ratio <= 1 {
		return 0, 0, false
	}
	confidence = 1 - 1/ratio
	if confidence < sliderGapMinConfidence {
		return 0, 0, false
	}
	return float64(peakX) / float64(max(1, width-1)), confidence, true
}
