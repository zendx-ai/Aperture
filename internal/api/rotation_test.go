package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/api/apitest"
)

type drainingWorkspace struct {
	fakeWorkspace
	entered chan struct{}
	release chan struct{}
}

type serialDrainWorkspace struct {
	fakeWorkspace
	entered chan int
	release chan struct{}
	calls   atomic.Int32
}

func (w *serialDrainWorkspace) RevokeCredential(ctx context.Context, _ string) error {
	w.entered <- int(w.calls.Add(1))
	select {
	case <-w.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestConcurrentRotationsSerializeUntilCredentialDrainCompletes(t *testing.T) {
	dir := privateTempDir(t)
	workspace := &serialDrainWorkspace{entered: make(chan int, 2), release: make(chan struct{}, 2)}
	service, err := New(workspace, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	defer close(workspace.release)
	cookie := bootstrapUI(t, service, server.URL)
	type result struct {
		token string
		err   error
	}
	rotate := func() <-chan result {
		done := make(chan result, 1)
		go func() {
			request, _ := http.NewRequest("POST", server.URL+"/api/connection/tokens/default/rotate", nil)
			request.AddCookie(cookie)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				done <- result{err: err}
				return
			}
			defer response.Body.Close()
			var body struct{ Token string }
			err = json.NewDecoder(response.Body).Decode(&body)
			done <- result{token: body.Token, err: err}
		}()
		return done
	}
	first := rotate()
	select {
	case <-workspace.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("first rotation did not enter drain")
	}
	second := rotate()
	select {
	case <-workspace.entered:
		t.Fatal("second rotation entered drain before the first completed")
	case <-time.After(100 * time.Millisecond):
	}
	workspace.release <- struct{}{}
	select {
	case <-workspace.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("second rotation did not enter drain")
	}
	workspace.release <- struct{}{}
	for i, done := range []<-chan result{first, second} {
		var rotated result
		select {
		case rotated = <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("rotation did not finish")
		}
		if rotated.err != nil || rotated.token == "" {
			t.Fatalf("rotation %d: %+v", i, rotated)
		}
		request, _ := http.NewRequest("GET", server.URL+"/api/state", nil)
		request.Header.Set("Authorization", "Bearer "+rotated.token)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		want := http.StatusUnauthorized
		if i == 1 {
			want = http.StatusOK
		}
		if response.StatusCode != want {
			t.Fatalf("rotation %d secret returned status %d, want %d", i, response.StatusCode, want)
		}
	}
}

type failedDrainWorkspace struct{ fakeWorkspace }

func (w *failedDrainWorkspace) RevokeCredential(context.Context, string) error {
	return tokenProblem{"revocation_pending", "Credential revoked; browser work is still draining.", 503}
}

func TestFailedCredentialDrainKeepsTokenRevoked(t *testing.T) {
	dir := privateTempDir(t)
	service, err := New(&failedDrainWorkspace{}, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	secret := apitest.GeneratedToken(t, dir)
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapUI(t, service, server.URL)
	request, _ := http.NewRequest("POST", server.URL+"/api/connection/tokens/default/rotate", nil)
	request.AddCookie(cookie)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 503 {
		t.Fatalf("failed drain: %d", response.StatusCode)
	}
	request, _ = http.NewRequest("GET", server.URL+"/api/state", nil)
	request.Header.Set("Authorization", "Bearer "+secret)
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatal("failed drain re-enabled the old credential")
	}
}

func (w *drainingWorkspace) RevokeCredential(context.Context, string) error {
	close(w.entered)
	<-w.release
	return nil
}

func TestRotationDoesNotBlockOtherCredentialAuthentication(t *testing.T) {
	dir := privateTempDir(t)
	workspace := &drainingWorkspace{entered: make(chan struct{}), release: make(chan struct{})}
	service, err := New(workspace, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	defer close(workspace.release)
	cookie := bootstrapUI(t, service, server.URL)
	create, _ := http.NewRequest("POST", server.URL+"/api/connection/tokens", strings.NewReader(`{"name":"Independent reader","scope":"read"}`))
	create.AddCookie(cookie)
	response, err := http.DefaultClient.Do(create)
	if err != nil {
		t.Fatal(err)
	}
	var created struct{ Token string }
	err = json.NewDecoder(response.Body).Decode(&created)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || created.Token == "" {
		t.Fatalf("create: %v %#v", err, created)
	}
	secret := apitest.GeneratedToken(t, dir)
	rotate, _ := http.NewRequest("POST", server.URL+"/api/connection/tokens/default/rotate", nil)
	rotate.AddCookie(cookie)
	rotated := make(chan error, 1)
	go func() {
		response, err := http.DefaultClient.Do(rotate)
		if err == nil {
			response.Body.Close()
		}
		rotated <- err
	}()
	select {
	case <-workspace.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("rotation did not enter credential drain")
	}
	for _, test := range []struct {
		token string
		want  int
	}{{created.Token, 200}, {string(secret), 401}} {
		request, _ := http.NewRequest("GET", server.URL+"/api/state", nil)
		request.Header.Set("Authorization", "Bearer "+test.token)
		status := make(chan int, 1)
		go func() {
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				status <- 0
				return
			}
			response.Body.Close()
			status <- response.StatusCode
		}()
		select {
		case got := <-status:
			if got != test.want {
				t.Fatalf("authentication during drain: %d, want %d", got, test.want)
			}
		case <-time.After(time.Second):
			t.Fatal("credential draining blocked authentication")
		}
	}
	select {
	case err := <-rotated:
		t.Fatalf("rotation returned before drain completed: %v", err)
	default:
	}
}
