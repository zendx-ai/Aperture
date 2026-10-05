package workspace_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestRunExpiryNormalizesFieldsAndClampsHumanWait(t *testing.T) {
	for _, reason := range []string{"authority_expired", "attention_expired"} {
		t.Run(reason, func(t *testing.T) {
			dir := t.TempDir()
			w, err := workspace.New(dir, newFake())
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			stamp := func(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }
			begin := time.Now().Add(-72 * time.Hour)
			r := domain.Run{ID: "expiry", Epoch: 1, Status: "queued", Config: taskConfig("unused"), CreatedAt: stamp(begin), Progress: domain.RunProgress{Stage: "collecting"}, Result: domain.RunResult{Completeness: "unknown"}, Clocks: domain.RunClocks{AuthorizationExpiresAt: stamp(time.Now().Add(-time.Hour)), ActiveStartedAt: stamp(begin)}}
			if reason == "attention_expired" {
				r.Status = "waiting-human"
				r.SuspendedAt = stamp(begin)
				r.Clocks.AuthorizationExpiresAt = stamp(time.Now().Add(time.Hour))
				r.Attention = &domain.RunAttention{ID: "attention", CreatedAt: stamp(begin), Deadline: stamp(begin.Add(30 * time.Minute))}
			}
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("INSERT INTO documents(kind,id,data) VALUES('run',?,?)", r.ID, string(data)); err != nil {
				t.Fatal(err)
			}
			until := time.Now().Add(5 * time.Second)
			var got *domain.Run
			for time.Now().Before(until) {
				result, err := w.Execute(context.Background(), domain.Command{Type: "run.get", RunID: r.ID}, human)
				if err != nil {
					t.Fatal(err)
				}
				got = result.Data.Run
				if got.Status == "failed" {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if got.Status != "failed" || got.Progress.Stage != "failed" || got.Clocks.ActiveStartedAt != "" || got.SuspendedAt != "" || got.FinishedAt == "" || got.Result.Completeness != "partial" || got.Result.StopReason != reason {
				t.Errorf("expiry left contradictory fields: %+v", got)
			}
			if reason == "attention_expired" {
				if got.Clocks.HumanWaitMS != (30 * time.Minute).Milliseconds() {
					t.Errorf("human wait = %d, want 1800000", got.Clocks.HumanWaitMS)
				}
				if got.Attention.ResolvedAt != "" || got.Attention.ResolvedBy != "" {
					t.Error("expiry fabricated human resolution")
				}
				later := run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human).Data.Run
				if later.Clocks.HumanWaitMS != got.Clocks.HumanWaitMS {
					t.Error("human wait charged twice")
				}
			}
		})
	}
}
