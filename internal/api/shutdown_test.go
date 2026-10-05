package api

import (
	"errors"
	"net"
	"testing"
)

type failingCloseListener struct {
	net.Listener
	err error
}

func (l failingCloseListener) Close() error {
	_ = l.Listener.Close()
	return l.err
}

func TestCloseReportsListenerCleanupFailure(t *testing.T) {
	server, err := New(&fakeWorkspace{}, Options{DataDir: privateTempDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = server.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("listener cleanup failed")
	server.listener = failingCloseListener{Listener: server.listener, err: failure}
	if err = server.Close(); !errors.Is(err, failure) {
		t.Fatalf("cleanup failure was discarded: %v", err)
	}
}
