package store_test

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"path/filepath"
	"testing"
)

func TestAttentionSourcesExcludeReconciledOperationEvidence(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	op := domain.Operation{ID: "resolved", Type: "session.evaluate", Status: "uncertain", Detail: new("No receipt")}
	if err := s.Set("operation", op.ID, op, nil); err != nil {
		t.Fatal(err)
	}
	record := domain.Reconciliation{ID: "decision", ItemID: "operation:" + op.ID, Kind: "operation", TargetID: op.ID, Revision: domain.AttentionEvidenceRevision(op)}
	if err := s.Set("reconciliation", record.ID, record, nil); err != nil {
		t.Fatal(err)
	}
	sources, err := s.AttentionSources()
	if err != nil {
		t.Fatal(err)
	}
	if len(sources.Operations) != 0 {
		t.Fatal("poll query loaded reconciled operation")
	}
	op.Detail = new("New receipt")
	if err := s.Set("operation", op.ID, op, nil); err != nil {
		t.Fatal(err)
	}
	sources, err = s.AttentionSources()
	if err != nil {
		t.Fatal(err)
	}
	if len(sources.Operations) != 1 {
		t.Fatal("new evidence stayed hidden")
	}
}
