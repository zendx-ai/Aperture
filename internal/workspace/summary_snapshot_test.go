package workspace_test

import (
	"context"
	"testing"

	"aperture/internal/domain"
)

func TestSummaryCountsUseOneSnapshotDuringWrites(t *testing.T) {
	w, db, _ := summaryFixture(t, 0)
	done := make(chan error, 1)
	op := domain.Operation{ID: "changing", Status: "succeeded", CreatedAt: "2026-10-10T00:00:00.000Z"}
	go func() {
		for range 500 {
			if _, err := db.Exec("INSERT INTO operations(id,created_at,status,data) VALUES(?,?,?,?)", op.ID, op.CreatedAt, op.Status, string(raw(op))); err != nil {
				done <- err
				return
			}
			if _, err := db.Exec("DELETE FROM operations WHERE id=?", op.ID); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	var mismatch bool
	for range 500 {
		state, err := w.State(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if state.OperationCount != len(state.Operations) || state.OperationsOmitted != 0 {
			mismatch = true
			break
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if mismatch {
		t.Fatal("operation count and rows came from different snapshots")
	}
}
