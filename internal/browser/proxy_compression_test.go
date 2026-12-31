package browser

import (
	"context"
	"errors"
	"slices"
	"testing"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func TestProxyCompressionNegotiation(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		proxied, unsupported bool
	}{
		{"direct uses engine defaults", false, false},
		{"proxied negotiates compressed responses", true, false},
		{"older engine retains its native handling", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var offered []proto.NetworkContentEncoding
			peer := &coordinatorPeer{call: func(_ context.Context, _ string, method string, params any) ([]byte, error) {
				if method == "Network.setAcceptedEncodings" {
					offered = params.(proto.NetworkSetAcceptedEncodings).Encodings
					if tc.unsupported {
						return nil, errors.New("method unavailable")
					}
				}
				return []byte("{}"), nil
			}}
			s, target := coordinatorFixture(t, peer, "iframe", "https://example.test/frame")
			if tc.proxied {
				s.input.Proxy = &domain.RuntimeProxy{ID: "fixture"}
			}
			if err := s.configurePausedTarget(t.Context(), targetSession{s, target.session, t.Context()}, target); err != nil {
				t.Fatal(err)
			}
			if !tc.proxied {
				if offered != nil {
					t.Fatal("direct session changed its compression policy")
				}
				return
			}
			for _, enc := range []proto.NetworkContentEncoding{"gzip", "br", "zstd", "deflate"} {
				if !slices.Contains(offered, enc) {
					t.Errorf("missing %q from proxied frame's accepted encodings %v", enc, offered)
				}
			}
			if slices.Contains(peer.calls, "Network.setExtraHTTPHeaders") {
				t.Fatal("rewrote origin headers")
			}
		})
	}
}
