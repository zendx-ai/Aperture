package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"
	"time"
)

type templateRect struct {
	Left   float64 `json:"left"`
	Top    float64 `json:"top"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type templateSliderGeometry struct {
	Background     templateRect `json:"background"`
	BackgroundData string       `json:"backgroundData"`
	Piece          templateRect `json:"piece"`
	PieceData      string       `json:"pieceData"`
	Handle         templateRect `json:"handle"`
	Track          templateRect `json:"track"`
	Error          string       `json:"error,omitempty"`
}

// tryImageTemplateSlider solves a slider whose declarative metadata identifies
// a background image, a movable piece image, a handle and a track. It fetches
// the already-authored images through the page's own network context, finds
// the cut-out by masked normalized cross-correlation of edge maps and then
// uses the same trusted CDP drag path as every other solver. This is the
// approach used by open-source GeeTest v4 solvers (edge maps -> matchTemplate),
// implemented in pure Go without an OpenCV dependency.
func (solver *challengeSolver) tryImageTemplateSlider(ctx context.Context, p *pageState, candidate challengeFrameCandidate, pageOrigin, frameOrigin string) bool {
	profile := candidate.profile
	if len(profile.InlineImageBackgroundSelectors) == 0 || len(profile.InlineImagePieceSelectors) == 0 || len(profile.InlineImageHandleSelectors) == 0 || len(profile.InlineImageTrackSelectors) == 0 {
		return false
	}
	key := "template|" + solver.visionKey(p, profile)
	solver.mu.Lock()
	if solver.templateTried == nil {
		solver.templateTried = map[string]int{}
	}
	state := solver.templateTried[key]
	solver.mu.Unlock()
	// 1..19 are bounded readiness misses while the widget loads its images;
	// 100 means a real match was found and the drag was dispatched.
	if state >= 100 || state >= 20 {
		return false
	}
	miss := func() bool {
		solver.mu.Lock()
		solver.templateTried[key]++
		solver.mu.Unlock()
		solver.setPending(p, candidate.url, profile, "Reading the "+profile.Label+" background and puzzle piece for edge-template alignment.")
		return true
	}
	geometry, err := solver.fetchTemplateSlider(ctx, p, profile)
	if err != nil {
		return miss()
	}
	bgData, err := decodeDataURL(geometry.BackgroundData)
	if err != nil {
		return miss()
	}
	pieceData, err := decodeDataURL(geometry.PieceData)
	if err != nil {
		return miss()
	}
	initialY := geometry.Piece.Top - geometry.Background.Top
	dxImage, score, bgImageWidth, err := matchImageSliderPiece(bgData, pieceData, initialY)
	if err != nil || score < 0.25 {
		return miss()
	}
	scale := geometry.Background.Width / math.Max(1, float64(bgImageWidth))
	dx := dxImage * scale
	start := point{x: geometry.Handle.Left + geometry.Handle.Width/2, y: geometry.Handle.Top + geometry.Handle.Height/2}
	maxTravel := geometry.Track.Width - geometry.Handle.Width
	if maxTravel > 0 && dx > maxTravel {
		dx = maxTravel
	}
	if dx < 4 {
		return miss()
	}
	solver.mu.Lock()
	solver.templateTried[key] = 100
	solver.mu.Unlock()
	end := point{x: start.x + dx, y: start.y}
	detail := fmt.Sprintf("Dragged the %s edge-matched slider piece by %.0f CSS px (correlation %.2f).", profile.Label, dx, score)
	_, err = solver.moveAndDrag(ctx, p, p.rev(), challengeDragPlan{Start: start, End: end, Detail: detail}, func() {
		solver.recordAttempt("template|"+key, profile, pageOrigin, frameOrigin, false, detail)
	})
	if err != nil {
		return false
	}
	// Success badges often animate in after the release. Poll for a few seconds
	// so the deterministic solver owns its attribution instead of waking BYOK
	// on an already-solved widget.
	for attempt := 0; attempt < 60; attempt++ {
		if err := pauseInput(ctx, 150*time.Millisecond); err != nil {
			return true
		}
		if solver.inlineSuccess(ctx, p, profile) || solver.hasResponseToken(ctx, p, profile) {
			solver.markSolved(profile, pageOrigin, frameOrigin, detail+" Verification succeeded.")
			return true
		}
	}
	return false
}

func decodeDataURL(value string) ([]byte, error) {
	comma := strings.IndexByte(value, ',')
	if comma < 0 {
		return nil, errors.New("data URL missing payload")
	}
	header := strings.ToLower(value[:comma])
	if !strings.Contains(header, ";base64") {
		return nil, errors.New("unsupported data URL")
	}
	return base64.StdEncoding.DecodeString(value[comma+1:])
}

func (solver *challengeSolver) fetchTemplateSlider(ctx context.Context, p *pageState, profile challengeProfile) (templateSliderGeometry, error) {
	doc, err := p.topDocument(ctx)
	if err != nil {
		return templateSliderGeometry{}, err
	}
	selectors, _ := json.Marshal(map[string]string{
		"background": profile.InlineImageBackgroundSelectors[0],
		"piece":      profile.InlineImagePieceSelectors[0],
		"handle":     profile.InlineImageHandleSelectors[0],
		"track":      profile.InlineImageTrackSelectors[0],
	})
	expression := `(async function(){const sels=` + string(selectors) + `;function info(key){const el=document.querySelector(sels[key]);if(!el)return null;const r=el.getBoundingClientRect();const bg=getComputedStyle(el).backgroundImage||"";const m=bg.match(/url\(["']?(.*?)["']?\)/);return {url:m?m[1]:(el.currentSrc||el.src||""),left:r.left,top:r.top,width:r.width,height:r.height};}const bg=info("background"),piece=info("piece"),handle=info("handle"),track=info("track");if(!bg||!piece||!handle||!track||!bg.url||!piece.url)return JSON.stringify({error:"missing image slider elements"});const load=async url=>{const r=await fetch(url,{credentials:"omit",cache:"force-cache"});if(!r.ok)throw Error("image HTTP "+r.status);const b=await r.blob();return await new Promise((resolve,reject)=>{const fr=new FileReader();fr.onload=()=>resolve(fr.result);fr.onerror=()=>reject(fr.error);fr.readAsDataURL(b);});};return JSON.stringify({background:bg,backgroundData:await load(bg.url),piece:piece,pieceData:await load(piece.url),handle:handle,track:track});})()`
	value, _, err := p.evalOnDocument(ctx, doc, expression, nil, true)
	if err != nil || value == nil {
		return templateSliderGeometry{}, errors.New("slider geometry unavailable")
	}
	var geometry templateSliderGeometry
	if err := json.Unmarshal([]byte(value.Value.Str()), &geometry); err != nil {
		return templateSliderGeometry{}, err
	}
	if geometry.Error != "" {
		return templateSliderGeometry{}, errors.New(geometry.Error)
	}
	return geometry, nil
}

type grayImage struct {
	w, h  int
	gray  []float32
	alpha []uint8
	edge  []float32
}

func decodeGrayImage(data []byte) (grayImage, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return grayImage{}, err
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w < 8 || h < 8 || w > 4096 || h > 4096 {
		return grayImage{}, errors.New("unsupported slider image dimensions")
	}
	result := grayImage{w: w, h: h, gray: make([]float32, w*h), alpha: make([]uint8, w*h), edge: make([]float32, w*h)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			luma := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 257.0
			index := y*w + x
			result.gray[index] = float32(luma)
			result.alpha[index] = uint8(a / 257)
		}
	}
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			index := y*w + x
			gx := result.gray[index+1] - result.gray[index-1]
			gy := result.gray[index+w] - result.gray[index-w]
			result.edge[index] = float32(math.Hypot(float64(gx), float64(gy)))
		}
	}
	return result, nil
}

// matchImageSliderPiece returns the piece's target left offset in image pixels
// and the normalized correlation score. Only opaque piece pixels contribute to
// the edge template, so transparent corners and antialiasing fringes do not
// penalize the real cut-out.
func matchImageSliderPiece(backgroundPNG, piecePNG []byte, initialY float64) (float64, float64, int, error) {
	background, err := decodeGrayImage(backgroundPNG)
	if err != nil {
		return 0, 0, 0, err
	}
	piece, err := decodeGrayImage(piecePNG)
	if err != nil {
		return 0, 0, 0, err
	}
	if piece.w >= background.w || piece.h >= background.h {
		return 0, 0, 0, errors.New("slider piece does not fit the background")
	}
	type sample struct {
		x, y int
		tz   float64
	}
	var samples []sample
	var sumTemplate float64
	for y := 0; y < piece.h; y++ {
		for x := 0; x < piece.w; x++ {
			index := y*piece.w + x
			if piece.alpha[index] < 128 {
				continue
			}
			value := piece.edge[index]
			samples = append(samples, sample{x, y, float64(value)})
			sumTemplate += float64(value)
		}
	}
	if len(samples) < 64 {
		return 0, 0, 0, errors.New("slider piece mask is too small")
	}
	meanTemplate := sumTemplate / float64(len(samples))
	var templateNorm float64
	for i := range samples {
		samples[i].tz -= meanTemplate
		templateNorm += samples[i].tz * samples[i].tz
	}
	if templateNorm <= 0 {
		return 0, 0, 0, errors.New("slider piece has no edge texture")
	}
	scoreAt := func(offsetX, offsetY int) float64 {
		var sum, sumSquares, cross float64
		for _, sample := range samples {
			value := float64(background.edge[(offsetY+sample.y)*background.w+offsetX+sample.x])
			sum += value
			sumSquares += value * value
			cross += value * sample.tz
		}
		n := float64(len(samples))
		variance := sumSquares - sum*sum/n
		if variance <= 1e-6 {
			return -1
		}
		return cross / math.Sqrt(variance*templateNorm)
	}
	maxX, maxY := background.w-piece.w, background.h-piece.h
	fullSearch := func() (int, int, float64) {
		bestX, bestY, best := 0, 0, -2.0
		for y := 0; y <= maxY; y++ {
			for x := 0; x <= maxX; x++ {
				if score := scoreAt(x, y); score > best {
					bestX, bestY, best = x, y, score
				}
			}
		}
		return bestX, bestY, best
	}
	guessY := int(math.Round(initialY))
	if guessY < 0 {
		guessY = 0
	}
	if guessY > maxY {
		guessY = maxY
	}
	bestX, best, bestY := 0, -2.0, guessY
	// GeeTest keeps the piece at a fixed vertical slot; prioritize that lane.
	for y := max(0, guessY-4); y <= min(maxY, guessY+4); y++ {
		for x := 0; x <= maxX; x++ {
			if score := scoreAt(x, y); score > best {
				bestX, bestY, best = x, y, score
			}
		}
	}
	if best < 0.20 {
		bestX, bestY, best = fullSearch()
	}
	_ = bestY
	return float64(bestX), best, background.w, nil
}
