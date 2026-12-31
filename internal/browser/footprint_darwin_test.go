//go:build darwin && cgo

package browser

import (
	"context"
	"os"
	"testing"
)

func TestPhysicalFootprintIsOptionalAndCancellable(t *testing.T) {
	if got := processFootprintMB(t.Context(), []int{os.Getpid()}); got == nil || *got <= 0 {
		t.Fatal("no physical footprint for this process")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if processFootprintMB(ctx, []int{os.Getpid()}) != nil || processFootprintMB(t.Context(), nil) != nil {
		t.Fatal("missing samples must not be reported as measured zero")
	}
}
