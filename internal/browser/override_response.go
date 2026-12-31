package browser

import (
	"encoding/base64"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

// Require a positive offer on every response. Loading an arbitrary site or
// merely knowing its URL never gives a controller permission to replace it.
func offeredResponse(e *proto.FetchRequestPaused, kind string) (int, bool) {
	if e.ResponseStatusCode == nil || *e.ResponseStatusCode != 200 || e.ResponseErrorReason != "" || e.Request == nil || e.Request.Method != "GET" {
		return 0, false
	}
	for k := range e.Request.Headers {
		switch strings.ToLower(k) {
		case "cookie", "authorization", "proxy-authorization", "range":
			return 0, false
		}
	}
	h := make(http.Header)
	for _, v := range e.ResponseHeaders {
		if v == nil {
			return 0, false
		}
		switch strings.ToLower(v.Name) {
		case "content-disposition", "content-encoding", "content-range", "transfer-encoding", "set-cookie", "set-cookie2", "www-authenticate", "proxy-authenticate", "content-md5", "digest", "content-digest", "repr-digest", "signature", "signature-input":
			return 0, false
		}
		h.Add(v.Name, v.Value)
	}
	for _, key := range []string{"X-Aperture-Overrides", "Content-Type", "Content-Length"} {
		if len(h.Values(key)) != 1 {
			return 0, false
		}
	}
	if h.Get("X-Aperture-Overrides") != "allow" {
		return 0, false
	}
	private := false
	for _, line := range h.Values("Cache-Control") {
		for field := range strings.SplitSeq(line, ",") {
			if strings.EqualFold(strings.TrimSpace(field), "no-store") {
				private = true
			}
		}
	}
	if !private {
		return 0, false
	}
	size, err := strconv.Atoi(h.Get("Content-Length"))
	if err != nil || size < 1 || size > domain.MaxOverrideBytes {
		return 0, false
	}
	media, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") {
		return 0, false
	}
	return size, kind == "document" && media == "text/html" || kind == "script" && (media == "text/javascript" || media == "application/javascript")
}

func offeredURL(origin, raw string) bool {
	if len(raw) > 2000 || raw != domain.PublicURL(raw) || !strings.HasPrefix(raw, origin+"/") || strings.ContainsAny(raw, "?#") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return false
	}
	actual, err := domain.CanonicalOrigin(raw)
	return err == nil && actual == origin
}

func (s *running) offeredBody(c targetSession, e *proto.FetchRequestPaused, kind string) *string {
	size, ok := offeredResponse(e, kind)
	if !ok {
		return nil
	}
	reply, err := (proto.FetchGetResponseBody{RequestID: e.RequestID}).Call(c)
	if err != nil || reply == nil {
		return nil
	}
	body := reply.Body
	if reply.Base64Encoded {
		raw, err := base64.StdEncoding.DecodeString(body)
		if err != nil {
			return nil
		}
		body = string(raw)
	}
	if len(body) != size || !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return nil
	}
	return &body
}

// Preserve the site's original policies, including CSP, CORS and MIME type.
// Do not reuse the original validators or a stale Content-Length.
func replacementHeaders(headers []*proto.FetchHeaderEntry, size int) []*proto.FetchHeaderEntry {
	out := make([]*proto.FetchHeaderEntry, 0, len(headers)+1)
	for _, v := range headers {
		switch strings.ToLower(v.Name) {
		case "content-length", "etag", "last-modified", "connection", "keep-alive", "trailer":
			continue
		}
		out = append(out, v)
	}
	return append(out, &proto.FetchHeaderEntry{Name: "Content-Length", Value: strconv.Itoa(size)})
}

// The coordinator sees the committed document origin before its script
// requests. Check that scope before admission, including the overload path.
// An unrelated embed may neither inherit an edit nor invalidate one.
func (s *running) offerFrame(id proto.TargetSessionID, e *proto.FetchRequestPaused) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.targetSessions[id]
	return t != nil && t.included && t.info != nil && t.info.Type == "page" && string(t.info.TargetID) == string(e.FrameID) &&
		(e.ResourceType == proto.NetworkResourceTypeDocument || e.ResourceType == proto.NetworkResourceTypeScript && t.offersScripts)
}

func (s *running) offeredOverride(c targetSession, e *proto.FetchRequestPaused, epoch uint64) *overrideSource {
	loading := s.currentLoading()
	if loading == nil {
		return nil
	}
	p := loading.overrides
	if p == nil || e.Request == nil || e.Request.Method != "GET" || !offeredURL(p.origin, e.Request.URL) || s.allowsURL(e.Request.URL) != nil {
		return nil
	}
	if !s.offerFrame(c.id, e) {
		return nil
	}
	kind := strings.ToLower(string(e.ResourceType))
	// An unrelated document including a script neither opts into an edit
	// nor withdraws the original site's offer.
	if kind == "script" {
		tree, err := (proto.PageGetFrameTree{}).Call(c)
		if err != nil || tree == nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil {
			return nil
		}
		frame := tree.FrameTree.Frame
		actual, err := domain.CanonicalOrigin(frame.SecurityOrigin)
		if err != nil || actual != p.origin || frame.ID != e.FrameID {
			return nil
		}
	}
	body := s.offeredBody(c, e, kind)
	return p.observe(epoch, kind, e.Request.URL, body)
}
