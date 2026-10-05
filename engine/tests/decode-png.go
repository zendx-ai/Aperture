package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"os"
)

func main() {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 65536), 16*1024*1024)
	writer := bufio.NewWriter(os.Stdout)
	defer writer.Flush()
	for scanner.Scan() {
		result := map[string]any{}
		data, err := base64.StdEncoding.DecodeString(scanner.Text())
		if err == nil {
			img, decodeErr := png.Decode(bytes.NewReader(data))
			err = decodeErr
			if err == nil {
				bounds := img.Bounds()
				pixels := make([]byte, bounds.Dx()*bounds.Dy()*4)
				for y := 0; y < bounds.Dy(); y++ {
					for x := 0; x < bounds.Dx(); x++ {
						c := color.NRGBAModel.Convert(img.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.NRGBA)
						i := (y*bounds.Dx() + x) * 4
						pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = c.R, c.G, c.B, c.A
					}
				}
				result["width"], result["height"], result["pixels"] = bounds.Dx(), bounds.Dy(), base64.StdEncoding.EncodeToString(pixels)
			}
		}
		if err != nil {
			result["error"] = err.Error()
		}
		out, _ := json.Marshal(result)
		fmt.Fprintln(writer, string(out))
		writer.Flush()
	}
}
