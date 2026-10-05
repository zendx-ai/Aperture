//go:build darwin && !ios

package desktop

import "testing"

func TestNativeShellNavigationBoundary(t *testing.T) {
	const origin = "http://127.0.0.1:4318"
	for _, value := range []string{origin, origin + "/", origin + "/#tasks", origin + "/index.html"} {
		if !nativeNavigationAllows(value, origin) {
			t.Errorf("trusted shell refused: %s", value)
		}
	}
	for _, value := range []string{"https://example.com", origin + "/lab", origin + "/lab/posts", origin + "/api/state", "http://127.0.0.1:4319/", "http://localhost:4318/", "http://user:secret@127.0.0.1:4318/", "file:///etc/passwd", "javascript:alert(1)", "data:text/html,content", "about:blank", "http://127.0.0.1:4318.evil.test/", origin + "/%2e%2e/lab"} {
		if nativeNavigationAllows(value, origin) {
			t.Errorf("untrusted document allowed: %s", value)
		}
	}
}

func TestNativeDownloadBoundary(t *testing.T) {
	const origin = "http://127.0.0.1:4318"
	for _, value := range []string{origin + "/api/artifacts/a/file", "blob:" + origin + "/1234"} {
		if !nativeDownloadAllows(value, origin) {
			t.Errorf("export refused: %s", value)
		}
	}
	for _, value := range []string{origin + "/lab", origin + "/api/state", origin + "/api/artifacts/a", origin + "/api/artifacts/a/b/file", origin + "/api/artifacts/a/file?extra=1", origin + "/file", "blob:https://evil.test/1234", "https://evil.test/api/artifacts/a/file", "file:///etc/passwd"} {
		if nativeDownloadAllows(value, origin) {
			t.Errorf("unsafe download accepted: %s", value)
		}
	}
}
