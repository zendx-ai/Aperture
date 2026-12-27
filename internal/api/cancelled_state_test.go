package api

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aperture/internal/domain"
)

type interruptedState struct {
	fakeWorkspace
	cancel context.CancelFunc
}

func (f *interruptedState) StateFor(context.Context, domain.Principal) (domain.WorkspaceState, error) {
	if f.cancel != nil {
		f.cancel()
	}
	return domain.WorkspaceState{}, sql.ErrTxDone
}

func TestCancelledStateReadIsNotAnInternalError(t *testing.T) {
	for _, aborted := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		reader := &interruptedState{}
		want := 500
		if aborted {
			reader.cancel = cancel
			want = 408
		}
		s, err := New(reader, Options{DataDir: privateTempDir(t)})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(ctx, "GET", "http://127.0.0.1/api/state", nil)
		req.AddCookie(&http.Cookie{Name: "aperture_ui", Value: s.uiToken})
		r := httptest.NewRecorder()
		s.Handler().ServeHTTP(r, req)
		cancel()
		s.Close()
		if r.Code != want || strings.Contains(r.Body.String(), "sql:") {
			t.Fatalf("aborted %t: want %d got %d", aborted, want, r.Code)
		}
	}
}
