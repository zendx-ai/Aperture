package domain

import "testing"

func TestDirectStaticCompileValidationAndPrecedence(t *testing.T) {
	if !(&PageLoading{DirectStatic: &DirectStaticPolicy{}}).Normal() {
		t.Fatal("disabled empty directStatic must stay Normal")
	}
	if (&PageLoading{DirectStatic: &DirectStaticPolicy{Enabled: true}}).Normal() {
		t.Fatal("enabled directStatic must not be Normal")
	}
	preset, ok := PageLoadingPreset("direct-static")
	if !ok || !preset.HasDirectStatic() {
		t.Fatalf("missing direct-static preset: %+v %v", preset, ok)
	}
	if _, ok := PageLoadingPreset("unknown"); ok {
		t.Fatal("accepted unknown preset")
	}
	if err := ValidateCommand(Command{Type: "session.quick", Preset: "direct-static"}); err != nil {
		t.Fatalf("session.quick rejected direct-static preset: %v", err)
	}
	if err := ValidateCommand(Command{Type: "session.quick", Preset: "direct-static", PageLoading: preset}); err == nil {
		t.Fatal("session.quick accepted both preset and pageLoading")
	}

	for _, bad := range []*DirectStaticPolicy{
		{Enabled: true, Resources: []string{"document"}},
		{Enabled: true, Resources: []string{"fetch"}},
		{Enabled: true, Resources: []string{"xhr"}},
		{Enabled: true, Resources: []string{"websocket"}},
		{Enabled: true, Resources: []string{"other"}},
		{Enabled: true, Resources: []string{"any"}},
		{Enabled: true, Resources: []string{"image", "image"}},
		{Enabled: true, Hosts: []string{"*"}},
		{Enabled: true, Hosts: []string{"https://cdn.example.org"}},
		{Enabled: true, Hosts: []string{"cdn.example.org:443"}},
		{Enabled: true, Hosts: []string{"cdn.example.org/assets"}},
		{Enabled: true, Hosts: []string{"*.127.0.0.1"}},
		{Enabled: true, Hosts: []string{"*cdn.example.org"}},
		{Enabled: false, Resources: []string{"document"}},
	} {
		if _, err := (&PageLoading{DirectStatic: bad}).Compile(); err == nil {
			t.Errorf("expected error for invalid directStatic policy %+v", bad)
		}
	}

	p := &PageLoading{
		BlockAnalytics: true,
		DirectStatic: &DirectStaticPolicy{
			Enabled: true,
			Hosts:   []string{"static.example.org", "*.cdn.example.org"},
		},
		Rules: []ResourceRule{
			{Action: "block", Resource: "image", Pattern: "https://static.example.org/blocked/*"},
			{Action: "allow", Resource: "image", Pattern: "https://static.example.org/captcha/*"},
		},
	}
	compiled, err := p.Compile()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind, method, url, want string
	}{
		{"image", "GET", "https://static.example.org/hero.webp", "direct"},
		{"stylesheet", "GET", "https://a.cdn.example.org/app.css", "direct"},
		{"font", "GET", "https://a.b.cdn.example.org/inter.woff2", "direct"},
		{"media", "GET", "https://cdn.example.org/video.mp4", "allow"}, // bare domain does not match *.cdn.example.org
		{"script", "GET", "https://static.example.org/app.js", "allow"},
		{"fetch", "GET", "https://static.example.org/api", "allow"},
		{"xhr", "GET", "https://static.example.org/api", "allow"},
		{"document", "GET", "https://static.example.org/", "allow"},
		{"image", "POST", "https://static.example.org/upload", "allow"},
		{"image", "GET", "https://static.example.org/blocked/ad.png", "block"},
		{"image", "GET", "https://static.example.org/captcha/challenge.png", "allow"},
		{"image", "GET", "https://other.example.net/pic.jpg", "allow"},
		{"image", "GET", "https://www.google-analytics.com/collect", "block"},
	} {
		if got := compiled.Decide(tc.kind, tc.method, tc.url, ""); got.Action != tc.want {
			t.Errorf("Decide(%s, %s, %s) = %s, want %s", tc.kind, tc.method, tc.url, got.Action, tc.want)
		}
	}
	if !compiled.FiltersForSession("image", true) {
		t.Fatal("proxied session must filter direct-static image")
	}
	directOnly, err := DirectStaticPageLoading().Compile()
	if err != nil {
		t.Fatal(err)
	}
	if !directOnly.FiltersForSession("font", true) {
		t.Fatal("proxied session must filter direct-static font")
	}
	if directOnly.FiltersForSession("font", false) {
		t.Fatal("unproxied session must not filter font solely for directStatic")
	}

	var totals TransferTotals
	b := int64(2048)
	totals.Add(PageFile{Outcome: "direct", DirectBytes: &b, TransferBytes: new(int64(0)), BodyBytes: &b})
	if totals.DirectStaticCount != 1 || totals.DirectStaticBytes != 2048 {
		t.Fatalf("unexpected TransferTotals direct stats: %+v", totals)
	}
}
