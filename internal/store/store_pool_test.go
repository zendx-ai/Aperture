package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpenConfiguresWriterSyncFullAndEveryReadPoolConn(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var syncMode int
	if err := s.db.QueryRow("PRAGMA synchronous").Scan(&syncMode); err != nil {
		t.Fatal(err)
	}
	if syncMode != 2 {
		t.Fatalf("writer PRAGMA synchronous = %d, want 2 (FULL)", syncMode)
	}

	conns := make([]*sql.Conn, 4)
	defer func() {
		for _, c := range conns {
			if c != nil {
				_ = c.Close()
			}
		}
	}()
	for i := range conns {
		c, err := s.reads.Conn(context.Background())
		if err != nil {
			t.Fatalf("conn %d: %v", i, err)
		}
		conns[i] = c
		var queryOnly, busyTimeout int
		if err := c.QueryRowContext(context.Background(), "PRAGMA query_only").Scan(&queryOnly); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRowContext(context.Background(), "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
			t.Fatal(err)
		}
		if queryOnly != 1 || busyTimeout != 5000 {
			t.Fatalf("read conn %d pragmas: query_only=%d busy_timeout=%d, want 1 and 5000", i, queryOnly, busyTimeout)
		}
	}
}
