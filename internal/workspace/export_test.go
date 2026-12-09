package workspace

import (
	"context"
	"net"
)

// SetRotationDialerForTest overrides outbound direct connections for proxy.rotate in package tests.
func SetRotationDialerForTest(w *Workspace, dial func(context.Context, string, string) (net.Conn, error)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rotationDial = dial
}
