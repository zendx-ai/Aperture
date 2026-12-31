package browser

import (
	"context"
	"math"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

type motorPersona struct {
	seed             int
	baseTempoMS      float64
	jerkSkew         float64
	reportIntervalMS float64
	overshootRate    float64
	overshootFrac    float64
	tremorAmp        float64
	tremorFreqHz     float64
	trackpad         bool
	rolloverRate     float64
	typoRate         float64
	edgeChoice       int
	distraction      bool
	distractionAfter int
}

// naturalRhythm keeps a small, session-scoped vigilance model for the human
// motor persona. Active dispatch time raises fatigue modestly, idle time
// decays it, and each action draws whether a bounded distraction pause is
// allowed. Values are non-negative and clamped so timing stays bounded.
type naturalRhythm struct {
	mu      sync.Mutex
	started bool
	seed    int
	fatigue float64
	actions int
	lastAt  time.Time
}

const (
	rhythmIdleGrace        = 15 * time.Second
	rhythmRecoveryHalfLife = 90 * time.Second
	rhythmActiveToFull     = 120 * time.Second
)

func (r *naturalRhythm) begin(seed int, at time.Time) (float64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.started || r.seed != seed {
		r.started = true
		r.seed = seed
		base := splitMix64(uint64(max(1, seed)) ^ 0x6e61747572616c21)
		r.fatigue = float64(base%1000) / 1000 * 0.10
		r.actions = 0
		r.lastAt = at
	}
	if idle := at.Sub(r.lastAt); idle > rhythmIdleGrace {
		r.fatigue *= math.Exp(-float64(idle-rhythmIdleGrace) / float64(rhythmRecoveryHalfLife))
	}
	r.fatigue = min(max(r.fatigue, 0), 1)
	rngSeed := splitMix64(uint64(r.seed) ^ (uint64(r.actions+1) * 0x9e3779b97f4a7c15) ^ uint64(at.UnixNano()))
	draw := float64(splitMix64(rngSeed)%10000) / 10000
	return r.fatigue, draw < 0.04+0.08*r.fatigue
}

func (r *naturalRhythm) end(at time.Time, active time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.started {
		return
	}
	if active < 0 {
		active = 0
	}
	r.fatigue = min(1, r.fatigue+float64(active)/float64(rhythmActiveToFull))
	r.actions++
	r.lastAt = at
}

// applyRhythm tilts the seeded persona toward slightly slower, less careful
// input as fatigue rises. It changes timing only; requested values, field
// safety rules and sensitive-field exclusions are unchanged.
func (m *motorPersona) applyRhythm(fatigue float64, distracted bool, ctx context.Context) {
	if m == nil {
		return
	}
	f := min(max(fatigue, 0), 1)
	m.baseTempoMS *= 1 + 0.14*f
	m.reportIntervalMS *= 1 + 0.12*f
	m.typoRate *= 1 + 0.8*f
	m.overshootRate = min(0.42, m.overshootRate*(1+0.25*f))
	m.distraction = distracted && !m.shortBudget(ctx)
	if m.distraction {
		m.distractionAfter = 2 + m.rng().Intn(3)
	}
}

var gestureSeq atomic.Uint64

func newMotorPersona(seed int, mac bool) *motorPersona {
	base := splitMix64(uint64(max(1, seed)))
	r := rand.New(rand.NewSource(int64(base)))
	trackpadProb := 0.45
	if mac {
		trackpadProb = 0.78
	}
	return &motorPersona{
		seed:             seed,
		baseTempoMS:      74 + r.Float64()*42,
		jerkSkew:         0.68 + r.Float64()*0.14,
		reportIntervalMS: 8 + r.Float64()*7,
		overshootRate:    0.10 + r.Float64()*0.14,
		overshootFrac:    0.045 + r.Float64()*0.055,
		tremorAmp:        0.25 + r.Float64()*0.45,
		tremorFreqHz:     8.5 + r.Float64()*3.0,
		trackpad:         r.Float64() < trackpadProb,
		rolloverRate:     0.22 + r.Float64()*0.26,
		typoRate:         0.015 + r.Float64()*0.02,
		edgeChoice:       r.Intn(4),
	}
}

func (m *motorPersona) rng() *rand.Rand {
	seq := gestureSeq.Add(1)
	s := splitMix64(uint64(m.seed) ^ (seq * 0x9e3779b97f4a7c15) ^ uint64(time.Now().UnixNano()))
	return rand.New(rand.NewSource(int64(s)))
}

func (m *motorPersona) shortBudget(ctx context.Context) bool {
	deadline, ok := ctx.Deadline()
	if !ok {
		return false
	}
	return time.Until(deadline) < 2*time.Second
}

func warpAsymmetricProgress(elapsed, skewPower float64) float64 {
	t := min(max(elapsed, 0), 1)
	u := math.Pow(t, skewPower)
	return math.Pow(u, 3) * (10 - 15*u + 6*u*u)
}

var qwertyNeighbors = map[rune]rune{
	'a': 's', 'b': 'v', 'c': 'x', 'd': 's', 'e': 'r', 'f': 'd', 'g': 'f',
	'h': 'g', 'i': 'u', 'j': 'h', 'k': 'j', 'l': 'k', 'm': 'n', 'n': 'b',
	'o': 'p', 'p': 'o', 'q': 'w', 'r': 'e', 's': 'a', 't': 'r', 'u': 'i',
	'v': 'c', 'w': 'e', 'x': 'z', 'y': 't', 'z': 'x',
}

func adjacentTypoRune(ch rune) (rune, bool) {
	n, ok := qwertyNeighbors[ch]
	return n, ok
}

type typoFieldState struct {
	Safe  bool   `json:"safe"`
	Value string `json:"value"`
}

func inspectTypoField(ctx context.Context, el *nodeHandle) (typoFieldState, error) {
	if el == nil {
		return typoFieldState{}, nil
	}
	var state typoFieldState
	err := nodeJSON(ctx, el, `function(){
		if(!this||!this.isConnected)return {safe:false,value:''};
		const value='value' in this ? String(this.value||'') : String(this.textContent||'');
		const tag=String(this.tagName||'').toUpperCase();
		const type=String(this.type||'').toLowerCase();
		if(tag==='INPUT'&&type!==''&&type!=='text'&&type!=='search'){return {safe:false,value};}
		if(tag!=='INPUT'&&tag!=='TEXTAREA'){return {safe:false,value};}
		if(this.readOnly||this.disabled){return {safe:false,value};}
		const ac=String(this.getAttribute('autocomplete')||'').toLowerCase();
		if(ac.includes('one-time-code')||ac.includes('password')||ac.includes('cc-')||ac.includes('username')){return {safe:false,value};}
		const ml=Number(this.maxLength);
		if(ml>0&&ml<=8){return {safe:false,value};}
		if(this.pattern){return {safe:false,value};}
		if(typeof this.selectionStart==='number'&&typeof this.selectionEnd==='number'&&this.selectionStart!==this.selectionEnd){return {safe:false,value};}
		return {safe:true,value};
	}`, nil, &state)
	return state, err
}

func readTypoValue(ctx context.Context, el *nodeHandle) (string, error) {
	if el == nil {
		return "", nil
	}
	var value string
	err := nodeJSON(ctx, el, `function(){if(!this||!this.isConnected)throw new Error('detached');return 'value' in this ? String(this.value||'') : String(this.textContent||'')}`, nil, &value)
	return value, err
}

func (p *pageState) ensureEdgeCursor(ctx context.Context, guard *targetGuard, revision int, persona *motorPersona) error {
	if persona == nil {
		return nil
	}
	if _, ok := p.pointerState(); ok {
		return nil
	}
	vp := p.owner.input.Profile.Viewport
	w := float64(max(320, vp.Width))
	h := float64(max(240, vp.Height))
	r := persona.rng()
	var edge point
	switch persona.edgeChoice % 4 {
	case 0:
		edge = point{8 + r.Float64()*14, h * (0.2 + r.Float64()*0.6)}
	case 1:
		edge = point{w * (0.2 + r.Float64()*0.6), 8 + r.Float64()*14}
	case 2:
		edge = point{w - 8 - r.Float64()*14, h * (0.2 + r.Float64()*0.6)}
	default:
		edge = point{w * (0.2 + r.Float64()*0.6), h - 8 - r.Float64()*14}
	}
	if err := p.inputCheck(ctx, guard, revision); err != nil {
		return err
	}
	zero := 0
	if err := markDispatch(ctx); err != nil {
		return err
	}
	if err := (proto.InputDispatchMouseEvent{
		Type:    proto.InputDispatchMouseEventTypeMouseMoved,
		X:       edge.x,
		Y:       edge.y,
		Button:  proto.InputMouseButtonNone,
		Buttons: &zero,
	}).Call(p.page.Context(ctx)); err != nil {
		return err
	}
	p.setPointer(edge)
	return nil
}

func imeComposeAndCommit(ctx context.Context, in *inputSession, cluster string, tempo float64) error {
	if err := in.guard.verifyDocumentAndFocus(ctx); err != nil {
		return err
	}
	if err := in.p.inputCheck(ctx, in.guard, in.revision); err != nil {
		return err
	}
	page := in.p.page.Context(ctx)
	n := domain.UTF16Len(cluster)
	if err := markDispatch(ctx); err != nil {
		return err
	}
	in.composing = true
	if err := (proto.InputImeSetComposition{
		Text:           cluster,
		SelectionStart: n,
		SelectionEnd:   n,
	}).Call(page); err != nil {
		// Retain in.composing if the browser may have received the dispatched composition.
		return err
	}
	if err := pauseInput(ctx, time.Duration(tempo*variable(.25, .45))*time.Millisecond); err != nil {
		return err
	}
	if err := in.p.inputCheck(ctx, in.guard, in.revision); err != nil {
		return err
	}
	if err := in.guard.verifyDocumentAndFocus(ctx); err != nil {
		return err
	}
	if err := markDispatch(ctx); err != nil {
		return err
	}
	in.composing = false
	if err := (proto.InputInsertText{Text: cluster}).Call(page); err != nil {
		return err
	}
	if strings.TrimSpace(cluster) == "" {
		return nil
	}
	return pauseInput(ctx, time.Duration(tempo*variable(.3, .7))*time.Millisecond)
}
