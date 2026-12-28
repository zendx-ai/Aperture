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

func TestInterruptedReadCommandOnlyClassifiesItsOwnCancellation(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		abort      bool
		err        error
		status     int
	}{
		{"abandoned list", `{"type":"task.list","omitState":true}`, true, context.Canceled, 408},
		{"desktop account search", `{"type":"account.find","input":{"query":"Editorial"},"omitState":true}`, true, context.Canceled, 408},
		{"closed account panel", `{"type":"account.list","profileId":"example","omitState":true}`, true, context.Canceled, 408},
		{"account list still open", `{"type":"account.list","profileId":"example"}`, false, context.Canceled, 500},
		{"unrelated lookup error", `{"type":"account.find","input":{"query":"Editorial"}}`, true, sql.ErrConnDone, 500},
		{"account edit", `{"type":"account.save","profileId":"example","input":{"platform":"Editorial","username":"writer"}}`, true, context.Canceled, 500},
		{"live caller", `{"type":"task.list"}`, false, context.Canceled, 500},
		{"independent failure", `{"type":"task.list"}`, true, sql.ErrConnDone, 500},
		{"mutation", `{"type":"session.quick"}`, true, context.Canceled, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := New(&statusWorkspace{err: tc.err}, Options{DataDir: privateTempDir(t)})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1/api/command", strings.NewReader(tc.body))
			req.AddCookie(&http.Cookie{Name: "aperture_ui", Value: s.uiToken})
			if tc.abort {
				cancel()
			}
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != tc.status || strings.Contains(rec.Body.String(), "STATE_INTERRUPTED") != (tc.status == 408) {
				t.Fatalf("wanted status %d, got %d %s", tc.status, rec.Code, rec.Body.String())
			}
		})
	}
}
