package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"aperture/internal/domain"
)

func TestRetainedStateDifferential(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Old holders are interleaved with enough settled history to exceed the
	// window. SQL status deliberately disagrees: decoded data is authoritative.
	for i := 0; i < 430; i++ {
		raw := fmt.Sprintf(`{"id":"s-%03d","profileId":"profile","status":"stopped","owner":"agent","generation":%d,"pages":[{"id":"p-%d","url":"https://synthetic.invalid/"}],"allowedOrigins":["https://synthetic.invalid"],"identity":{"coverage":"synthetic"},"engine":"persona-chromium","engineVersion":"synthetic"}`, i, i, i)
		var session domain.Session
		if err := json.Unmarshal([]byte(raw), &session); err != nil {
			t.Fatal(err)
		}
		switch i % 7 {
		case 0:
			session.Status = "starting"
		case 1:
			session.Status = "running"
		case 2:
			session.CleanupPending = true
		case 3:
			session.Status = "crashed"
		case 4:
			session.Control = "attention"
		case 5:
			session.Control = "agent"
		}
		if err := s.SaveSession(session.ID, session.ProfileID, "stopped", session, new("private-lease")); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Set("profile", "profile", domain.Profile{ID: "profile", Engine: "persona-chromium"}, nil); err != nil {
		t.Fatal(err)
	}
	full, err := s.ReadState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	window, err := s.ReadWorkspaceState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.Session{}
	holders := []domain.Session{}
	settled := 0
	for _, session := range full.Data.Sessions {
		if session.ReservesSlot() {
			holders = append(holders, session)
		}
		if session.ReservesSlot() || session.Status == "crashed" {
			want = append(want, session)
		} else if settled < 100 {
			want = append(want, session)
			settled++
		}
	}
	if !reflect.DeepEqual(window.Data.Sessions, want) {
		t.Fatal("retained sessions differ from full-history selection")
	}
	window.Data.Sessions = full.Data.Sessions
	if !reflect.DeepEqual(window, full) {
		t.Fatal("non-session state or attention changed")
	}
	_, got, err := s.ReadAdmission(t.Context(), domain.WorkspaceSettings{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, holders) {
		t.Fatal("admission lost or changed reservation records")
	}
	var history []domain.Session
	if err := s.Sessions(&history); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(history, full.Data.Sessions) || len(history) != 430 {
		t.Fatal("full history changed")
	}
}

func TestRetainedReadsValidateOmittedHistory(t *testing.T) {
	for _, raw := range []string{`{"status":`, `{"status":"stopped","pages":42}`, `{"status":"stopped","generation":"invalid"}`} {
		t.Run(raw, func(t *testing.T) {
			s, err := Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			// The invalid row is older than every displayed settled record.
			if _, err := s.db.Exec(`INSERT INTO sessions(id,profile_id,status,data,lease_hash) VALUES('bad','p','stopped',?,'')`, raw); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 105; i++ {
				id := fmt.Sprint(i)
				if err := s.SaveSession(id, "p", "stopped", domain.Session{ID: id, Status: "stopped"}, new("")); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.ReadState(t.Context()); err == nil {
				t.Fatal("full read accepted invalid history")
			}
			if _, err := s.ReadWorkspaceState(t.Context()); err == nil {
				t.Fatal("window ignored invalid history")
			}
			if _, _, err := s.ReadAdmission(t.Context(), domain.WorkspaceSettings{}); err == nil {
				t.Fatal("admission ignored invalid history")
			}
		})
	}
}

var benchmarkRetainedSessions []domain.Session

func BenchmarkSessionReadPaths(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "workspace.sqlite"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	if err := s.Transaction(func(tx *Tx) error {
		for i := 0; i < 2000; i++ {
			session := domain.Session{ID: fmt.Sprint(i), ProfileID: "synthetic", Status: "stopped"}
			if i < 5 {
				session.CleanupPending = true
			}
			if err := tx.SaveSession(session.ID, session.ProfileID, session.Status, session, new("")); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"full-history", "state-window", "admission"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var sessions []domain.Session
				var err error
				switch mode {
				case "full-history":
					err = readSessions(s.reads, &sessions)
				case "state-window":
					sessions, err = readRetainedSessions(s.reads, 100, true)
				case "admission":
					sessions, err = readRetainedSessions(s.reads, 0, false)
				}
				if err != nil {
					b.Fatal(err)
				}
				benchmarkRetainedSessions = sessions
			}
		})
	}
}
