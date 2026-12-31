package workspace

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/store"
)

var benchmarkState domain.WorkspaceState
var benchmarkSessions []domain.Session

// Only local engine metadata is available; any browser operation panics.
type stateMetadataRuntime struct{ domain.BrowserRuntime }

func (stateMetadataRuntime) Engines(context.Context) ([]domain.EngineStatus, error) {
	return []domain.EngineStatus{}, nil
}

func (stateMetadataRuntime) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return map[string]domain.EngineAvailability{}, nil
}

func syntheticStateWorkspace(tb testing.TB) *Workspace {
	tb.Helper()
	dir := tb.TempDir()
	st, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { st.Close() })
	err = st.Transaction(func(tx *store.Tx) error {
		for i := 0; i < 2000; i++ {
			s := domain.Session{ID: fmt.Sprintf("session-%04d", i), ProfileID: "synthetic", Status: "stopped"}
			if i < 5 {
				s.Status, s.CleanupPending = "crashed", true
			}
			if err := tx.SaveSession(s.ID, s.ProfileID, s.Status, s, new("")); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	return &Workspace{store: st, runtime: stateMetadataRuntime{}, callContext: context.Background(), dataDir: dir}
}

func BenchmarkStateStoredSessions(b *testing.B) {
	w := syntheticStateWorkspace(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		state, err := w.State(ctx)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkState = state
	}
}

func BenchmarkLimitSettledSessions(b *testing.B) {
	sessions := make([]domain.Session, 2000)
	for i := range sessions {
		sessions[i].Status = "stopped"
	}
	for i := 0; i < 5; i++ {
		sessions[len(sessions)-1-i].Status = "crashed"
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		benchmarkSessions = limitSettled(sessions, 100, func(s domain.Session) bool {
			return reserved(s) || s.Status == "crashed"
		})
	}
}

func TestLimitSettledPreservesOrderAndInput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input []int
		limit int
		want  []int
	}{
		{"nil", nil, 100, []int{}},
		{"empty", []int{}, 100, []int{}},
		{"mixed", []int{1, 2, 3, 4, 5, 6}, 1, []int{1, 2, 4, 6}},
		{"zero", []int{1, 2, 3, 4}, 0, []int{2, 4}},
		{"negative", []int{1, 2, 3, 4}, -1, []int{2, 4}},
		{"under-limit", []int{1, 3}, 100, []int{1, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := append([]int(nil), tc.input...)
			calls := 0
			got := limitSettled(tc.input, tc.limit, func(v int) bool { calls++; return v%2 == 0 })
			if !reflect.DeepEqual(got, tc.want) || calls != len(tc.input) {
				t.Fatalf("got %v (%d calls), want %v (%d calls)", got, calls, tc.want, len(tc.input))
			}
			if len(got) > 0 {
				got[0] = -99
			}
			for i := range tc.input {
				if tc.input[i] != before[i] {
					t.Fatal("modified input")
				}
			}
		})
	}
}

func TestStateStoredSessionsRetainsCleanupBeyondHistoryLimit(t *testing.T) {
	w := syntheticStateWorkspace(t)
	state, err := w.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Sessions) != 105 || state.Capacity.Reserved != 5 || len(state.Capacity.Holders) != 5 {
		t.Fatalf("lost history or cleanup holders: sessions=%d capacity=%+v", len(state.Sessions), state.Capacity)
	}
	for i, s := range state.Sessions {
		want := 1999 - i
		if i >= 100 {
			want = 104 - i
		}
		if s.ID != fmt.Sprintf("session-%04d", want) {
			t.Fatalf("session %d: %s", i, s.ID)
		}
	}
}
