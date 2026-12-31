package browser

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
)

func publicTestReply(policy, body string) publicReply {
	return publicReply{value: domain.FetchResult{Status: 200, Headers: map[string]string{"cache-control": policy, "content-type": "text/plain"}, Body: body, Bytes: len(body), EncodedBytes: new(int64(16))}, verified: true}
}

func TestPublicReadPolicyAndValidators(t *testing.T) {
	now := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
	c := publicCache{clock: func() time.Time { return now }}
	k := publicKey([32]byte{1}, "https://example.test/a", 256)
	read := func(expected string, reply publicReply, validator string) domain.FetchResult {
		t.Helper()
		value, err := c.read(t.Context(), k, func(headers map[string]string) (publicReply, error) {
			if expected == "hit" {
				t.Fatal("fresh entry made a request")
			}
			if headers["If-Modified-Since"] != validator {
				t.Fatalf("validator %+v, expected %s", headers, validator)
			}
			return reply, nil
		})
		if err != nil || value.CacheStatus != expected {
			t.Fatalf("expected %s, got %v, %v", expected, value, err)
		}
		return value
	}
	last := "Tue, 29 Dec 2026 23:00:00 GMT"
	reply := publicTestReply("public, max-age=60, stale-if-error=15", "hello from origin")
	reply.value.Headers["last-modified"] = last
	reply.value.Headers["age"] = "55"
	miss := read("miss", reply, "")
	// Mutating caller-owned metadata cannot change a later hit.
	delete(miss.Headers, "last-modified")
	*miss.EncodedBytes = 999
	now = now.Add(4 * time.Second)
	if hit := read("hit", publicReply{}, ""); hit.SavedBytes != 16 || hit.Headers["last-modified"] != last {
		t.Fatalf("lost original metadata: %+v", hit)
	}
	now = now.Add(2 * time.Second)
	unavailable := publicReply{value: domain.FetchResult{Status: 503, EncodedBytes: new(int64(81))}, verified: true}
	if stale := read("stale-if-error", unavailable, last); stale.Body != "hello from origin" {
		t.Fatal("lost stale representation")
	} else if stale.NetworkStatus != 503 || stale.SavedBytes != 0 || stale.EncodedBytes == nil || *stale.EncodedBytes != 81 {
		t.Error("stale fallback discarded the failed response transfer or counted its body as a saving")
	}
	renewed := publicReply{verified: true, value: domain.FetchResult{Status: 304, Headers: map[string]string{"cache-control": "public, max-age=1, stale-if-error=5"}}}
	read("revalidated", renewed, last)
	now = now.Add(7 * time.Second)
	read("bypass", unavailable, last)
	stats := c.stats()
	if stats.Entries != 0 || stats.Requests != 5 || stats.HitRate != .2 || stats.SavedBytes != 32 || stats.Bypassed != 1 || stats.Stale != 1 || stats.Revalidated != 1 {
		t.Fatalf("unexpected counters: %+v", stats)
	}
}

func TestPublicCacheDeclinesUnverifiedOrPrivateData(t *testing.T) {
	cases := []string{"public", "public, no-store, max-age=60", "public, private, max-age=60", "private, max-age=1", "public, max-age=30, max-age=50", "public, max-age=-1", "public, max-age=1, s-maxage=10", "public, no-cache, max-age=30", `public, max-age="60"`}
	for _, cc := range cases {
		reply := publicTestReply(cc, "ineligible")
		if e := newPublicEntry(reply.value, time.Now(), time.Now()); e != nil {
			t.Errorf("admitted invalid policy %q", cc)
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*publicReply)
	}{
		{"missing proof", func(r *publicReply) { r.verified = false }},
		{"private header", func(r *publicReply) { r.value.Headers["set-cookie"] = "example" }},
		{"unsupported variance", func(r *publicReply) { r.value.Headers["vary"] = "Accept-Encoding, Cookie" }},
		{"malformed age", func(r *publicReply) { r.value.Headers["age"] = "-2" }},
		{"incomplete", func(r *publicReply) { r.value.Truncated = true }},
		{"redirect", func(r *publicReply) { r.value.Status = 301 }},
		{"error", func(r *publicReply) { r.value.Status = 401 }},
		{"empty", func(r *publicReply) { r.value.Body = ""; r.value.Bytes = 0 }},
		{"over budget", func(r *publicReply) {
			r.value.Body = strings.Repeat("a", publicCacheMaxBody+1)
			r.value.Bytes = len(r.value.Body)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := publicCache{}
			reply := publicTestReply("public, max-age=60", "private")
			tc.change(&reply)
			got, err := c.read(t.Context(), publicReadKey{}, func(map[string]string) (publicReply, error) { return reply, nil })
			if err != nil || got.CacheStatus != "bypass" || c.stats().Entries != 0 {
				t.Fatalf("ineligible data reused: %s %v", got.CacheStatus, err)
			}
		})
	}
}

func TestPublicReadConcurrentLoadsAndCancellation(t *testing.T) {
	for _, valid := range []bool{true, false} {
		t.Run(fmt.Sprintf("eligible=%t", valid), func(t *testing.T) {
			cache := publicCache{}
			key := publicReadKey{variant: [32]byte{1}}
			blocked, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			loader := func(map[string]string) (publicReply, error) {
				n := calls.Add(1)
				if n == 1 {
					close(blocked)
					<-release
				}
				reply := publicTestReply("public, max-age=60", fmt.Sprintf("read %d", n))
				reply.verified = valid
				return reply, nil
			}
			start := func(ctx context.Context) <-chan domain.FetchResult {
				done := make(chan domain.FetchResult, 1)
				go func() {
					v, err := cache.read(ctx, key, loader)
					if err != nil {
						t.Error(err)
					}
					done <- v
				}()
				return done
			}
			first := start(t.Context())
			<-blocked
			second := start(t.Context())
			canceled, cancel := context.WithCancel(t.Context())
			stopped := make(chan error, 1)
			go func() { _, err := cache.read(canceled, key, loader); stopped <- err }()
			deadline := time.Now().Add(3 * time.Second)
			for cache.stats().Requests < 3 {
				if time.Now().After(deadline) {
					close(release)
					cancel()
					t.Fatal("readers did not join flight")
				}
				runtime.Gosched()
			}
			cancel()
			if err := <-stopped; !errors.Is(err, context.Canceled) {
				t.Errorf("waiter cancellation: %v", err)
			}
			close(release)
			a, b := <-first, <-second
			if valid && (a.CacheStatus != "miss" || b.CacheStatus != "coalesced" || a.Body != b.Body || calls.Load() != 1) {
				t.Errorf("shared flight: %+v %+v calls=%d", a, b, calls.Load())
			}
			if !valid && (a.CacheStatus != "bypass" || b.CacheStatus != "bypass" || a.Body == b.Body || calls.Load() != 2) {
				t.Errorf("private response leaked: %+v %+v", a, b)
			}
			if cache.stats().InFlight != 0 {
				t.Fatal("leaked flight")
			}
		})
	}
}

func TestPublicCacheEvictionAndExpiry(t *testing.T) {
	now := time.Now()
	c := publicCache{clock: func() time.Time { return now }}
	load := func(map[string]string) (publicReply, error) {
		return publicTestReply("public, max-age=30", "sample"), nil
	}
	for i := 0; i <= publicCacheMaxEntries; i++ {
		if _, err := c.read(t.Context(), publicReadKey{variant: [32]byte{byte(i)}}, load); err != nil {
			t.Fatal(err)
		}
	}
	if stats := c.stats(); stats.Entries != publicCacheMaxEntries || stats.Evictions != 1 {
		t.Fatal(stats)
	}
	if v, _ := c.read(t.Context(), publicReadKey{}, load); v.CacheStatus != "miss" {
		t.Fatal("first entry was not evicted")
	}
	for i := 0; i < 10; i++ {
		r := publicTestReply("public, max-age=30", strings.Repeat(".", publicCacheMaxBody))
		if _, err := c.read(t.Context(), publicReadKey{variant: [32]byte{byte(i), 1}}, func(map[string]string) (publicReply, error) { return r, nil }); err != nil {
			t.Fatal(err)
		}
	}
	if stats := c.stats(); stats.StoredBytes > publicCacheMaxBytes || stats.Entries > 8 || stats.Entries < 1 {
		t.Fatal(stats)
	}
	now = now.Add(31 * time.Second)
	if stats := c.stats(); stats.StoredBytes != 0 || stats.Entries != 0 {
		t.Fatal("expired cache still counted")
	}
}

func TestPublicCacheNoStaleOnFailedProofOrRequiredValidation(t *testing.T) {
	for _, mode := range []string{"must-revalidate", "unverified", "interstitial", "401", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Now()
			c := publicCache{clock: func() time.Time { return now }}
			policy := "public, max-age=10, stale-if-error=60"
			if mode == "must-revalidate" {
				policy += ", must-revalidate"
			}
			k := publicReadKey{variant: [32]byte{1}}
			_, err := c.read(t.Context(), k, func(map[string]string) (publicReply, error) { return publicTestReply(policy, "old"), nil })
			if err != nil {
				t.Fatal(err)
			}
			now = now.Add(12 * time.Second)
			e := publicReply{verified: mode != "unverified", value: domain.FetchResult{Status: 503}}
			if mode == "interstitial" {
				e.value.Body = "Verify you are human"
			}
			if mode == "401" {
				e.value.Status = 401
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			got, err := c.read(ctx, k, func(map[string]string) (publicReply, error) {
				if mode == "cancel" {
					cancel()
				}
				return e, nil
			})
			if got.Body == "old" || got.CacheStatus == "stale-if-error" || mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("unexpected stale result: %+v %v", got, err)
			}
		})
	}
}

func TestPublicReadAppliesExistingEncodedReflectionCheck(t *testing.T) {
	s := &running{input: domain.RuntimeLaunch{Proxy: &domain.RuntimeProxy{Username: "sample-private-label"}}}
	const address = "https://public.example.test/item"
	if !s.allowsPublicRead(t.Context(), domain.FetchResult{URL: address, Body: "ordinary sample"}) {
		t.Fatal("rejected a harmless response")
	}
	for _, r := range []domain.FetchResult{
		{URL: address, Body: `{"content":"sample-\u0070rivate-label"}`},
		{URL: address, Body: "ordinary", Headers: map[string]string{"etag": `"sample-\u0070rivate-label"`}},
	} {
		if s.allowsPublicRead(t.Context(), r) {
			t.Fatal("retained a reflected private value")
		}
	}
}

func TestPublicCacheInvalidationFencesConcurrentLoads(t *testing.T) {
	c := publicCache{}
	const address = "https://example.test/list"
	const other = "https://independent.test/item"
	read := func(url string, size int) string {
		t.Helper()
		v, err := c.read(t.Context(), publicKey([32]byte{1}, url, size), func(map[string]string) (publicReply, error) {
			return publicTestReply("public,max-age=60", "current"), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return v.CacheStatus
	}
	read(address, 1024)
	read(other, 512)
	live := make(chan struct{})
	finish := make(chan struct{})
	done := make(chan string, 1)
	go func() {
		v, err := c.read(t.Context(), publicKey([32]byte{1}, address, 512), func(map[string]string) (publicReply, error) {
			close(live)
			<-finish
			return publicTestReply("public, max-age=60", "old"), nil
		})
		if err != nil {
			t.Error(err)
		}
		done <- v.CacheStatus
	}()
	<-live
	c.invalidateOrigin("https://EXAMPLE.test:443/changed")
	close(finish)
	if <-done != "bypass" || read(address, 512) != "miss" || read(address, 1024) != "miss" || read(other, 512) != "hit" {
		t.Fatal("invalidation missed a variant, repopulated stale content or affected an unrelated origin")
	}
}
