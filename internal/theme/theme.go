// Package theme shares the application palette with Go-rendered surfaces.
package theme

import (
	_ "embed"
	"encoding/hex"
	"strings"
)

//go:embed tokens.css
var stylesheet string

var (
	_, canvasRGB      = requiredHex("--canvas")
	profileDefault, _ = requiredHex("--profile-default")
)

// CSS returns the bundled stylesheet for standalone HTML pages.
func CSS() string { return stylesheet }

// CanvasRGB returns the canvas color for the native window background.
func CanvasRGB() (red, green, blue uint8) {
	return canvasRGB[0], canvasRGB[1], canvasRGB[2]
}

// ProfileDefault returns the default color of new profiles and groups.
func ProfileDefault() string { return profileDefault }

func requiredHex(name string) (string, [3]byte) {
	for line := range strings.SplitSeq(stylesheet, "\n") {
		property, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || property != name {
			continue
		}
		value, ok = strings.CutSuffix(strings.TrimSpace(value), ";")
		if ok && len(value) == 7 && value[0] == '#' {
			var rgb [3]byte
			if _, err := hex.Decode(rgb[:], []byte(value[1:])); err == nil {
				return value, rgb
			}
		}
		break
	}
	panic("theme: expected a six-digit hex value for " + name)
}
