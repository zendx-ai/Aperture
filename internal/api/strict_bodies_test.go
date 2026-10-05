package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAuxiliaryRoutesRejectTrailingJSONBeforeSideEffects(t *testing.T) {
	var opened atomic.Int32
	service, err := New(&fakeWorkspace{}, Options{DataDir: privateTempDir(t), OpenExternal: func(string) error { opened.Add(1); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapUI(t, service, server.URL)
	for _, test := range []struct{ path, body, code string }{
		{"/api/open-external", `{"url":"https://example.test"}`, "INVALID_URL"},
		{"/lab/posts", `{"id":"a9608b8f-2b51-4fb7-95a9-84c41de90f4e","title":"A note","body":"Retained only on valid input"}`, "INVALID_POST"},
	} {
		for _, trailing := range []string{" {}", " trailing"} {
			request, _ := http.NewRequest("POST", server.URL+test.path, strings.NewReader(test.body+trailing))
			request.AddCookie(cookie)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			var body struct{ Error struct{ Code string } }
			err = json.NewDecoder(response.Body).Decode(&body)
			response.Body.Close()
			if err != nil || response.StatusCode != 400 || body.Error.Code != test.code {
				t.Errorf("%s: status=%d error=%v body=%+v", test.path, response.StatusCode, err, body)
			}
		}
	}
	if opened.Load() != 0 {
		t.Error("invalid JSON opened an external browser")
	}
	response, err := http.Get(server.URL + "/lab/posts")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var body struct{ Posts []practicePost }
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Posts) != 0 {
		t.Fatal("invalid JSON persisted a practice note")
	}
}
