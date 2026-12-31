package browser

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
)

const (
	publicCacheMaxEntries = 128
	publicCacheMaxBody    = 1 << 20
	publicCacheMaxBytes   = 8 << 20
	publicCacheMaxPending = 32
)

// Runtime-local and lazy. No response data is written to the workspace store.
type publicCache struct {
	mu       sync.Mutex
	entries  map[publicReadKey]*publicEntry
	pending  map[publicReadKey]*publicFlight
	totals   domain.PublicCacheStats
	sequence uint64
	clock    func() time.Time
}

type publicEntry struct {
	value                             domain.FetchResult
	freshUntil, staleUntil, discardAt time.Time
	size                              int
	used                              uint64
}

type publicFlight struct {
	invalidated bool
	done        chan struct{}
	result      *publicEntry // Only a response approved for storage can be shared.
}

type publicReply struct {
	value    domain.FetchResult
	verified bool
}

type publicLoader func(map[string]string) (publicReply, error)

func (r *Runtime) PublicCacheStats() domain.PublicCacheStats {
	return r.publicReads.stats()
}

func (c *publicCache) now() time.Time {
	if c.clock != nil {
		return c.clock()
	}
	return time.Now()
}

func (c *publicCache) stats() domain.PublicCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire(c.now())
	result := c.totals
	result.Entries = len(c.entries)
	result.InFlight = len(c.pending)
	if result.Requests != 0 {
		result.HitRate = float64(result.Hits) / float64(result.Requests)
	}
	return result
}

func (c *publicCache) remove(key publicReadKey) {
	if old := c.entries[key]; old != nil {
		c.totals.StoredBytes -= old.size
		delete(c.entries, key)
	}
}

func (c *publicCache) expire(now time.Time) {
	for k, v := range c.entries {
		if !now.Before(v.discardAt) {
			c.remove(k)
		}
	}
}

func (c *publicCache) put(key publicReadKey, entry *publicEntry) {
	c.remove(key)
	if c.entries == nil {
		c.entries = make(map[publicReadKey]*publicEntry)
	}
	for len(c.entries) >= publicCacheMaxEntries || c.totals.StoredBytes+entry.size > publicCacheMaxBytes {
		var oldest *publicEntry
		var victim publicReadKey
		for k, v := range c.entries {
			if oldest == nil || v.used < oldest.used {
				oldest = v
				victim = k
			}
		}
		if oldest == nil {
			return
		}
		c.remove(victim)
		c.totals.Evictions++
	}
	c.sequence++
	entry.used = c.sequence
	c.entries[key] = entry
	c.totals.StoredBytes += entry.size
}

type publicReadKey struct {
	origin  [32]byte
	variant [32]byte
}

func publicKey(partition [32]byte, address string, limit int) publicReadKey {
	// Different read bounds must never let a short read poison a longer one.
	origin, _ := domain.CanonicalOrigin(address)
	return publicReadKey{
		origin:  sha256.Sum256([]byte(origin)),
		variant: sha256.Sum256(fmt.Appendf(nil, "%x:%d:%s", partition, limit, address)),
	}
}

// Successful writes can invalidate related representations as well as the
// target. Retire all variants on that origin, including pending old reads.
func (c *publicCache) invalidateOrigin(address string) {
	origin, err := domain.CanonicalOrigin(address)
	if err != nil {
		return
	}
	digest := sha256.Sum256([]byte(origin))
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.entries {
		if k.origin == digest {
			c.remove(k)
		}
	}
	for k, f := range c.pending {
		if k.origin == digest {
			f.invalidated = true
		}
	}
}

func copyPublicRead(value domain.FetchResult) domain.FetchResult {
	value.Headers = maps.Clone(value.Headers)
	if value.EncodedBytes != nil {
		value.EncodedBytes = new(*value.EncodedBytes)
	}
	return value
}

func (c *publicCache) reuse(entry *publicEntry, status string) domain.FetchResult {
	c.sequence++
	entry.used = c.sequence
	out := copyPublicRead(entry.value)
	out.CacheStatus = status
	if out.EncodedBytes != nil {
		out.SavedBytes = *out.EncodedBytes
		c.totals.SavedBytes += out.SavedBytes
	} else {
		c.totals.UnknownSavings++
	}
	out.EncodedBytes = new(int64(0))
	return out
}

// A waiter never receives another caller's error, partial body, or private
// response. When admission fails, it performs its own independent anonymous GET.
func (c *publicCache) read(ctx context.Context, key publicReadKey, load publicLoader) (domain.FetchResult, error) {
	if err := ctx.Err(); err != nil {
		return domain.FetchResult{}, err
	}
	c.mu.Lock()
	c.totals.Requests++
	now := c.now()
	c.expire(now)
	old := c.entries[key]
	if old != nil && now.Before(old.freshUntil) {
		c.totals.Hits++
		out := c.reuse(old, "hit")
		c.mu.Unlock()
		return out, nil
	}
	if pending := c.pending[key]; pending != nil {
		if pending.invalidated {
			c.mu.Unlock()
			return c.bypass(ctx, load)
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			c.mu.Lock()
			c.totals.Errors++
			c.mu.Unlock()
			return domain.FetchResult{}, ctx.Err()
		case <-pending.done:
		}
		c.mu.Lock()
		if e := pending.result; e != nil && e == c.entries[key] && c.now().Before(e.freshUntil) && ctx.Err() == nil {
			c.totals.Coalesced++
			out := c.reuse(e, "coalesced")
			c.mu.Unlock()
			return out, nil
		}
		c.mu.Unlock()
		return c.bypass(ctx, load)
	}
	if len(c.pending) >= publicCacheMaxPending {
		c.mu.Unlock()
		return c.bypass(ctx, load)
	}
	flight := &publicFlight{done: make(chan struct{})}
	if c.pending == nil {
		c.pending = make(map[publicReadKey]*publicFlight)
	}
	c.pending[key] = flight
	c.mu.Unlock()

	var conditional map[string]string
	if old != nil {
		if tag := old.value.Headers["etag"]; tag != "" {
			conditional = map[string]string{"If-None-Match": tag}
		} else if t := old.value.Headers["last-modified"]; t != "" {
			conditional = map[string]string{"If-Modified-Since": t}
		}
	}
	reply, err := load(conditional)
	// Evaluate potentially large response bodies without blocking unrelated
	// lookups, memory accounting or readers on another origin.
	received := c.now()
	var candidate *publicEntry
	if err == nil && reply.verified {
		switch reply.value.Status {
		case 200:
			candidate = newPublicEntry(reply.value, now, received)
		case 304:
			if old != nil && conditional != nil {
				candidate = renewPublic(old, reply.value, now, received)
			}
		case 500, 502, 503, 504:
			reply.verified = !looksLikeInterstitial(reply.value.Body)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	defer func() { delete(c.pending, key); close(flight.done) }()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		c.totals.Errors++
		return domain.FetchResult{}, err
	}
	answer := reply.value
	if flight.invalidated {
		candidate = nil
	}
	if old != nil && old == c.entries[key] && reply.verified && received.Before(old.discardAt) {
		switch answer.Status {
		case http.StatusNotModified:
			if candidate != nil {
				c.put(key, candidate)
				flight.result = candidate
				c.totals.Revalidated++
				result := c.reuse(candidate, "revalidated")
				result.NetworkStatus = http.StatusNotModified
				return result, nil
			}
		case 500, 502, 503, 504:
			if received.Before(old.staleUntil) {
				c.totals.Stale++
				// This request downloaded a failure response. Keep its observed
				// payload size and never claim the stale body's size as a saving.
				result := copyPublicRead(old.value)
				result.CacheStatus = "stale-if-error"
				result.NetworkStatus = answer.Status
				result.EncodedBytes = answer.EncodedBytes
				return result, nil
			}
		}
	}
	c.remove(key)
	if answer.Status == http.StatusNotModified {
		c.totals.Errors++
		return domain.FetchResult{}, failure("fetch_failed", "A public response could not be revalidated.")
	}
	if candidate != nil {
		c.put(key, candidate)
		flight.result = candidate
		c.totals.Misses++
		answer.CacheStatus = "miss"
		return answer, nil
	}
	c.totals.Bypassed++
	answer.CacheStatus = "bypass"
	return answer, nil
}

func (c *publicCache) bypass(ctx context.Context, load publicLoader) (domain.FetchResult, error) {
	var reply publicReply
	err := ctx.Err()
	if err == nil {
		reply, err = load(nil)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		c.totals.Errors++
		return domain.FetchResult{}, err
	}
	c.totals.Bypassed++
	reply.value.CacheStatus = "bypass"
	return reply.value, nil
}

// Only numeric, unambiguous directives are supported. Prefer bypass over
// treating an unknown lifetime, private response or invalid Age as fresh.
func publicLifetime(headers map[string]string, requested, received time.Time) (fresh, stale time.Time, ok bool) {
	cc := headers["cache-control"]
	if !explicitlyPublicCacheControl(cc) {
		return
	}
	var maxAge, staleSeconds int64
	var hasAge, hasStale, mustValidate bool
	for raw := range strings.SplitSeq(strings.ToLower(cc), ",") {
		name, value, hasValue := strings.Cut(strings.TrimSpace(raw), "=")
		switch strings.TrimSpace(name) {
		case "public", "immutable", "no-transform":
			if hasValue {
				return
			}
		case "no-cache", "private", "no-store", "s-maxage":
			return
		case "proxy-revalidate", "must-revalidate":
			if hasValue {
				return
			}
			mustValidate = true
		case "max-age", "stale-if-error":
			seconds, err := strconv.ParseUint(strings.TrimSpace(value), 10, 31)
			if err != nil || !hasValue {
				return
			}
			if strings.TrimSpace(name) == "max-age" {
				if hasAge {
					return
				}
				hasAge = true
				maxAge = int64(seconds)
			} else {
				if hasStale {
					return
				}
				hasStale = true
				staleSeconds = int64(seconds)
			}
		default:
			return
		}
	}
	if !hasAge {
		return
	}
	age := received.Sub(requested)
	if a, found := headers["age"]; found {
		n, err := strconv.ParseUint(a, 10, 31)
		if err != nil {
			return
		}
		age += time.Duration(n) * time.Second
	}
	if d, found := headers["date"]; found {
		stamp, err := http.ParseTime(d)
		if err != nil {
			return
		}
		age = max(age, received.Sub(stamp))
	}
	fresh = received.Add(time.Duration(min(maxAge, 3600))*time.Second - age)
	stale = fresh
	if !mustValidate {
		stale = fresh.Add(time.Duration(min(staleSeconds, 300)) * time.Second)
	}
	return fresh, stale, true
}

// A public cache directive alone does not make an interstitial reusable.
// Explicit server signals, response metadata and transport checks are also required.
func looksLikeInterstitial(body string) bool {
	text := strings.ToLower(body)
	for _, marker := range []string{"captcha", "cf-chl-", "challenge-platform", "verify you are", "verify that you", "just a moment", "access denied", "unusual traffic", "checking your browser", "password", "security check", "verify you're human", "authentication required", "<form", "cloudflare challenge", "robot check"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func newPublicEntry(value domain.FetchResult, requested, received time.Time) *publicEntry {
	if value.Status != 200 || value.Truncated || value.Bytes < 1 || value.Bytes > publicCacheMaxBody || value.Bytes != len(value.Body) {
		return nil
	}
	h := value.Headers
	mt, params, err := mime.ParseMediaType(h["content-type"])
	if err != nil || (mt != "text/plain" && mt != "text/html" && mt != "application/json") ||
		(params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		return nil
	}
	if vary, present := h["vary"]; present && !strings.EqualFold(strings.TrimSpace(vary), "accept-encoding") {
		return nil
	}
	if len(h) > 16 || len(h["etag"]) > 512 || len(h["last-modified"]) > 64 {
		return nil
	}
	for k, v := range h {
		if len(v) > 2048 || strings.ContainsAny(v, "\r\n\x00") {
			return nil
		}
		switch k {
		case "content-type", "cache-control", "age", "date", "vary", "etag", "last-modified", "content-length", "content-encoding", "expires":
		default:
			return nil
		}
	}
	if tag, found := h["etag"]; found {
		opaque := strings.TrimPrefix(tag, "W/")
		if len(opaque) < 2 || opaque[0] != '"' || opaque[len(opaque)-1] != '"' || strings.ContainsAny(opaque[1:len(opaque)-1], "\" \t") {
			return nil
		}
	}
	if d, found := h["last-modified"]; found {
		if _, err := http.ParseTime(d); err != nil {
			return nil
		}
	}
	fresh, stale, ok := publicLifetime(h, requested, received)
	if !ok || looksLikeInterstitial(value.Body) {
		return nil
	}
	discard := stale
	if h["etag"] != "" || h["last-modified"] != "" {
		discard = maxTime(discard, received.Add(time.Hour))
	}
	if !received.Before(discard) {
		return nil
	}
	size := len(value.URL) + len(value.Body)
	for k, v := range h {
		size += len(k) + len(v)
	}
	return &publicEntry{value: copyPublicRead(value), freshUntil: fresh, staleUntil: stale, discardAt: discard, size: size}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func renewPublic(old *publicEntry, response domain.FetchResult, requested, received time.Time) *publicEntry {
	if response.Truncated || response.Body != "" {
		return nil
	}
	value := copyPublicRead(old.value)
	delete(value.Headers, "age")
	delete(value.Headers, "date")
	for k, v := range response.Headers {
		switch k {
		case "cache-control", "date", "age", "expires", "vary":
		case "etag", "content-encoding", "content-type", "last-modified":
			if value.Headers[k] != v {
				return nil
			}
		case "content-length":
			continue
		default:
			return nil
		}
		value.Headers[k] = v
	}
	return newPublicEntry(value, requested, received)
}
