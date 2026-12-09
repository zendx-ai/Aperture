package workspace

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"

	"aperture/internal/domain"
)

func screenshotImage(data []byte) (*domain.ScreenshotImage, error) {
	config, err := png.DecodeConfig(bytes.NewReader(data))
	// The largest profile viewport is 3840x2160; native Retina captures can
	// contain two device pixels per CSS pixel on each axis.
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 7680 || config.Height > 4320 || int64(config.Width)*int64(config.Height) > 3840*2160*4 {
		return nil, fail("invalid_image", "The screenshot is not a supported PNG image.", 502)
	}
	source, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fail("invalid_image", "The screenshot could not be decoded.", 502)
	}
	w, h := config.Width, config.Height
	if longest := max(w, h); longest > 1568 {
		w = max(1, w*1568/longest)
		h = max(1, h*1568/longest)
	}
	var output image.Image = source
	if w != config.Width || h != config.Height {
		resized := image.NewRGBA(image.Rect(0, 0, w, h))
		// Area weights preserve thin details when many source pixels become one.
		for y := 0; y < h; y++ {
			top, bottom := float64(y)*float64(config.Height)/float64(h), float64(y+1)*float64(config.Height)/float64(h)
			for x := 0; x < w; x++ {
				left, right := float64(x)*float64(config.Width)/float64(w), float64(x+1)*float64(config.Width)/float64(w)
				var r, g, b float64
				for sy := int(top); sy < int(math.Ceil(bottom)); sy++ {
					wy := math.Min(bottom, float64(sy+1)) - math.Max(top, float64(sy))
					for sx := int(left); sx < int(math.Ceil(right)); sx++ {
						weight := wy * (math.Min(right, float64(sx+1)) - math.Max(left, float64(sx)))
						red, green, blue, _ := source.At(sx, sy).RGBA()
						r += float64(red) * weight
						g += float64(green) * weight
						b += float64(blue) * weight
					}
				}
				area := (right - left) * (bottom - top) * 257
				resized.SetRGBA(x, y, color.RGBA{R: uint8(math.Round(r / area)), G: uint8(math.Round(g / area)), B: uint8(math.Round(b / area)), A: 255})
			}
		}
		output = resized
	}
	var encoded bytes.Buffer
	if err = jpeg.Encode(&encoded, output, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return &domain.ScreenshotImage{Data: encoded.Bytes(), MIMEType: "image/jpeg", Width: w, Height: h}, nil
}
