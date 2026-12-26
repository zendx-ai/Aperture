package browser

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

func TestNativeLocaleMatchesNavigatorAndHTTP(t *testing.T) {
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<title>Locale</title><p id="header">`+html.EscapeString(r.Header.Get("Accept-Language"))+`</p><p id="hint-header">`+html.EscapeString(r.Header.Get("Sec-CH-UA"))+`</p><p id="browser"></p><p id="brands"></p><p id="ua"></p><pre id="high"></pre><script>document.querySelector('#browser').textContent=navigator.language+' | '+Intl.DateTimeFormat().resolvedOptions().locale;document.querySelector('#brands').textContent=String(navigator.userAgentData?.brands?.length||0);document.querySelector('#ua').textContent=navigator.userAgent;navigator.userAgentData?.getHighEntropyValues(['architecture','bitness','model','platformVersion','fullVersionList','wow64','uaFullVersion']).then(v=>document.querySelector('#high').textContent=JSON.stringify(v))</script>`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "zh-CN", Timezone: "Asia/Singapore", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: server.URL})
	if e != nil {
		t.Fatalf("launch failure: %T %#v", e, e)
	}
	ob, e := r.Observe(ctx, id, "")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(ob.Text, "zh-CN | zh-CN") {
		t.Fatalf("navigator language and Intl locale diverged: %s", ob.Text)
	}
	capture, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#header"})
	if e != nil || len(capture.Records) != 1 || !strings.HasPrefix(capture.Records[0].Text, "zh-CN") {
		t.Fatalf("HTTP Accept-Language diverged: %+v %v", capture.Records, e)
	}
	brands, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#brands"})
	hints, hintErr := r.Extract(ctx, id, domain.ExtractInput{Selector: "#hint-header"})
	if e != nil || hintErr != nil || len(brands.Records) != 1 || brands.Records[0].Text == "0" || len(hints.Records) != 1 || hints.Records[0].Text == "" {
		t.Fatalf("browser UA client hints disappeared: brands=%+v headers=%+v errors=%v %v", brands.Records, hints.Records, e, hintErr)
	}
	ua, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#ua"})
	info, infoErr := r.Info(ctx, id)
	major := ""
	if parts := strings.SplitN(info.Version, "/", 2); len(parts) == 2 {
		major = strings.SplitN(parts[1], ".", 2)[0]
	}
	if e != nil || infoErr != nil || len(ua.Records) != 1 || major == "" || !strings.Contains(ua.Records[0].Text, "Chrome/"+major+".") {
		t.Fatalf("native UA did not identify actual browser version: ua=%+v version=%q errors=%v %v", ua.Records, info.Version, e, infoErr)
	}
	ready, e := r.Verify(ctx, id, domain.Verification{Selector: "#high", Text: "platformVersion"})
	if e != nil || !ready.Confirmed {
		t.Fatalf("high entropy UA values were unavailable: %+v %v", ready, e)
	}
	high, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#high"})
	s, _ := r.get(id)
	if e != nil || len(high.Records) != 1 || s.identity == nil || s.identity.metadata == nil {
		t.Fatalf("high entropy evidence unavailable: %+v %v", high.Records, e)
	}
	actual := map[string]any{}
	expected := map[string]any{}
	if e = json.Unmarshal([]byte(high.Records[0].Text), &actual); e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(s.identity.metadata)
	if e = json.Unmarshal(b, &expected); e != nil {
		t.Fatal(e)
	}
	if _, ok := expected["wow64"]; !ok {
		expected["wow64"] = false
	}
	for _, key := range []string{"architecture", "bitness", "model", "platformVersion", "fullVersionList", "wow64"} {
		if !reflect.DeepEqual(actual[key], expected[key]) {
			t.Fatalf("UA high entropy %s changed: browser=%v captured=%v", key, actual[key], expected[key])
		}
	}
	if actual["uaFullVersion"] != expected["fullVersion"] {
		t.Fatalf("UA full version changed: browser=%v captured=%v", actual["uaFullVersion"], expected["fullVersion"])
	}
}
