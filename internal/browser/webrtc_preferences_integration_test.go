package browser

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func TestProxiedWebRTCPreferencesBlockCandidates(t *testing.T) {
	requireNativeChrome(t)
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<title>ICE fixture</title><button id="gather" onclick="gather()">Gather ICE</button><pre id="ice"></pre><script>
async function gather() {
  const peer=new RTCPeerConnection({iceServers:[{urls:'stun:stun.l.google.com:19302'}]});
  const result={complete:false,srflx:false,rawHost:false,count:0};
  const finished=new Promise(resolve=>{
    peer.onicecandidate=event=>{
      const c=event.candidate;
      if(!c){result.complete=true;resolve();return;}
      result.count++;
      if(c.type==='srflx')result.srflx=true;
      if(c.type==='host' && c.address && !c.address.toLowerCase().endsWith('.local'))result.rawHost=true;
    };
    setTimeout(resolve,15000);
  });
  try {
    peer.createDataChannel('probe');
    await peer.setLocalDescription(await peer.createOffer());
    await finished;
    document.querySelector('#ice').textContent=JSON.stringify(result);
  } catch(error) {
    document.querySelector('#ice').textContent=JSON.stringify({error:error.name});
  } finally { peer.close(); }
}
</script>`)
	}))
	defer fixture.Close()
	fixtureURL, err := url.Parse(fixture.URL)
	if err != nil {
		t.Fatal(err)
	}
	var tunnels atomic.Int64
	var connections sync.Map
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodConnect || request.Host != fixtureURL.Host {
			http.Error(w, "Only the fixture tunnel is allowed.", http.StatusForbidden)
			return
		}
		upstream, err := net.DialTimeout("tcp", fixtureURL.Host, 2*time.Second)
		if err != nil {
			http.Error(w, "Fixture unavailable.", http.StatusBadGateway)
			return
		}
		client, buffered, err := w.(http.Hijacker).Hijack()
		if err != nil {
			upstream.Close()
			return
		}
		connections.Store(client, upstream)
		defer connections.Delete(client)
		defer client.Close()
		defer upstream.Close()
		if _, err = buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		if err = buffered.Flush(); err != nil {
			return
		}
		tunnels.Add(1)
		go func() {
			_, _ = io.Copy(upstream, buffered)
			upstream.Close()
		}()
		_, _ = io.Copy(client, upstream)
	}))
	defer proxy.Close()
	defer connections.Range(func(client, upstream any) bool {
		client.(net.Conn).Close()
		upstream.(net.Conn).Close()
		return true
	})

	type iceResult struct {
		Complete bool   `json:"complete"`
		Srflx    bool   `json:"srflx"`
		RawHost  bool   `json:"rawHost"`
		Count    int    `json:"count"`
		Error    string `json:"error"`
	}
	measure := func(proxied bool) iceResult {
		t.Helper()
		root := t.TempDir()
		prepareTestDirectories(t, root)
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		const id = "webrtc-preferences"
		r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Interaction: "instant", StartURL: "about:blank"}, func(in *domain.RuntimeLaunch) {
			if proxied {
				in.Proxy = &domain.RuntimeProxy{Server: proxy.URL}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := r.Stop(context.Background(), id); err != nil {
				t.Errorf("stop ICE session: %v", err)
			}
		}()
		s, err := r.get(id)
		if err != nil {
			t.Fatal(err)
		}
		// The only HTTPS destination is this test's self-signed loopback fixture.
		if err = (proto.SecuritySetIgnoreCertificateErrors{Ignore: true}).Call(s.browser.Context(ctx)); err != nil {
			t.Fatal(err)
		}
		if err = r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: fixture.URL}); err != nil {
			t.Fatal(err)
		}
		if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#gather"}); err != nil {
			t.Fatal(err)
		}
		timeout := 20000
		ready, err := r.Verify(ctx, id, domain.Verification{Selector: "#ice", Text: "{", TimeoutMS: &timeout})
		if err != nil || !ready.Confirmed {
			t.Fatalf("ICE fixture did not finish: %+v, %v", ready, err)
		}
		capture, err := r.Extract(ctx, id, domain.ExtractInput{Selector: "#ice"})
		if err != nil || len(capture.Records) != 1 {
			t.Fatalf("ICE fixture result unavailable: %v", err)
		}
		var result iceResult
		if err = json.Unmarshal([]byte(capture.Records[0].Text), &result); err != nil || result.Error != "" {
			t.Fatalf("ICE fixture error: %q, %v", result.Error, err)
		}
		return result
	}
	baseline := measure(false)
	if !baseline.Srflx {
		t.Skip("inconclusive: the direct baseline produced no srflx candidate; public STUN reachability was not established")
	}
	proxied := measure(true)
	if tunnels.Load() == 0 {
		t.Fatal("the HTTPS fixture bypassed the HTTP CONNECT proxy")
	}
	if !proxied.Complete {
		t.Fatal("inconclusive: proxied ICE gathering did not complete")
	}
	if proxied.Srflx || proxied.RawHost {
		t.Fatalf("proxied ICE exposed a candidate: srflx=%v rawHost=%v count=%d", proxied.Srflx, proxied.RawHost, proxied.Count)
	}
}
