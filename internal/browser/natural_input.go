package browser

import (
	"context"
	"math"
	"math/rand"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

type point struct{ x, y float64 }
type desktopKey struct {
	x, y   float64
	finger int
	hand   string
}

var desktopKeys = func() map[string]*desktopKey {
	keys := map[string]*desktopKey{}
	rows := []struct {
		plain, shifted string
		offset         float64
		fingers        []int
	}{
		{"`1234567890-=", "~!@#$%^&*()_+", 0, []int{0, 0, 1, 2, 3, 3, 6, 6, 7, 8, 9, 9, 9}},
		{"qwertyuiop[]\\", "QWERTYUIOP{}|", 1.5, []int{0, 1, 2, 3, 3, 6, 6, 7, 8, 9, 9, 9, 9}},
		{"asdfghjkl;'", `ASDFGHJKL:"`, 1.75, []int{0, 1, 2, 3, 3, 6, 6, 7, 8, 9, 9}},
		{"zxcvbnm,./", "ZXCVBNM<>?", 2.25, []int{0, 1, 2, 3, 3, 6, 6, 7, 8, 9}},
	}
	for y, row := range rows {
		plain, shifted := []rune(row.plain), []rune(row.shifted)
		for x, ch := range plain {
			hand := "left"
			if row.fingers[x] >= 5 {
				hand = "right"
			}
			key := &desktopKey{x: row.offset + float64(x), y: float64(y), finger: row.fingers[x], hand: hand}
			keys[string(ch)] = key
			keys[string(shifted[x])] = key
		}
	}
	keys[" "] = &desktopKey{x: 6, y: 4, finger: 4, hand: "thumb"}
	return keys
}()

func reachCost(current, previous *desktopKey) float64 {
	if current == nil || previous == nil || current.hand == "thumb" || previous.hand == "thumb" {
		return 0
	}
	if current.hand != previous.hand {
		return -5
	}
	cost := math.Min(28, math.Hypot(current.x-previous.x, current.y-previous.y)*5)
	if current.finger == previous.finger {
		cost += 17
	}
	return cost
}

func variable(min, max float64) float64      { return min + rand.Float64()*(max-min) }
func clampFloat(v, min, max float64) float64 { return math.Max(min, math.Min(max, v)) }
func pauseInput(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return checkContext(ctx)
	case <-timer.C:
		return nil
	}
}
func (p *pageState) inputCheck(ctx context.Context, revision int, dispatched bool) error {
	if e := checkContext(ctx); e != nil {
		return e
	}
	p.mu.Lock()
	changed := p.revision != revision
	p.mu.Unlock()
	if changed && !dispatched {
		return failure("STALE_OBSERVATION", "The page changed during input. Observe again.")
	}
	return nil
}
func (p *pageState) move(ctx context.Context, revision int, target point, width float64) error {
	p.mu.Lock()
	start := p.cursor
	p.mu.Unlock()
	dx, dy := target.x-start.x, target.y-start.y
	distance := math.Hypot(dx, dy)
	if distance < 0.5 {
		return nil
	}
	duration := clampFloat((90+95*math.Log2(1+distance/math.Max(8, width)))*variable(.83, 1.2), 110, 1000)
	bend := math.Min(90, distance*variable(.045, .13))
	if rand.Intn(2) == 0 {
		bend = -bend
	}
	firstAlong, secondAlong := variable(.2, .4), variable(.6, .8)
	secondBend := bend * variable(.5, 1)
	first := point{start.x + dx*firstAlong - dy/distance*bend, start.y + dy*firstAlong + dx/distance*bend}
	second := point{start.x + dx*secondAlong - dy/distance*secondBend, start.y + dy*secondAlong + dx/distance*secondBend}
	started := time.Now()
	for sample := 0; sample < 100; sample++ {
		if e := pauseInput(ctx, time.Duration(variable(9, 20))*time.Millisecond); e != nil {
			return e
		}
		elapsed := clampFloat(float64(time.Since(started).Milliseconds())/duration, 0, 1)
		progress := math.Pow(elapsed, 3) * (10 - 15*elapsed + 6*elapsed*elapsed)
		inverse := 1 - progress
		pos := point{math.Pow(inverse, 3)*start.x + 3*inverse*inverse*progress*first.x + 3*inverse*progress*progress*second.x + math.Pow(progress, 3)*target.x, math.Pow(inverse, 3)*start.y + 3*inverse*inverse*progress*first.y + 3*inverse*progress*progress*second.y + math.Pow(progress, 3)*target.y}
		if elapsed >= 1 || sample == 99 {
			pos = target
		}
		if e := p.inputCheck(ctx, revision, false); e != nil {
			return e
		}
		if e := p.page.Context(ctx).Mouse.MoveTo(proto.NewPoint(pos.x, pos.y)); e != nil {
			return e
		}
		p.mu.Lock()
		p.cursor = pos
		p.mu.Unlock()
		if elapsed >= 1 {
			return nil
		}
	}
	return nil
}
func naturalAction(ctx context.Context, s *running, p *pageState, el *rod.Element, a domain.BrowserAction) (err error) {
	var e error
	p.mu.Lock()
	revision := p.revision
	p.mu.Unlock()
	page := p.page.Context(ctx)
	pressed := []input.Key{}
	var heldButton proto.InputMouseButton
	defer func() {
		clean := p.page.Context(context.Background())
		if heldButton != "" {
			_ = clean.Mouse.Up(heldButton, 1)
		}
		for i := len(pressed) - 1; i >= 0; i-- {
			_ = clean.Keyboard.Release(pressed[i])
		}
	}()
	down := func(key input.Key) error {
		if e := p.inputCheck(ctx, revision, false); e != nil {
			return e
		}
		if e := page.Keyboard.Press(key); e != nil {
			return e
		}
		pressed = append(pressed, key)
		return nil
	}
	up := func(key input.Key) error {
		if e := p.page.Context(context.Background()).Keyboard.Release(key); e != nil {
			return e
		}
		for i := len(pressed) - 1; i >= 0; i-- {
			if pressed[i] == key {
				pressed = append(pressed[:i], pressed[i+1:]...)
				break
			}
		}
		return nil
	}
	if e := p.inputCheck(ctx, revision, false); e != nil {
		return e
	}
	switch a.Type {
	case "click":
		if el == nil {
			return failure("TARGET_NOT_FOUND", "Choose an element before clicking.")
		}
		if e = el.Context(ctx).Timeout(1500 * time.Millisecond).WaitVisible(); e != nil {
			return e
		}
		if e = el.Context(ctx).Timeout(1500 * time.Millisecond).WaitEnabled(); e != nil {
			return e
		}
		if e = el.Context(ctx).ScrollIntoView(); e != nil {
			return e
		}
		shape, e := el.Context(ctx).Shape()
		if e != nil {
			return e
		}
		box := shape.Box()
		if box == nil {
			return failure("STALE_OBSERVATION", "Click target is no longer visible.")
		}
		x := box.X + box.Width*variable(.35, .65)
		y := box.Y + box.Height*variable(.35, .65)
		if e = p.move(ctx, revision, point{x, y}, math.Min(box.Width, box.Height)); e != nil {
			return e
		}
		if e = p.inputCheck(ctx, revision, false); e != nil {
			return e
		}
		return el.Context(ctx).Timeout(1500*time.Millisecond).Click(proto.InputMouseButtonLeft, 1)
	case "pointer":
		if a.X == nil || a.Y == nil {
			return failure("TARGET_NOT_FOUND", "Pointer coordinates are required.")
		}
		if e = p.move(ctx, revision, point{*a.X, *a.Y}, 18); e != nil {
			return e
		}
		heldButton = proto.InputMouseButtonLeft
		if a.Button == "right" {
			heldButton = proto.InputMouseButtonRight
		}
		if e = page.Mouse.Down(heldButton, 1); e != nil {
			return e
		}
		if e = pauseInput(ctx, time.Duration(variable(42, 108))*time.Millisecond); e != nil {
			return e
		}
		if e = page.Mouse.Up(heldButton, 1); e != nil {
			return e
		}
		heldButton = ""
		return nil
	case "scroll":
		x := 0.0
		if a.X != nil {
			x = *a.X
		}
		y := 0.0
		if a.Y != nil {
			y = *a.Y
		}
		distance := math.Hypot(x, y)
		if distance == 0 {
			return nil
		}
		count := int(clampFloat(math.Ceil(distance/variable(65, 115)), 3, 28))
		weights := make([]float64, count)
		total := 0.0
		for i := range weights {
			weights[i] = (.12 + math.Pow(math.Sin(math.Pi*(float64(i)+.5)/float64(count)), variable(1.1, 1.8))) * variable(.85, 1.15)
			total += weights[i]
		}
		sentX, sentY := 0.0, 0.0
		for i, w := range weights {
			if e = pauseInput(ctx, time.Duration(variable(17, 43))*time.Millisecond); e != nil {
				return e
			}
			dx, dy := x*w/total, y*w/total
			if i == count-1 {
				dx = x - sentX
				dy = y - sentY
			}
			if e = page.Mouse.Scroll(dx, dy, 1); e != nil {
				return e
			}
			sentX += dx
			sentY += dy
		}
		return pauseInput(ctx, time.Duration(variable(32, 58))*time.Millisecond)
	case "press":
		parts := parseKeySpec(a.Key)
		mac := s.input.Profile.Engine == "chromium" && runtime.GOOS == "darwin"
		keys := []input.Key{}
		for _, part := range parts {
			if part == "ControlOrMeta" {
				if mac {
					part = "Meta"
				} else {
					part = "Control"
				}
			}
			key, ok := keyName(part)
			if !ok {
				return failure("BROWSER_ACTION_FAILED", "Unsupported key: "+part)
			}
			keys = append(keys, key)
		}
		for _, key := range keys {
			if e = down(key); e != nil {
				return e
			}
			if e = pauseInput(ctx, time.Duration(variable(10, 31))*time.Millisecond); e != nil {
				return e
			}
		}
		if e = pauseInput(ctx, time.Duration(variable(42, 106))*time.Millisecond); e != nil {
			return e
		}
		for i := len(keys) - 1; i >= 0; i-- {
			if e = up(keys[i]); e != nil {
				return e
			}
		}
		return nil
	case "fill", "type":
		if el == nil {
			return failure("TARGET_NOT_FOUND", "Choose an editable element before typing.")
		}
		if e = el.Context(ctx).Timeout(1500 * time.Millisecond).WaitVisible(); e != nil {
			return e
		}
		if e = el.Context(ctx).Timeout(1500 * time.Millisecond).WaitWritable(); e != nil {
			return e
		}
		if a.Type == "fill" {
			var meta struct{ Tag, Type string }
			if v, e := el.Context(ctx).Evaluate(rod.Eval(`function() { return {tag:this.tagName,type:this.type||''} }`)); e == nil {
				_ = v.Value.Unmarshal(&meta)
			}
			if meta.Tag == "SELECT" {
				return el.Select([]string{"option[value=" + strconv.Quote(a.Text) + "]"}, true, rod.SelectorTypeCSSSector)
			}
			if meta.Tag == "INPUT" && strings.Contains(" date datetime-local month range time week color ", " "+meta.Type+" ") {
				return fillElement(ctx, el, a.Text)
			}
		}
		if e = el.Context(ctx).Focus(); e != nil {
			return e
		}
		if a.Type == "fill" {
			modifier := input.ControlLeft
			if s.input.Profile.Engine == "chromium" && runtime.GOOS == "darwin" {
				modifier = input.MetaLeft
			}
			if e = down(modifier); e != nil {
				return e
			}
			if e = down(input.KeyA); e != nil {
				return e
			}
			if e = up(input.KeyA); e != nil {
				return e
			}
			if e = up(modifier); e != nil {
				return e
			}
			if e = down(input.Backspace); e != nil {
				return e
			}
			if e = up(input.Backspace); e != nil {
				return e
			}
		}
		previous := ""
		var previousKey *desktopKey
		tempo := variable(72, 113)
		shiftHeld := false
		for _, cluster := range graphemeClusters(a.Text) {
			if e = checkContext(ctx); e != nil {
				return e
			}
			valid, e := el.Context(ctx).Evaluate(rod.Eval(`function() { return this.isConnected && (document.activeElement===this || this.contains(document.activeElement)) }`))
			if cancelled := checkContext(ctx); cancelled != nil {
				return cancelled
			}
			if e != nil || !valid.Value.Bool() {
				return failure("STALE_OBSERVATION", "Input focus changed while typing.")
			}
			tempo = tempo*.82 + variable(70, 115)*.18
			flight := tempo * variable(.25, .52)
			currentKey := desktopKeys[cluster]
			flight += reachCost(currentKey, previousKey)
			if strings.TrimSpace(previous) == "" && previous != "" {
				flight += variable(55, 145)
			}
			if strings.ContainsAny(previous, ".!?,;:") {
				flight += variable(90, 245)
			}
			if e = pauseInput(ctx, time.Duration(flight)*time.Millisecond); e != nil {
				return e
			}
			ascii := len(cluster) == 1 && cluster[0] >= 32 && cluster[0] <= 126
			if ascii {
				ch := rune(cluster[0])
				shifted := unicode.IsUpper(ch) || strings.ContainsRune("~!@#$%^&*()_+{}|:\"<>?", ch)
				if shiftHeld && !shifted {
					if e = up(input.ShiftLeft); e != nil {
						return e
					}
					shiftHeld = false
				}
				if shifted && !shiftHeld {
					if e = down(input.ShiftLeft); e != nil {
						return e
					}
					shiftHeld = true
				}
				key := input.Key(ch)
				if e = down(key); e != nil {
					return e
				}
				if e = pauseInput(ctx, time.Duration(tempo*variable(.43, .82))*time.Millisecond); e != nil {
					return e
				}
				if e = up(key); e != nil {
					return e
				}
			} else {
				if shiftHeld {
					if e = up(input.ShiftLeft); e != nil {
						return e
					}
					shiftHeld = false
				}
				if e = page.InsertText(cluster); e != nil {
					return e
				}
				if e = pauseInput(ctx, time.Duration(tempo*variable(.5, 1.05))*time.Millisecond); e != nil {
					return e
				}
			}
			previous = cluster
			previousKey = currentKey
		}
		if shiftHeld {
			if e = up(input.ShiftLeft); e != nil {
				return e
			}
		}
		return nil
	}
	return failure("BROWSER_ACTION_FAILED", "Unsupported natural browser action.")
}
func graphemeClusters(text string) []string {
	out := []string{}
	var current []rune
	joinNext := false
	for _, r := range text {
		combining := unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == 0xfe0f || r == 0xfe0e || r >= 0x1f3fb && r <= 0x1f3ff
		if len(current) == 0 || combining || joinNext || r == 0x200d {
			current = append(current, r)
		} else {
			out = append(out, string(current))
			current = []rune{r}
		}
		joinNext = r == 0x200d
	}
	if len(current) > 0 {
		out = append(out, string(current))
	}
	return out
}
