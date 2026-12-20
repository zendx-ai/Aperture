package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

type consistencyResult struct {
	MWide        float64  `json:"mWide"`
	INarrow      float64  `json:"iNarrow"`
	RectDiff     float64  `json:"rectDiff"`
	AudioMaxAbs  float64  `json:"audioMaxAbs"`
	AudioDiff    float64  `json:"audioDiff"`
	AudioFinite  bool     `json:"audioFinite"`
	CanvasSample [][4]int `json:"canvasSample"`
	CanvasPNG    string   `json:"canvasPng"`
}

func runCrossAPIConsistencyCheck(t *testing.T, engine domain.EngineKind) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body style="margin:0"><div id="rect-probe" style="width:120px;height:40px;margin:10px;background:#ccc">Probe</div><script>window.__apertureConsistency = async () => {
  const c = document.createElement('canvas');
  c.width = 240; c.height = 80;
  const ctx = c.getContext('2d');
  ctx.fillStyle = '#ffffff';
  ctx.fillRect(0, 0, c.width, c.height);
  ctx.fillStyle = '#112233';
  ctx.fillRect(10, 10, 60, 40);
  ctx.font = '18px sans-serif';
  ctx.fillStyle = '#334455';
  ctx.fillText('Aperture MMMM', 16, 42);
  const mWide = ctx.measureText('MMMMMMMMMM').width;
  const iNarrow = ctx.measureText('iiiiiiiiii').width;

  const el = document.getElementById('rect-probe');
  const br = el.getBoundingClientRect();
  const cr = el.getClientRects()[0];
  const rectDiff = Math.max(
    Math.abs(br.x - cr.x),
    Math.abs(br.y - cr.y),
    Math.abs(br.width - cr.width),
    Math.abs(br.height - cr.height)
  );

  const renderAudio = async () => {
    const oac = new OfflineAudioContext(1, 2048, 44100);
    const osc = oac.createOscillator();
    osc.type = 'triangle';
    osc.frequency.value = 440;
    osc.connect(oac.destination);
    osc.start(0);
    const buf = await oac.startRendering();
    return buf.getChannelData(0);
  };
  const a1 = await renderAudio();
  const a2 = await renderAudio();
  let audioMaxAbs = 0;
  let audioDiff = 0;
  let audioFinite = true;
  for (let i = 0; i < a1.length; i++) {
    if (!Number.isFinite(a1[i]) || !Number.isFinite(a2[i])) audioFinite = false;
    audioMaxAbs = Math.max(audioMaxAbs, Math.abs(a1[i]));
    audioDiff = Math.max(audioDiff, Math.abs(a1[i] - a2[i]));
  }

  const pts = [[5, 5], [20, 20], [50, 35], [100, 40], [150, 38]];
  const canvasSample = pts.map(([x, y]) => {
    const d = ctx.getImageData(x, y, 1, 1).data;
    return [d[0], d[1], d[2], d[3]];
  });
  const blob = await new Promise((resolve) => c.toBlob(resolve, 'image/png'));
  const ab = await blob.arrayBuffer();
  const bytes = new Uint8Array(ab);
  let bin = '';
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return { mWide, iNarrow, rectDiff, audioMaxAbs, audioDiff, audioFinite, canvasSample, canvasPng: btoa(bin) };
};</script></body></html>`))
	}))
	defer server.Close()

	root := t.TempDir()
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	id := uuid.NewString()
	startURL := server.URL
	if engine == "fingerprint" {
		startURL = workerURL(server.URL)
	}
	_, err := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{
		Engine:      engine,
		Seed:        4242,
		Locale:      "en-US",
		Timezone:    "UTC",
		Viewport:    domain.Viewport{Width: 800, Height: 600},
		Interaction: "instant",
		StartURL:    startURL,
	}, func(in *domain.RuntimeLaunch) {
		in.DataDir = filepath.Join(root, "profile")
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Stop(context.Background(), id) }()

	ev, err := r.Evaluate(ctx, id, domain.EvaluateInput{
		World:      domain.WorldPage,
		Expression: `window.__apertureConsistency()`,
		TimeoutMS:  15000,
	})
	if err != nil {
		t.Fatalf("%s evaluate failed: %v", engine, err)
	}
	var res consistencyResult
	if err := json.Unmarshal(ev.Value, &res); err != nil {
		t.Fatalf("%s decode failed: %v (%s)", engine, err, string(ev.Value))
	}
	if res.MWide <= 20 || res.MWide <= res.INarrow {
		t.Errorf("%s TextMetrics anomaly: MMMMMMMMMM=%.2f iiiiiiiiii=%.2f", engine, res.MWide, res.INarrow)
	}
	if res.RectDiff > 0.01 {
		t.Errorf("%s getClientRects vs getBoundingClientRect diverged by %.4fpx", engine, res.RectDiff)
	}
	if !res.AudioFinite || res.AudioMaxAbs < 0.1 {
		t.Errorf("%s OfflineAudioContext invalid/silent: finite=%v maxAbs=%.6f", engine, res.AudioFinite, res.AudioMaxAbs)
	}
	if res.AudioDiff > 0 {
		t.Errorf("%s OfflineAudioContext non-deterministic across identical renders: maxDiff=%.8g", engine, res.AudioDiff)
	}

	rawPNG, err := base64.StdEncoding.DecodeString(res.CanvasPNG)
	if err != nil {
		t.Fatalf("%s invalid PNG base64: %v", engine, err)
	}
	img, err := png.Decode(bytes.NewReader(rawPNG))
	if err != nil {
		t.Fatalf("%s PNG decode failed: %v", engine, err)
	}
	pts := [][2]int{{5, 5}, {20, 20}, {50, 35}, {100, 40}, {150, 38}}
	if len(res.CanvasSample) != len(pts) {
		t.Fatalf("%s expected %d canvas samples, got %d", engine, len(pts), len(res.CanvasSample))
	}
	for i, pt := range pts {
		r16, g16, b16, a16 := img.At(pt[0], pt[1]).RGBA()
		got := [4]int{int(r16 >> 8), int(g16 >> 8), int(b16 >> 8), int(a16 >> 8)}
		want := res.CanvasSample[i]
		for ch := range 4 {
			if math.Abs(float64(got[ch]-want[ch])) > 0 {
				t.Errorf("%s Canvas readback vs PNG mismatch at %v ch=%d: png=%v getImageData=%v", engine, pt, ch, got, want)
				break
			}
		}
	}
}

func TestCrossAPIConsistencyNativeChromium(t *testing.T) {
	requireNativeChrome(t)
	runCrossAPIConsistencyCheck(t, "chromium")
}

func TestCrossAPIConsistencyFingerprintWorker(t *testing.T) {
	if os.Getenv("APERTURE_TEST_FINGERPRINT") != "1" {
		t.Skip("set APERTURE_TEST_FINGERPRINT=1 to test Docker fingerprint worker")
	}
	runCrossAPIConsistencyCheck(t, "fingerprint")
}

func TestLocaleAppliesAllIntlFormattingNativeChromium(t *testing.T) {
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>Intl test</body></html>`))
	}))
	defer server.Close()

	root := t.TempDir()
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	id := uuid.NewString()
	_, err := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{
		Engine:      "chromium",
		Locale:      "de-DE",
		Timezone:    "Europe/Berlin",
		Viewport:    domain.Viewport{Width: 800, Height: 600},
		Interaction: "instant",
		StartURL:    server.URL,
	}, func(in *domain.RuntimeLaunch) {
		in.DataDir = filepath.Join(root, "profile")
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Stop(context.Background(), id) }()

	ev, err := r.Evaluate(ctx, id, domain.EvaluateInput{
		World: domain.WorldPage,
		Expression: `(() => ({
  language: navigator.language,
  timezone: new Intl.DateTimeFormat(undefined).resolvedOptions().timeZone,
  number: new Intl.NumberFormat(undefined).format(1234567.89),
  currencyParts: new Intl.NumberFormat(undefined, { style: 'currency', currency: 'EUR' }).formatToParts(12.5),
  month: new Intl.DateTimeFormat(undefined, { month: 'long', timeZone: 'Europe/Berlin' }).format(new Date('2026-01-15T12:00:00Z')),
  collated: ['z', 'ä'].sort(new Intl.Collator(undefined).compare),
}))()`,
		TimeoutMS: 10000,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Language      string `json:"language"`
		Timezone      string `json:"timezone"`
		Number        string `json:"number"`
		CurrencyParts []struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"currencyParts"`
		Month    string   `json:"month"`
		Collated []string `json:"collated"`
	}
	if err := json.Unmarshal(ev.Value, &got); err != nil {
		t.Fatalf("decode failed: %v (%s)", err, string(ev.Value))
	}
	if got.Language != "de-DE" || got.Timezone != "Europe/Berlin" || got.Number != "1.234.567,89" || got.Month != "Januar" {
		t.Fatalf("locale/timezone did not drive all Intl formatters: %+v", got)
	}
	if len(got.Collated) != 2 || got.Collated[0] != "ä" || got.Collated[1] != "z" {
		t.Fatalf("expected de-DE collation ['ä','z'], got %+v", got.Collated)
	}
	var decimalSep, currencyVal string
	var currencyIdx, intIdx = -1, -1
	for i, part := range got.CurrencyParts {
		if part.Type == "decimal" {
			decimalSep = part.Value
		} else if part.Type == "currency" {
			currencyVal = part.Value
			currencyIdx = i
		} else if part.Type == "integer" && intIdx == -1 {
			intIdx = i
		}
	}
	if decimalSep != "," || currencyVal != "€" || currencyIdx <= intIdx {
		t.Fatalf("expected de-DE EUR currency parts (comma decimal, trailing €), got %+v", got.CurrencyParts)
	}
}
