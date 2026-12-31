package browser

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"aperture/internal/domain"
)

// Fetch performs a same-origin fetch inside the running page. No new document
// is parsed or painted; the profile's network stack, cookies and TLS identity
// remain authoritative. Only GET/POST are exposed and response bytes are capped.
func (r *Runtime) Fetch(ctx context.Context, id string, in domain.FetchInput) (domain.FetchResult, error) {
	s, err := r.get(id)
	if err != nil {
		return domain.FetchResult{}, err
	}
	p, err := s.current("")
	if err != nil {
		return domain.FetchResult{}, err
	}
	if err = s.allowsURL(in.URL); err != nil {
		return domain.FetchResult{}, err
	}
	info, err := p.page.Context(ctx).Info()
	if err != nil || info == nil {
		return domain.FetchResult{}, inspectionError(ctx, err)
	}
	target, err := url.Parse(in.URL)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		return domain.FetchResult{}, failure("invalid_url", "Fetch requires an absolute HTTP(S) URL.")
	}
	current, err := url.Parse(info.URL)
	if err != nil || current.Host == "" || !strings.EqualFold(current.Scheme, target.Scheme) || !strings.EqualFold(current.Host, target.Host) {
		return domain.FetchResult{}, failure("fetch_not_same_origin", "Fetch is restricted to the current page origin.")
	}
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = "GET"
	}
	if method != "GET" && method != "POST" {
		return domain.FetchResult{}, failure("invalid_action", "Fetch supports GET and POST only.")
	}
	timeout := 15000
	if in.TimeoutMS != nil {
		timeout = *in.TimeoutMS
	}
	if timeout < 100 || timeout > 60000 {
		return domain.FetchResult{}, failure("validation_error", "Fetch timeoutMs must be 100..60000.")
	}
	maxBytes := 262144
	if in.MaxBytes != nil {
		maxBytes = *in.MaxBytes
	}
	if maxBytes < 1 || maxBytes > 4<<20 {
		return domain.FetchResult{}, failure("validation_error", "Fetch maxBytes must be 1..4194304.")
	}
	if len(in.Body) > 1<<20 || len(in.Headers) > 32 {
		return domain.FetchResult{}, failure("validation_error", "Fetch body or headers exceed the bounded limit.")
	}
	if in.Cache != "" {
		if in.Cache != "public" || method != "GET" || len(in.Headers) != 0 || in.Body != "" || in.Partition == ([32]byte{}) {
			return domain.FetchResult{}, failure("validation_error", "Public caching requires an anonymous GET without headers or a body.")
		}
		return r.fetchPublic(ctx, s, p, in, maxBytes, timeout)
	}
	headers := map[string]string{}
	for k, v := range in.Headers {
		lower := strings.ToLower(strings.TrimSpace(k))
		if lower == "" || lower == "cookie" || lower == "host" || lower == "content-length" || strings.ContainsAny(k, "\r\n") || strings.ContainsAny(v, "\r\n") || len(k) > 128 || len(v) > 2048 {
			return domain.FetchResult{}, failure("validation_error", "Fetch headers contain a disallowed or invalid field.")
		}
		headers[k] = v
	}
	headersJSON, _ := json.Marshal(headers)
	args := []any{in.URL, method, string(headersJSON), in.Body, maxBytes, timeout}
	started := time.Now()
	script := `async function(url, method, headersJSON, body, maxBytes, timeout) {
		const controller = new AbortController();
		const timer = setTimeout(() => controller.abort(), timeout);
		try {
			const init = {method, headers: JSON.parse(headersJSON), credentials: "include", signal: controller.signal};
			if (method === "POST") init.body = body;
			const response = await fetch(url, init);
			const {text,truncated} = await (` + boundedFetchBody + `)(response,maxBytes,false);
			const out = {};
			response.headers.forEach((value, key) => out[key] = value);
			return JSON.stringify({ok:true, status:response.status, headers:out, body:text, truncated});
		} catch (e) {
			return JSON.stringify({ok:false, error:String(e && e.message || e)});
		} finally { clearTimeout(timer); controller.abort(); }
	}`
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout+500)*time.Millisecond)
	defer cancel()
	if method == "POST" {
		// A server can commit a change and then disconnect before the body
		// arrives. Retire previous results and reads racing this dispatch,
		// even if the outcome is uncertain. Never repeat the write.
		r.publicReads.invalidateOrigin(in.URL)
		defer r.publicReads.invalidateOrigin(in.URL)
	}
	value, err := p.page.Context(callCtx).Timeout(time.Duration(timeout+400)*time.Millisecond).Eval(script, args...)
	if err != nil {
		if callCtx.Err() != nil {
			return domain.FetchResult{}, failure("browser_timeout", "Session fetch exceeded its timeout.")
		}
		return domain.FetchResult{}, inspectionError(ctx, err)
	}
	var raw struct {
		OK        bool              `json:"ok"`
		Status    int               `json:"status"`
		Headers   map[string]string `json:"headers"`
		Body      string            `json:"body"`
		Truncated bool              `json:"truncated"`
		Error     string            `json:"error"`
	}
	if err := json.Unmarshal([]byte(value.Value.Str()), &raw); err != nil {
		return domain.FetchResult{}, failure("serialization_error", "Fetch response was not valid JSON.")
	}
	if !raw.OK {
		return domain.FetchResult{}, failure("fetch_failed", "Session fetch failed: "+raw.Error)
	}
	body := raw.Body
	if len(body) > maxBytes {
		body = body[:maxBytes]
		for len(body) > 0 && !utf8.ValidString(body) {
			body = body[:len(body)-1]
		}
		raw.Truncated = true
	}
	result := domain.FetchResult{URL: in.URL, Status: raw.Status, Headers: raw.Headers, Body: body, Bytes: len(body), Truncated: raw.Truncated, DurationMS: int(time.Since(started).Milliseconds())}
	measureFetch(&result)
	return result, nil
}

// EncodedBytes describes the complete declared encoded payload, excluding
// headers. It does not establish whether the browser contacted the server.
func measureFetch(result *domain.FetchResult) {
	if raw, exists := result.Headers["content-encoding"]; !exists {
		result.ContentEncoding = "identity"
	} else {
		switch value := strings.ToLower(strings.TrimSpace(raw)); value {
		case "gzip", "br", "deflate", "zstd", "identity":
			result.ContentEncoding = value
		default:
			result.ContentEncoding = "unknown"
		}
	}
	if n, err := strconv.ParseUint(result.Headers["content-length"], 10, 53); err == nil && !result.Truncated && result.Status != 304 && result.Status != 204 && result.Status != 205 {
		result.EncodedBytes = new(int64(n))
	}
}

// Read at most the requested decoded prefix plus a browser-owned stream
// chunk. A partial trailing code point stays in the decoder on cancellation.
const boundedFetchBody = `async function(response,limit,strict) {
    const reader = response.body?.getReader();
    const decoder = new TextDecoder("utf-8", {fatal:strict});
    let remaining = limit, text = "", truncated = false;
    if (reader) {
      try {
        for (;;) {
          const {done, value} = await reader.read();
          if (done) { text += decoder.decode(); break; }
          const part = value.subarray(0, remaining);
          text += decoder.decode(part, {stream:true});
          remaining -= part.length;
          if (part.length !== value.length) { truncated = true; break; }
        }
      } finally {
        // Do not wait on an unbounded stream to cancel before the outer abort.
        reader.cancel().catch(() => {});
        reader.releaseLock();
      }
    }
    return {text,truncated};
}`
